package httpapi_test

// Members, in bulk (bulk-actions.md slice 8): team_members.remove removes
// a Team's members from it, from its Members tab; members.remove removes
// members from the Organization, from Members; and invitations.revoke and
// invitations.resend revoke or resend Invitations, from the Invitations
// tab. Each row is the single action's own code, as the person, now; the
// person themself and a Team's last Team owner are skipped; and each
// Invitation a Resend resends is emailed on its own, once it ends.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// bulkMembersOrg is a memberDirectoryOrg with more people: Avery is its
// Organization admin; Blake the only Team owner of Payments, on which Dana,
// Gale and Hana are Team members; Erin and Gale the two Team owners of
// Operations; Iris an Organization member on no Team.
type bulkMembersOrg struct {
	*memberDirectoryOrg
	orgID            uuid.UUID
	gale, hana, iris *browser
	ops              uuid.UUID
}

func newBulkMembersOrg(t *testing.T) *bulkMembersOrg {
	t.Helper()
	d := newMemberDirectoryOrg(t)
	h := d.h
	o := &bulkMembersOrg{memberDirectoryOrg: d}
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&o.orgID); err != nil {
		t.Fatal(err)
	}
	o.gale = h.browserFor(h.seedAccount("contoso", "Gale Garcia", "gale@contoso.example", ""))
	o.hana = h.browserFor(h.seedAccount("contoso", "Hana Hughes", "hana@contoso.example", ""))
	o.iris = h.browserFor(h.seedAccount("contoso", "Iris Ito", "iris@contoso.example", ""))
	h.onTeam(o.payments.Id, o.gale.accountID, api.TeamRoleMember)
	h.onTeam(o.payments.Id, o.hana.accountID, api.TeamRoleMember)
	o.ops = h.seedTeam(o.orgID, "Operations", o.erin.accountID)
	h.onTeam(o.ops, o.gale.accountID, api.TeamRoleOwner)
	return o
}

// prepareMembers prepares, as b, a bulk action of action on sel, and
// returns the response.
func (h *harness) prepareMembers(b *browser, action bulk.Action, sel api.BulkSelection) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(action), Selection: sel})
}

// mustPrepareMembers is prepareMembers, failing the test unless it's
// prepared.
func (h *harness) mustPrepareMembers(b *browser, action bulk.Action, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.prepareMembers(b, action, sel)
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// teamMembersOf is a selection of all that match q, or every member with
// q "", of a Team's member list.
func teamMembersOf(team uuid.UUID, q string) api.BulkSelection {
	return api.BulkSelection{TeamId: &team, MemberQuery: searchOf[api.MemberListQuery](q)}
}

// searchOf is a list's search q as its query object, with no search for "".
func searchOf[T api.MemberListQuery | api.InvitationListQuery](q string) *T {
	var out T
	if q != "" {
		switch v := any(&out).(type) {
		case *api.MemberListQuery:
			v.Q = &q
		case *api.InvitationListQuery:
			v.Q = &q
		}
	}
	return &out
}

// rowsByName is a bulk action's rows, by name.
func (h *harness) rowsByName(b *browser, id uuid.UUID) map[string]api.BulkActionItem {
	h.t.Helper()
	out := map[string]api.BulkActionItem{}
	for _, it := range h.bulkItems(b, id, "", 100) {
		out[it.Name] = it
	}
	return out
}

// wantRow fails the test unless row is in state, with reason (or none for
// ""), saying message.
func wantRow(t *testing.T, name string, row api.BulkActionItem, state bulk.State, reason, message string) {
	t.Helper()
	gotReason := ""
	if row.Reason != nil {
		gotReason = *row.Reason
	}
	gotMessage := ""
	if row.Message != nil {
		gotMessage = *row.Message
	}
	if row.State != api.BulkActionItemState(state) || gotReason != reason || gotMessage != message {
		t.Errorf("%s's row: %s %q %q, want %s %q %q", name, row.State, gotReason, gotMessage, state, reason, message)
	}
}

// onTeamCount is how many of accounts are on team.
func (h *harness) onTeamCount(team uuid.UUID, accounts ...uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND account_id = ANY ($2)`, team, accounts)
}

// inOrgCount is how many of accounts are members of org.
func (h *harness) inOrgCount(org uuid.UUID, accounts ...uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM organization_members WHERE organization_id = $1 AND account_id = ANY ($2)`, org, accounts)
}

// detailsOf is an audit entry's details.
func detailsOf(t *testing.T, e auditEntry) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(e.details, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestBulkRemoveTeamMembers covers a Team owner removing every member of
// their Team that matches the list: themself is skipped, the rest removed as
// one Remove would, each audited with the bulk action's ID and marked done
// in the same transaction, the bulk action's own entries naming the Team.
func TestBulkRemoveTeamMembers(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	before := h.lastAuditID()

	a := h.mustPrepareMembers(o.blake, bulk.RemoveTeamMembers, teamMembersOf(o.payments.Id, ""))
	if a.Counts.Total != 4 || a.Counts.Waiting != 3 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "remove 3 members" ||
		a.TeamId == nil || *a.TeamId != o.payments.Id || a.TeamName == nil || *a.TeamName != "Payments" {
		t.Fatalf("prepared %+v %v %v %v", a.Counts, a.ConfirmPhrase, a.TeamId, a.TeamName)
	}
	if got := skipsOf(a); got["self: That's you. Leave from the Team's page."] != 1 {
		t.Errorf("skipped %v, want Blake, themself", got)
	}
	// It takes no Team as it starts: it's the one it was prepared for.
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/start",
		api.StartBulkActionRequest{Confirm: a.ConfirmPhrase, TeamId: &o.payments.Id}), http.StatusBadRequest)
	wantError(t, h.startBulk(o.blake, a.Id, "remove 2 members"), http.StatusUnprocessableEntity, "confirmation_mismatch")
	wantStatus(t, h.startBulk(o.blake, a.Id, "Remove  3 MEMBERS"), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 3 {
		t.Fatalf("after its run: %s %+v", got.Status, got.Counts)
	}
	h.wantActedMarked(a.Id, 3)
	if n := h.onTeamCount(o.payments.Id, o.dana.accountID, o.gale.accountID, o.hana.accountID); n != 0 {
		t.Errorf("%d of Dana, Gale and Hana still on Payments", n)
	}
	if n := h.onTeamCount(o.payments.Id, o.blake.accountID); n != 1 {
		t.Error("Blake removed themself")
	}
	rows := h.rowsByName(o.blake, a.Id)
	wantRow(t, "Gale", rows["Gale Garcia"], bulk.StateDone, "", "Removed from the Payments Team.")
	entries := h.auditEntriesOf(before, audit.TeamMemberRemoved)
	if len(entries) != 3 {
		t.Fatalf("%d team.member_removed entries, want 3", len(entries))
	}
	for _, e := range entries {
		if d := detailsOf(t, e); d["bulkActionId"] != a.Id.String() || d["team"] != "Payments" || e.actor == nil || *e.actor != o.blake.accountID ||
			e.role != string(audit.RoleTeamOwner) {
			t.Errorf("entry %v, want Blake as Team owner, with the bulk action's ID", e)
		}
	}
	started := h.lastDetails(audit.BulkActionStarted, before)
	if started["team"] != "Payments" || started["teamId"] != o.payments.Id.String() || started["action"] != string(bulk.RemoveTeamMembers) {
		t.Errorf("bulk_action.started %v, want the Team", started)
	}
}

// TestBulkRemoveMembersSkipsWithReasons prepares each skip of a Remove by
// its reason, in its words: the person themself; a Team member who isn't
// its Team owner, for every row; and a Team's only Team owner, for a Team's
// and for the Organization's, naming the Teams. A row that would remove a
// Team's last Team owner together with another, each fine on its own,
// waits, and is skipped as it runs, under the lock: the Team keeps one.
func TestBulkRemoveMembersSkipsWithReasons(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h

	// Dana is a Team member of Payments, not its Team owner.
	a := h.mustPrepareMembers(o.dana, bulk.RemoveTeamMembers, teamMembersOf(o.payments.Id, ""))
	if got := skipsOf(a); got["forbidden: Only the Payments Team's Team owners and Organization admins can remove its members."] != 3 ||
		got["self: That's you. Leave from the Team's page."] != 1 || a.Counts.Waiting != 0 {
		t.Errorf("Dana's: %v %+v", got, a.Counts)
	}
	wantError(t, h.startBulk(o.dana, a.Id, ""), http.StatusConflict, "nothing_to_do")

	// Avery, an Organization admin, selects Blake, Payments' only Team owner.
	a = h.mustPrepareMembers(o.avery, bulk.RemoveTeamMembers, teamMembersOf(o.payments.Id, ""))
	if got := skipsOf(a); got["last_team_owner: The Payments Team's last Team owner. Remove them on their own, from their row, to choose who takes over."] != 1 ||
		a.Counts.Waiting != 3 {
		t.Errorf("Avery's of Payments: %v %+v", got, a.Counts)
	}

	// The Organization's: Avery is themself, Blake the only Team owner of
	// Payments; Erin and Gale own Operations together, so each waits.
	m := h.mustPrepareMembers(o.avery, bulk.RemoveMembers, api.BulkSelection{MemberQuery: searchOf[api.MemberListQuery]("")})
	got := skipsOf(m)
	if got["self: That's you. To leave the Organization, remove yourself from your own row."] != 1 ||
		got["last_team_owner: The only Team owner of Payments. Choose who takes over on their page first."] != 1 ||
		m.Counts.Waiting != m.Counts.Total-2 {
		t.Errorf("Avery's of the Organization: %v %+v", got, m.Counts)
	}
	// Blake owns another Team alone, too: both are named.
	h.seedTeam(o.orgID, "Billing", o.blake.accountID)
	m = h.mustPrepareMembers(o.avery, bulk.RemoveMembers, api.BulkSelection{Ids: &[]uuid.UUID{o.blake.accountID, o.iris.accountID}})
	if got := skipsOf(m); got["last_team_owner: The only Team owner of Billing and Payments. Choose who takes over on their page first."] != 1 {
		t.Errorf("Blake's row: %v", got)
	}

	// Erin and Gale, Operations' two Team owners, from the Organization:
	// the first goes, and the second is then its last, so it's skipped as
	// it runs, with the same words.
	m = h.mustPrepareMembers(o.avery, bulk.RemoveMembers, api.BulkSelection{Ids: &[]uuid.UUID{o.erin.accountID, o.gale.accountID}})
	if m.Counts.Waiting != 2 {
		t.Fatalf("prepared %+v, want both waiting", m.Counts)
	}
	h.mustStartBulk(o.avery, m)
	h.runBulk(h.bulkRunner(), m.Id)
	after := h.bulkAction(o.avery, m.Id)
	if after.Counts.Done != 1 || after.Counts.Skipped != 1 || len(after.Skipped) != 1 || !after.Skipped[0].AsItRan ||
		after.Skipped[0].Message != "The only Team owner of Operations. Choose who takes over on their page first." {
		t.Errorf("after its run: %+v %+v, want one removed and the other skipped as it ran", after.Counts, after.Skipped)
	}
	if n := h.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner'`, o.ops); n != 1 {
		t.Errorf("Operations has %d Team owners, want 1", n)
	}

	// The same of a Team's: Gale and Hana, Operations' Team owners now,
	// from Operations.
	h.onTeam(o.ops, o.hana.accountID, api.TeamRoleOwner)
	if n := h.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner'`, o.ops); n != 2 {
		t.Fatalf("Operations has %d Team owners, want 2", n)
	}
	tm := h.mustPrepareMembers(o.avery, bulk.RemoveTeamMembers, api.BulkSelection{TeamId: &o.ops, Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}})
	if tm.Counts.Waiting != 2 {
		t.Fatalf("prepared %+v, want both waiting", tm.Counts)
	}
	h.mustStartBulk(o.avery, tm)
	h.runBulk(h.bulkRunner(), tm.Id)
	after = h.bulkAction(o.avery, tm.Id)
	if after.Counts.Done != 1 || after.Counts.Skipped != 1 || !after.Skipped[0].AsItRan || after.Skipped[0].Reason != "last_team_owner" {
		t.Errorf("after its run: %+v %+v", after.Counts, after.Skipped)
	}
	if n := h.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner'`, o.ops); n != 1 {
		t.Errorf("Operations has %d Team owners, want 1: a bulk Remove left it none", n)
	}
	h.wantActedMarked(tm.Id, 1)
}

// TestBulkRemoveMembersFromTheOrganization covers an Organization admin
// removing members from the Organization as one Remove would: each leaves
// every Team, their pending Membership requests are cancelled, another
// Organization admin can go, and every entry names the bulk action.
func TestBulkRemoveMembersFromTheOrganization(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	wantStatus(t, h.askToJoin(o.hana, o.ops, ""), http.StatusCreated)
	wantStatus(t, h.setRole(o.avery, "contoso", o.iris.accountID, api.RoleAdmin), http.StatusOK)
	before := h.lastAuditID()

	a := h.mustPrepareMembers(o.avery, bulk.RemoveMembers, api.BulkSelection{Ids: &[]uuid.UUID{o.hana.accountID, o.iris.accountID, o.dana.accountID}})
	if a.Counts.Waiting != 3 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "remove 3 members" || a.TeamId != nil {
		t.Fatalf("prepared %+v %v", a.Counts, a.ConfirmPhrase)
	}
	h.mustStartBulk(o.avery, a)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(o.avery, a.Id); got.Counts.Done != 3 {
		t.Fatalf("after its run: %+v", got.Counts)
	}
	h.wantActedMarked(a.Id, 3)
	if n := h.inOrgCount(o.orgID, o.hana.accountID, o.iris.accountID, o.dana.accountID); n != 0 {
		t.Errorf("%d of them still members", n)
	}
	if n := h.count(`SELECT count(*) FROM organization_members WHERE organization_id = $1 AND role = 'admin'`, o.orgID); n != 1 {
		t.Errorf("%d Organization admins, want Avery alone", n)
	}
	for _, action := range []audit.Action{audit.MemberRemoved, audit.TeamMemberRemoved, audit.MembershipRequestCancelled} {
		entries := h.auditEntriesOf(before, action)
		if len(entries) == 0 {
			t.Errorf("no %s entries", action)
		}
		for _, e := range entries {
			if d := detailsOf(t, e); d["bulkActionId"] != a.Id.String() {
				t.Errorf("%s entry %v, want the bulk action's ID", action, d)
			}
		}
	}
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE requested_by IS NOT DISTINCT FROM $1 AND status = 'pending'`, o.hana.accountID); n != 0 {
		t.Error("Hana's request to join Operations is still pending")
	}
	if row := h.rowOf(o.avery, a.Id, o.iris.accountID); row.Message == nil || *row.Message != "Removed from the Organization." {
		t.Errorf("Iris's row: %+v", row)
	}
}

// TestBulkMembersRunAsThePersonNow: each row is checked as the person is
// as it's done. An Organization admin who stops being one sees the rows
// left fail, saying so; a Team owner too; someone removed meanwhile is
// skipped as it ran; and a Team deleted meanwhile fails the rows left.
func TestBulkMembersRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h

	// Avery is no longer an Organization admin by the second row; Erin is,
	// so the Organization keeps one. Gale left meanwhile.
	a := h.mustPrepareMembers(o.avery, bulk.RemoveMembers, api.BulkSelection{Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}})
	h.mustStartBulk(o.avery, a)
	h.exec(`DELETE FROM team_members WHERE account_id = $1`, o.gale.accountID)
	h.exec(`DELETE FROM organization_members WHERE account_id = $1`, o.gale.accountID)
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.erin.accountID)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
		}
	}
	h.runBulk(r, a.Id)
	rows := h.rowsByName(o.erin, a.Id)
	wantRow(t, "Gale", rows["Gale Garcia"], bulk.StateSkipped, "not_member", "No longer a member of the Organization.")
	wantRow(t, "Hana", rows["Hana Hughes"], bulk.StateFailed, "",
		"The person who started this bulk action is no longer an Organization admin, so Lookout left it.")
	if n := h.inOrgCount(o.orgID, o.hana.accountID); n != 1 {
		t.Error("Hana was removed by someone who no longer may")
	}
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.avery.accountID)

	// Blake stops being Payments' Team owner as it runs.
	b := h.mustPrepareMembers(o.blake, bulk.RemoveTeamMembers, teamMembersOf(o.payments.Id, ""))
	h.mustStartBulk(o.blake, b)
	h.exec(`UPDATE team_members SET role = 'owner' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.dana.accountID)
	h.exec(`UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.blake.accountID)
	h.runBulk(h.bulkRunner(), b.Id)
	for _, it := range h.bulkItems(o.blake, b.Id, "failed", 25) {
		if it.Message == nil || *it.Message !=
			"The person who started this bulk action is no longer a Team owner of the Payments Team or an Organization admin, so Lookout left it." {
			t.Errorf("row %+v", it)
		}
	}
	if got := h.bulkAction(o.blake, b.Id); got.Counts.Failed != 2 || got.Counts.Done != 0 {
		t.Errorf("Blake's: %+v, want the 2 rows left failed", got.Counts)
	}

	// The Team is deleted as it runs.
	h.onTeam(o.ops, o.hana.accountID, api.TeamRoleOwner)
	c := h.mustPrepareMembers(o.avery, bulk.RemoveTeamMembers, api.BulkSelection{TeamId: &o.ops, Ids: &[]uuid.UUID{o.erin.accountID, o.hana.accountID}})
	h.mustStartBulk(o.avery, c)
	h.exec(`DELETE FROM teams WHERE id = $1`, o.ops)
	h.runBulk(h.bulkRunner(), c.Id)
	for _, it := range h.bulkItems(o.avery, c.Id, "", 25) {
		wantRow(t, it.Name, it, bulk.StateFailed, "", "The Operations Team was deleted, so Lookout left it.")
	}
}

// TestBulkInvitations covers revoking and resending Invitations in bulk:
// those accepted, declined or revoked already are skipped, saying which; an
// expired one is resent; each resent Invitation is emailed on its own, to
// its own address, as its row commits; and each entry names the bulk
// action.
func TestBulkInvitations(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)
	pending := []api.Invitation{
		h.invite(o.avery, "contoso", "kim@adatum.example"),
		h.invite(o.avery, "contoso", "lee@adatum.example"),
		h.invite(o.avery, "contoso", "max@adatum.example"),
	}
	revoked := h.invite(o.avery, "contoso", "ned@adatum.example")
	wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+revoked.Id.String()+"/revoke", nil), http.StatusOK)
	// Max's has expired: still pending, and resent.
	h.exec(`UPDATE invitations SET expires_at = now() - interval '1 day' WHERE id = $1`, pending[2].Id)
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	a := h.mustPrepareMembers(o.avery, bulk.ResendInvitations, api.BulkSelection{InvitationQuery: searchOf[api.InvitationListQuery]("adatum")})
	if a.Counts.Waiting != 3 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "resend 3 Invitations" {
		t.Fatalf("prepared %+v %v", a.Counts, a.ConfirmPhrase)
	}
	if got := skipsOf(a); got["answered: Already revoked."] != 1 {
		t.Errorf("skipped %v", got)
	}
	h.mustStartBulk(o.avery, a)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		// Newest first: Ned's, revoked already, at 1, skipped; then Max's,
		// Lee's and Kim's.
		if position == 4 {
			// Each is emailed as its row commits, as one Resend is: the
			// two rows before the last are, by then.
			if got := h.mailSince(sent, ""); len(got) != 2 {
				t.Errorf("emailed %v by the last row, want the two rows' before it", subjects(got))
			}
		}
	}
	h.runBulk(r, a.Id)
	if got := h.bulkAction(o.avery, a.Id); got.Counts.Done != 3 {
		t.Fatalf("after its run: %+v", got.Counts)
	}
	h.wantActedMarked(a.Id, 3)
	got := h.mailSince(sent, "")
	var to []string
	for _, m := range got {
		to = append(to, strings.ToLower(m.To))
		if m.Subject != "You're invited to join Contoso on Lookout" || !strings.Contains(m.Text, "Avery Operator") {
			t.Errorf("email %q to %s, want one Invitation from Avery", m.Subject, m.To)
		}
	}
	slices.Sort(to)
	if !slices.Equal(to, []string{"kim@adatum.example", "lee@adatum.example", "max@adatum.example"}) {
		t.Errorf("emailed %v, want each Invitation once, on its own", to)
	}
	if n := h.count(`SELECT count(*) FROM invitations WHERE id = $1 AND expires_at > now()`, pending[2].Id); n != 1 {
		t.Error("Max's expired Invitation wasn't given a new 14 days")
	}
	for _, e := range h.auditEntriesOf(before, audit.InvitationResent) {
		if d := detailsOf(t, e); d["bulkActionId"] != a.Id.String() {
			t.Errorf("invitation.resent %v, want the bulk action's ID", d)
		}
	}
	h.deliverAll()
	if n := len(h.mail.Sent()) - sent; n != 3 {
		t.Errorf("%d emails once delivered again, want the 3: none sent twice", n)
	}

	// Revoke: Kim accepts first, so hers is skipped as answered.
	kim := h.browserFor(h.seedAccount("fabrikam", "Kim Kowalski", "kim@adatum.example", ""))
	h.exec(`UPDATE invitations SET status = 'accepted', responded_at = now(), responded_by = $2 WHERE id = $1`, pending[0].Id, kim.accountID)
	v := h.mustPrepareMembers(o.avery, bulk.RevokeInvitations, api.BulkSelection{InvitationQuery: searchOf[api.InvitationListQuery]("adatum")})
	if v.Counts.Waiting != 2 || *v.ConfirmPhrase != "revoke 2 Invitations" {
		t.Fatalf("prepared %+v %v", v.Counts, v.ConfirmPhrase)
	}
	if got := skipsOf(v); got["answered: Already accepted."] != 1 || got["answered: Already revoked."] != 1 {
		t.Errorf("skipped %v", got)
	}
	// Lee's is declined as it runs: skipped as it ran.
	h.mustStartBulk(o.avery, v)
	h.exec(`UPDATE invitations SET status = 'declined', responded_at = now() WHERE id = $1`, pending[1].Id)
	h.runBulk(h.bulkRunner(), v.Id)
	wantRow(t, "Lee", h.rowOf(o.avery, v.Id, pending[1].Id), bulk.StateSkipped, "answered", "Already declined.")
	wantRow(t, "Max", h.rowOf(o.avery, v.Id, pending[2].Id), bulk.StateDone, "", "Revoked.")
	if n := h.count(`SELECT count(*) FROM invitations WHERE id = $1 AND status = 'revoked'`, pending[2].Id); n != 1 {
		t.Error("Max's Invitation isn't revoked")
	}
	for _, e := range h.auditEntriesOf(before, audit.InvitationRevoked) {
		if d := detailsOf(t, e); d["bulkActionId"] != v.Id.String() {
			t.Errorf("invitation.revoked %v, want the bulk action's ID", d)
		}
	}
}

// TestBulkMemberSelectionIsTheList holds a selection of all that match to
// its list's own pages, row for row and in order, for each list and
// search, less the rows unticked; and keeps a selection by ID to the list's
// rows: another Team's or Organization's are never selected.
func TestBulkMemberSelectionIsTheList(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	for i := range 7 {
		id := h.seedAccount("contoso", fmt.Sprintf("Pat Payments %d", i), fmt.Sprintf("pat%d@contoso.example", i), "")
		h.onTeam(o.payments.Id, id, api.TeamRoleMember)
	}
	for i := range 6 {
		h.invite(o.avery, "contoso", fmt.Sprintf("guest%d@fabrikam.example", i))
	}
	h.invite(o.avery, "contoso", "pat@northwind.example")
	h.createOrg(o.avery, "Northwind", "northwind")
	elsewhere := h.invite(o.avery, "northwind", "pat@contoso.example")
	stranger := h.seedAccount("northwind", "Pat Stranger", "pat@northwind.example", "")

	// walk is every row of a list's pages, or none when it shows close
	// matches, which aren't counted.
	walk := func(path, q string, ids func(*response) ([]uuid.UUID, *string, bool)) []uuid.UUID {
		var out []uuid.UUID
		cursor := ""
		for {
			target := path + "?limit=2"
			if q != "" {
				target += "&q=" + q
			}
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			res := h.get(o.avery.Client, target)
			wantStatus(t, res, http.StatusOK)
			page, next, close := ids(res)
			if close {
				return nil
			}
			out = append(out, page...)
			if next == nil {
				return out
			}
			cursor = *next
		}
	}
	members := func(res *response) ([]uuid.UUID, *string, bool) {
		p := decode[api.MemberList](t, res)
		var out []uuid.UUID
		for _, m := range p.Members {
			out = append(out, m.Account.Id)
		}
		return out, p.NextCursor, p.CloseMatches
	}
	teamMembers := func(res *response) ([]uuid.UUID, *string, bool) {
		p := decode[api.TeamMemberList](t, res)
		var out []uuid.UUID
		for _, m := range p.Members {
			out = append(out, m.Account.Id)
		}
		return out, p.NextCursor, p.CloseMatches
	}
	invitations := func(res *response) ([]uuid.UUID, *string, bool) {
		p := decode[api.InvitationList](t, res)
		var out []uuid.UUID
		for _, i := range p.Invitations {
			out = append(out, i.Id)
		}
		return out, p.NextCursor, p.CloseMatches
	}
	selected := func(a api.BulkAction) []uuid.UUID {
		var out []uuid.UUID
		for i, it := range h.bulkItems(o.avery, a.Id, "", 3) {
			if it.Position != i+1 {
				t.Errorf("row %d has position %d", i+1, it.Position)
			}
			out = append(out, it.ObjectId)
		}
		return out
	}
	for _, q := range []string{"", "pat", "pay", "payments%203", "contoso.example", "fabrikam", "zzz"} {
		search := strings.ReplaceAll(q, "%20", " ")
		cases := []struct {
			name   string
			action bulk.Action
			path   string
			ids    func(*response) ([]uuid.UUID, *string, bool)
			sel    api.BulkSelection
		}{
			{"the directory", bulk.RemoveMembers, "/api/v1/orgs/contoso/members", members,
				api.BulkSelection{MemberQuery: searchOf[api.MemberListQuery](search)}},
			{"Payments' members", bulk.RemoveTeamMembers, teamPath("contoso", o.payments.Id) + "/members", teamMembers,
				teamMembersOf(o.payments.Id, search)},
			{"the Invitations", bulk.RevokeInvitations, "/api/v1/orgs/contoso/invitations", invitations,
				api.BulkSelection{InvitationQuery: searchOf[api.InvitationListQuery](search)}},
		}
		for _, c := range cases {
			listed := walk(c.path, q, c.ids)
			if len(listed) == 0 {
				// Close matches aren't "all that match", which is none.
				if res := h.prepareMembers(o.avery, c.action, c.sel); res.StatusCode != http.StatusCreated ||
					decode[api.BulkAction](t, res).Counts.Total != 0 {
					t.Errorf("%s %q: prepared %d %s, want nothing selected", c.name, q, res.StatusCode, res.Body)
				}
				continue
			}
			a := h.mustPrepareMembers(o.avery, c.action, c.sel)
			if got := selected(a); !slices.Equal(got, listed) {
				t.Errorf("%s %q: selected %v, want the list's %v, in its order", c.name, q, got, listed)
			}
			// Less the rows unticked.
			except := []uuid.UUID{listed[0]}
			c.sel.Except = &except
			a = h.mustPrepareMembers(o.avery, c.action, c.sel)
			if got := selected(a); !slices.Equal(got, listed[1:]) {
				t.Errorf("%s %q less the first: selected %v, want %v", c.name, q, got, listed[1:])
			}
		}
	}

	// By ID: only the list's own rows.
	for _, c := range []struct {
		name   string
		action bulk.Action
		sel    api.BulkSelection
		want   []uuid.UUID
	}{
		{"another Organization's member", bulk.RemoveMembers,
			api.BulkSelection{Ids: &[]uuid.UUID{stranger, o.iris.accountID}}, []uuid.UUID{o.iris.accountID}},
		{"another Team's member", bulk.RemoveTeamMembers,
			api.BulkSelection{TeamId: &o.payments.Id, Ids: &[]uuid.UUID{o.erin.accountID, o.hana.accountID}}, []uuid.UUID{o.hana.accountID}},
		{"another Organization's Invitation", bulk.RevokeInvitations,
			api.BulkSelection{Ids: &[]uuid.UUID{elsewhere.Id}}, nil},
	} {
		res := h.prepareMembers(o.avery, c.action, c.sel)
		if c.want == nil {
			wantError(t, res, http.StatusNotFound, "not_found")
			continue
		}
		wantStatus(t, res, http.StatusCreated)
		if got := selected(decode[api.BulkAction](t, res)); !slices.Equal(got, c.want) {
			t.Errorf("%s: selected %v, want %v", c.name, got, c.want)
		}
	}
	// Another Organization's Team.
	nwTeam := h.createTeam(o.avery, "northwind", "Northwind Payments")
	wantError(t, h.prepareMembers(o.avery, bulk.RemoveTeamMembers, teamMembersOf(nwTeam.Id, "")), http.StatusNotFound, "team_not_found")
}

// TestBulkMembersRoleMatrix covers who may prepare each action on members
// and Invitations, as for its list: a Team's members and Organization
// admins for a Team's, Organization admins alone for the directory and the
// Invitations, someone from another Organization never; and that only the
// person who prepared one starts it, and only they and Organization admins
// read it.
func TestBulkMembersRoleMatrix(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	h.invite(o.avery, "contoso", "kim@fabrikam.example")
	team := teamMembersOf(o.payments.Id, "")
	members := api.BulkSelection{MemberQuery: searchOf[api.MemberListQuery]("")}
	invitations := api.BulkSelection{InvitationQuery: searchOf[api.InvitationListQuery]("")}
	type want struct {
		status int
		code   string
	}
	ok := want{status: http.StatusCreated}
	adminOnly := want{http.StatusForbidden, "forbidden"}
	teamOnly := want{http.StatusForbidden, "team_member_required"}
	notFound := want{http.StatusNotFound, "organization_not_found"}
	for _, c := range []struct {
		action bulk.Action
		sel    api.BulkSelection
		// Avery, Blake (Payments' Team owner), Dana (its Team member), Iris
		// (on no Team) and Frank (Fabrikam's).
		admin, owner, member, outsider, otherOrg want
	}{
		{bulk.RemoveTeamMembers, team, ok, ok, ok, teamOnly, notFound},
		{bulk.RemoveMembers, members, ok, adminOnly, adminOnly, adminOnly, notFound},
		{bulk.RevokeInvitations, invitations, ok, adminOnly, adminOnly, adminOnly, notFound},
		{bulk.ResendInvitations, invitations, ok, adminOnly, adminOnly, adminOnly, notFound},
	} {
		for _, r := range []struct {
			b    *browser
			want want
		}{{o.avery, c.admin}, {o.blake, c.owner}, {o.dana, c.member}, {o.iris, c.outsider}, {o.frank, c.otherOrg}} {
			res := h.prepareMembers(r.b, c.action, c.sel)
			if r.want.code == "" {
				wantStatus(t, res, r.want.status)
			} else {
				wantError(t, res, r.want.status, r.want.code)
			}
		}
	}
	// The selection's own shape.
	for _, sel := range []api.BulkSelection{
		{MemberQuery: searchOf[api.MemberListQuery]("")},                 // a Team's needs its Team
		{TeamId: &o.payments.Id, Query: &api.AppRegistrationListQuery{}}, // not an app registration list's
		{TeamId: &o.payments.Id, InvitationQuery: searchOf[api.InvitationListQuery]("")},
		{TeamId: &o.payments.Id},
	} {
		wantStatus(t, h.prepareMembers(o.avery, bulk.RemoveTeamMembers, sel), http.StatusBadRequest)
	}
	wantStatus(t, h.prepareMembers(o.avery, bulk.RemoveMembers, team), http.StatusBadRequest)
	wantStatus(t, h.prepareMembers(o.avery, bulk.RevokeInvitations, members), http.StatusBadRequest)
	wantStatus(t, h.prepareBulk(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{uuid.New()}, TeamId: &o.payments.Id}), http.StatusBadRequest)

	// Only the preparer starts it; only they and Organization admins read it.
	a := h.mustPrepareMembers(o.blake, bulk.RemoveTeamMembers, team)
	wantError(t, h.startBulk(o.avery, a.Id, *a.ConfirmPhrase), http.StatusForbidden, "forbidden")
	wantStatus(t, h.startBulk(o.dana, a.Id, *a.ConfirmPhrase), http.StatusNotFound)
	wantStatus(t, h.get(o.avery.Client, bulkActionPath(a.Id)), http.StatusOK)
	wantStatus(t, h.get(o.dana.Client, bulkActionPath(a.Id)), http.StatusNotFound)
	wantStatus(t, h.get(o.frank.Client, "/api/v1/orgs/contoso/bulk-actions/"+a.Id.String()), http.StatusNotFound)
}

// memberWorkerRunner is a runner of bulk actions' rows as the worker is:
// another process, with a pool of its own, so a row's transaction can be
// open while the API answers. It does members and Invitations only.
func (h *harness) memberWorkerRunner() *bulk.Runner {
	h.t.Helper()
	pool := dbtest.OtherProcess(h.t, h.pool)
	claimer := claims.New(pool, nil, h.recorder, h.base, nil)
	teams := tenancy.New(pool, notify.InvitationMailer{Recorder: h.recorder, PublicBaseURL: h.base}, slog.New(slog.DiscardHandler),
		tenancy.WithTeamReleaser(claimer),
		tenancy.WithMembershipRequestMailer(notify.MembershipRequestMailer{Recorder: h.recorder, PublicBaseURL: h.base}))
	return bulk.NewRunner(pool, nil, claimer, teams, h.recorder, nil)
}

// TestBulkMembersStopReachesTheAct: a Stop that lands after the job's own
// look at the bulk action's status, and before the row's transaction takes
// the Organization's lock, still stops the row, as it checks again under
// the lock: nothing changes, and the row ends not started, not marked as
// having acted. For each of the four actions.
func TestBulkMembersStopReachesTheAct(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	kim := h.invite(o.avery, "contoso", "kim@fabrikam.example")
	lee := h.invite(o.avery, "contoso", "lee@fabrikam.example")
	h.deliverAll()
	sent := len(h.mail.Sent())

	for _, c := range []struct {
		name      string
		action    bulk.Action
		sel       api.BulkSelection
		unchanged string
		args      []any
	}{
		{"a Team's Remove", bulk.RemoveTeamMembers,
			api.BulkSelection{TeamId: &o.payments.Id, Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}},
			`SELECT count(*) FROM team_members WHERE team_id = $1 AND account_id = ANY ($2)`,
			[]any{o.payments.Id, []uuid.UUID{o.gale.accountID, o.hana.accountID}}},
		{"the Organization's Remove", bulk.RemoveMembers,
			api.BulkSelection{Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}},
			`SELECT count(*) FROM organization_members WHERE organization_id = $1 AND account_id = ANY ($2)`,
			[]any{o.orgID, []uuid.UUID{o.gale.accountID, o.hana.accountID}}},
		{"a Revoke", bulk.RevokeInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}},
			`SELECT count(*) FROM invitations WHERE id = ANY ($1) AND status = 'pending'`, []any{[]uuid.UUID{kim.Id, lee.Id}}},
		{"a Resend", bulk.ResendInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}},
			`SELECT count(*) FROM invitations WHERE id = ANY ($1) AND sent_at = created_at`, []any{[]uuid.UUID{kim.Id, lee.Id}}},
	} {
		a := h.mustPrepareMembers(o.avery, c.action, c.sel)
		h.mustStartBulk(o.avery, a)
		r := h.memberWorkerRunner()
		r.Parallel = 1
		stopped := false
		r.BeforeAct = func(int) {
			if !stopped {
				stopped = true
				wantStatus(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
			}
		}
		h.runBulk(r, a.Id)
		if !stopped {
			t.Fatalf("%s: no row came to act", c.name)
		}
		got := h.bulkAction(o.avery, a.Id)
		if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 0 || got.Counts.NotStarted != 2 {
			t.Errorf("%s: after a Stop as its first row acted: %+v, want none done and both not started", c.name, got.Counts)
		}
		if n := h.count(c.unchanged, c.args...); n != 2 {
			t.Errorf("%s: %d of the 2 unchanged, want both: the row acted after its bulk action stopped", c.name, n)
		}
		h.wantActedMarked(a.Id, 0)
	}
	if got := h.mailSince(sent, ""); len(got) != 0 {
		t.Errorf("emailed %v after a Resend that was stopped first", subjects(got))
	}
}

// TestBulkMembersCrashedRowIsNotDoneTwice: a row whose action committed and
// whose outcome wasn't recorded, as when its job died, is found done, not
// done again: its Invitation isn't resent twice, nor emailed twice.
func TestBulkMembersCrashedRowIsNotDoneTwice(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)
	kim := h.invite(o.avery, "contoso", "kim@fabrikam.example")
	lee := h.invite(o.avery, "contoso", "lee@fabrikam.example")
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	a := h.mustPrepareMembers(o.avery, bulk.ResendInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}})
	h.mustStartBulk(o.avery, a)
	h.exec(`UPDATE bulk_action_items SET asked_at = now() WHERE bulk_action_id = $1 AND position = 1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(o.avery, a.Id); got.Counts.Done != 2 {
		t.Errorf("after its run: %+v, want both done", got.Counts)
	}
	if n := len(h.auditEntriesOf(before, audit.InvitationResent)); n != 1 {
		t.Errorf("%d resends audited, want 1: the row found done wasn't done again", n)
	}
	if got := h.mailSince(sent, ""); len(got) != 1 {
		t.Errorf("emailed %d, want only the row that ran", len(got))
	}

	// A Team's Remove, the same.
	b := h.mustPrepareMembers(o.blake, bulk.RemoveTeamMembers, api.BulkSelection{TeamId: &o.payments.Id, Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}})
	h.mustStartBulk(o.blake, b)
	h.exec(`UPDATE bulk_action_items SET asked_at = now() WHERE bulk_action_id = $1 AND position = 1`, b.Id)
	h.runBulk(h.bulkRunner(), b.Id)
	if got := h.bulkAction(o.blake, b.Id); got.Counts.Done != 2 {
		t.Errorf("after its run: %+v, want both done", got.Counts)
	}
	if n := h.onTeamCount(o.payments.Id, o.gale.accountID, o.hana.accountID); n != 1 {
		t.Errorf("%d of Gale and Hana on Payments, want the one whose row was found done", n)
	}
}

// TestBulkMembersMigrationGoesDownAndUp covers migration 00078 going down
// and up again on a database with a bulk Remove done, a Revoke running and
// a Resend prepared, and a bulk Claim: going down deletes the actions on
// members and Invitations, which earlier versions don't know, keeps the
// Claim, and keeps what each did.
func TestBulkMembersMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	b := newBulkOrg(t)
	h := b.h
	claim := h.prepareClaim(b.avery, api.BulkSelection{Ids: &[]uuid.UUID{b.payroll.Id}})
	gale := h.seedAccount("contoso", "Gale Garcia", "gale@contoso.example", "")
	a := h.mustPrepareMembers(b.avery, bulk.RemoveMembers, api.BulkSelection{Ids: &[]uuid.UUID{gale}})
	h.mustStartBulk(b.avery, a)
	h.runBulk(h.bulkRunner(), a.Id)
	kim := h.invite(b.avery, "contoso", "kim@fabrikam.example")
	lee := h.invite(b.avery, "contoso", "lee@fabrikam.example")
	v := h.mustPrepareMembers(b.avery, bulk.RevokeInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}})
	h.mustStartBulk(b.avery, v)
	h.mustPrepareMembers(b.avery, bulk.ResendInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}})

	h.migrateTo(77)
	h.migrateTo(78)
	h.migrateTo(77)
	h.migrateToLatest()
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action IN ('team_members.remove', 'members.remove', 'invitations.revoke', 'invitations.resend')`); n != 0 {
		t.Errorf("%d actions on members kept across going down, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE id = $1`, claim.Id); n != 1 {
		t.Error("the bulk Claim went with them, want it kept")
	}
	if n := h.count(`SELECT count(*) FROM organization_members WHERE account_id = $1`, gale); n != 0 {
		t.Error("Gale is back: what a bulk action did stays")
	}
	// A bulk Revoke works after going up again.
	r := h.mustPrepareMembers(b.avery, bulk.RevokeInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}})
	h.mustStartBulk(b.avery, r)
	h.runBulk(h.bulkRunner(), r.Id)
	if got := h.bulkAction(b.avery, r.Id); got.Counts.Done != 2 {
		t.Errorf("after the migration: %+v", got.Counts)
	}
}

// prepareBulkTeamMembers prepares a team_members.remove of every member of
// the role matrix's Team.
func prepareBulkTeamMembers(tg target) opRequest {
	return tg.at(http.MethodPost, "/bulk-actions", api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.RemoveTeamMembers), Selection: teamMembersOf(tg.o.team.Id, ""),
	})
}

// prepareBulkMembers prepares a members.remove of the whole member
// directory.
func prepareBulkMembers(tg target) opRequest {
	return tg.at(http.MethodPost, "/bulk-actions", api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.RemoveMembers), Selection: api.BulkSelection{MemberQuery: searchOf[api.MemberListQuery]("")},
	})
}

// prepareBulkInvitations prepares an invitations.resend of every
// Invitation.
func prepareBulkInvitations(tg target) opRequest {
	return tg.at(http.MethodPost, "/bulk-actions", api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.ResendInvitations), Selection: api.BulkSelection{InvitationQuery: searchOf[api.InvitationListQuery]("")},
	})
}

// TestBulkMembersNeverRemoveThePersonAsTheyRun: preparing skips the person
// themself, and so does each row as it runs, under the lock, should one
// reach them: here, the person's own row, made to wait. Neither Remove
// takes them off the Team or out of the Organization.
func TestBulkMembersNeverRemoveThePersonAsTheyRun(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	for _, c := range []struct {
		name    string
		by      *browser
		action  bulk.Action
		sel     api.BulkSelection
		message string
		still   func() int
	}{
		{"a Team's Remove", o.blake, bulk.RemoveTeamMembers,
			api.BulkSelection{TeamId: &o.payments.Id, Ids: &[]uuid.UUID{o.blake.accountID, o.dana.accountID}},
			"That's you. Leave from the Team's page.",
			func() int { return h.onTeamCount(o.payments.Id, o.blake.accountID) }},
		{"the Organization's Remove", o.avery, bulk.RemoveMembers,
			api.BulkSelection{Ids: &[]uuid.UUID{o.avery.accountID, o.iris.accountID}},
			"That's you. To leave the Organization, remove yourself from your own row.",
			func() int { return h.inOrgCount(o.orgID, o.avery.accountID) }},
	} {
		a := h.mustPrepareMembers(c.by, c.action, c.sel)
		if got := skipsOf(a); got["self: "+c.message] != 1 {
			t.Fatalf("%s: prepared %v, want the person skipped", c.name, got)
		}
		// Their row waits, as if it had been prepared so.
		h.exec(`UPDATE bulk_action_items SET state = 'waiting', reason = NULL, message = NULL
			WHERE bulk_action_id = $1 AND object_id = $2`, a.Id, c.by.accountID)
		wantStatus(t, h.startBulk(c.by, a.Id, fmt.Sprintf("remove %d members", 2)), http.StatusAccepted)
		h.runBulk(h.bulkRunner(), a.Id)
		wantRow(t, c.name, h.rowOf(c.by, a.Id, c.by.accountID), bulk.StateSkipped, "self", c.message)
		if n := c.still(); n != 1 {
			t.Errorf("%s removed the person running it", c.name)
		}
	}
}

// TestBulkResendEmailsAsEachRowCommits: a bulk Resend's Invitation emails
// aren't held until it ends, as they never merge: each goes as its row
// commits, as one Resend's does. So an Invitation revoked after its row,
// while the Resend still runs, is never sent a fresh one at the end: one
// email for each row, and none after the revoke.
func TestBulkResendEmailsAsEachRowCommits(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)
	kim := h.invite(o.avery, "contoso", "kim@adatum.example")
	lee := h.invite(o.avery, "contoso", "lee@adatum.example")
	h.deliverAll()
	sent := len(h.mail.Sent())

	a := h.mustPrepareMembers(o.avery, bulk.ResendInvitations, api.BulkSelection{Ids: &[]uuid.UUID{kim.Id, lee.Id}})
	h.mustStartBulk(o.avery, a)
	// Newest first: Lee's row, then Kim's.
	r := h.bulkRunner()
	r.Parallel = 1
	atRevoke := -1
	r.BeforeRow = func(position int) {
		if position != 2 {
			return
		}
		// Lee's row has committed: Lee's email is queued already.
		if got := h.messagesTo(sent, "lee@adatum.example"); len(got) != 1 {
			t.Errorf("Lee was sent %d emails as their row committed, want 1", len(got))
		}
		// Then Lee's Invitation is revoked, while the Resend still runs.
		wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+lee.Id.String()+"/revoke", nil), http.StatusOK)
		atRevoke = len(h.mail.Sent())
	}
	h.runBulk(r, a.Id)
	if atRevoke < 0 {
		t.Fatal("the second row never came")
	}
	if got := h.bulkAction(o.avery, a.Id); got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 {
		t.Fatalf("after its run: %s %+v", got.Status, got.Counts)
	}
	h.deliverAll()
	if got := h.messagesTo(atRevoke, "lee@adatum.example"); len(got) != 0 {
		t.Errorf("Lee was sent %d more emails after their Invitation was revoked, want none", len(got))
	}
	if got := h.mailSince(sent, ""); len(got) != 2 {
		t.Errorf("sent %v, want one Invitation for each row", subjects(got))
	}
	if got := h.messagesTo(sent, "kim@adatum.example"); len(got) != 1 {
		t.Errorf("Kim was sent %d emails, want 1", len(got))
	}
}

// TestBulkTeamRemoveStopsBeforeItsTeamIsRead: a row of a Team's Remove
// checks its bulk action still runs before it reads the Team, as a bulk
// Delete's row does. A Stop that lands as the row begins, with the Team
// deleted meanwhile, leaves the rows not started, rather than failed for
// the Team.
func TestBulkTeamRemoveStopsBeforeItsTeamIsRead(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	a := h.mustPrepareMembers(o.avery, bulk.RemoveTeamMembers,
		api.BulkSelection{TeamId: &o.payments.Id, Ids: &[]uuid.UUID{o.gale.accountID, o.hana.accountID}})
	h.mustStartBulk(o.avery, a)
	r := h.memberWorkerRunner()
	r.Parallel = 1
	stopped := false
	r.BeforeAct = func(int) {
		if !stopped {
			stopped = true
			wantStatus(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
			h.exec(`DELETE FROM teams WHERE id = $1`, o.payments.Id)
		}
	}
	h.runBulk(r, a.Id)
	if !stopped {
		t.Fatal("no row came to act")
	}
	got := h.bulkAction(o.avery, a.Id)
	if got.Counts.NotStarted != 2 || got.Counts.Failed != 0 || got.Counts.Done != 0 {
		t.Errorf("after a Stop, with the Team gone: %+v, want both not started, none failed", got.Counts)
	}
}

// TestBulkTeamRemoveDoesNotStartOnceItsTeamIsGone: a Team's Remove whose
// Team was deleted after it was prepared isn't started: 404
// team_not_found, nothing audited, and it stays prepared.
func TestBulkTeamRemoveDoesNotStartOnceItsTeamIsGone(t *testing.T) {
	parallel(t)
	o := newBulkMembersOrg(t)
	h := o.h
	a := h.mustPrepareMembers(o.avery, bulk.RemoveTeamMembers, teamMembersOf(o.payments.Id, ""))
	h.exec(`DELETE FROM teams WHERE id = $1`, o.payments.Id)
	before := h.lastAuditID()
	wantError(t, h.startBulk(o.avery, a.Id, *a.ConfirmPhrase), http.StatusNotFound, "team_not_found")
	if got := h.bulkAction(o.avery, a.Id); got.Status != api.BulkActionStatus(bulk.StatusPrepared) {
		t.Errorf("status %s, want still prepared", got.Status)
	}
	if n := len(h.auditEntriesOf(before, audit.BulkActionStarted)); n != 0 {
		t.Errorf("%d bulk_action.started entries, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'bulkActionId' = $2`, bulk.RunArgs{}.Kind(), a.Id.String()); n != 0 {
		t.Errorf("%d jobs queued, want none", n)
	}
}
