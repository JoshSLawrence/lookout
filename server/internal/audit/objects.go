package audit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Object is an object an audit entry names that has a place in the web
// app, a page or a tab or list that shows it: its type, one of ObjectTypes,
// and its ID as entries name it. An Entra tenant's ID is its tenant ID, the
// Mail connection's and the Organization's the Organization's, a client
// secret's its key ID in Entra, and a Team's settings the Team's.
type Object struct {
	Type string
	ID   string
}

// Kinds of object that aren't the target of any entry, as a page's objects
// name them.
const (
	// ObjectExtraAddress is an extra address: a Team's, shown on its
	// Notifications tab, one of the Organization digest's, shown on the
	// Extra addresses page, or one of Organization admin email's.
	ObjectExtraAddress = "extra_address"
	// ObjectTeamSettings is a Team's Defaults and its Team digest, on its
	// Defaults and Notifications tabs, by the Team's ID.
	ObjectTeamSettings = "team_settings"
)

// ObjectTypes are the kinds of object an audit entry can name that have a
// place, which an Organization admin may open every one of, but for
// another member's Subscription.
var ObjectTypes = []string{
	TargetAppRegistration, TargetRotationBinding, TargetTeam, TargetAccount,
	TargetEntraTenant, TargetKeyVaultConnection, TargetKeyVault, TargetMailConnection,
	TargetClientSecret, TargetClaimRequest, TargetTransferRequest, TargetMembershipRequest, TargetInvitation,
	ObjectExtraAddress, ObjectTeamSettings, TargetOrganization, TargetSubscription, TargetBulkAction,
}

// MemberObjectTypes are the kinds an Organization member who isn't an
// Organization admin may be offered. Any member may open an app
// registration's page, with its client secrets, a Rotation binding's and a
// Team's. The rest are offered as ListAuditObjects says, by the reader's
// part in each: a claim request to its Team's members and its requester, a
// Transfer request to either of its Teams' members and its sender, a
// Membership request to its Team's owners and its requester, a Team's
// settings to its members, a Team's extra address to its owners, a
// Subscription to the member whose it is, and a bulk action to the member
// who prepared it. The kinds left out are Organization admins' pages: a
// member's (ADR-0012), an Entra tenant's, a Key Vault connection's, a
// Registered vault's (ADR-0013), the Mail connection's, the Invitations,
// the Organization's settings and its digest's extra addresses.
var MemberObjectTypes = []string{
	TargetAppRegistration, TargetRotationBinding, TargetTeam, TargetClientSecret,
	TargetClaimRequest, TargetTransferRequest, TargetMembershipRequest, ObjectTeamSettings, ObjectExtraAddress, TargetSubscription,
	TargetBulkAction,
}

// ObjectIDKeys are the keys in an entry's details that hold the ID of an
// object with a place, at any depth, and its type. The value is the ID, a
// from and to pair of them, or a list of them. A new action's details that
// name an object under one of these keys get its link without more work.
// A client secret, by its key ID, is its app registration's: the one whose
// ID is beside it, under appRegistrationId, or else the entry's.
var ObjectIDKeys = map[string]string{
	"accountId":            TargetAccount,
	"teamId":               TargetTeam,
	"appRegistrationId":    TargetAppRegistration,
	"bindingId":            TargetRotationBinding,
	"registeredVaultId":    TargetKeyVault,
	"keyVaultConnectionId": TargetKeyVaultConnection,
	"entraTenantId":        TargetEntraTenant,
	"tenantId":             TargetEntraTenant,
	"keyId":                TargetClientSecret,
	"clientSecretKeyId":    TargetClientSecret,
	// Several client secrets with one name (OrphanAmbiguous).
	"keyIds":              TargetClientSecret,
	"extraAddressId":      ObjectExtraAddress,
	"membershipRequestId": TargetMembershipRequest,
	// An accepted Transfer request's transfer names it.
	"transferRequestId": TargetTransferRequest,
}

// NotObjectIDKeys are the keys in an entry's details that end in "Id" but
// that a page's objects don't resolve, because they don't hold the ID of an
// object with a place, or hold one that no sentence links yet, and why.
// Every details key ending in "Id" is in ObjectIDKeys or here, as package
// httpapi's tests check of every entry they write, so a new one is placed
// on purpose.
var NotObjectIDKeys = map[string]string{
	"currentKeyId":    "a client secret's key ID in Entra, which no sentence names",
	"newKeyId":        "a client secret's key ID in Entra, which no sentence names",
	"supersededKeyId": "a client secret's key ID in Entra, which no sentence names",
	"missingKeyId":    "a client secret's key ID in Entra, which no sentence names",
	"clientSecretId":  "Lookout's ID for a client secret, which is named by its key ID instead",
	"clientId":        "an Entra application's client ID, not Lookout's",
	"appId":           "an Entra application ID, not Lookout's",
	"keyVaultSecretAppId": "the application ID a Key Vault secret's tag names: " +
		"Entra's, with no name in the sentence",
	"objectId": "an Entra object ID, not Lookout's",
	// An approved claim request's claim names the request in its
	// sentence's words only ("by an approved claim request"), and its
	// decision has an entry of its own, which links it.
	"claimRequestId": "a claim request, which its claim's sentence doesn't name",
	// A binding's vault's connection, for Organization admins only
	// (AdminDetails): a Key Vault connection's ID or an Entra tenant's, as
	// vaultConnectionKind says, so no one kind. No sentence names it: a
	// binding's entry names its Registered vault, which links to its
	// connection (#294, D3).
	"vaultConnectionId":            "a connection of either kind, as vaultConnectionKind says, which no sentence names",
	"vaultConnectionEntraTenantId": "the Entra tenant of a binding's vault's connection, which no sentence names",
	// What Graph said of a failed rotation (GraphDetails), for a support
	// case with Microsoft.
	"graphRequestId":       "Microsoft Graph's ID for a request it answered: no page",
	"graphClientRequestId": "Microsoft Graph's client request ID for a request it answered: no page",
	// The bulk action that made a change (bulk-actions.md §8.8). Its own
	// entries name it as their target, which links its result page.
	"bulkActionId": "a bulk action, which a change's sentence doesn't name: its own entries link it",
}

// objectsOf returns the objects that entries name, as they'll be sent,
// that exist now in the Organization and that reader may open: every kind
// for an Organization admin (admin), and MemberObjectTypes for anyone else,
// each as ListAuditObjects says, and the Organization's settings to an
// Organization admin. It reads them in one query of a primary-key lookup
// per kind, with the reader's Teams read once, so a page costs the same
// whatever it holds, and none if it names nothing else.
//
// It reads only entries as they'll be sent, with what the reader may not
// see already left out (ListOrganization), so a detail they don't get is
// never resolved. Besides their details, entries name objects by their
// target, their related app registration, Team and Entra tenant, and their
// actor; a Team they name also names its settings.
func objectsOf(ctx context.Context, db dbq.DBTX, orgID, reader uuid.UUID, entries []Row, admin bool) ([]Object, error) {
	types := ObjectTypes
	if !admin {
		types = MemberObjectTypes
	}
	named := map[string]map[uuid.UUID]bool{}
	// A client secret is named by its app registration and key ID.
	type secret struct{ app, key uuid.UUID }
	secrets := map[secret]bool{}
	add := func(typ, id, app string) {
		// The Organization's settings are offered by the page (below).
		if !slices.Contains(types, typ) || typ == TargetOrganization {
			return
		}
		u, err := uuid.Parse(id)
		if err != nil {
			return
		}
		if typ == TargetClientSecret {
			if a, err := uuid.Parse(app); err == nil {
				secrets[secret{a, u}] = true
			}
			return
		}
		set := func(typ string) {
			if named[typ] == nil {
				named[typ] = map[uuid.UUID]bool{}
			}
			named[typ][u] = true
		}
		set(typ)
		if typ == TargetTeam && slices.Contains(types, ObjectTeamSettings) {
			set(ObjectTeamSettings)
		}
	}
	for _, e := range entries {
		app := ""
		if e.AppRegistrationID != nil {
			app = e.AppRegistrationID.String()
		}
		// A client secret's entry names it by Lookout's own ID for it, and
		// its details by its key ID.
		if e.TargetType != TargetClientSecret {
			add(e.TargetType, e.TargetID, app)
		}
		for typ, id := range map[string]*uuid.UUID{
			TargetAppRegistration: e.AppRegistrationID, TargetTeam: e.TeamID, TargetEntraTenant: e.EntraTenantID,
			TargetAccount: e.ActorAccountID,
		} {
			if id != nil {
				add(typ, id.String(), app)
			}
		}
		var details any
		if err := json.Unmarshal(e.Details, &details); err != nil {
			return nil, fmt.Errorf("read audit entry %d: %w", e.ID, err)
		}
		namedIn(details, app, add)
	}
	// An Organization admin may open the Organization's settings from any
	// page of its audit log, as entries name them in words, not by ID ("the
	// Organization defaults"). The Organization is the one being read, so it
	// exists.
	out := []Object{}
	if admin && len(entries) > 0 {
		out = append(out, Object{Type: TargetOrganization, ID: orgID.String()})
	}
	if len(named) == 0 && len(secrets) == 0 {
		return out, nil
	}
	ids := func(typ string) []uuid.UUID {
		out := make([]uuid.UUID, 0, len(named[typ]))
		for id := range named[typ] {
			out = append(out, id)
		}
		return out
	}
	secretApps, secretKeys := make([]uuid.UUID, 0, len(secrets)), make([]uuid.UUID, 0, len(secrets))
	for s := range secrets {
		secretApps, secretKeys = append(secretApps, s.app), append(secretKeys, s.key)
	}
	rows, err := dbq.New(db).ListAuditObjects(ctx, dbq.ListAuditObjectsParams{
		OrganizationID:        orgID,
		Reader:                reader,
		Admin:                 admin,
		AppRegistrationIds:    ids(TargetAppRegistration),
		RotationBindingIds:    ids(TargetRotationBinding),
		TeamIds:               ids(TargetTeam),
		AccountIds:            ids(TargetAccount),
		EntraTenantIds:        ids(TargetEntraTenant),
		KeyVaultConnectionIds: ids(TargetKeyVaultConnection),
		KeyVaultIds:           ids(TargetKeyVault),
		// The Mail connection's ID is the Organization's.
		MailConnection:                 named[TargetMailConnection][orgID],
		ClientSecretAppRegistrationIds: secretApps,
		ClientSecretKeyIds:             secretKeys,
		ClaimRequestIds:                ids(TargetClaimRequest),
		TransferRequestIds:             ids(TargetTransferRequest),
		MembershipRequestIds:           ids(TargetMembershipRequest),
		InvitationIds:                  ids(TargetInvitation),
		ExtraAddressIds:                ids(ObjectExtraAddress),
		TeamSettingsIds:                ids(ObjectTeamSettings),
		SubscriptionIds:                ids(TargetSubscription),
		BulkActionIds:                  ids(TargetBulkAction),
	})
	if err != nil {
		return nil, fmt.Errorf("read which objects the audit log names exist: %w", err)
	}
	for _, r := range rows {
		out = append(out, Object{Type: r.Type, ID: r.ID})
	}
	slices.SortFunc(out, func(a, b Object) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID))
	})
	// A client secret named twice, by two entries, or a key ID shared by two
	// app registrations, is listed once.
	return slices.Compact(out), nil
}

// namedIn calls add with each object ID that details, decoded from JSON,
// holds under one of ObjectIDKeys, at any depth, and the app registration
// it's of: the one whose ID is beside it, or else app.
func namedIn(details any, app string, add func(typ, id, app string)) {
	switch v := details.(type) {
	case map[string]any:
		if id, ok := v["appRegistrationId"].(string); ok {
			app = id
		}
		for k, x := range v {
			if typ, ok := ObjectIDKeys[k]; ok {
				switch id := x.(type) {
				case string:
					add(typ, id, app)
				case map[string]any:
					// A change, from one to another.
					for _, side := range []string{"from", "to"} {
						if s, ok := id[side].(string); ok {
							add(typ, s, app)
						}
					}
				case []any:
					for _, one := range id {
						if s, ok := one.(string); ok {
							add(typ, s, app)
						}
					}
				}
			}
			namedIn(x, app, add)
		}
	case []any:
		for _, x := range v {
			namedIn(x, app, add)
		}
	}
}
