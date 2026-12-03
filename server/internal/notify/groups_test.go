package notify_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// teamKinds are the kinds a Team's members get (Event.TeamMembersOf), and
// the group a Team member's Opt-out of which stops them.
var teamKinds = map[notify.Kind]notify.Group{
	notify.KindTeamDigest: notify.GroupDigest,

	notify.KindHeadsUp:         notify.GroupRoutine,
	notify.KindRotated:         notify.GroupRoutine,
	notify.KindDeletionWarning: notify.GroupRoutine,
	notify.KindDeleted:         notify.GroupRoutine,

	notify.KindRotationFailed: notify.GroupAttention,
	notify.KindBrokenBinding:  notify.GroupAttention,
	notify.KindDeletedInEntra: notify.GroupAttention,
	notify.KindOrphanReported: notify.GroupAttention,
	// Expiry warning and Expired are about unmanaged client secrets, which
	// someone has to rotate by hand (owner decision, 2026-11-18).
	notify.KindExpiryWarning: notify.GroupAttention,
	notify.KindExpired:       notify.GroupAttention,
}

// notTeamEmail are the kinds no Opt-out stops, and why.
var notTeamEmail = map[notify.Kind]string{
	notify.KindInvitation:                 "goes to the invited address",
	notify.KindMailConnectionTest:         "goes to the address an Organization admin chose",
	notify.KindClaimRequestSubmitted:      "goes to Organization admins, who decide it",
	notify.KindClaimRequestDecided:        "goes to Team owners, about a request they made",
	notify.KindMembershipRequestSubmitted: "goes to Team owners, and waits for their decision",
	notify.KindMembershipRequestDecided:   "goes to the requester",
	notify.KindAppRegistrationTransferred: "goes to both Teams' Team owners: a change of who's responsible (#408)",
	notify.KindTransferRequestSubmitted:   "goes to the receiving Team's Team owners, and waits for their decision (#408)",
	notify.KindTransferRequestDecided:     "goes to the giving Team's Team owners, about a request it made (#408)",
	notify.KindConnectionRotated:          "goes to Organization admins",
	notify.KindConnectionRotationFailed:   "goes to Organization admins",
	notify.KindConnectionExpiryWarning:    "goes to Organization admins",
	notify.KindConnectionExpiryUnknown:    "goes to Organization admins",
	notify.KindCheckFailing:               "goes to Organization admins",
	notify.KindCheckRecovered:             "goes to Organization admins",
	notify.KindOrganizationDigest:         "each member opts in to their own",
	notify.KindOrphanDeleted:              "emails no one: it's for digests only",
	notify.KindExpiredCleanedUp:           "emails no one: it's for digests only",
	notify.KindExtraAddressAdded:          "goes once to the extra address just added, to say so",
}

// TestEveryKindHasAGroup: each kind a Team's members get is in the group
// the approved design names, and every other kind is listed, with why no
// Opt-out stops it. A new Kind fails this test until someone decides.
func TestEveryKindHasAGroup(t *testing.T) {
	for k, want := range teamKinds {
		if got := notify.GroupOf(k); got != want {
			t.Errorf("GroupOf(%s) = %q, want %q", k, got, want)
		}
	}
	for k := range notTeamEmail {
		if got := notify.GroupOf(k); got != notify.GroupNone {
			t.Errorf("GroupOf(%s) = %q, want none: it %s", k, got, notTeamEmail[k])
		}
	}
	for _, k := range declaredKinds(t) {
		_, team := teamKinds[k]
		_, other := notTeamEmail[k]
		if team == other {
			t.Errorf("%s must be in exactly one of teamKinds and notTeamEmail: decide which group of a Team's email it is, if any", k)
		}
	}
	for _, k := range notify.SubscribableKinds {
		if notify.GroupOf(k) == notify.GroupNone {
			t.Errorf("%s is subscribable, so goes to a Team's members, but has no group", k)
		}
	}
}

// declaredKinds are the Kind constants notify.go declares.
func declaredKinds(t *testing.T) []notify.Kind {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "notify.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []notify.Kind
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "Kind" {
				continue
			}
			for _, v := range vs.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("a Kind constant isn't a string literal: %#v", v)
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, notify.Kind(s))
			}
		}
	}
	if len(out) < len(teamKinds)+len(notTeamEmail) {
		t.Fatalf("found %d Kind constants in notify.go, fewer than the %d this test lists", len(out), len(teamKinds)+len(notTeamEmail))
	}
	return out
}

// adminKinds are the kinds Lookout records for Organization admins
// (Event.OrganizationAdmins), and the group of Organization admin email
// each is in (docs/design/proposals/admin-email.md §3, D2): a check that
// works again is in the group of the check that failed.
var adminKinds = map[notify.Kind]notify.Group{
	notify.KindConnectionRotated: notify.GroupRoutine,

	notify.KindCheckFailing:             notify.GroupAttention,
	notify.KindCheckRecovered:           notify.GroupAttention,
	notify.KindConnectionRotationFailed: notify.GroupAttention,
	notify.KindConnectionExpiryWarning:  notify.GroupAttention,
	notify.KindConnectionExpiryUnknown:  notify.GroupAttention,
	notify.KindRotationFailed:           notify.GroupAttention,
	// One no Team claims, or on a connection's app registration.
	notify.KindOrphanReported: notify.GroupAttention,

	notify.KindClaimRequestSubmitted: notify.GroupClaimRequests,
}

// notAdminEmail are the kinds Lookout never records for Organization
// admins because they're one, and who gets them instead.
var notAdminEmail = map[notify.Kind]string{
	notify.KindInvitation:                 "the invited address",
	notify.KindMailConnectionTest:         "the address an Organization admin chose",
	notify.KindClaimRequestDecided:        "the requesting Team's Team owners",
	notify.KindMembershipRequestSubmitted: "the Team's Team owners",
	notify.KindMembershipRequestDecided:   "the requester",
	notify.KindAppRegistrationTransferred: "both Teams' Team owners",
	notify.KindTransferRequestSubmitted:   "the receiving Team's Team owners",
	notify.KindTransferRequestDecided:     "the giving Team's Team owners",
	notify.KindRotated:                    "the Team's members",
	notify.KindDeleted:                    "the Team's members",
	notify.KindBrokenBinding:              "the Team's members",
	notify.KindDeletedInEntra:             "the Team's members",
	notify.KindHeadsUp:                    "the Team's members",
	notify.KindDeletionWarning:            "the Team's members",
	notify.KindExpiryWarning:              "the Team's members",
	notify.KindExpired:                    "the Team's members",
	notify.KindTeamDigest:                 "the Team's members",
	notify.KindOrganizationDigest:         "each member who opts in, and its own extra addresses",
	notify.KindOrphanDeleted:              "no one: it's for digests only",
	notify.KindExpiredCleanedUp:           "no one: it's for digests only",
	notify.KindExtraAddressAdded:          "the extra address just added",
}

// TestEveryAdminKindHasAGroup: each kind recorded for Organization admins
// is in the group of Organization admin email the approved design names,
// and every other kind is listed, with who gets it instead. A new Kind
// fails this test until someone decides, and Record refuses to send a kind
// to Organization admins that's in no group
// (TestRecordRefusesAdminKindWithoutGroup), so a new Organization admin
// email can't be one its extra addresses never get.
func TestEveryAdminKindHasAGroup(t *testing.T) {
	for k, want := range adminKinds {
		if got := notify.AdminGroupOf(k); got != want {
			t.Errorf("AdminGroupOf(%s) = %q, want %q", k, got, want)
		}
	}
	for k, who := range notAdminEmail {
		if got := notify.AdminGroupOf(k); got != notify.GroupNone {
			t.Errorf("AdminGroupOf(%s) = %q, want none: it goes to %s", k, got, who)
		}
	}
	for _, k := range declaredKinds(t) {
		_, admin := adminKinds[k]
		_, other := notAdminEmail[k]
		if admin == other {
			t.Errorf("%s must be in exactly one of adminKinds and notAdminEmail: decide whether it's Organization admin email, and in which group", k)
		}
	}
	for _, g := range notify.AdminGroups {
		if !slices.Contains(slices.Collect(maps.Values(adminKinds)), g) {
			t.Errorf("no kind is in the group %q of Organization admin email", g)
		}
	}
}
