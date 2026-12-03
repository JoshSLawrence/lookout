package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// Opt-outs: each Team member's choice of which groups of a Team's email
// they get.

const teamEmailPath = "/api/v1/orgs/contoso/team-email"

func teamEmailOf(teamID uuid.UUID) string {
	return "/api/v1/orgs/contoso/teams/" + teamID.String() + "/email"
}

func (h *harness) setMyTeamEmail(b *browser, teamID uuid.UUID, digest, routine, attention bool) *response {
	h.t.Helper()
	return h.call(b, http.MethodPut, teamEmailOf(teamID)+"/me", api.TeamEmailReceives{Digest: digest, Routine: routine, Attention: attention})
}

// myTeamEmail is what b gets of its Team's email.
func (h *harness) myTeamEmail(b *browser, teamID uuid.UUID) api.MyTeamEmail {
	h.t.Helper()
	list := decode[api.MyTeamEmailList](h.t, h.call(b, http.MethodGet, teamEmailPath, nil))
	for _, t := range list.Teams {
		if t.Team.Id == teamID {
			return t
		}
	}
	h.t.Fatalf("%s isn't on Team %s: %+v", b.accountID, teamID, list)
	return api.MyTeamEmail{}
}

func receives(digest, routine, attention bool) api.TeamEmailReceives {
	return api.TeamEmailReceives{Digest: digest, Routine: routine, Attention: attention}
}

// optOutEntries are the details of each team.email_opt_out_changed entry
// for team by account, oldest first, as "group receiving role".
func (h *harness) optOutEntries(team, account uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT details->>'group', details->>'receiving', acting_role FROM audit_entries
		WHERE action = 'team.email_opt_out_changed' AND target_type = 'team' AND target_id = $1 AND team_id = $2
		  AND actor_account_id = $3 ORDER BY id`, team.String(), team, account)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var group, receiving, role string
		if err := rows.Scan(&group, &receiving, &role); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, group+" "+receiving+" "+role)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestMyTeamEmail: each Team member lists their Teams with every group on
// until they turn one off, and changes only their own choices, each change
// audited in the Team's Activity. A Team owner chooses as a Team member
// does, Needs attention included, and a change of role keeps the choices.
// Leaving the Team clears them.
func TestMyTeamEmail(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	payments, ops := o.payments.Id, o.ops.Id

	// Dana is a Team member of Payments and the Team owner of Operations.
	list := decode[api.MyTeamEmailList](t, h.call(o.dana, http.MethodGet, teamEmailPath, nil))
	if list.TimeZone != "UTC" || len(list.Teams) != 2 || list.Teams[0].Team.Name != "Operations" || list.Teams[1].Team.Name != "Payments" {
		t.Fatalf("Dana's Teams: %+v", list)
	}
	for _, team := range list.Teams {
		if team.Receives != receives(true, true, true) ||
			team.Digest != (api.TeamDigestSchedule{Cadence: api.Weekly, Time: "08:00", Weekday: api.Monday, MonthDay: 1}) {
			t.Errorf("before any choice, %s: %+v", team.Team.Name, team)
		}
	}
	if got := decode[api.MyTeamEmailList](t, h.call(o.avery, http.MethodGet, teamEmailPath, nil)); len(got.Teams) != 0 {
		t.Errorf("Avery is on no Team, but lists %+v", got.Teams)
	}

	// Dana turns everything off for Payments: one entry for each group,
	// as a Team member, in Payments' Activity.
	res := h.setMyTeamEmail(o.dana, payments, false, false, false)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MyTeamEmail](t, res); got.Receives != receives(false, false, false) || got.Team.Id != payments {
		t.Errorf("after turning everything off: %+v", got)
	}
	want := []string{"digest false team_member", "routine false team_member", "attention false team_member"}
	if got := h.optOutEntries(payments, o.dana.accountID); !slices.Equal(got, want) {
		t.Errorf("audit: %v, want %v", got, want)
	}
	activity := decode[api.AuditPage](t, h.call(o.blake, http.MethodGet, teamPath("contoso", payments)+"/activity?action=team.email_opt_out_changed", nil))
	if len(activity.Entries) != 3 {
		t.Errorf("Payments' Activity has %d Opt-out entries, want 3", len(activity.Entries))
	}
	// Saving the same choices again records nothing; turning one back on
	// records it.
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, false, false), http.StatusOK)
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, false), http.StatusOK)
	want = append(want, "routine true team_member")
	if got := h.optOutEntries(payments, o.dana.accountID); !slices.Equal(got, want) {
		t.Errorf("audit: %v, want %v", got, want)
	}
	// It's Payments' choice only.
	if got := h.myTeamEmail(o.dana, ops).Receives; got != receives(true, true, true) {
		t.Errorf("Dana's Operations email changed with Payments': %+v", got)
	}

	// A Team owner turns Needs attention off as a Team member does: it's
	// saved, and audited as a Team owner.
	res = h.setMyTeamEmail(o.blake, payments, true, true, false)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MyTeamEmail](t, res); got.Receives != receives(true, true, false) || got.Role != api.TeamRoleOwner {
		t.Errorf("Blake, a Team owner, after turning Needs attention off: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM team_email_opt_outs WHERE account_id = $1 AND team_id = $2 AND email_group = 'attention'`,
		o.blake.accountID, payments); n != 1 {
		t.Errorf("Blake's Needs attention Opt-out: %d rows, want 1", n)
	}
	// And the others, and back on.
	wantStatus(t, h.setMyTeamEmail(o.blake, payments, false, true, false), http.StatusOK)
	wantStatus(t, h.setMyTeamEmail(o.blake, payments, false, true, true), http.StatusOK)
	if got := h.myTeamEmail(o.blake, payments).Receives; got != receives(false, true, true) {
		t.Errorf("Blake, a Team owner: %+v", got)
	}
	if got, want := h.optOutEntries(payments, o.blake.accountID),
		[]string{"attention false team_owner", "digest false team_owner", "attention true team_owner"}; !slices.Equal(got, want) {
		t.Errorf("Blake's audit: %v, want %v", got, want)
	}
	// Dana, the Team owner of Operations, too.
	wantStatus(t, h.setMyTeamEmail(o.dana, ops, true, true, false), http.StatusOK)
	if got := h.myTeamEmail(o.dana, ops).Receives; got != receives(true, true, false) {
		t.Errorf("Dana, Operations' Team owner: %+v", got)
	}
	wantStatus(t, h.setMyTeamEmail(o.dana, ops, true, true, true), http.StatusOK)

	// Only a Team's own members choose: not an Organization admin who
	// isn't on it, nor another Organization's Team.
	wantError(t, h.setMyTeamEmail(o.avery, payments, false, true, true), http.StatusForbidden, "not_team_member")
	wantError(t, h.setMyTeamEmail(o.dana, uuid.New(), false, true, true), http.StatusNotFound, "team_not_found")

	// Made a Team owner, Dana keeps her choices, Needs attention off
	// included: the row from when she was a Team member applies.
	wantStatus(t, h.setTeamRole(o.blake, "contoso", payments, o.dana.accountID, api.TeamRoleOwner, nil), http.StatusOK)
	if got := h.myTeamEmail(o.dana, payments); got.Receives != receives(false, true, false) || got.Role != api.TeamRoleOwner {
		t.Errorf("Dana as Team owner: %+v", got)
	}
	// As a Team owner she turns Needs attention on again, audited as one.
	entries := len(h.optOutEntries(payments, o.dana.accountID))
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, true), http.StatusOK)
	if got := h.optOutEntries(payments, o.dana.accountID); !slices.Equal(got[entries:], []string{"attention true team_owner"}) {
		t.Errorf("Dana's audit as a Team owner: %v", got[entries:])
	}
	// And off, which stays off when she's a Team member again.
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, false), http.StatusOK)
	wantStatus(t, h.setTeamRole(o.blake, "contoso", payments, o.dana.accountID, api.TeamRoleMember, nil), http.StatusOK)
	if got := h.myTeamEmail(o.dana, payments); got.Receives != receives(false, true, false) {
		t.Errorf("Dana as Team member again: %+v", got)
	}

	// Leaving the Team clears her choices: rejoining starts with
	// everything on.
	wantStatus(t, h.removeTeamMember(o.blake, "contoso", payments, o.dana.accountID, nil), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM team_email_opt_outs WHERE account_id = $1 AND team_id = $2`, o.dana.accountID, payments); n != 0 {
		t.Errorf("Dana left Payments, but %d of her Opt-outs remain", n)
	}
	o.addDana()
	if got := h.myTeamEmail(o.dana, payments).Receives; got != receives(true, true, true) {
		t.Errorf("Dana rejoined Payments: %+v", got)
	}
}

// TestMyTeamEmailNeedsEveryGroup: a body that leaves out a group is
// refused, naming what's missing, rather than turning it off.
func TestMyTeamEmailNeedsEveryGroup(t *testing.T) {
	parallel(t)
	// The bodies don't match openapi.yaml, so the harness mustn't refuse
	// them first.
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	payments := h.createTeam(avery, "contoso", "Payments").Id
	for body, missing := range map[string]string{
		`{"digest": false}`:                    "routine, attention",
		`{"digest": false, "attention": true}`: "routine",
		`{}`:                                   "digest, routine, attention",
		// null would decode to false: the same silent Opt-out.
		`{"digest": null, "routine": true, "attention": true}`: "digest",
	} {
		res := h.call(avery, http.MethodPut, teamEmailOf(payments)+"/me", json.RawMessage(body))
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "leaves out "+missing+": send each of digest, routine, attention, as true or false") {
			t.Errorf("%s: message %q doesn't name %s", body, msg, missing)
		}
	}
	if n := h.count(`SELECT count(*) FROM team_email_opt_outs`); n != 0 {
		t.Errorf("a refused body wrote %d Opt-outs", n)
	}
	if got := h.myTeamEmail(avery, payments).Receives; got != receives(true, true, true) {
		t.Errorf("after refused bodies: %+v", got)
	}
	// With all three, it's saved.
	wantStatus(t, h.call(avery, http.MethodPut, teamEmailOf(payments)+"/me",
		json.RawMessage(`{"digest": false, "routine": true, "attention": true}`)), http.StatusOK)
	if got := h.myTeamEmail(avery, payments).Receives; got != receives(false, true, true) {
		t.Errorf("after a whole body: %+v", got)
	}
}

// TestTeamEmailChoicesAreForManagers: a Team's Team members see how many
// get each group of its email; its Team owners and Organization admins
// also see each member's choices, by name; anyone else sees nothing.
func TestTeamEmailChoicesAreForManagers(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	payments := o.payments.Id
	erin := h.join(o.avery, "contoso", "spoofer")
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, false), http.StatusOK)
	// Blake, its Team owner, has Needs attention off, which the counts
	// and his choices show as a Team member's would.
	wantStatus(t, h.setMyTeamEmail(o.blake, payments, true, false, false), http.StatusOK)
	counts := api.TeamEmailCounts{Digest: 1, Routine: 1, Attention: 0}

	// Dana, a Team member: counts, and no names.
	res := h.call(o.dana, http.MethodGet, teamEmailOf(payments), nil)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamEmail](t, res); got.Members != 2 || got.Receiving != counts || got.CanManage || got.Choices != nil {
		t.Errorf("as a Team member: %+v", got)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(res.Body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["choices"]; ok || strings.Contains(string(res.Body), o.dana.accountID.String()) {
		t.Errorf("a Team member sees others' choices: %s", res.Body)
	}

	// Blake, its Team owner, and Avery, an Organization admin on no Team:
	// everyone's choices, by name.
	blakeName, _ := h.accountOf(o.blake)
	danaName, _ := h.accountOf(o.dana)
	for who, b := range map[string]*browser{"Team owner": o.blake, "Organization admin": o.avery} {
		got := decode[api.TeamEmail](t, h.call(b, http.MethodGet, teamEmailOf(payments), nil))
		if got.Members != 2 || got.Receiving != counts || !got.CanManage || got.Choices == nil {
			t.Fatalf("as %s: %+v", who, got)
		}
		byName := map[string]api.TeamEmailChoice{}
		for _, c := range *got.Choices {
			byName[c.Account.DisplayName] = c
		}
		if c := byName[danaName]; c.Account.Id != o.dana.accountID || c.Role != api.TeamRoleMember ||
			c.Receives != receives(false, true, false) {
			t.Errorf("as %s, Dana's choices: %+v", who, c)
		}
		if c := byName[blakeName]; c.Role != api.TeamRoleOwner || c.Receives != receives(true, false, false) {
			t.Errorf("as %s, Blake's choices: %+v", who, c)
		}
	}

	// Erin, a member on no Team, sees nothing, and nobody sees another
	// Organization's Team.
	wantError(t, h.call(erin, http.MethodGet, teamEmailOf(payments), nil), http.StatusForbidden, "team_member_required")
	wantError(t, h.call(erin, http.MethodPut, teamEmailOf(payments)+"/me", receives(false, false, true)), http.StatusForbidden, "not_team_member")
	wantError(t, h.call(o.avery, http.MethodGet, teamEmailOf(uuid.New()), nil), http.StatusNotFound, "team_not_found")
}

// TestTeamDigestRecipientsExcludeOptOuts: the Team digest's recipients, as
// the Team digest settings count them and as Send now to everyone sends
// it, leave out Team members who turned it off, and the count, the toast's
// count and the emails agree. Sending it to yourself ignores your choice.
func TestTeamDigestRecipientsExcludeOptOuts(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments := o.payments.Id
	_, blakeAddr := h.accountOf(o.blake)

	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, true), http.StatusOK)
	if got := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil)); got.Recipients != 1 {
		t.Errorf("with Dana's digest off, it has %d recipients, want 1", got.Recipients)
	}
	sent := len(h.mail.Sent())
	res := h.sendTeamDigest(o.blake, payments, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.DigestSent](t, res); got.Recipients != 1 {
		t.Errorf("sent to %d recipients, want 1", got.Recipients)
	}
	if got := recipients(h.mailSince(sent, "Daily Team digest for Payments")); !slices.Equal(got, []string{blakeAddr}) {
		t.Errorf("it went to %v, want only Blake", got)
	}

	// With every Team member's off, there's nobody to send it to, but
	// Blake can still send it to himself.
	wantStatus(t, h.setMyTeamEmail(o.blake, payments, false, true, true), http.StatusOK)
	if got := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil)); got.Recipients != 0 {
		t.Errorf("with every digest off, it has %d recipients", got.Recipients)
	}
	wantError(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusConflict, "no_recipients")
	sent = len(h.mail.Sent())
	wantStatus(t, h.sendTeamDigest(o.blake, payments, api.Self), http.StatusOK)
	if got := recipients(h.mailSince(sent, "Daily Team digest for Payments")); !slices.Equal(got, []string{blakeAddr}) {
		t.Errorf("sent to himself, it went to %v", got)
	}
}
