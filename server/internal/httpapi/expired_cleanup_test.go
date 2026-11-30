package httpapi_test

// Cleaning up Expired client secrets (#400, slice 1 of
// docs/design/proposals/bulk-actions.md): a Team owner of the claiming Team,
// or an Organization admin, has Lookout delete an app registration's
// unmanaged client secrets that have expired, and nothing else.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertest"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

func cleanUpExpiredPath(appID uuid.UUID) string {
	return appPath(appID) + "/client-secrets/clean-up-expired"
}

// cleanUpExpired asks, as b, for the app registration's client secrets
// keys to be cleaned up.
func (h *harness) cleanUpExpired(b *browser, appID uuid.UUID, keys ...uuid.UUID) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, cleanUpExpiredPath(appID), api.CleanUpExpiredRequest{KeyIds: keys})
}

// expiredOutcome is what one cleanup job did.
type expiredOutcome struct {
	bindings.ExpiredCleanupResult
	err error
}

// cleanExpiredAll does the worker's part of Clean up expired: it runs every
// job queued so far, once each, and returns what each did, by app
// registration.
func (h *harness) cleanExpiredAll() map[uuid.UUID]expiredOutcome {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT DISTINCT (args->>'appRegistrationId')::uuid FROM river_job WHERE kind = $1`,
		bindings.ExpiredCleanupArgs{}.Kind())
	if err != nil {
		h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
	out := map[uuid.UUID]expiredOutcome{}
	for _, id := range ids {
		res, err := h.rotator.CleanUpExpired(h.t.Context(), id)
		out[id] = expiredOutcome{res, err}
	}
	return out
}

// expiredJobs counts the cleanup jobs queued for an app registration.
func (h *harness) expiredJobs(appID uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'appRegistrationId' = $2`,
		bindings.ExpiredCleanupArgs{}.Kind(), appID.String())
}

// addExpired adds to an app registration in Contoso a client secret that
// expired ago, and syncs, and returns its key ID.
func (o *bindingsOrg) addExpired(objectID uuid.UUID, name string, ago time.Duration) uuid.UUID {
	o.h.t.Helper()
	return o.h.graph.AddClientSecret(o.contoso, objectID, azure.FakeCredential{DisplayName: name, Lifetime: -ago}).KeyID
}

// cleanupsOf is the app registration's queued or failed cleanups of
// Expired client secrets, by key ID.
func (o *bindingsOrg) cleanupsOf(appID uuid.UUID) map[uuid.UUID]api.ClientSecretCleanup {
	o.h.t.Helper()
	out := map[uuid.UUID]api.ClientSecretCleanup{}
	for _, c := range o.detail(appID).ClientSecretCleanups {
		out[c.KeyId] = c
	}
	return out
}

// TestCleanUpExpiredQualifies covers which client secrets Clean up expired
// deletes (§10.2, D15-D17): an unmanaged one that has expired, even
// yesterday, and never a Rotation binding's current, superseded or pending
// one, an orphaned or exempt one, one with an unresolved attempt's name,
// one with no expiry, one that hasn't expired, or one that expired less than
// 5 minutes ago. Nor any on a connection's app registration, or one deleted
// in Entra.
func TestCleanUpExpiredQualifies(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// Build Pipeline's ci becomes superseded, and the binding gets a new
	// current one.
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	superseded, current := b.SupersededClientSecrets[0].KeyId, b.CurrentClientSecret.KeyId
	obj := o.build.ObjectId
	keys := map[string]uuid.UUID{
		"old":       o.addExpired(obj, "legacy-deploy-2024", 200*24*time.Hour),
		"yesterday": o.addExpired(obj, "ci-runner", 24*time.Hour),
		"recent":    o.addExpired(obj, "just-now", time.Minute),
		"working":   keyOf(t, o.build, "ci-next"),
		"no expiry": o.addExpired(obj, "forever", 24*time.Hour),
		"pending":   o.addExpired(obj, "Lookout: pending", 24*time.Hour),
		"orphaned":  o.addExpired(obj, "Lookout: orphan", 24*time.Hour),
		"exempt":    o.addExpired(obj, "vendor-portal", 24*time.Hour),
		"attempted": o.addExpired(obj, "Lookout: attempted", 24*time.Hour),
	}
	h.graph.SetClientSecretEnd(o.contoso, obj, keys["no expiry"], nil)
	// Each of the binding's own is expired, by Entra and the mirror.
	past := time.Now().Add(-48 * time.Hour)
	h.graph.SetClientSecretEnd(o.contoso, obj, superseded, &past)
	h.graph.SetClientSecretEnd(o.contoso, obj, current, &past)
	h.sync(o.contoso)
	keys["current"], keys["superseded"] = current, superseded
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at)
		SELECT $1, $2, key_id, end_at FROM client_secrets WHERE app_registration_id = $2 AND key_id = $3`, b.Id, o.build.Id, keys["pending"])
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`, o.build.Id, o.orgID, keys["orphaned"])
	h.recordAttempt(o.build.Id, "Lookout: attempted", time.Now().Add(-24*time.Hour), time.Now().Add(-25*time.Hour))
	app := o.detail(o.build.Id).AppRegistration
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/client-secrets/"+secretID(t, app, "vendor-portal").String()+"/exemption",
		api.SetExemptionRequest{Reason: "The vendor rotates it by hand.", ExpiryWarnings: true}), http.StatusOK)

	want := map[string]api.ExpiredCleanupSkippedReason{
		"recent": api.ExpiredCleanupSkippedReasonExpiredRecently, "working": api.ExpiredCleanupSkippedReasonNotExpired, "no expiry": api.ExpiredCleanupSkippedReasonNoExpiry,
		"current": api.ExpiredCleanupSkippedReasonManaged, "superseded": api.ExpiredCleanupSkippedReasonManaged, "pending": api.ExpiredCleanupSkippedReasonManaged,
		"orphaned": api.ExpiredCleanupSkippedReasonOrphaned, "exempt": api.ExpiredCleanupSkippedReasonExempt, "attempted": api.ExpiredCleanupSkippedReasonAttempted,
	}
	order := []string{"old", "yesterday", "recent", "working", "no expiry", "current", "superseded", "pending", "orphaned", "exempt", "attempted"}
	var all []uuid.UUID
	for _, name := range order {
		all = append(all, keys[name])
	}
	// One the mirror doesn't have, such as another app registration's.
	all = append(all, keyOf(t, o.hr, "hr-portal"))
	removed := h.graph.PasswordsRemoved(o.contoso)
	res := h.cleanUpExpired(o.blake, o.build.Id, all...)
	wantStatus(t, res, http.StatusAccepted)
	got := decode[api.ExpiredCleanupQueued](t, res)
	if !slices.Equal(got.Queued, []uuid.UUID{keys["old"], keys["yesterday"]}) {
		t.Errorf("queued %v, want the two expired ones, old %s and yesterday's %s", got.Queued, keys["old"], keys["yesterday"])
	}
	skipped := map[uuid.UUID]api.ExpiredCleanupSkipped{}
	for _, s := range got.Skipped {
		skipped[s.KeyId] = s
	}
	for name, reason := range want {
		if s := skipped[keys[name]]; s.Reason != reason || s.Message == "" {
			t.Errorf("%s: skipped as %q (%q), want %q", name, s.Reason, s.Message, reason)
		}
	}
	if s := skipped[keyOf(t, o.hr, "hr-portal")]; s.Reason != api.ExpiredCleanupSkippedReasonNotFound {
		t.Errorf("another app registration's: skipped as %q, want not_found", s.Reason)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("asking called Graph: deleting is the worker's job")
	}
	if c := o.cleanupsOf(o.build.Id); len(c) != 2 || !c[keys["old"]].CleanupQueued || !c[keys["yesterday"]].CleanupQueued {
		t.Errorf("the page's cleanups: %+v", c)
	}

	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 2 || out.Failed != 0 {
		t.Fatalf("the cleanup job: %+v", out)
	}
	left := o.inEntra(obj)
	for name, key := range keys {
		gone := !slices.Contains(left, key)
		if gone != (name == "old" || name == "yesterday") {
			t.Errorf("%s: gone from Entra is %v", name, gone)
		}
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 2 {
		t.Errorf("%d removePassword calls, want 2", n)
	}
	// Gone from the mirror at once, with what was queued for them.
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = ANY ($1)`, []uuid.UUID{keys["old"], keys["yesterday"]}); n != 0 {
		t.Errorf("the mirror still has %d of them", n)
	}
	if c := o.cleanupsOf(o.build.Id); len(c) != 0 {
		t.Errorf("cleanups left: %+v", c)
	}
	// The binding is as it was.
	if got := o.binding(o.build.Id, b.Id); got.CurrentClientSecret.KeyId != current || len(got.SupersededClientSecrets) != 1 {
		t.Errorf("the binding after the cleanup: %+v", got)
	}

	// Asking for only those that don't qualify refuses, saying why.
	res = h.cleanUpExpired(o.blake, o.build.Id, keys["exempt"])
	wantError(t, res, http.StatusConflict, "nothing_to_clean_up")
	if got, want := decode[api.Error](t, res).Message, "This client secret can't be cleaned up. It's exempt, so it stays. Remove the exemption, then ask again."; got != want {
		t.Errorf("refused, saying %q; want %q", got, want)
	}

	// A connection's app registration, and one deleted in Entra.
	connExpired := h.graph.AddClientSecret(o.contoso, o.conn.ObjectId, azure.FakeCredential{DisplayName: "old", Lifetime: -24 * time.Hour})
	h.sync(o.contoso)
	wantError(t, h.cleanUpExpired(o.avery, o.conn.Id, connExpired.KeyID), http.StatusConflict, "connection_app_registration")
	hrExpired := o.addExpired(o.hr.ObjectId, "hr-old", 24*time.Hour)
	h.sync(o.contoso)
	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
	h.sync(o.contoso)
	wantError(t, h.cleanUpExpired(o.blake, o.hr.Id, hrExpired), http.StatusConflict, "deleted_in_entra")
	if n := h.expiredJobs(o.conn.Id) + h.expiredJobs(o.hr.Id); n != 0 {
		t.Errorf("%d jobs queued for refused requests", n)
	}
}

// TestCleanUpExpiredWhoMay covers who may (D18): Team owners of the
// claiming Team and Organization admins, on a claimed app registration only.
// Another Team's owner and a Team member are refused, and on an unclaimed
// app registration so is an Organization admin, told to claim it first.
func TestCleanUpExpiredWhoMay(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	a := o.addExpired(o.build.ObjectId, "a", 24*time.Hour)
	b := o.addExpired(o.build.ObjectId, "b", 24*time.Hour)
	unclaimed := o.addExpired(o.export.ObjectId, "export-old", 24*time.Hour)
	h.sync(o.contoso)

	wantError(t, h.cleanUpExpired(o.dana, o.build.Id, a), http.StatusForbidden, "forbidden")
	o.addDana()
	wantError(t, h.cleanUpExpired(o.dana, o.build.Id, a), http.StatusForbidden, "forbidden")
	res := h.cleanUpExpired(o.avery, o.export.Id, unclaimed)
	wantError(t, res, http.StatusConflict, "not_claimed")
	if !strings.Contains(string(res.Body), "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first.") {
		t.Errorf("not claimed says %s", res.Body)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups`); n != 0 {
		t.Fatalf("%d cleanups queued by refused requests", n)
	}

	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, a), http.StatusAccepted)
	wantStatus(t, h.cleanUpExpired(o.avery, o.build.Id, b), http.StatusAccepted)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 2 {
		t.Fatalf("the cleanup job: %+v", out)
	}

	// Each person is checked again as the job runs: one no longer a Team
	// owner leaves theirs queued, and it fails, saying why.
	c := o.addExpired(o.build.ObjectId, "c", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/members/"+o.dana.accountID.String()+"/role",
		api.SetTeamMemberRoleRequest{Role: api.TeamRoleOwner}), http.StatusOK)
	wantStatus(t, h.cleanUpExpired(o.dana, o.build.Id, c), http.StatusAccepted)
	wantStatus(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/members/"+o.dana.accountID.String()+"/role",
		api.SetTeamMemberRoleRequest{Role: api.TeamRoleMember}), http.StatusOK)
	removed := h.graph.PasswordsRemoved(o.contoso)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 0 || out.Failed != 1 || out.Again {
		t.Fatalf("the cleanup job, as someone no longer a Team owner: %+v", out)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed || !slices.Contains(o.inEntra(o.build.ObjectId), c) {
		t.Error("it deleted the client secret of someone no longer a Team owner")
	}
	got := o.cleanupsOf(o.build.Id)[c]
	if got.CleanupQueued || got.CleanupError == nil || !strings.Contains(*got.CleanupError, "no longer a Team owner") {
		t.Errorf("after a refusal: %+v", got)
	}
}

// TestCleanUpExpiredWriteModes covers the Entra tenant's write modes (D19):
// Lookout deletes where it may create a client secret, Tenant-wide or
// Owned-only as one of the app registration's Entra owners, and is refused
// in Read-only, or Owned-only without ownership; the job checks again.
func TestCleanUpExpiredWriteModes(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sp := h.graph.ServicePrincipalID(o.contoso)
	h.exec(`UPDATE entra_tenants SET service_principal_id = $2 WHERE tenant_id = $1`, o.contoso, sp)
	setMode := func(mode azure.WriteMode) {
		t.Helper()
		h.graph.SetWriteMode(o.contoso, mode)
		h.exec(`UPDATE entra_tenants SET write_mode = $2 WHERE tenant_id = $1`, o.contoso, string(mode))
	}
	owners := func(ids ...uuid.UUID) {
		t.Helper()
		h.graph.SetOwners(o.contoso, o.build.ObjectId, ids)
		h.sync(o.contoso)
	}
	for _, tc := range []struct {
		name  string
		mode  azure.WriteMode
		owner bool
		want  int
	}{
		{"Read-only", azure.WriteModeReadOnly, false, http.StatusConflict},
		{"Owned-only, not an Entra owner", azure.WriteModeOwnedOnly, false, http.StatusConflict},
		{"Owned-only, an Entra owner", azure.WriteModeOwnedOnly, true, http.StatusAccepted},
		{"Tenant-wide", azure.WriteModeTenantWide, false, http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := o.addExpired(o.build.ObjectId, "old "+tc.name, 24*time.Hour)
			if tc.owner {
				owners(sp)
			} else {
				owners()
			}
			setMode(tc.mode)
			res := h.cleanUpExpired(o.blake, o.build.Id, key)
			if tc.want == http.StatusConflict {
				wantError(t, res, tc.want, "no_write_access")
				if h.expiredJobs(o.build.Id) != 0 {
					t.Error("a refused request queued a job")
				}
				return
			}
			wantStatus(t, res, tc.want)
			if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
				t.Fatalf("the cleanup job: %+v", out)
			}
			if slices.Contains(o.inEntra(o.build.ObjectId), key) {
				t.Error("still in Entra")
			}
		})
	}

	// Asked for while Lookout could write, and Read-only by the time the
	// job runs: left, saying why, and not tried again.
	setMode(azure.WriteModeTenantWide)
	key := o.addExpired(o.build.ObjectId, "old again", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	setMode(azure.WriteModeReadOnly)
	removed := h.graph.PasswordsRemoved(o.contoso)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Failed != 1 || out.Again {
		t.Fatalf("the cleanup job in Read-only: %+v", out)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("the job called removePassword in Read-only")
	}
	if got := o.cleanupsOf(o.build.Id)[key]; got.CleanupQueued || got.CleanupError == nil ||
		*got.CleanupError != "This Entra tenant's connection only has Application.Read.All, so Lookout can't delete client secrets in it. "+
			"Grant Application.ReadWrite.All (Tenant-wide), or Application.ReadWrite.OwnedBy (Owned-only), with admin consent, then ask an Organization admin to test the connection." {
		t.Errorf("after Read-only: %+v", got)
	}
}

// TestCleanUpExpiredReadsEntraLive covers the live read the job makes
// before deleting (§10.4): a client secret the mirror has that Entra no
// longer lists counts as deleted, without calling removePassword; one
// whose expiry Entra has later than the mirror, after the person asked,
// or less than 5 minutes ago, is left.
func TestCleanUpExpiredReadsEntraLive(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	gone := o.addExpired(obj, "gone", 24*time.Hour)
	later := o.addExpired(obj, "later", 24*time.Hour)
	recent := o.addExpired(obj, "recent", 24*time.Hour)
	stays := o.addExpired(obj, "stays", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, gone, later, recent, stays), http.StatusAccepted)

	// Since the mirror was read: one deleted outside Lookout, unseen by
	// any sync; one Entra says expires next week; one Entra says expired a
	// minute ago.
	h.graph.RemoveClientSecretUnreported(o.contoso, obj, gone)
	nextWeek, aMinuteAgo := time.Now().Add(7*24*time.Hour), time.Now().Add(-time.Minute)
	h.graph.SetClientSecretEnd(o.contoso, obj, later, &nextWeek)
	h.graph.SetClientSecretEnd(o.contoso, obj, recent, &aMinuteAgo)
	removed := h.graph.PasswordsRemoved(o.contoso)
	last := h.lastAuditID()
	out := h.cleanExpiredAll()[o.build.Id]
	if out.err != nil || out.Deleted != 2 || out.Failed != 2 || out.Again {
		t.Fatalf("the cleanup job: %+v", out)
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 1 {
		t.Errorf("%d removePassword calls, want only the one Entra listed as expired", n)
	}
	left := o.inEntra(obj)
	if !slices.Contains(left, later) || !slices.Contains(left, recent) || slices.Contains(left, stays) {
		t.Errorf("in Entra after the job: %v", left)
	}
	entries := h.auditEntriesAfter(last)
	var alreadyGone []string
	for _, e := range entries {
		var d struct {
			KeyID       string `json:"keyId"`
			AlreadyGone bool   `json:"alreadyGone"`
		}
		if err := json.Unmarshal(e.details, &d); err != nil {
			t.Fatal(err)
		}
		if d.AlreadyGone {
			alreadyGone = append(alreadyGone, d.KeyID)
		}
	}
	if len(entries) != 2 || !slices.Equal(alreadyGone, []string{gone.String()}) {
		t.Errorf("audited %v; already gone %v, want %s", entries, alreadyGone, gone)
	}
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, gone); n != 0 {
		t.Error("the mirror still has the one already gone")
	}
	c := o.cleanupsOf(o.build.Id)
	for key, want := range map[uuid.UUID]string{later: "hasn't expired", recent: "less than 5 minutes ago"} {
		if got := c[key]; got.CleanupQueued || got.CleanupError == nil || !strings.Contains(*got.CleanupError, want) {
			t.Errorf("%s: %+v, want an error saying %q", key, got, want)
		}
	}

	// One that Entra says expired after the person asked isn't theirs to
	// have agreed to.
	afterAsking := o.addExpired(obj, "after asking", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, afterAsking), http.StatusAccepted)
	h.exec(`UPDATE expired_client_secret_cleanups SET requested_at = now() - interval '2 days' WHERE key_id = $1`, afterAsking)
	if out := h.cleanExpiredAll()[o.build.Id]; out.Failed != 1 || !slices.Contains(o.inEntra(obj), afterAsking) {
		t.Errorf("one that expired after the person asked: %+v", out)
	}
	if got := o.cleanupsOf(o.build.Id)[afterAsking]; got.CleanupError == nil || !strings.Contains(*got.CleanupError, "when you asked") {
		t.Errorf("one that expired after the person asked: %+v", got)
	}
}

// TestCleanUpExpiredGraphFailures covers Graph throttling, which its client
// retries; a delete that fails partway, which leaves the rest done and
// audited, queues the failed one for another try with why, and is done by
// the next; one Graph refuses, which isn't tried again; and one that keeps
// failing, which is tried ExpiredCleanupTries times.
func TestCleanUpExpiredGraphFailures(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId

	// Throttled, and retried by the Graph client.
	throttled := o.addExpired(obj, "throttled", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, throttled), http.StatusAccepted)
	h.graph.ThrottleNext(o.contoso, 2)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
		t.Fatalf("throttled: %+v", out)
	}

	// Partly done: one of three fails, in a way that may have deleted it,
	// and with Entra still listing it the job can't tell: it keeps the
	// decision, and the next job, reading Entra again, does it.
	var three []uuid.UUID
	for _, name := range []string{"one", "two", "three"} {
		three = append(three, o.addExpired(obj, name, 24*time.Hour))
	}
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, three...), http.StatusAccepted)
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	out := h.cleanExpiredAll()[o.build.Id]
	if out.Deleted != 2 || out.Kept != 1 || out.Failed != 0 || out.err != nil {
		t.Fatalf("partly done: %+v", out)
	}
	var failed uuid.UUID
	for _, k := range three {
		if slices.Contains(o.inEntra(obj), k) {
			failed = k
		}
	}
	got := o.cleanupsOf(o.build.Id)
	if len(got) != 1 || !got[failed].CleanupQueued || got[failed].CleanupError == nil ||
		!strings.Contains(*got[failed].CleanupError, "couldn't tell whether this was deleted") {
		t.Errorf("after partly done: %+v", got)
	}
	// The worker's next run: the harness runs only what's queued, so run
	// it as the snoozed job would.
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("the next try: %+v, %v", res, err)
	}
	if slices.Contains(o.inEntra(obj), failed) || len(o.cleanupsOf(o.build.Id)) != 0 {
		t.Error("the next try left it")
	}

	// Refused: not tried again.
	refused := o.addExpired(obj, "refused", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, refused), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.ConnectionError{Problem: azure.ProblemConsentMissing,
		Err: &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges"}})
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Failed != 1 || out.Again {
		t.Fatalf("refused: %+v", out)
	}
	if got := o.cleanupsOf(o.build.Id)[refused]; got.CleanupQueued || got.CleanupError == nil || !strings.Contains(*got.CleanupError, "refused") {
		t.Errorf("after a refusal: %+v", got)
	}

	// Entra unreadable every time, for a new request: nothing was
	// deleted, so it fails, tried ExpiredCleanupTries times, then left with
	// why, until someone asks again, which starts afresh.
	failing := o.addExpired(obj, "failing", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, failing), http.StatusAccepted)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	for i := range bindings.ExpiredCleanupTries {
		res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
		if again := i+1 < bindings.ExpiredCleanupTries; res.Failed != 1 || res.Again != again || (err != nil) != again {
			t.Fatalf("try %d: %+v, %v", i+1, res, err)
		}
	}
	if got := o.cleanupsOf(o.build.Id)[failing]; got.CleanupQueued || got.CleanupError == nil {
		t.Errorf("after the last try: %+v", got)
	}
	h.graph.FailApplicationReads(o.contoso, obj, false)
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, failing, refused), http.StatusAccepted)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 2 {
		t.Fatalf("asked again: %+v", out)
	}
}

// TestCleanUpExpiredAuditsEachAsThePerson covers what's recorded (§10.4,
// §8.8, D22): one audit entry for each client secret deleted, with the
// person who asked as actor, in the role they asked in, naming the app
// registration, its Entra tenant and Team, and the client secret; no email;
// and a count in the next Team digest's "Since the last digest".
func TestCleanUpExpiredAuditsEachAsThePerson(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	byBlake := []uuid.UUID{o.addExpired(o.build.ObjectId, "legacy-deploy-2024", 30*24*time.Hour), o.addExpired(o.build.ObjectId, "ci-runner", 24*time.Hour)}
	byAvery := o.addExpired(o.build.ObjectId, "unnamed", 24*time.Hour)
	h.sync(o.contoso)
	h.deliverAll()
	sent := len(h.mail.Sent())

	last := h.lastAuditID()
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, byBlake...), http.StatusAccepted)
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Errorf("asking audited %v: only deleting is", entries)
	}
	h.cleanExpiredAll()
	wantStatus(t, h.cleanUpExpired(o.avery, o.build.Id, byAvery), http.StatusAccepted)
	h.cleanExpiredAll()

	entries := h.auditEntriesAfter(last)
	if len(entries) != 3 {
		t.Fatalf("audited %v, want one entry for each client secret", entries)
	}
	for i, e := range entries {
		actor, role, key := o.blake.accountID, audit.RoleTeamOwner, byBlake[min(i, 1)]
		if i == 2 {
			actor, role, key = o.avery.accountID, audit.RoleOrganizationAdmin, byAvery
		}
		var d map[string]any
		if err := json.Unmarshal(e.details, &d); err != nil {
			t.Fatal(err)
		}
		switch {
		case e.action != string(audit.ExpiredCleanedUp), e.role != string(role), !sameID(e.actor, &actor):
			t.Errorf("entry %d: %s by %v as %s, want %s by %s as %s", i, e.action, e.actor, e.role, audit.ExpiredCleanedUp, actor, role)
		case !sameID(e.org, &o.orgID), !sameID(e.app, &o.build.Id), !sameID(e.team, &o.payments.Id), !sameID(e.tenant, &o.contoso):
			t.Errorf("entry %d names the wrong objects: %s", i, e)
		case e.targetType != audit.TargetAppRegistration, e.targetID != o.build.Id.String():
			t.Errorf("entry %d targets %s %s", i, e.targetType, e.targetID)
		case i < 2 && d["keyId"] != byBlake[0].String() && d["keyId"] != byBlake[1].String(), i == 2 && d["keyId"] != key.String():
			t.Errorf("entry %d names key %v", i, d["keyId"])
		case d["expired"] != true, d["alreadyGone"] != false, d["expiresAt"] == nil, d["hint"] == nil, d["clientSecret"] == nil, d["team"] != "Payments":
			t.Errorf("entry %d details: %v", i, d)
		}
	}

	// No email, now or when the events are delivered: they're the
	// digest's.
	h.deliverAll()
	if n := len(h.mail.Sent()) - sent; n != 0 {
		t.Errorf("%d emails sent", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = $1`, string(notify.KindExpiredCleanedUp)); n != 3 {
		t.Errorf("%d digest events, want 3", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id WHERE e.kind = $1`,
		string(notify.KindExpiredCleanedUp)); n != 0 {
		t.Errorf("%d deliveries of them", n)
	}
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if got := countsOf(d.Since)["Expired client secrets cleaned up"]; got != 3 {
		t.Errorf("the Team digest counts %d expired client secrets cleaned up, want 3: %v", got, d.Since.Counts)
	}
}

// TestCleanUpExpiredTwice covers pressing twice: the second queues no
// second job, though its asker takes the request over, and the job deletes
// each client secret once, as that asker; asking again once they're gone
// answers that there's nothing to clean up.
func TestCleanUpExpiredTwice(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	a := o.addExpired(o.build.ObjectId, "a", 24*time.Hour)
	b := o.addExpired(o.build.ObjectId, "b", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, a, b), http.StatusAccepted)
	var first time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT requested_at FROM expired_client_secret_cleanups WHERE key_id = $1`, a).Scan(&first); err != nil {
		t.Fatal(err)
	}
	res := h.cleanUpExpired(o.avery, o.build.Id, a, b)
	wantStatus(t, res, http.StatusAccepted)
	if got := decode[api.ExpiredCleanupQueued](t, res); len(got.Queued) != 2 {
		t.Errorf("the second press: %+v", got)
	}
	if n := h.expiredJobs(o.build.Id); n != 1 {
		t.Errorf("%d jobs queued, want 1", n)
	}
	var again time.Time
	var by uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT requested_at, requested_by FROM expired_client_secret_cleanups WHERE key_id = $1`, a).Scan(&again, &by); err != nil {
		t.Fatal(err)
	}
	if again.Before(first) || by != o.avery.accountID {
		t.Errorf("after the second press, the request is %s's, at %s; want Avery's", by, again)
	}
	removed, last := h.graph.PasswordsRemoved(o.contoso), h.lastAuditID()
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 2 {
		t.Fatalf("the cleanup job: %+v", out)
	}
	// The job run again, as River might after a lost answer, does nothing.
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 0 || res.Failed != 0 {
		t.Errorf("the job again: %+v, %v", res, err)
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 2 {
		t.Errorf("%d removePassword calls, want 2", n)
	}
	entries := h.auditEntriesAfter(last)
	for _, e := range entries {
		if !sameID(e.actor, &o.avery.accountID) {
			t.Errorf("deleted as %v, want the latest asker, Avery: %s", e.actor, e)
		}
	}
	if n := len(entries); n != 2 {
		t.Errorf("%d audit entries, want 2", n)
	}
	wantError(t, h.cleanUpExpired(o.blake, o.build.Id, a, b), http.StatusConflict, "nothing_to_clean_up")

	// A job that died holding them: once its lease runs out, the scheduler
	// queues another, which finds them.
	c := o.addExpired(o.build.ObjectId, "c", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, c), http.StatusAccepted)
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() - interval '1 second',
		requested_at = now() - interval '10 minutes' WHERE key_id = $1`, c)
	worker := &bindings.ScheduleCleanupsWorker{Queries: dbqOf(h), Log: slog.New(slog.DiscardHandler)}
	if err := worker.Work(rivertest.WorkContext(t.Context(), h.jobs), &river.Job[bindings.ScheduleCleanupsArgs]{JobRow: &rivertype.JobRow{}}); err != nil {
		t.Fatal(err)
	}
	if n := h.expiredJobs(o.build.Id); n != 1 {
		t.Fatalf("the scheduler queued %d jobs, want 1", n)
	}
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
		t.Errorf("after a job died: %+v", out)
	}
}

// TestCleanUpExpiredAfterDeletingABinding covers #377 (§10.8): deleting a
// Rotation binding leaves its client secrets in Entra, unmanaged, so its
// superseded one, once expired, is an Expired client secret, and Clean up
// expired removes it.
func TestCleanUpExpiredAfterDeletingABinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	old := b.SupersededClientSecrets[0].KeyId
	yesterday := time.Now().Add(-24 * time.Hour)
	h.graph.SetClientSecretEnd(o.contoso, o.build.ObjectId, old, &yesterday)
	h.sync(o.contoso)
	// While the binding has it, it's the binding's to clean up.
	wantError(t, h.cleanUpExpired(o.blake, o.build.Id, old), http.StatusConflict, "nothing_to_clean_up")

	wantStatus(t, h.call(o.blake, http.MethodDelete, bindingPath(o.build.Id, b.Id), nil), http.StatusOK)
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.CleanupArgs{}.Kind())
	for _, s := range o.detail(o.build.Id).AppRegistration.ClientSecrets {
		if s.KeyId == old && (s.Managed || s.Superseded) {
			t.Fatalf("after deleting the binding, its old client secret is %+v", s)
		}
	}
	res := h.cleanUpExpired(o.blake, o.build.Id, old)
	wantStatus(t, res, http.StatusAccepted)
	if got := decode[api.ExpiredCleanupQueued](t, res); !slices.Equal(got.Queued, []uuid.UUID{old}) {
		t.Errorf("queued %v", got.Queued)
	}
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
		t.Fatalf("the cleanup job: %+v", out)
	}
	if slices.Contains(o.inEntra(o.build.ObjectId), old) {
		t.Error("the deleted binding's old client secret is still in Entra")
	}
}

// TestCleanUpExpiredChecksAgainAsTheJobRuns covers the job's own check,
// under the Organization's lock, of what may have changed since someone
// asked (§10.4 steps 1 and 4): each change is made straight in the
// database, as no endpoint can make it while a cleanup is queued
// (TestCleanUpExpiredYieldsToChanges), and the job leaves the client secret
// in Entra, says why, and doesn't try again. What it says of a client
// secret that's no longer one Lookout may clean up is the whole message.
func TestCleanUpExpiredChecksAgainAsTheJobRuns(t *testing.T) {
	// Each case makes its own harness.
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(o *bindingsOrg, key uuid.UUID)
		says   string
		whole  bool
	}{
		{"exempt", func(o *bindingsOrg, key uuid.UUID) {
			o.h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
				VALUES ($1, $2, $3, $4, 'The vendor rotates it.')`, o.orgID, o.build.Id, key, o.payments.Id)
		}, "It's exempt now, so Lookout left it. Remove the exemption, then ask again.", true},
		{"its app registration exempt", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, team_id, reason)
				VALUES ($1, $2, $3, 'The vendor rotates them.')`, o.orgID, o.build.Id, o.payments.Id)
		}, "It's exempt now, so Lookout left it. Remove the exemption, then ask again.", true},
		{"adopted into a Rotation binding", func(o *bindingsOrg, key uuid.UUID) {
			res := o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(o.h.t, res, http.StatusCreated)
			o.h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, superseded_at)
				VALUES ($1, $2, $3, 'superseded', now())`, decode[api.RotationBinding](o.h.t, res).Id, o.build.Id, key)
		}, "A Rotation binding manages it now, so Lookout left it to the binding.", true},
		{"orphaned", func(o *bindingsOrg, key uuid.UUID) {
			o.h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
				o.build.Id, o.orgID, key)
		}, "It's an orphaned client secret now, which the Organization's Orphan handling looks after, so Lookout left it.", true},
		{"named as an unresolved attempt", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.recordAttempt(o.build.Id, "old", time.Now().Add(-24*time.Hour), time.Now().Add(-25*time.Hour))
		}, "A rotation that hasn't finished may have created it, so Lookout left it to that rotation. Ask again once the rotation is done.", true},
		{"released", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`DELETE FROM claims WHERE app_registration_id = $1`, o.build.Id)
		}, "No Team claims the app registration any more", false},
		{"claimed by another Team", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`UPDATE claims SET team_id = $2 WHERE app_registration_id = $1`, o.build.Id, o.ops.Id)
		}, "now claimed by another Team", false},
		{"deleted in Entra", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.build.Id)
		}, bindings.ExpiredDeletedInEntraMessage, true},
		{"a connection's", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version)
				SELECT organization_id, 'Writer', gen_random_uuid(), app_id, '\x00', 1 FROM app_registrations WHERE id = $1`, o.build.Id)
		}, bindings.ExpiredConnectionAppMessage, true},
		{"Read-only", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
		}, "so Lookout can't delete client secrets in it", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
			h.sync(o.contoso)
			wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
			tc.change(o, key)
			removed := h.graph.PasswordsRemoved(o.contoso)
			out := h.cleanExpiredAll()[o.build.Id]
			if out.err != nil || out.Deleted != 0 || out.Failed != 1 || out.Again {
				t.Fatalf("the cleanup job: %+v", out)
			}
			if h.graph.PasswordsRemoved(o.contoso) != removed || !slices.Contains(o.inEntra(o.build.ObjectId), key) {
				t.Error("it deleted the client secret")
			}
			var queued bool
			var why *string
			if err := h.pool.QueryRow(t.Context(), `SELECT requested_at IS NOT NULL, cleanup_error FROM expired_client_secret_cleanups WHERE key_id = $1`,
				key).Scan(&queued, &why); err != nil {
				t.Fatal(err)
			}
			if queued || why == nil || !strings.Contains(*why, tc.says) || tc.whole && *why != tc.says {
				t.Errorf("queued %v, saying %q; want left, saying %q", queued, deref(why), tc.says)
			}
		})
	}
}

// TestCleanUpExpiredYieldsToChanges covers both sides of the guard
// (package expiredcleanup): while the job holds a client secret, each
// change that would stop it qualifying is refused, saying to try again in a
// minute; while it's only queued, the change drops it from the queue, and
// the job then does nothing.
func TestCleanUpExpiredYieldsToChanges(t *testing.T) {
	// Each case makes its own harness.
	t.Parallel()
	for _, tc := range []struct {
		name string
		// setup, if set, runs once, before anything is asked for, and what
		// it returns goes to each change.
		setup  func(o *bindingsOrg) uuid.UUID
		change func(o *bindingsOrg, prepared uuid.UUID) *response
	}{
		{"exempting it", nil, func(o *bindingsOrg, _ uuid.UUID) *response {
			app := o.detail(o.build.Id).AppRegistration
			return o.h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/client-secrets/"+secretID(o.h.t, app, "old").String()+"/exemption",
				api.SetExemptionRequest{Reason: "The vendor rotates it.", ExpiryWarnings: true})
		}},
		{"exempting its app registration", nil, func(o *bindingsOrg, _ uuid.UUID) *response {
			return o.h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/exemption",
				api.SetExemptionRequest{Reason: "The vendor rotates them.", ExpiryWarnings: true})
		}},
		{"creating a binding from it", nil, func(o *bindingsOrg, _ uuid.UUID) *response {
			return o.createBinding(o.blake, o.detail(o.build.Id).AppRegistration, "old", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
		}},
		{"repairing a binding with it", func(o *bindingsOrg) uuid.UUID {
			app := o.detail(o.build.Id).AppRegistration
			b := o.rotatedBinding(app, "ci", api.CreateRotationBindingRequest{})
			o.breakBinding(app, b)
			return b.Id
		}, func(o *bindingsOrg, binding uuid.UUID) *response {
			return o.h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, binding)+"/repair",
				api.RepairRotationBindingRequest{ClientSecretId: secretID(o.h.t, o.detail(o.build.Id).AppRegistration, "old")})
		}},
		{"releasing its app registration", nil, func(o *bindingsOrg, _ uuid.UUID) *response {
			return o.h.release(o.blake, o.build.Id)
		}},
		{"deleting the claiming Team", nil, func(o *bindingsOrg, _ uuid.UUID) *response {
			return o.h.call(o.blake, http.MethodPost, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/delete",
				api.DeleteTeamRequest{ConfirmName: "Payments"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
			h.sync(o.contoso)
			var prepared uuid.UUID
			if tc.setup != nil {
				prepared = tc.setup(o)
			}

			// Running: refused, and nothing changes.
			wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
			h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes' WHERE key_id = $1`, key)
			last := h.lastAuditID()
			res := tc.change(o, prepared)
			wantError(t, res, http.StatusConflict, "cleanup_in_progress")
			if want := "Lookout is cleaning up an expired client secret of " + o.build.DisplayName + ". Try again in a few minutes, once it's done."; !strings.Contains(string(res.Body), want) {
				t.Errorf("refused, saying %s; want %q", res.Body, want)
			}
			if entries := h.auditEntriesAfter(last); len(entries) != 0 {
				t.Errorf("a refused change wrote %v", entries)
			}
			if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND lease IS NOT NULL`, key); n != 1 {
				t.Error("a refused change touched the running cleanup")
			}

			// Queued only: the change is made, and the cleanup dropped.
			h.exec(`UPDATE expired_client_secret_cleanups SET lease = NULL, lease_until = NULL WHERE key_id = $1`, key)
			h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
			if res := tc.change(o, prepared); res.StatusCode >= 300 {
				t.Fatalf("with the cleanup only queued: %d %s", res.StatusCode, res.Body)
			}
			if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, key); n != 0 {
				t.Error("the queued cleanup is still there")
			}
			if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted+res.Failed != 0 {
				t.Errorf("the job after the change: %+v, %v", res, err)
			}
			if !slices.Contains(o.inEntra(o.build.ObjectId), key) {
				t.Error("the client secret is gone from Entra")
			}
		})
	}
}

// TestCleanUpExpiredGraphRefusals: Graph refusing removePassword outright,
// a 403, or a 4xx such as a 422, refuses the same next time, so it isn't
// tried again, and the decision ends; a 400, which we assume, undocumented,
// Graph answers for a key ID it doesn't know, as when an earlier try's
// answer was lost, or a 503, may have deleted it, so the decision stays, as
// an unclear try.
func TestCleanUpExpiredGraphRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	for _, tc := range []struct {
		err  error
		kept bool
	}{
		{&azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges."}, false},
		{&azure.GraphError{Status: 422, Code: "Request_UnprocessableEntity", Message: "fake: no."}, false},
		{&azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: Invalid keyId."}, true},
		{&azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: try later"}, true},
	} {
		key := o.addExpired(o.build.ObjectId, "refused", 24*time.Hour)
		h.sync(o.contoso)
		wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
		h.graph.RefuseNextRemovePasswords(o.contoso, 1, tc.err)
		out := h.cleanExpiredAll()[o.build.Id]
		marked := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND deleting_at IS NOT NULL`, key) == 1
		switch {
		case tc.kept && (out.Kept != 1 || !marked):
			t.Errorf("%v: %+v, decision kept %v; want it kept, as a try", tc.err, out.ExpiredCleanupResult, marked)
		case !tc.kept && (out.Failed != 1 || out.Again || marked):
			t.Errorf("%v: %+v, decision kept %v; want it failed, not tried again", tc.err, out.ExpiredCleanupResult, marked)
		}
		h.exec(`DELETE FROM expired_client_secret_cleanups WHERE key_id = $1`, key)
		h.graph.RemoveClientSecret(o.contoso, o.build.ObjectId, key)
		h.sync(o.contoso)
	}
}

// TestCleanUpExpiredRecordsEveryDeletion covers recording what the job did
// failing after Graph has deleted the client secret: it's tried again at
// once, and if it keeps failing, the job's decision to delete stays, so no
// change may drop it and no one may ask for it again meanwhile, and the
// next job records the deletion, as the person who asked. Tried again, it
// records what it would have the first time: a decision it gives up on
// stays given up on.
func TestCleanUpExpiredRecordsEveryDeletion(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	owner := func(sql string) {
		t.Helper()
		// Only the owner role may add a trigger.
		if _, err := h.db.Owner.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	// The function runs as the owner, which alone can read its counts.
	owner(`CREATE TABLE expired_audit_failures (n integer NOT NULL);
		INSERT INTO expired_audit_failures VALUES (0);
		CREATE SEQUENCE expired_audit_tries;
		CREATE FUNCTION fail_expired_audit() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$
		BEGIN
			-- A sequence counts every try, rolled back or not.
			IF NEW.action IN ('client_secret.cleaned_up', 'client_secret.cleanup_unconfirmed')
				AND nextval('expired_audit_tries') <= (SELECT n FROM expired_audit_failures) THEN
				RAISE EXCEPTION 'fake: the audit entry failed';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_expired_audit BEFORE INSERT ON audit_entries
			FOR EACH ROW EXECUTE FUNCTION fail_expired_audit();`)
	// failures makes the next n tries to audit a cleanup fail.
	failures := func(n int) {
		t.Helper()
		owner(fmt.Sprintf(`UPDATE expired_audit_failures SET n = %d; SELECT setval('expired_audit_tries', 1, false)`, n))
	}

	// Once: the job tries again, and records it.
	failures(1)
	once := o.addExpired(o.build.ObjectId, "once", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, once), http.StatusAccepted)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
		t.Fatalf("with one failure to record: %+v", out)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1`, once.String()); n != 1 {
		t.Errorf("%d audit entries of it, want 1", n)
	}

	// Every time: Graph deleted it, and the job fails.
	failures(1000)
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	// The worker comes back once its lease has run out, to record it.
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
	if wait := expiredSnooze(t, h, o.build.Id); wait <= 5*time.Minute || wait > 6*time.Minute {
		t.Errorf("the worker comes back in %s, want once its 5-minute lease has run out", wait)
	}
	if slices.Contains(o.inEntra(o.build.ObjectId), key) {
		t.Fatal("Graph didn't delete it")
	}
	audited := func() int {
		return h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1`, key.String())
	}
	if n := audited(); n != 0 {
		t.Fatalf("%d audit entries of it, though recording failed", n)
	}
	// The job died, as far as anyone can tell. Before any sync, the mirror
	// still has it: asking again queues nothing, and leaves the decision
	// as it was, Blake's, as a Team owner.
	h.exec(`UPDATE expired_client_secret_cleanups SET lease_until = now() - interval '1 second' WHERE key_id = $1`, key)
	res := h.cleanUpExpired(o.avery, o.build.Id, key)
	wantError(t, res, http.StatusConflict, "nothing_to_clean_up")
	if got, want := decode[api.Error](t, res).Message, "This client secret can't be cleaned up. "+
		"It's already being cleaned up. Reload the app registration in a minute to see how it went."; got != want {
		t.Errorf("asking again before a sync says %q, want %q", got, want)
	}
	var by uuid.UUID
	var role string
	if err := h.pool.QueryRow(t.Context(), `SELECT requested_by, deleting_role FROM expired_client_secret_cleanups WHERE key_id = $1`,
		key).Scan(&by, &role); err != nil || by != o.blake.accountID || role != "team_owner" {
		t.Errorf("after asking again, the decision is %s's as %s (%v); want Blake's as team_owner", by, role, err)
	}
	// And a sync finds it gone.
	h.sync(o.contoso)
	// No change drops the decision, nor asking again.
	wantError(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/exemption",
		api.SetExemptionRequest{Reason: "The vendor rotates them.", ExpiryWarnings: true}), http.StatusConflict, "cleanup_in_progress")
	wantError(t, h.cleanUpExpired(o.avery, o.build.Id, key), http.StatusConflict, "nothing_to_clean_up")
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND deleting_at IS NOT NULL`, key); n != 1 {
		t.Fatal("the decision to delete is gone")
	}

	// The cleanup scheduler queues the next job, which records it, as
	// Blake.
	failures(0)
	h.exec(`UPDATE expired_client_secret_cleanups SET requested_at = now() - interval '10 minutes' WHERE key_id = $1`, key)
	scheduler := &bindings.ScheduleCleanupsWorker{Queries: dbqOf(h), Log: slog.New(slog.DiscardHandler)}
	if err := scheduler.Work(rivertest.WorkContext(t.Context(), h.jobs), &river.Job[bindings.ScheduleCleanupsArgs]{JobRow: &rivertype.JobRow{}}); err != nil {
		t.Fatal(err)
	}
	removed := h.graph.PasswordsRemoved(o.contoso)
	if out := h.cleanExpiredAll()[o.build.Id]; out.err != nil || out.Deleted != 1 {
		t.Fatalf("the next job: %+v", out)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("the next job called removePassword again")
	}
	if n := audited(); n != 1 {
		t.Errorf("%d audit entries of it, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND actor_account_id = $2 AND acting_role = 'team_owner'`, key.String(), o.blake.accountID); n != 1 {
		t.Error("it isn't recorded as Blake, the Team owner who asked")
	}
	// It names the client secret, though the sync dropped it from the
	// mirror: the decision kept its name, hint and expiry.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND details->>'clientSecret' = 'old' AND details->>'hint' IS NOT NULL AND details->>'expiresAt' IS NOT NULL`, key.String()); n != 1 {
		t.Error("its audit entry doesn't name the client secret")
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, key); n != 0 {
		t.Error("the cleanup is still there")
	}

	// A decision a job left, now exempt: it gives up, and recording that
	// fails once; the second try gives up too, rather than keep it.
	stopped := o.addExpired(o.build.ObjectId, "stopped", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, stopped), http.StatusAccepted)
	h.expiredDecision(stopped)
	h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
		VALUES ($1, $2, $3, $4, 'The vendor rotates it.')`, o.orgID, o.build.Id, stopped, o.payments.Id)
	failures(1)
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Unconfirmed != 1 || res.Kept != 0 {
		t.Fatalf("giving up, with one failure to record: %+v, %v; want it given up", res, err)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleanup_unconfirmed' AND details->>'keyId' = $1`, stopped.String()); n != 1 {
		t.Errorf("%d entries of giving up, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, stopped); n != 0 {
		t.Error("the decision is still there")
	}
}

// TestCleanUpExpiredSaysWhatsRunning: asking for a client secret a job
// holds queues nothing, and says a cleanup of it is already running.
func TestCleanUpExpiredSaysWhatsRunning(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	held := o.addExpired(o.build.ObjectId, "held", 24*time.Hour)
	free := o.addExpired(o.build.ObjectId, "free", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, held), http.StatusAccepted)
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes' WHERE key_id = $1`, held)
	res := h.cleanUpExpired(o.avery, o.build.Id, held, free)
	wantStatus(t, res, http.StatusAccepted)
	got := decode[api.ExpiredCleanupQueued](t, res)
	if !slices.Equal(got.Queued, []uuid.UUID{free}) || len(got.Skipped) != 1 || got.Skipped[0].KeyId != held ||
		got.Skipped[0].Reason != api.ExpiredCleanupSkippedReasonRunning {
		t.Errorf("asking for one held and one free: %+v", got)
	}
	if want := "The other one is already being cleaned up."; got.SkippedSummary != want {
		t.Errorf("the summary of those left says %q, want %q", got.SkippedSummary, want)
	}
	var by uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT requested_by FROM expired_client_secret_cleanups WHERE key_id = $1`, held).Scan(&by); err != nil || by != o.blake.accountID {
		t.Errorf("the held one is now %s's (%v), want still Blake's", by, err)
	}
	wantError(t, h.cleanUpExpired(o.avery, o.build.Id, held), http.StatusConflict, "nothing_to_clean_up")
}

// TestSweepYieldsToExpiredCleanup: the orphan sweep, deleting under Orphan
// handling Delete, leaves a client secret a cleanup of Expired client
// secrets holds, for the next sweep, and drops one only queued, so no
// cleanup takes it once the sweep has (package expiredcleanup).
func TestSweepYieldsToExpiredCleanup(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	orphan := h.plantOrphan(o.contoso, o.build.ObjectId, o.build.Id, "Lookout: contoso-build-pipeline-client-secret 2026-11-14")
	// As if asked for, though the endpoint never queues an attempt's.
	h.exec(`INSERT INTO expired_client_secret_cleanups (app_registration_id, key_id, organization_id, requested_by, requested_at, team_id,
		lease, lease_until) VALUES ($1, $2, $3, $4, now(), $5, gen_random_uuid(), now() + interval '5 minutes')`,
		o.build.Id, orphan.KeyID, o.orgID, o.blake.accountID, o.payments.Id)

	h.rereadLater(o.contoso, sweepLater)
	if !slices.Contains(o.inEntra(o.build.ObjectId), orphan.KeyID) {
		t.Fatal("the sweep deleted a client secret a cleanup holds")
	}

	h.exec(`UPDATE expired_client_secret_cleanups SET lease = NULL, lease_until = NULL WHERE key_id = $1`, orphan.KeyID)
	h.rereadLater(o.contoso, sweepLater)
	if slices.Contains(o.inEntra(o.build.ObjectId), orphan.KeyID) {
		t.Fatal("the sweep left the orphan once the cleanup was only queued")
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, orphan.KeyID); n != 0 {
		t.Error("the queued cleanup of the orphan the sweep deleted is still there")
	}
}

// expiredDecision leaves what a job that died after deciding to delete key,
// and before calling Graph or recording anything, leaves: the decision, as
// a Team owner, and no lease.
func (h *harness) expiredDecision(key uuid.UUID) {
	h.t.Helper()
	h.exec(`UPDATE expired_client_secret_cleanups SET deleting_at = now(), deleting_role = 'team_owner',
		display_name = 'from the decision', lease = NULL, lease_until = NULL WHERE key_id = $1`, key)
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.ExpiredCleanupArgs{}.Kind())
}

// TestCleanUpExpiredRecoversADecision covers a job taking up a decision to
// delete that an earlier job left: checked again, it's deleted as now if it
// passes; if it doesn't, Graph isn't called: it's only recorded, as the
// earlier job's, should Entra no longer list it, and otherwise, as the
// earlier job may have deleted it all the same, it ends unconfirmed.
func TestCleanUpExpiredRecoversADecision(t *testing.T) {
	// Each case makes its own harness.
	t.Parallel()
	for _, tc := range []struct {
		name    string
		demoted bool
		gone    bool
	}{
		{name: "still listed, the asker still a Team owner"},
		{name: "still listed, the asker no longer a Team owner", demoted: true},
		{name: "gone, the asker no longer a Team owner", demoted: true, gone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			o.addDana()
			h := o.h
			role := func(r api.TeamRole) {
				t.Helper()
				wantStatus(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/members/"+o.dana.accountID.String()+"/role",
					api.SetTeamMemberRoleRequest{Role: r}), http.StatusOK)
			}
			role(api.TeamRoleOwner)
			key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
			h.sync(o.contoso)
			wantStatus(t, h.cleanUpExpired(o.dana, o.build.Id, key), http.StatusAccepted)
			h.expiredDecision(key)
			if tc.demoted {
				role(api.TeamRoleMember)
			}
			if tc.gone {
				// Gone from Entra, and from the mirror, as a sync finds it:
				// the decision still names it.
				h.graph.RemoveClientSecretUnreported(o.contoso, o.build.ObjectId, key)
				h.exec(`DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, o.build.Id, key)
			}
			removed, last := h.graph.PasswordsRemoved(o.contoso), h.lastAuditID()
			res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
			if err != nil {
				t.Fatal(err)
			}
			calls := h.graph.PasswordsRemoved(o.contoso) - removed
			entries := h.auditEntriesAfter(last)
			switch {
			case !tc.demoted:
				if res.Deleted != 1 || calls != 1 || len(entries) != 1 || !sameID(entries[0].actor, &o.dana.accountID) {
					t.Errorf("deleted %d with %d calls, audited %v; want it deleted as Dana", res.Deleted, calls, entries)
				}
			case tc.gone:
				if res.Deleted != 1 || calls != 0 || len(entries) != 1 || !sameID(entries[0].actor, &o.dana.accountID) ||
					entries[0].role != string(audit.RoleTeamOwner) || !strings.Contains(string(entries[0].details), `"alreadyGone": true`) ||
					!strings.Contains(string(entries[0].details), "from the decision") {
					t.Errorf("recorded %d with %d calls, audited %v; want the earlier job's deletion recorded, as Dana, a Team owner then", res.Deleted, calls, entries)
				}
			default:
				if res.Unconfirmed != 1 || res.Failed != 0 || calls != 0 || !slices.Contains(o.inEntra(o.build.ObjectId), key) {
					t.Errorf("%+v with %d calls; want it unconfirmed, and Graph not called", res, calls)
				}
				if len(entries) != 1 || entries[0].action != string(audit.ExpiredCleanupUnconfirmed) || !sameID(entries[0].actor, &o.dana.accountID) {
					t.Fatalf("audited %v; want it unconfirmed, as Dana", entries)
				}
				if want := "The person who asked is no longer a Team owner of the Team that claims it, or an Organization admin, " +
					"so Lookout stopped. It may already have deleted it."; !strings.Contains(string(entries[0].details), want) {
					t.Errorf("audited %s; want it to say %q", entries[0].details, want)
				}
			}
			if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND deleting_at IS NOT NULL`, key); n != 0 {
				t.Error("the decision is still there")
			}
		})
	}
}

// TestCleanUpExpiredKeepsWhatItCantTell covers Lookout not knowing whether
// a client secret was deleted: a decision a job left, with Entra unreadable,
// and a removePassword whose answer is lost and whose read afterwards fails.
// Each keeps its decision, with no try counted, so no change may drop it,
// and the next job that can read Entra settles it; after
// expiredMaxRecoveries jobs that can't, the last audits that it may have
// been deleted, and lets go.
func TestCleanUpExpiredKeepsWhatItCantTell(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	kept := func(key uuid.UUID) (marked bool, recoveries int) {
		t.Helper()
		if err := h.pool.QueryRow(t.Context(), `SELECT deleting_at IS NOT NULL AND lease IS NULL AND requested_at IS NOT NULL AND tries = 0, recoveries
			FROM expired_client_secret_cleanups WHERE key_id = $1`, key).Scan(&marked, &recoveries); err != nil {
			t.Fatal(err)
		}
		return marked, recoveries
	}

	// The first job's removePassword: someone deletes it just before, so
	// Graph answers 400, and the read that would tell fails. The row says
	// what each call answered, and blames neither for the other's.
	lost := o.addExpired(o.build.ObjectId, "lost", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, lost), http.StatusAccepted)
	h.hooks.beforeRemovePassword = func(key uuid.UUID) {
		h.graph.RemoveClientSecretUnreported(o.contoso, o.build.ObjectId, key)
		h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, true)
	}
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, false)
	if err != nil || res.Kept != 1 || res.Deleted+res.Failed+res.Unconfirmed != 0 {
		t.Fatalf("with a 400, as someone deleted it first, and the read after failing: %+v, %v", res, err)
	}
	if marked, n := kept(lost); !marked || n != 1 {
		t.Fatalf("the decision kept %v, after %d recoveries; want kept, after 1", marked, n)
	}
	var row string
	if err := h.pool.QueryRow(t.Context(), `SELECT cleanup_error FROM expired_client_secret_cleanups WHERE key_id = $1`, lost).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, " +
		"and then the read of the app registration failed. " +
		"Lookout will look again in a few minutes and finish the cleanup if it can. " +
		"When Lookout tried to delete it, Graph said: 400 Request_BadRequest: fake: No password credential found with keyId. " +
		"When Lookout then read the app registration, Graph said: 503 serviceUnavailable: fake: reading the app registration failed"; row != want {
		t.Errorf("the row says %q, want %q", row, want)
	}
	wantError(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/exemption",
		api.SetExemptionRequest{Reason: "The vendor rotates them.", ExpiryWarnings: true}), http.StatusConflict, "cleanup_in_progress")
	// The next job reads Entra: gone, so it records the deletion.
	last := h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("the next job: %+v, %v", res, err)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 1 || !strings.Contains(string(entries[0].details), `"alreadyGone": true`) {
		t.Errorf("audited %v", entries)
	}

	// A decision a job left, with Entra unreadable every time.
	stuck := o.addExpired(o.build.ObjectId, "stuck", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, stuck), http.StatusAccepted)
	h.expiredDecision(stuck)
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, true)
	defer h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, false)
	removed, last := h.graph.PasswordsRemoved(o.contoso), h.lastAuditID()
	for i := 1; i < bindings.ExpiredMaxRecoveries; i++ {
		if i == 1 {
			// The worker comes back in a minute, to read Entra again.
			if wait := expiredSnooze(t, h, o.build.Id); wait != time.Minute {
				t.Errorf("the worker comes back in %s, want a minute", wait)
			}
		} else if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("job %d: %+v, %v", i, res, err)
		}
		if marked, n := kept(stuck); !marked || n != i {
			t.Fatalf("after job %d, the decision kept %v, after %d recoveries", i, marked, n)
		}
		var why string
		if err := h.pool.QueryRow(t.Context(), `SELECT cleanup_error FROM expired_client_secret_cleanups WHERE key_id = $1`, stuck).Scan(&why); err != nil {
			t.Fatal(err)
		}
		if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph failed when Lookout read the app registration. " +
			"Lookout will look again in a few minutes and finish the cleanup if it can. " +
			"Graph said: 503 serviceUnavailable: fake: reading the app registration failed"; why != want {
			t.Errorf("the row says %q, want %q", why, want)
		}
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Fatalf("audited %v before giving up", entries)
	}
	// The last gives up: it says what Lookout knows, and lets go, and the
	// worker waits for nothing more.
	w := &bindings.CleanUpExpiredWorker{Rotator: h.rotator}
	if err := w.Work(t.Context(), &river.Job[bindings.ExpiredCleanupArgs]{JobRow: &rivertype.JobRow{},
		Args: bindings.ExpiredCleanupArgs{AppRegistrationID: o.build.Id}}); err != nil {
		t.Fatalf("the last job answered %v, want nothing to wait for", err)
	}
	entries := h.auditEntriesAfter(last)
	var given struct {
		Error string `json:"error"`
	}
	if len(entries) != 1 || json.Unmarshal(entries[0].details, &given) != nil || entries[0].action != string(audit.ExpiredCleanupUnconfirmed) ||
		!sameID(entries[0].actor, &o.blake.accountID) {
		t.Fatalf("giving up audited %v; want one entry, unconfirmed, as Blake", entries)
	}
	if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph failed when Lookout read the app registration. " +
		"Graph said: 503 serviceUnavailable: fake: reading the app registration failed"; given.Error != want {
		t.Errorf("its error is %q, want %q", given.Error, want)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, stuck); n != 0 {
		t.Error("the decision is still there after giving up")
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a job that couldn't read Entra called removePassword")
	}
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/exemption",
		api.SetExemptionRequest{Reason: "The vendor rotates them.", ExpiryWarnings: true}), http.StatusOK)
}

// TestRemovingAnEntraTenantWaitsForACleanup: an Entra tenant isn't removed
// while a cleanup of one of its app registrations' Expired client secrets
// runs, or has a decision it hasn't recorded, which removing the tenant
// would take with it; only queued, it goes with the tenant.
func TestRemovingAnEntraTenantWaitsForACleanup(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	hr := o.addExpired(o.hr.ObjectId, "hr-old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	wantStatus(t, h.cleanUpExpired(o.blake, o.hr.Id, hr), http.StatusAccepted)
	h.expiredDecision(key)
	h.expiredDecision(hr)
	var name string
	if err := h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&name); err != nil {
		t.Fatal(err)
	}
	remove := func() *response {
		return h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"?confirm="+url.QueryEscape(name), nil)
	}
	res := remove()
	wantError(t, res, http.StatusConflict, "cleanup_in_progress")
	if want := "Lookout is cleaning up expired client secrets of 2 app registrations in this Entra tenant, including Contoso Build Pipeline. " +
		"Try again in a few minutes, once it's done."; !strings.Contains(string(res.Body), want) {
		t.Errorf("refused, saying %s; want %q", res.Body, want)
	}
	h.exec(`UPDATE expired_client_secret_cleanups SET deleting_at = NULL, deleting_role = NULL WHERE key_id = $1`, hr)
	if want := "Lookout is cleaning up an expired client secret of Contoso Build Pipeline. Try again in a few minutes, once it's done."; !strings.Contains(string(remove().Body), want) {
		t.Errorf("with one, refused saying otherwise; want %q", want)
	}
	h.exec(`UPDATE expired_client_secret_cleanups SET deleting_at = NULL, deleting_role = NULL WHERE key_id = $1`, key)
	if res := remove(); res.StatusCode >= 300 {
		t.Fatalf("with the cleanup only queued: %d %s", res.StatusCode, res.Body)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups`); n != 0 {
		t.Error("the queued cleanup outlived its Entra tenant")
	}
}

// expiredSnooze runs the cleanup worker for the app registration once, as
// River would, and returns how long it snoozed for.
func expiredSnooze(t *testing.T, h *harness, appID uuid.UUID) time.Duration {
	t.Helper()
	w := &bindings.CleanUpExpiredWorker{Rotator: h.rotator}
	err := w.Work(t.Context(), &river.Job[bindings.ExpiredCleanupArgs]{JobRow: &rivertype.JobRow{}, Args: bindings.ExpiredCleanupArgs{AppRegistrationID: appID}})
	var snooze *rivertype.JobSnoozeError
	if !errors.As(err, &snooze) {
		t.Fatalf("the worker answered %v, want a snooze", err)
	}
	return snooze.Duration
}

// TestCleanUpExpiredWhenGraphsAnswerIsUnclear covers removePassword failing
// in a way that may have deleted the client secret all the same, with the
// read after it still listing it, perhaps stale: the decision stays, as a
// try, and a later job reads Entra again; Graph refusing outright ends it.
func TestCleanUpExpiredWhenGraphsAnswerIsUnclear(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	row := func(key uuid.UUID) (marked bool, tries int, why string) {
		t.Helper()
		if err := h.pool.QueryRow(t.Context(), `SELECT deleting_at IS NOT NULL AND requested_at IS NOT NULL, unclear_tries, coalesce(cleanup_error, '')
			FROM expired_client_secret_cleanups WHERE key_id = $1`, key).Scan(&marked, &tries, &why); err != nil {
			t.Fatal(err)
		}
		return marked, tries, why
	}

	// Graph deletes it and the answer is lost; the read after is stale.
	lost := o.addExpired(obj, "lost", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, lost), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleNextApplicationRead(o.contoso, obj) }
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Kept != 1 || res.Deleted+res.Failed+res.Unconfirmed != 0 {
		t.Fatalf("with the answer lost and a stale read: %+v, %v", res, err)
	}
	marked, tries, why := row(lost)
	if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, and Entra may not show it yet. " +
		"Lookout will look again in a few minutes and finish the cleanup if it can. " +
		"Graph said: 504 gatewayTimeout: fake: removePassword acted, but its answer was lost"; !marked || tries != 1 || why != want {
		t.Errorf("kept %v after %d tries, saying %q; want kept after 1, saying %q", marked, tries, why, want)
	}
	if slices.Contains(o.inEntra(obj), lost) {
		t.Fatal("Graph didn't delete it")
	}
	// A later job reads Entra again, and records the deletion.
	last := h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("the next job: %+v, %v", res, err)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 1 || !strings.Contains(string(entries[0].details), `"recovered": true`) {
		t.Errorf("audited %v; want the deletion, recovered", entries)
	}

	// A 409 that Graph's client didn't clear, every time, with Entra still
	// listing it: kept, as unclear tries, until the last, which is an
	// ordinary failure, with what Graph said, and no unconfirmed entry.
	stuck := o.addExpired(obj, "stuck", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, stuck), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 100, &azure.GraphError{Status: 409, Code: "Request_MultipleObjectsWithSameKeyValue", Message: "fake: conflict"})
	last = h.lastAuditID()
	for i := 1; i < bindings.ExpiredCleanupTries; i++ {
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("try %d: %+v, %v", i, res, err)
		}
		if marked, tries, _ := row(stuck); !marked || tries != i {
			t.Fatalf("after try %d: kept %v, after %d tries", i, marked, tries)
		}
	}
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Failed != 1 || res.Unconfirmed+res.Kept != 0 || res.Again {
		t.Fatalf("the last try: %+v, %v", res, err)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Errorf("audited %v; want nothing: Lookout didn't delete it", entries)
	}
	if marked, _, why := row(stuck); marked || why != "Lookout tried 3 times to delete the client secret, and Entra still lists it. Ask again, or delete it in Entra. "+
		"Graph said: 409 Request_MultipleObjectsWithSameKeyValue: fake: conflict" {
		t.Errorf("after the last try: decision kept %v, saying %q", marked, why)
	}
	h.graph.RefuseNextRemovePasswords(o.contoso, 0, nil)

	// Graph refusing outright surely deleted nothing: the decision ends.
	refused := o.addExpired(obj, "refused", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, refused), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: denied"})
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Failed != 1 || res.Kept != 0 {
		t.Fatalf("refused: %+v, %v", res, err)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND deleting_at IS NULL`, refused); n != 1 {
		t.Error("a refusal kept the decision")
	}
}

// TestCleanUpExpiredStartsAfresh: asking again, and a try that surely
// failed, set the recoveries back to none, so a new request has every one.
func TestCleanUpExpiredStartsAfresh(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	recoveries := func() int {
		t.Helper()
		return h.count(`SELECT recoveries FROM expired_client_secret_cleanups WHERE key_id = $1`, key)
	}
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	// A failure after 4 recoveries, the last but one.
	h.exec(`UPDATE expired_client_secret_cleanups SET recoveries = $2 WHERE key_id = $1`, key, bindings.ExpiredMaxRecoveries-1)
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Failed != 1 {
		t.Fatalf("in Read-only: %+v, %v", res, err)
	}
	if n := recoveries(); n != 0 {
		t.Errorf("%d recoveries after a failure, want 0", n)
	}
	h.exec(`UPDATE entra_tenants SET write_mode = 'tenant_wide' WHERE tenant_id = $1`, o.contoso)
	h.exec(`UPDATE expired_client_secret_cleanups SET recoveries = $2 WHERE key_id = $1`, key, bindings.ExpiredMaxRecoveries-1)
	wantStatus(t, h.cleanUpExpired(o.avery, o.build.Id, key), http.StatusAccepted)
	if n := recoveries(); n != 0 {
		t.Errorf("%d recoveries after asking again, want 0", n)
	}
	// So one job that can't tell keeps the decision, rather than give up.
	h.expiredDecision(key)
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, true)
	defer h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, false)
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 || res.Unconfirmed != 0 {
		t.Errorf("one job that can't tell: %+v, %v; want the decision kept", res, err)
	}
}

// TestCleanUpExpiredSettlesWhatItCan covers the rest of what a job does
// with what it can't do: a lease another job took meanwhile isn't its to
// record, and it rolls back; an app registration Graph says is gone settles
// a decision an earlier job left, as gone, and leaves a new one; and a job
// with a decision it can't tell about and a failure that may pass comes
// back in a minute, not at River's first retry.
func TestCleanUpExpiredSettlesWhatItCan(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId

	// Its lease taken while it deletes: nothing recorded, the decision
	// stays.
	taken := o.addExpired(obj, "taken", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, taken), http.StatusAccepted)
	h.hooks.beforeRemovePassword = func(key uuid.UUID) {
		h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid() WHERE key_id = $1`, key)
	}
	last := h.lastAuditID()
	_, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err == nil || !strings.Contains(err.Error(), "no longer holds it") {
		t.Fatalf("with its lease taken: %v", err)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Errorf("audited %v without its lease", entries)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND deleting_at IS NOT NULL`, taken); n != 1 {
		t.Error("the decision is gone")
	}
	h.exec(`DELETE FROM expired_client_secret_cleanups WHERE key_id = $1`, taken)

	// A decision an earlier job left and a new request, and Entra can't be
	// read: the decision is kept, the new one fails as may pass, and the
	// worker comes back in a minute.
	decided := o.addExpired(obj, "decided", 24*time.Hour)
	fresh := o.addExpired(obj, "fresh", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, decided), http.StatusAccepted)
	h.expiredDecision(decided)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, fresh), http.StatusAccepted)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	if wait := expiredSnooze(t, h, o.build.Id); wait != time.Minute {
		t.Errorf("the worker comes back in %s, want a minute", wait)
	}
	h.graph.FailApplicationReads(o.contoso, obj, false)
	h.exec(`UPDATE expired_client_secret_cleanups SET requested_at = NULL, cleanup_error = 'x' WHERE key_id = $1`, fresh)

	// Graph says the app registration is gone: the decision settles, as
	// gone, at once, and a new request is left.
	again := o.addExpired(obj, "again", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, again), http.StatusAccepted)
	h.graph.RemoveApplication(o.contoso, obj)
	last = h.lastAuditID()
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	if err != nil || res.Deleted != 1 || res.Failed != 1 || res.Kept != 0 {
		t.Fatalf("with the app registration gone: %+v, %v", res, err)
	}
	entries := h.auditEntriesAfter(last)
	if len(entries) != 1 || !strings.Contains(string(entries[0].details), `"keyId": "`+decided.String()+`"`) ||
		!strings.Contains(string(entries[0].details), `"recovered": true`) || !strings.Contains(string(entries[0].details), `"alreadyGone": true`) {
		t.Errorf("audited %v; want the earlier decision recorded as gone", entries)
	}
}

// TestCleanUpExpiredCountsAndWords covers how each way a cleanup can end is
// counted and said:
//   - read failures and unclear answers have counts of their own, so two
//     failed reads don't use up a later unclear answer's tries;
//   - a 400 on every try, with Entra listing it every time, ends
//     unconfirmed: Graph says that for a key ID it doesn't know, so Lookout
//     can't tell whether an earlier try deleted it;
//   - removePassword failing and the app registration then gone is recorded
//     as gone;
//   - removePassword failing and the read showing it gone is a deletion,
//     whose answer was lost;
//   - Graph refusing to delete, or to read, says so, with what Graph said.
func TestCleanUpExpiredCountsAndWords(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	why := func(key uuid.UUID) string {
		t.Helper()
		var s *string
		if err := h.pool.QueryRow(t.Context(), `SELECT cleanup_error FROM expired_client_secret_cleanups WHERE key_id = $1`, key).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return deref(s)
	}
	audited := func(last int64) []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, e := range h.auditEntriesAfter(last) {
			var d map[string]any
			if err := json.Unmarshal(e.details, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
		return out
	}

	// Two failed reads, then a lost answer and a stale read: kept, as its
	// first unclear try, not given up.
	probe := o.addExpired(obj, "probe", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, probe), http.StatusAccepted)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	for i := range 2 {
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); res.Failed != 1 || !res.Again || err == nil {
			t.Fatalf("failed read %d: %+v, %v", i+1, res, err)
		}
	}
	// Tried again, it says so, and only that.
	if got, want := why(probe), "Microsoft Graph failed when Lookout read the app registration. Lookout will try again. "+
		"Graph said: 503 serviceUnavailable: fake: reading the app registration failed"; got != want {
		t.Errorf("the row says %q, want %q", got, want)
	}
	h.graph.FailApplicationReads(o.contoso, obj, false)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleNextApplicationRead(o.contoso, obj) }
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Kept != 1 || res.Unconfirmed != 0 {
		t.Fatalf("an unclear answer after two failed reads: %+v, %v; want it kept", res, err)
	}
	last := h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("the next job: %+v, %v", res, err)
	}
	if got := audited(last); len(got) != 1 || got[0]["recovered"] != true {
		t.Errorf("audited %v; want the deletion, recovered", got)
	}

	// A 400 every time, listed every time: it may have been deleted.
	bad := o.addExpired(obj, "bad-request", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, bad), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 100, &azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: Invalid keyId."})
	last = h.lastAuditID()
	for i := 1; i < bindings.ExpiredCleanupTries; i++ {
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("400, try %d: %+v, %v", i, res, err)
		}
	}
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Unconfirmed != 1 || res.Failed != 0 {
		t.Fatalf("400, the last try: %+v, %v; want it unconfirmed", res, err)
	}
	h.graph.RefuseNextRemovePasswords(o.contoso, 0, nil)
	if got, want := audited(last), "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, "+
		"and Entra may not show it yet. Graph said: 400 Request_BadRequest: fake: Invalid keyId."; len(got) != 1 || got[0]["error"] != want || h.auditEntriesAfter(last)[0].action != string(audit.ExpiredCleanupUnconfirmed) {
		t.Errorf("audited %v; want it unconfirmed, saying %q", got, want)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, bad); n != 0 {
		t.Error("the row is still there")
	}

	// removePassword fails, and the app registration is gone after: gone.
	h.hooks.removePassword = func(context.Context, func(context.Context) error) error {
		h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
		return &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake"}}
	}
	hrKey := o.addExpired(o.hr.ObjectId, "hr-old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.hr.Id, hrKey), http.StatusAccepted)
	last = h.lastAuditID()
	res, err = h.rotator.CleanUpExpired(t.Context(), o.hr.Id)
	h.hooks.removePassword = nil
	if err != nil || res.Deleted != 1 {
		t.Fatalf("with the app registration gone after: %+v, %v", res, err)
	}
	if got := audited(last); len(got) != 1 || got[0]["alreadyGone"] != true || got[0]["answerLost"] != nil {
		t.Errorf("audited %v; want it gone", got)
	}

	// removePassword's answer lost, and the read after shows it gone: a
	// deletion, its answer lost.
	lost := o.addExpired(obj, "lost", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, lost), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	last = h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("with its answer lost: %+v, %v", res, err)
	}
	if got := audited(last); len(got) != 1 || got[0]["alreadyGone"] != false || got[0]["answerLost"] != true {
		t.Errorf("audited %v; want a deletion, its answer lost", got)
	}

	// Graph refusing to delete: what it said.
	refused := o.addExpired(obj, "refused", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, refused), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 422, Code: "Request_UnprocessableEntity", Message: "fake: no."})
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Failed != 1 || res.Again {
		t.Fatalf("refused: %+v, %v", res, err)
	}
	if got, want := why(refused), "Microsoft Graph refused to delete the client secret, so Lookout left it. Graph said: 422 Request_UnprocessableEntity: fake: no."; got != want {
		t.Errorf("the row says %q, want %q", got, want)
	}

	// Graph refusing the connection's read of the app registration.
	unread := o.addExpired(obj, "unread", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, unread), http.StatusAccepted)
	h.graph.RefuseApplicationReads(o.contoso, obj, &azure.ConnectionError{Problem: azure.ProblemConsentMissing,
		Err: &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges."}})
	res, err = h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.graph.RefuseApplicationReads(o.contoso, obj, nil)
	if err != nil || res.Failed != 1 || res.Again {
		t.Fatalf("with the read refused: %+v, %v", res, err)
	}
	if got, want := why(unread), "Microsoft Graph refused to let the Entra connection read the app registration, so Lookout left it. "+
		azure.ProblemConsentMissing.Advice()+" Graph said: 403 Authorization_RequestDenied: fake: Insufficient privileges."; got != want {
		t.Errorf("the row says %q, want %q", got, want)
	}
}

// expiredCounts is a cleanup's counts: of jobs that couldn't read Entra, of
// unclear answers from removePassword, and whether any was a 400.
type expiredCounts struct {
	recoveries, unclear int
	badRequest          bool
}

func (h *harness) expiredCounts(key uuid.UUID) expiredCounts {
	h.t.Helper()
	var c expiredCounts
	if err := h.pool.QueryRow(h.t.Context(), `SELECT recoveries, unclear_tries, bad_request_said IS NOT NULL
		FROM expired_client_secret_cleanups WHERE key_id = $1`, key).Scan(&c.recoveries, &c.unclear, &c.badRequest); err != nil {
		h.t.Fatal(err)
	}
	return c
}

// TestCleanUpExpiredTakesA400AsMaybeDeleted covers a 400 from removePassword
// among a decision's unclear answers: Graph says that for a key ID it
// doesn't know, so an earlier try may have deleted it, and a stale read
// still list it. Once the unclear tries run out, Lookout records that it
// may have been deleted, and lets go, rather than call it a failure, even
// if the last answer wasn't a 400.
func TestCleanUpExpiredTakesA400AsMaybeDeleted(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	key := o.addExpired(obj, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)

	// Job 1: Graph deletes it and the answer is lost (a 504), and every read
	// from here on is stale, still listing it: the read after, and each of
	// jobs 2 and 3's reads before and after.
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 5) }
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Kept != 1 {
		t.Fatalf("job 1: %+v, %v", res, err)
	}
	if slices.Contains(o.inEntra(obj), key) {
		t.Fatal("Graph didn't delete it")
	}
	if got, want := h.expiredCounts(key), (expiredCounts{unclear: 1}); got != want {
		t.Fatalf("after job 1: %+v, want %+v", got, want)
	}
	// Job 2: removePassword answers 400, for a key ID Graph doesn't know.
	last := h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
		t.Fatalf("job 2: %+v, %v", res, err)
	}
	if got, want := h.expiredCounts(key), (expiredCounts{unclear: 2, badRequest: true}); got != want {
		t.Fatalf("after job 2: %+v, want %+v", got, want)
	}
	// Job 3: a 400 again, the last unclear try: it may have been deleted.
	res, err = h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	if err != nil || res.Unconfirmed != 1 || res.Failed+res.Kept+res.Deleted != 0 {
		t.Fatalf("job 3: %+v, %v; want it unconfirmed", res, err)
	}
	entries := h.auditEntriesAfter(last)
	var given struct {
		Error string `json:"error"`
	}
	if len(entries) != 1 || json.Unmarshal(entries[0].details, &given) != nil || entries[0].action != string(audit.ExpiredCleanupUnconfirmed) {
		t.Fatalf("audited %v; want one entry, unconfirmed", entries)
	}
	if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, and Entra may not show it yet. " +
		"Graph said: 400 Request_BadRequest: fake: No password credential found with keyId."; given.Error != want {
		t.Errorf("its error is %q, want %q", given.Error, want)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, key); n != 0 {
		t.Error("the row is still there")
	}

	// The same, but the last try is a 503: an earlier 400 is enough.
	later := o.addExpired(obj, "later", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, later), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 5) }
	res, err = h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Kept != 1 {
		t.Fatalf("job 1: %+v, %v", res, err)
	}
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
		t.Fatalf("job 2: %+v, %v", res, err)
	}
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: unavailable"})
	last = h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Unconfirmed != 1 || res.Failed != 0 {
		t.Fatalf("job 3, a 503 after a 400: %+v, %v; want it unconfirmed", res, err)
	}
	entries = h.auditEntriesAfter(last)
	if len(entries) != 1 || json.Unmarshal(entries[0].details, &given) != nil || entries[0].action != string(audit.ExpiredCleanupUnconfirmed) {
		t.Fatalf("audited %v; want one entry, unconfirmed", entries)
	}
	// It quotes both answers.
	if want := "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, and Entra may not show it yet. " +
		"Earlier, when Lookout tried to delete it, Graph said: 400 Request_BadRequest: fake: No password credential found with keyId. " +
		"The last time Lookout tried to delete it, Graph said: 503 serviceUnavailable: fake: unavailable"; given.Error != want {
		t.Errorf("its error is %q, want %q", given.Error, want)
	}
}

// expiredGivenUp is the one audit entry after last, which must say the
// cleanup ended unconfirmed, and its error.
func (h *harness) expiredGivenUp(last int64, key uuid.UUID) string {
	h.t.Helper()
	entries := h.auditEntriesAfter(last)
	var given struct {
		Error string `json:"error"`
	}
	if len(entries) != 1 || json.Unmarshal(entries[0].details, &given) != nil || entries[0].action != string(audit.ExpiredCleanupUnconfirmed) {
		h.t.Fatalf("audited %v; want one entry, unconfirmed", entries)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, key); n != 0 {
		h.t.Error("the row is still there")
	}
	return given.Error
}

// TestCleanUpExpiredKeepsA400 covers a 400 from removePassword counting
// whatever the read after it showed, and staying until the cleanup ends:
//   - a lost answer, then a 400 whose read after fails, a recovery, then
//     503s: it ends unconfirmed, quoting the 400 and the last answer;
//   - a 400 kept, then a job that can't read Entra, then 503s: the same.
func TestCleanUpExpiredKeepsA400(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	job := func(what string, want func(bindings.ExpiredCleanupResult) bool) {
		t.Helper()
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || !want(res) {
			t.Fatalf("%s: %+v, %v", what, res, err)
		}
	}
	kept := func(r bindings.ExpiredCleanupResult) bool { return r.Kept == 1 }
	unconfirmed := func(r bindings.ExpiredCleanupResult) bool { return r.Unconfirmed == 1 && r.Failed == 0 }
	const quoted = "Earlier, when Lookout tried to delete it, Graph said: 400 Request_BadRequest: fake: No password credential found with keyId. " +
		"The last time Lookout tried to delete it, Graph said: 503 serviceUnavailable: fake: unavailable"
	unavailable := &azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: unavailable"}

	// Job 1's answer lost, and every read stale but job 2's read after.
	key := o.addExpired(obj, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 6) }
	job("job 1, its answer lost", kept)
	// Job 2: a 400, and the read after fails.
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.FailApplicationReads(o.contoso, obj, true) }
	job("job 2, a 400 and a failed read", kept)
	h.hooks.beforeRemovePassword = nil
	h.graph.FailApplicationReads(o.contoso, obj, false)
	if got, want := h.expiredCounts(key), (expiredCounts{recoveries: 1, unclear: 1, badRequest: true}); got != want {
		t.Fatalf("after a 400 and a failed read: %+v, want %+v", got, want)
	}
	// Jobs 3 and 4: 503s.
	h.graph.RefuseNextRemovePasswords(o.contoso, 2, unavailable)
	job("job 3, a 503", kept)
	last := h.lastAuditID()
	job("job 4, a 503, the last unclear try", unconfirmed)
	if got, want := h.expiredGivenUp(last, key), "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, "+
		"and Entra may not show it yet. "+quoted; got != want {
		t.Errorf("its error is %q, want %q", got, want)
	}

	// A 400 kept, with Entra listing it; then a job that can't read Entra,
	// which keeps the 400; then 503s.
	again := o.addExpired(obj, "again", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, again), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: No password credential found with keyId."})
	job("a 400, listed", kept)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	job("Entra unreadable", kept)
	h.graph.FailApplicationReads(o.contoso, obj, false)
	if got, want := h.expiredCounts(again), (expiredCounts{recoveries: 1, unclear: 1, badRequest: true}); got != want {
		t.Fatalf("after a recovery: %+v, want %+v", got, want)
	}
	h.graph.RefuseNextRemovePasswords(o.contoso, 2, unavailable)
	job("a 503", kept)
	last = h.lastAuditID()
	job("a 503, the last unclear try", unconfirmed)
	if got, want := h.expiredGivenUp(last, again), "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't confirm that it deleted it, "+
		"and Entra may not show it yet. "+quoted; got != want {
		t.Errorf("its error is %q, want %q", got, want)
	}
}

// TestCleanUpExpiredA400ThenGone: a 400 from removePassword, with the read
// after showing it gone, is Graph not knowing the key ID: someone else, or
// an earlier try, deleted it, not this one. It's recorded as already gone,
// never as this job's deletion with its answer lost.
func TestCleanUpExpiredA400ThenGone(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	details := func(last int64) map[string]any {
		t.Helper()
		entries := h.auditEntriesAfter(last)
		if len(entries) != 1 {
			t.Fatalf("audited %v; want one entry", entries)
		}
		var d map[string]any
		if err := json.Unmarshal(entries[0].details, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	// A new decision: deleted outside Lookout just before its call.
	fresh := o.addExpired(obj, "fresh", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, fresh), http.StatusAccepted)
	h.hooks.beforeRemovePassword = func(key uuid.UUID) { h.graph.RemoveClientSecretUnreported(o.contoso, obj, key) }
	last := h.lastAuditID()
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Deleted != 1 {
		t.Fatalf("a 400, then gone: %+v, %v", res, err)
	}
	if d := details(last); d["alreadyGone"] != true || d["answerLost"] != nil || d["recovered"] != nil {
		t.Errorf("audited %v; want it already gone, not this job's", d)
	}

	// A decision whose earlier try's answer was lost, with a stale read:
	// the next job's read before is stale too, its call answers 400, and
	// the read after shows it gone. The earlier try deleted it.
	earlier := o.addExpired(obj, "earlier", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, earlier), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 2) }
	res, err = h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	h.hooks.beforeRemovePassword = nil
	if err != nil || res.Kept != 1 {
		t.Fatalf("the answer lost: %+v, %v", res, err)
	}
	removed, last := h.graph.PasswordsRemoved(o.contoso), h.lastAuditID()
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Deleted != 1 {
		t.Fatalf("a 400, then gone: %+v, %v", res, err)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("Graph deleted something with a 400")
	}
	if d := details(last); d["alreadyGone"] != true || d["answerLost"] != nil || d["recovered"] != true {
		t.Errorf("audited %v; want the earlier decision recorded as gone", d)
	}
}

// TestCleanUpExpiredCountsRecoveriesApart: jobs that can't read Entra count
// recoveries, not unclear tries, so a decision two of them kept still has
// all its unclear tries when removePassword then fails in a way that may
// have deleted it (a 503), with Entra still listing it.
func TestCleanUpExpiredCountsRecoveriesApart(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	key := o.addExpired(obj, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	h.expiredDecision(key)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	for i := range 2 {
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("failed read %d: %+v, %v", i+1, res, err)
		}
	}
	h.graph.FailApplicationReads(o.contoso, obj, false)
	if got, want := h.expiredCounts(key), (expiredCounts{recoveries: 2}); got != want {
		t.Fatalf("after two failed reads: %+v, want %+v", got, want)
	}
	h.graph.RefuseNextRemovePasswords(o.contoso, 100, &azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: unavailable"})
	defer h.graph.RefuseNextRemovePasswords(o.contoso, 0, nil)
	for i := 1; i < bindings.ExpiredCleanupTries; i++ {
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("unclear try %d: %+v, %v; want it kept", i, res, err)
		}
		if got, want := h.expiredCounts(key), (expiredCounts{recoveries: 2, unclear: i}); got != want {
			t.Fatalf("after unclear try %d: %+v, want %+v", i, got, want)
		}
	}
	last := h.lastAuditID()
	res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
	if err != nil || res.Failed != 1 || res.Kept+res.Unconfirmed != 0 || res.Again {
		t.Fatalf("the last unclear try: %+v, %v; want it failed", res, err)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Errorf("audited %v; want nothing", entries)
	}
	var decided bool
	var why string
	if err := h.pool.QueryRow(t.Context(), `SELECT deleting_at IS NOT NULL, cleanup_error FROM expired_client_secret_cleanups WHERE key_id = $1`,
		key).Scan(&decided, &why); err != nil {
		t.Fatal(err)
	}
	if want := "Lookout tried 3 times to delete the client secret, and Entra still lists it. Ask again, or delete it in Entra. " +
		"Graph said: 503 serviceUnavailable: fake: unavailable"; decided || why != want {
		t.Errorf("decision kept %v, saying %q; want it ended, saying %q", decided, why, want)
	}
}

// TestCleanUpExpiredUncertainOnlyOnceKept: a cleanup is uncertain on the
// app registration's page only once a job has kept its decision, not while
// a job is only working on it, decided or not.
func TestCleanUpExpiredUncertainOnlyOnceKept(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	key := o.addExpired(obj, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	uncertain := func() bool {
		t.Helper()
		c, ok := o.cleanupsOf(o.build.Id)[key]
		if !ok {
			t.Fatal("the cleanup isn't on the page")
		}
		return c.CleanupUncertain
	}
	if uncertain() {
		t.Error("queued, it's uncertain")
	}
	h.expiredDecision(key)
	if uncertain() {
		t.Error("decided, and never failed, it's uncertain")
	}
	h.exec(`UPDATE expired_client_secret_cleanups SET failed_at = deleting_at - interval '1 minute', cleanup_error = 'an earlier try' WHERE key_id = $1`, key)
	if uncertain() {
		t.Error("decided after an earlier failure, it's uncertain")
	}
	h.graph.FailApplicationReads(o.contoso, obj, true)
	defer h.graph.FailApplicationReads(o.contoso, obj, false)
	if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
		t.Fatalf("with Entra unreadable: %+v, %v", res, err)
	}
	if !uncertain() {
		t.Error("kept by a job, it isn't uncertain")
	}
}

// TestCleanUpExpiredGivesUpNamingEachCall: a cleanup that gives up after
// its recoveries, with a removePassword's 400 kept from earlier, quotes the
// 400 as that call's, and what Graph said to the read, if it answered, as
// the read's, never a quote after a failure that didn't reach Graph.
func TestCleanUpExpiredGivesUpNamingEachCall(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId
	const earlier = "Earlier, when Lookout tried to delete it, Graph said: 400 Request_BadRequest: fake: No password credential found with keyId."
	var version int
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&version); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		fail, restore func()
		// The error starts with prefix, and ends with suffix.
		prefix, suffix string
	}{
		{"a timeout", func() {
			h.graph.RefuseApplicationReads(o.contoso, obj, &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("fake: i/o timeout")})
		}, func() { h.graph.RefuseApplicationReads(o.contoso, obj, nil) },
			"Lookout couldn't tell whether this was deleted: Microsoft Graph didn't answer when Lookout read the app registration. ", earlier},
		{"a failed token request", func() {
			h.graph.RefuseApplicationReads(o.contoso, obj, &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, TokenRequest: true})
		}, func() { h.graph.RefuseApplicationReads(o.contoso, obj, nil) },
			"Lookout couldn't tell whether this was deleted: Lookout couldn't get a token for the Entra connection, to read the app registration. ", earlier},
		{"a master key that's missing", func() {
			h.exec(`UPDATE entra_tenants SET client_secret_key_version = 7 WHERE tenant_id = $1`, o.contoso)
		}, func() {
			h.exec(`UPDATE entra_tenants SET client_secret_key_version = $2 WHERE tenant_id = $1`, o.contoso, version)
		},
			"Lookout couldn't tell whether this was deleted: Lookout couldn't open the Entra connection's client secret with its master key", " in use. " + earlier},
		{"a 503", func() { h.graph.FailApplicationReads(o.contoso, obj, true) }, func() { h.graph.FailApplicationReads(o.contoso, obj, false) },
			"Lookout couldn't tell whether this was deleted: Microsoft Graph failed when Lookout read the app registration. ",
			earlier + " When Lookout read the app registration, Graph said: 503 serviceUnavailable: fake: reading the app registration failed"},
	} {
		// A 400 with Entra still listing it, kept; then the last recovery.
		key := o.addExpired(obj, "old "+tc.name, 24*time.Hour)
		h.sync(o.contoso)
		wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
		h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: No password credential found with keyId."})
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || res.Kept != 1 {
			t.Fatalf("%s: the 400: %+v, %v", tc.name, res, err)
		}
		h.exec(`UPDATE expired_client_secret_cleanups SET recoveries = $2 WHERE key_id = $1`, key, bindings.ExpiredMaxRecoveries-1)
		tc.fail()
		last := h.lastAuditID()
		res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id)
		tc.restore()
		if err != nil || res.Unconfirmed != 1 {
			t.Fatalf("%s: the last recovery: %+v, %v", tc.name, res, err)
		}
		got := h.expiredGivenUp(last, key)
		if !strings.HasPrefix(got, tc.prefix) || !strings.HasSuffix(got, tc.suffix) {
			t.Errorf("%s: its error is %q; want it to start %q and end %q", tc.name, got, tc.prefix, tc.suffix)
		}
		if n := strings.Count(got, "Graph said:"); n != strings.Count(got, ", Graph said:") {
			t.Errorf("%s: its error has a quote that names no call: %q", tc.name, got)
		}
	}
}

// TestCleanUpExpiredStopsWhatMayBeDone covers a decision whose earlier
// removePassword may already have deleted the client secret, its answer
// unconfirmed, ended now by a check that fails or by Graph refusing, with
// a stale read still listing it: Lookout can't say it left it, so it ends
// unconfirmed, audited as the person who asked, saying it stopped.
//   - A lost answer, a 400, then the asker no longer a Team owner;
//   - a 400, then Graph refusing;
//   - a lost answer, with no 400, then the client secret exempt;
//   - a decision a job left, kept after a read that failed, then the asker
//     no longer a Team owner;
//   - a decision a job left, then each other check that can fail: the
//     write mode, consent withdrawn as Graph refuses, the app registration
//     deleted in Entra, or a connection's, or no longer claimed.
//
// Each says why, never blaming Graph for a check it wasn't asked.
func TestCleanUpExpiredStopsWhatMayBeDone(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	obj := o.build.ObjectId
	const earlier = "Earlier, when Lookout tried to delete it, Graph said: 400 Request_BadRequest: fake: No password credential found with keyId."
	role := func(r api.TeamRole) {
		t.Helper()
		wantStatus(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/members/"+o.dana.accountID.String()+"/role",
			api.SetTeamMemberRoleRequest{Role: r}), http.StatusOK)
	}
	job := func(what string, want func(bindings.ExpiredCleanupResult) bool) {
		t.Helper()
		if res, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil || !want(res) {
			t.Fatalf("%s: %+v, %v", what, res, err)
		}
	}
	kept := func(r bindings.ExpiredCleanupResult) bool { return r.Kept == 1 }
	stopped := func(r bindings.ExpiredCleanupResult) bool { return r.Unconfirmed == 1 && r.Failed == 0 }
	actor := func(last int64, who uuid.UUID) {
		t.Helper()
		if entries := h.auditEntriesAfter(last); len(entries) != 1 || !sameID(entries[0].actor, &who) {
			t.Errorf("audited %v; want one entry, as the person who asked", entries)
		}
	}

	// Dana asks; job 1 deletes it, its answer lost, and every read after
	// is stale; job 2 gets a 400; then Dana is a Team member.
	role(api.TeamRoleOwner)
	demoted := o.addExpired(obj, "demoted", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.dana, o.build.Id, demoted), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 4) }
	job("job 1, its answer lost", kept)
	h.hooks.beforeRemovePassword = nil
	job("job 2, a 400", kept)
	if got, want := h.expiredCounts(demoted), (expiredCounts{unclear: 2, badRequest: true}); got != want {
		t.Fatalf("after job 2: %+v, want %+v", got, want)
	}
	role(api.TeamRoleMember)
	last := h.lastAuditID()
	job("job 3, Dana a Team member", stopped)
	if slices.Contains(o.inEntra(obj), demoted) {
		t.Error("it's still in Entra")
	}
	actor(last, o.dana.accountID)
	if got, want := h.expiredGivenUp(last, demoted), "The person who asked is no longer a Team owner of the Team that claims it, "+
		"or an Organization admin, so Lookout stopped. It may already have deleted it. "+earlier; got != want {
		t.Errorf("its error is %q, want %q", got, want)
	}

	// A 400 with Entra listing it, then Graph refusing.
	refused := o.addExpired(obj, "refused", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, refused), http.StatusAccepted)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: No password credential found with keyId."})
	job("a 400", kept)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: denied"})
	last = h.lastAuditID()
	job("then a 403", stopped)
	actor(last, o.blake.accountID)
	if got, want := h.expiredGivenUp(last, refused), "Microsoft Graph refused to delete the client secret, so Lookout stopped. "+
		"It may already have deleted it. "+earlier+" The last time Lookout tried to delete it, Graph said: 403 Authorization_RequestDenied: fake: denied"; got != want {
		t.Errorf("its error is %q, want %q", got, want)
	}

	// A lost answer, no 400, then exempt, with the read still stale.
	exempt := o.addExpired(obj, "exempt", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, exempt), http.StatusAccepted)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	h.hooks.beforeRemovePassword = func(uuid.UUID) { h.graph.StaleApplicationReads(o.contoso, obj, 2) }
	job("its answer lost", kept)
	h.hooks.beforeRemovePassword = nil
	h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
		VALUES ($1, $2, $3, $4, 'The vendor rotates it.')`, o.orgID, o.build.Id, exempt, o.payments.Id)
	last = h.lastAuditID()
	job("then exempt", stopped)
	if got, want := h.expiredGivenUp(last, exempt), "It's exempt now, so Lookout stopped. It may already have deleted it."; got != want {
		t.Errorf("its error is %q, want %q", got, want)
	}

	// A decision a job left on appID, then change; the next job stops.
	const may = ", so Lookout stopped. It may already have deleted it."
	left := func(appID, objectID uuid.UUID, b *browser, name string) uuid.UUID {
		t.Helper()
		key := o.addExpired(objectID, name, 24*time.Hour)
		h.sync(o.contoso)
		wantStatus(t, h.cleanUpExpired(b, appID, key), http.StatusAccepted)
		h.expiredDecision(key)
		return key
	}
	stops := func(name string, appID, key uuid.UUID, want string) {
		t.Helper()
		removed, last := h.graph.PasswordsRemoved(o.contoso), h.lastAuditID()
		if res, err := h.rotator.CleanUpExpired(t.Context(), appID); err != nil || res.Unconfirmed != 1 || res.Failed != 0 {
			t.Fatalf("%s: %+v, %v; want it unconfirmed", name, res, err)
		}
		if got := h.expiredGivenUp(last, key); got != want {
			t.Errorf("%s: its error is %q, want %q", name, got, want)
		}
		if h.graph.PasswordsRemoved(o.contoso) != removed {
			t.Errorf("%s: Graph deleted a client secret", name)
		}
	}

	role(api.TeamRoleOwner)
	recovered := left(o.build.Id, obj, o.dana, "recovered")
	h.graph.FailApplicationReads(o.contoso, obj, true)
	job("Entra unreadable", kept)
	h.graph.FailApplicationReads(o.contoso, obj, false)
	if got, want := h.expiredCounts(recovered), (expiredCounts{recoveries: 1}); got != want {
		t.Fatalf("after a failed read: %+v, want %+v", got, want)
	}
	role(api.TeamRoleMember)
	stops("demoted after a recovery", o.build.Id, recovered,
		"The person who asked is no longer a Team owner of the Team that claims it, or an Organization admin"+may)

	readOnly := left(o.build.Id, obj, o.blake, "read-only")
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
	stops("Read-only", o.build.Id, readOnly, "The Entra connection's write mode no longer lets Lookout delete client secrets in this app registration"+may)
	h.exec(`UPDATE entra_tenants SET write_mode = 'tenant_wide' WHERE tenant_id = $1`, o.contoso)

	consent := left(o.build.Id, obj, o.blake, "consent")
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.ConnectionError{Problem: azure.ProblemConsentMissing,
		Err: &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges."}})
	stops("consent withdrawn", o.build.Id, consent, "Microsoft Graph refused to delete the client secret: the Entra connection may not write to this app registration"+
		may+" Graph said: 403 Authorization_RequestDenied: fake: Insufficient privileges.")

	deleted := left(o.build.Id, obj, o.blake, "deleted")
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.build.Id)
	stops("deleted in Entra", o.build.Id, deleted, "Lookout's last sync found the app registration deleted in Entra"+may)
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = NULL WHERE id = $1`, o.build.Id)

	connection := left(o.hr.Id, o.hr.ObjectId, o.blake, "connection")
	h.exec(`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version)
		SELECT organization_id, 'Writer', gen_random_uuid(), app_id, '\x00', 1 FROM app_registrations WHERE id = $1`, o.hr.Id)
	stops("a connection's", o.hr.Id, connection, "It's now the app registration of an Entra connection, the Mail connection or a Key Vault connection"+may)

	unclaimed := left(o.build.Id, obj, o.blake, "unclaimed")
	h.exec(`DELETE FROM claims WHERE app_registration_id = $1`, o.build.Id)
	stops("unclaimed", o.build.Id, unclaimed, "No Team claims the app registration any more"+may)
	// No Team claims it now: the entry names the one that did when asked.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleanup_unconfirmed'
		AND details->>'keyId' = $1 AND team_id = $2`, unclaimed.String(), o.payments.Id); n != 1 {
		t.Error("giving up on one no Team claims doesn't name the Team that asked")
	}
}

// TestCleanUpExpiredBadRequestNeedsADecision: what Graph said to a 400 is
// only ever kept with a decision, as only a decision's removePassword gets
// one, and the database refuses it otherwise.
func TestCleanUpExpiredBadRequestNeedsADecision(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	_, err := h.pool.Exec(t.Context(), `UPDATE expired_client_secret_cleanups SET bad_request_said = 'Graph said: 400' WHERE key_id = $1`, key)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("keeping a 400 without a decision: %v; want a check violation (23514)", err)
	}
	h.expiredDecision(key)
	if _, err := h.pool.Exec(t.Context(), `UPDATE expired_client_secret_cleanups SET bad_request_said = 'Graph said: 400' WHERE key_id = $1`, key); err != nil {
		t.Fatalf("keeping a 400 with a decision: %v", err)
	}
}
