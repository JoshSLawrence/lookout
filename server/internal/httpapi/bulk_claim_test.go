package httpapi_test

// Claim, in bulk (bulk-actions.md slice 4): app_registrations.claim claims
// each app registration for one Team, chosen as it starts, as one Claim
// would, but checks a Team owner's Entra ownership against Lookout's mirror,
// while it's fresh, and never reads Entra (§8.6, ADR-0004's amendment).

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
)

// prepareClaim prepares, as b, a bulk Claim of sel, and fails the test
// unless it's prepared.
func (h *harness) prepareClaim(b *browser, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(bulk.Claim), Selection: sel})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startClaim starts, as b, bulk Claim a for team, with its own phrase,
// which names the Team.
func (h *harness) startClaim(b *browser, a api.BulkAction, team *api.Team) *response {
	h.t.Helper()
	req := api.StartBulkActionRequest{}
	if team != nil {
		req.TeamId = &team.Id
	}
	if a.ConfirmPhrase != nil && team != nil {
		req.Confirm = new(*a.ConfirmPhrase + " for " + team.Name)
	}
	return h.call(b, http.MethodPost, bulkActionPath(a.Id)+"/start", req)
}

// waitingIDs are the rows of bulk action id that wait to be done.
func (h *harness) waitingIDs(b *browser, id uuid.UUID) []uuid.UUID {
	h.t.Helper()
	var out []uuid.UUID
	for _, it := range h.bulkItems(b, id, "waiting", 100) {
		out = append(out, it.ObjectId)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

func sortedIDs(ids ...uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return ids
}

// claimedBy is the Team that claims app appID now, or "" if none does.
func (o *claimsOrg) claimedBy(appID uuid.UUID) string {
	o.h.t.Helper()
	var name string
	rows, err := o.h.pool.Query(o.h.t.Context(), `SELECT t.name FROM claims c JOIN teams t ON t.id = c.team_id WHERE c.app_registration_id = $1`, appID)
	if err != nil {
		o.h.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&name); err != nil {
			o.h.t.Fatal(err)
		}
	}
	return name
}

// skipCount is how many of a's rows were skipped for reason.
func skipCount(a api.BulkAction, reason string) int {
	n := 0
	for _, k := range a.Skipped {
		if k.Reason == reason {
			n += k.Count
		}
	}
	return n
}

// TestBulkClaimAsTeamOwner covers a Team owner claiming in bulk: each row is
// checked against the Entra owners Lookout has mirrored, so the rows they own
// are claimed and the rest skipped, with the reason; the start asks for a
// Team they may claim for and the phrase; each claim's audit entry says the
// mirror was used, when it was read, and names the bulk action; and nothing
// reads Entra or takes from a refresh budget. A single claim still reads
// Entra live.
func TestBulkClaimAsTeamOwner(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	before := h.lastAuditID()
	reads := h.graph.OwnerReads(o.contoso) + h.graph.OwnerReads(o.fabr)
	budgets := h.count(`SELECT count(*) FROM refresh_budgets`)

	a := h.prepareClaim(o.blake, everything())
	if a.Counts.Total != len(o.apps) || a.Counts.Waiting != 3 || a.EstimatedSeconds != 0 {
		t.Fatalf("prepared %+v, want all %d rows, 3 of them waiting, and no estimate", a.Counts, len(o.apps))
	}
	if got, want := h.waitingIDs(o.blake, a.Id), sortedIDs(o.hr.Id, o.build.Id, o.crm.Id); !slices.Equal(got, want) {
		t.Errorf("waiting %v, want the three Blake is an Entra owner of, by the mirror: %v", got, want)
	}
	if a.ConfirmPhrase == nil || *a.ConfirmPhrase != "claim 3 app registrations" {
		t.Errorf("confirmPhrase = %v, want claim 3 app registrations", a.ConfirmPhrase)
	}
	if a.OwnersReadAt == nil || time.Since(*a.OwnersReadAt) > time.Minute {
		t.Errorf("ownersReadAt = %v, want when the last sync read the owners, moments ago", a.OwnersReadAt)
	}
	skips := skipsOf(a)
	notOwner := "not_entra_owner: You aren't one of its Entra owners, as of the last sync. Request it instead."
	connection := "connection_app_registration: A connection's app registration can't be claimed."
	connections := h.count(`SELECT count(*) FROM app_registration_view WHERE organization_id = $1
		AND (is_entra_connection OR is_mail_connection OR is_key_vault_connection)`, o.orgID)
	if skips[connection] != connections || skips[notOwner] < 4 || skips[notOwner]+skips[connection] != a.Counts.Skipped {
		t.Errorf("skipped %v, want the %d connections' and the rest as not Blake's", skips, connections)
	}
	for _, k := range a.Skipped {
		if k.AsItRan {
			t.Errorf("skip %+v is as it ran, want as it was prepared", k)
		}
	}
	if h.count(`SELECT count(*) FROM audit_entries WHERE id > $1`, before) != 0 {
		t.Error("preparing a bulk Claim wrote to the audit log, want nothing until it starts")
	}

	// The Team: one they may claim for, which they must give.
	wantError(t, h.startClaim(o.blake, a, nil), http.StatusBadRequest, "bad_request")
	wantError(t, h.startClaim(o.blake, a, &o.ops), http.StatusForbidden, "forbidden")
	wantError(t, h.startClaim(o.blake, a, &api.Team{Id: uuid.New(), Name: "Gone"}), http.StatusNotFound, "team_not_found")
	// The phrase names the Team actually sent: not another, nor none.
	for _, wrong := range []string{"claim 4 app registrations for Payments", "claim 3 app registrations", "claim 3 app registrations for Operations"} {
		res := h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{TeamId: &o.payments.Id, Confirm: &wrong})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		if e := decode[api.Error](t, res); e.Code != "confirmation_mismatch" || !strings.Contains(e.Message, "“claim 3 app registrations for Payments”") {
			t.Errorf("start with %q: %+v, want confirmation_mismatch naming the phrase for Payments", wrong, e)
		}
	}
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 3 || got.TeamName == nil || *got.TeamName != "Payments" ||
		got.TeamId == nil || *got.TeamId != o.payments.Id {
		t.Fatalf("after its run: %+v, want finished, 3 rows done, for Payments", got)
	}
	for _, app := range []api.AppRegistration{o.hr, o.build, o.crm} {
		if by := o.claimedBy(app.Id); by != "Payments" {
			t.Errorf("%s is claimed by %q, want Payments", app.DisplayName, by)
		}
		if row := h.rowOf(o.blake, a.Id, app.Id); deref(row.Message) != "Claimed for the Payments Team." {
			t.Errorf("%s's row says %q", app.DisplayName, deref(row.Message))
		}
	}
	if by := o.claimedBy(o.payroll.Id); by != "" {
		t.Errorf("Payroll API, which Blake isn't an owner of, is claimed by %s", by)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND acting_role = 'team_owner'
		AND actor_account_id = $3 AND details->>'ownerCheck' = 'mirrored' AND details->>'bulkActionId' = $4
		AND details->>'method' = 'entra_owner' AND details->>'ownersReadAt' <> ''`,
		before, audit.AppRegistrationClaimed, o.blake.accountID, a.Id.String()); n != 3 {
		t.Errorf("%d claim entries as Team owner, by the mirror, naming the bulk action, want 3", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'teamId' = $3
		AND details->>'team' = 'Payments' AND (details->>'rows')::integer = 3`, before, audit.BulkActionStarted, o.payments.Id.String()); n != 1 {
		t.Errorf("%d started entries naming the Team, want 1", n)
	}
	if n := h.graph.OwnerReads(o.contoso) + h.graph.OwnerReads(o.fabr) - reads; n != 0 {
		t.Errorf("a bulk Claim read Entra owners %d times, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM refresh_budgets`); n != budgets {
		t.Errorf("a bulk Claim took from the refresh budgets: %d of them, want %d", n, budgets)
	}

	// A single claim still reads Entra live.
	h.graph.SetOwners(o.contoso, o.payroll.ObjectId, []uuid.UUID{fakeIdentity("member").ObjectID})
	wantStatus(t, h.claim(o.blake, o.payroll.Id, o.payments.Id), http.StatusOK)
	if n := h.graph.OwnerReads(o.contoso) - reads; n != 1 {
		t.Errorf("a single claim read Entra owners %d times, want once", n)
	}
}

// TestBulkClaimMirrorFreshness covers a Team owner's rows of an Entra
// tenant whose mirrored owners aren't fresh: its last sync failed, or none
// read its owners within 17 minutes. They're all skipped, saying to try
// after the next sync, while another tenant's still go by the mirror; and a
// sync that fails between prepare and a row's turn stops that row. An
// Organization admin's rows check nobody's ownership, whatever the mirror.
func TestBulkClaimMirrorFreshness(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	outOfDate := "owners_out_of_date: Lookout's copy of its Entra owners is out of date. Try again after the next sync."
	unclaimed := h.count(`SELECT count(*) FROM app_registration_view WHERE entra_tenant_id = $1 AND team_id IS NULL
		AND deleted_in_entra_at IS NULL AND NOT (is_entra_connection OR is_mail_connection OR is_key_vault_connection)`, o.contoso)
	for _, c := range []struct {
		name, stale string
	}{
		{"its last sync failed", `UPDATE entra_tenants SET last_sync_error = 'fake: Graph was down' WHERE tenant_id = $1`},
		{"its owners read 18 minutes ago", `UPDATE entra_tenants SET owners_refreshed_at = now() - interval '18 minutes' WHERE tenant_id = $1`},
		{"its owners never read", `UPDATE entra_tenants SET owners_refreshed_at = NULL WHERE tenant_id = $1`},
	} {
		t.Run(c.name, func(t *testing.T) {
			h.exec(`UPDATE entra_tenants SET last_sync_error = NULL, owners_refreshed_at = now() WHERE organization_id = $1`, o.orgID)
			h.exec(c.stale, o.contoso)
			a := h.prepareClaim(o.blake, everything())
			if a.Counts.Waiting != 0 || skipsOf(a)[outOfDate] != unclaimed {
				t.Errorf("prepared %+v %v, want none waiting, and Contoso's %d unclaimed rows out of date", a.Counts, skipsOf(a), unclaimed)
			}
			// Fabrikam's rows still go by its fresh mirror: none is Blake's.
			if skipCount(a, "not_entra_owner") == 0 {
				t.Errorf("skipped %v, want Fabrikam's checked against its fresh mirror", skipsOf(a))
			}
			wantError(t, h.startClaim(o.blake, a, &o.payments), http.StatusConflict, "nothing_to_do")
			// An Organization admin's claims check nobody's ownership.
			admin := h.prepareClaim(o.avery, everything())
			if skipCount(admin, "owners_out_of_date") != 0 || skipCount(admin, "not_entra_owner") != 0 || admin.OwnersReadAt != nil {
				t.Errorf("an Organization admin's: %v, ownersReadAt %v, want no ownership checked", skipsOf(admin), admin.OwnersReadAt)
			}
		})
	}

	// Read 16 minutes ago, it's fresh: a sync due, and not yet run.
	h.exec(`UPDATE entra_tenants SET last_sync_error = NULL, owners_refreshed_at = now() - interval '16 minutes' WHERE organization_id = $1`, o.orgID)
	a := h.prepareClaim(o.blake, everything())
	if a.Counts.Waiting != 3 || a.OwnersReadAt == nil || time.Since(*a.OwnersReadAt) < 15*time.Minute {
		t.Fatalf("with owners read 16 minutes ago: %+v, ownersReadAt %v, want 3 waiting, read then", a.Counts, a.OwnersReadAt)
	}

	// A sync that fails after it was prepared stops each row as it's
	// claimed.
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'fake: Graph was down' WHERE tenant_id = $1`, o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 0 || got.Counts.Skipped != a.Counts.Skipped+3 {
		t.Errorf("after the sync failed: %+v, want none done, the 3 skipped as it ran", got.Counts)
	}
	ran := 0
	for _, k := range got.Skipped {
		if k.AsItRan {
			ran += k.Count
			if k.Reason+": "+k.Message != outOfDate {
				t.Errorf("skipped as it ran: %+v, want out of date", k)
			}
		}
	}
	if ran != 3 {
		t.Errorf("%d rows skipped as it ran, want 3", ran)
	}
	for _, app := range []api.AppRegistration{o.hr, o.build, o.crm} {
		if by := o.claimedBy(app.Id); by != "" {
			t.Errorf("%s claimed by %s after the sync failed", app.DisplayName, by)
		}
	}
}

// TestBulkClaimFreshnessGoesByTheClaimsClock covers a row claimed after
// the mirror's 17 minutes have passed, by the claims service's own clock:
// it's skipped as out of date as it runs.
func TestBulkClaimFreshnessGoesByTheClaimsClock(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	a := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	h.claims.Now = func() time.Time { return time.Now().Add(18 * time.Minute) }
	t.Cleanup(func() { h.claims.Now = time.Now })
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(o.blake, a.Id); got.Counts.Done != 0 || skipCount(got, "owners_out_of_date") != 2 {
		t.Errorf("claimed 18 minutes on, by its clock: %+v %v, want both skipped as out of date", got.Counts, skipsOf(got))
	}
}

// TestBulkClaimGoesByTheLastSync states the lag the owner accepted (D29):
// someone removed as an Entra owner after the last sync can still claim in
// bulk, by the mirror, until the next sync reads the owners again.
func TestBulkClaimGoesByTheLastSync(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	h.graph.SetOwners(o.contoso, o.hr.ObjectId, nil)

	a := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	if a.Counts.Waiting != 1 || a.ConfirmPhrase != nil {
		t.Fatalf("prepared %+v, phrase %v: want HR Portal waiting, by the last sync's owners, and no phrase for one row", a.Counts, a.ConfirmPhrase)
	}
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	if by := o.claimedBy(o.hr.Id); by != "Payments" {
		t.Fatalf("HR Portal claimed by %q, want Payments: the mirror still had Blake as an owner", by)
	}
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)

	// The next sync that reads the owners sees the change.
	h.exec(`UPDATE entra_tenants SET owners_refreshed_at = now() - interval '16 minutes' WHERE tenant_id = $1`, o.contoso)
	h.sync(o.contoso)
	b := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	if b.Counts.Waiting != 0 || skipCount(b, "not_entra_owner") != 1 {
		t.Errorf("after the next sync: %+v %v, want HR Portal skipped, as Blake isn't an owner", b.Counts, skipsOf(b))
	}
}

// TestBulkClaimAsAdmin covers an Organization admin's bulk Claim: nobody's
// ownership is checked; a row a Team claims as it's prepared is skipped,
// naming the Team, and one claimed between prepare and its turn is skipped
// as it ran; each claim decides the app registration's pending claim
// requests, emailing the Teams' owners, as one Claim does.
func TestBulkClaimAsAdmin(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.requestClaim(o.dana, o.payroll.Id, o.ops.Id, "We run the payroll export."), http.StatusCreated)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	before := h.lastAuditID()

	a := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.export.Id, o.conn.Id, o.hr.Id, o.website.Id}})
	if a.Counts.Waiting != 3 || a.OwnersReadAt != nil {
		t.Fatalf("prepared %+v, ownersReadAt %v: want Payroll API, HR Portal and Fabrikam Website waiting", a.Counts, a.OwnersReadAt)
	}
	skips := skipsOf(a)
	if skips["already_claimed: Already claimed by Operations."] != 1 || skips["connection_app_registration: A connection's app registration can't be claimed."] != 1 {
		t.Errorf("skipped %v, want Data Export, claimed by Operations, and the connection's", skips)
	}
	// The phrase follows the Team sent: for Operations, it names Operations.
	other := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.hr.Id}})
	forPayments := *other.ConfirmPhrase + " for Payments"
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionPath(other.Id)+"/start", api.StartBulkActionRequest{TeamId: &o.ops.Id, Confirm: &forPayments}),
		http.StatusUnprocessableEntity, "confirmation_mismatch")
	// A single row asks for no phrase.
	if one := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id}}); one.ConfirmPhrase != nil {
		t.Errorf("a bulk Claim of one row asks for %q, want no phrase", *one.ConfirmPhrase)
	}
	wantStatus(t, h.startClaim(o.avery, a, &o.payments), http.StatusAccepted)
	// Fabrikam Website is claimed for another Team meanwhile.
	wantStatus(t, h.claim(o.avery, o.website.Id, o.ops.Id), http.StatusOK)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.avery, a.Id)
	if got.Counts.Done != 2 || got.Counts.Failed != 0 {
		t.Fatalf("after its run: %+v, want 2 rows done", got.Counts)
	}
	if row := h.rowOf(o.avery, a.Id, o.website.Id); row.State != api.BulkActionItemState(bulk.StateSkipped) ||
		deref(row.Reason) != "already_claimed" || deref(row.Message) != "Already claimed by Operations." {
		t.Errorf("Fabrikam Website's row: %+v, want skipped, already claimed by Operations", row)
	}
	var asItRan []api.BulkActionSkip
	for _, k := range got.Skipped {
		if k.AsItRan {
			asItRan = append(asItRan, k)
		}
	}
	if len(asItRan) != 1 || asItRan[0].Reason != "already_claimed" || asItRan[0].Count != 1 {
		t.Errorf("skipped as it ran: %+v, want Fabrikam Website, already claimed", asItRan)
	}
	if by := o.claimedBy(o.payroll.Id); by != "Payments" {
		t.Errorf("Payroll API is claimed by %q, want Payments", by)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND acting_role = 'organization_admin'
		AND details->>'method' = 'organization_admin' AND details->>'bulkActionId' = $3 AND NOT details ? 'ownerCheck'`,
		before, audit.AppRegistrationClaimed, a.Id.String()); n != 2 {
		t.Errorf("%d claim entries as Organization admin, checking nobody's ownership, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND (details->>'automatic')::boolean`,
		before, audit.ClaimRequestDenied); n != 1 {
		t.Errorf("%d claim requests denied automatically, want Operations' for Payroll API", n)
	}
	if got := h.mailTo("Claim request denied: Contoso Payroll API"); !slices.Equal(got, []string{"dana@fabrikam.example"}) {
		t.Errorf("the denial went to %v, want Operations' Team owner", got)
	}
}

// TestBulkClaimRowsRunAsThePersonNow covers each row being claimed as the
// person is as it's done: a Team owner who stops being one while it runs
// sees the rows left fail, saying so; and a Team deleted meanwhile fails
// every row left, saying so, while the result keeps its name.
func TestBulkClaimRowsRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
	sel := api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id, o.crm.Id}}
	a := h.prepareClaim(o.blake, sel)
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	var once sync.Once
	r.BeforeRow = func(position int) {
		if position > 1 {
			once.Do(func() {
				h.exec(`UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.blake.accountID)
			})
		}
	}
	h.runBulk(r, a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Counts.Done != 1 || got.Counts.Failed != 2 {
		t.Fatalf("after Blake stopped being a Team owner midway: %+v, want 1 row done and 2 failed", got.Counts)
	}
	for _, it := range h.bulkItems(o.blake, a.Id, "failed", 25) {
		if !strings.Contains(deref(it.Message), "no longer a Team owner of the Payments Team") {
			t.Errorf("%s's row says %q, want that the person is no longer a Team owner", it.Name, deref(it.Message))
		}
	}

	// The Team is deleted before its rows' turn.
	wantStatus(t, h.setTeamRole(o.dana, "contoso", o.payments.Id, o.blake.accountID, api.TeamRoleOwner, nil), http.StatusOK)
	wantStatus(t, h.release(o.blake, o.build.Id), http.StatusOK)
	b := h.prepareClaim(o.blake, sel)
	wantStatus(t, h.startClaim(o.blake, b, &o.payments), http.StatusAccepted)
	wantStatus(t, h.call(o.blake, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Payments"}),
		http.StatusNoContent)
	h.runBulk(h.bulkRunner(), b.Id)
	got = h.bulkAction(o.blake, b.Id)
	if got.Counts.Failed != 3 || got.TeamId != nil || got.TeamName == nil || *got.TeamName != "Payments" {
		t.Fatalf("after the Team was deleted: %+v, team %v %v, want 3 rows failed, and the Team's name kept", got.Counts, got.TeamId, got.TeamName)
	}
	for _, it := range h.bulkItems(o.blake, b.Id, "failed", 25) {
		if deref(it.Message) != "The Payments Team was deleted, so Lookout left it." {
			t.Errorf("%s's row says %q", it.Name, deref(it.Message))
		}
	}
}

// TestBulkClaimRecoversAndStops covers a job that died after a row's claim
// and before recording it, which the next job finds claimed by its own row,
// once, and a Stop before any row's turn, which claims nothing.
func TestBulkClaimRecoversAndStops(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	a := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	wantStatus(t, h.startClaim(o.blake, a, &o.payments), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	claimed := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, audit.AppRegistrationClaimed)
	h.exec(`UPDATE bulk_actions SET status = 'running', ended_at = NULL WHERE id = $1`, a.Id)
	h.exec(`UPDATE bulk_action_items SET state = 'running', message = NULL, finished_at = NULL, lease_until = now() - interval '1 second'
		WHERE bulk_action_id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 {
		t.Errorf("after the crash: %+v, want both rows done", got)
	}
	if h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, audit.AppRegistrationClaimed) != claimed {
		t.Error("the job after a crash claimed again")
	}

	b := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.crm.Id, o.payroll.Id}})
	wantStatus(t, h.startClaim(o.blake, b, &o.payments), http.StatusAccepted)
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(b.Id)+"/stop", nil), http.StatusOK)
	h.runBulk(h.bulkRunner(), b.Id)
	if got := h.bulkAction(o.blake, b.Id); got.Counts.NotStarted != 1 || got.Counts.Done != 0 || o.claimedBy(o.crm.Id) != "" {
		t.Errorf("stopped before its turn: %+v, want Legacy CRM not started, and unclaimed", got.Counts)
	}
}

// TestBulkClaimMigrationGoesDownAndUp covers migration 00072 going down and
// up again on a database with bulk Claims and a bulk cleanup: going down
// deletes the Claims, which earlier versions don't know, and keeps the
// cleanup.
func TestBulkClaimMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	a := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.website.Id}})
	wantStatus(t, h.startClaim(o.avery, a, &o.payments), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.crm.Id}})
	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{
		func() error { _, err := p.DownTo(t.Context(), 71); return err },
		func() error { _, err := p.UpTo(t.Context(), 72); return err },
		func() error { _, err := p.DownTo(t.Context(), 71); return err },
		func() error { _, err := p.Up(t.Context()); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = $1`, string(bulk.CleanUpExpired)); n != 1 {
		t.Errorf("%d bulk cleanups kept across the migration, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = $1`, string(bulk.Claim)); n != 0 {
		t.Errorf("%d bulk Claims kept across going down, want none", n)
	}
	if by := o.claimedBy(o.payroll.Id); by != "Payments" {
		t.Errorf("Payroll API claimed by %q after the migration, want Payments: what a Claim did stays", by)
	}
	// A bulk Claim works after going up again.
	b := h.prepareClaim(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.crm.Id}})
	if b.Counts.Total != 1 {
		t.Errorf("after the migration: %+v", b.Counts)
	}
}
