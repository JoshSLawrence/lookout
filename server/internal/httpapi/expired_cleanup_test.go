package httpapi_test

// Cleaning up Expired client secrets (#400, slice 1 of
// docs/design/proposals/bulk-actions.md): a Team owner of the claiming Team,
// or an Organization admin, has Lookout delete an app registration's
// unmanaged client secrets that have expired, and nothing else. It's
// synchronous (§10.9): the request checks, reads Entra, deletes and audits,
// and answers with what came of each.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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

// expiredCleanedUp asks, as b, for keys to be cleaned up, and returns what came of
// them, failing unless the request succeeded.
func (h *harness) expiredCleanedUp(b *browser, appID uuid.UUID, keys ...uuid.UUID) api.ExpiredCleanupResult {
	h.t.Helper()
	res := h.cleanUpExpired(b, appID, keys...)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.ExpiredCleanupResult](h.t, res)
}

// addExpired adds to an app registration in Contoso a client secret that
// expired ago, and returns its key ID. The mirror has it after a sync.
func (o *bindingsOrg) addExpired(objectID uuid.UUID, name string, ago time.Duration) uuid.UUID {
	o.h.t.Helper()
	return o.h.graph.AddClientSecret(o.contoso, objectID, azure.FakeCredential{DisplayName: name, Lifetime: -ago}).KeyID
}

// cleanedUpEntries counts the audit entries of keyID's cleanup.
func (h *harness) cleanedUpEntries(keyID uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1`, keyID.String())
}

// TestCleanUpExpiredQualifies covers which client secrets Clean up expired
// deletes (§10.2, D15-D17): an unmanaged one that has expired, even
// yesterday, and never a Rotation binding's current, superseded or pending
// one, an orphaned or exempt one, one with an unresolved attempt's name,
// one with no expiry, one that hasn't expired, or one that expired less than
// 5 minutes ago. Nor any on a connection's app registration, or one deleted
// in Entra. It answers once they're deleted.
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
	got := h.expiredCleanedUp(o.blake, o.build.Id, all...)
	if !slices.Equal(got.Deleted, []uuid.UUID{keys["old"], keys["yesterday"]}) || len(got.Failed) != 0 {
		t.Errorf("deleted %v, failed %v; want the two expired ones, old %s and yesterday's %s", got.Deleted, got.Failed, keys["old"], keys["yesterday"])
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
	if !strings.HasPrefix(got.Message, "Deleted 2 expired client secrets from Entra. Of the others, 3 are managed by Rotation bindings") {
		t.Errorf("says %q", got.Message)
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
	// Gone from the mirror at once.
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = ANY ($1)`, []uuid.UUID{keys["old"], keys["yesterday"]}); n != 0 {
		t.Errorf("the mirror still has %d of them", n)
	}
	// The binding is as it was.
	if got := o.binding(o.build.Id, b.Id); got.CurrentClientSecret.KeyId != current || len(got.SupersededClientSecrets) != 1 {
		t.Errorf("the binding after the cleanup: %+v", got)
	}

	// Asking for only those that don't qualify refuses, saying why, and
	// calls no one.
	removed = h.graph.PasswordsRemoved(o.contoso)
	res := h.cleanUpExpired(o.blake, o.build.Id, keys["exempt"])
	wantError(t, res, http.StatusConflict, "nothing_to_clean_up")
	if got, want := decode[api.Error](t, res).Message, "This client secret can't be cleaned up. It's exempt, so it stays. Remove the exemption, then ask again."; got != want {
		t.Errorf("refused, saying %q; want %q", got, want)
	}
	// Asking again for those it deleted: the mirror no longer has them.
	wantError(t, h.cleanUpExpired(o.blake, o.build.Id, keys["old"], keys["yesterday"]), http.StatusConflict, "nothing_to_clean_up")
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a refused request called removePassword")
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
}

// TestCleanUpExpiredWhoMay covers who may (D18): Team owners of the
// claiming Team and Organization admins, on a claimed app registration only.
// Another Team's owner and a Team member are refused, and on an unclaimed
// app registration so is an Organization admin, told to claim it first.
// None of those calls Entra.
func TestCleanUpExpiredWhoMay(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	a := o.addExpired(o.build.ObjectId, "a", 24*time.Hour)
	b := o.addExpired(o.build.ObjectId, "b", 24*time.Hour)
	unclaimed := o.addExpired(o.export.ObjectId, "export-old", 24*time.Hour)
	h.sync(o.contoso)
	removed := h.graph.PasswordsRemoved(o.contoso)

	wantError(t, h.cleanUpExpired(o.dana, o.build.Id, a), http.StatusForbidden, "forbidden")
	o.addDana()
	wantError(t, h.cleanUpExpired(o.dana, o.build.Id, a), http.StatusForbidden, "forbidden")
	res := h.cleanUpExpired(o.avery, o.export.Id, unclaimed)
	wantError(t, res, http.StatusConflict, "not_claimed")
	if !strings.Contains(string(res.Body), "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first.") {
		t.Errorf("not claimed says %s", res.Body)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Fatal("a refused request called removePassword")
	}

	if got := h.expiredCleanedUp(o.blake, o.build.Id, a); !slices.Equal(got.Deleted, []uuid.UUID{a}) || got.Message != "Deleted a from Entra." {
		t.Errorf("as a Team owner: %+v", got)
	}
	if got := h.expiredCleanedUp(o.avery, o.build.Id, b); !slices.Equal(got.Deleted, []uuid.UUID{b}) {
		t.Errorf("as an Organization admin: %+v", got)
	}
}

// TestCleanUpExpiredWriteModes covers the Entra tenant's write modes (D19):
// Lookout deletes where it may create a client secret, Tenant-wide or
// Owned-only as one of the app registration's Entra owners, and is refused
// in Read-only, or Owned-only without ownership.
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
		ok    bool
	}{
		{"Read-only", azure.WriteModeReadOnly, false, false},
		{"Owned-only, not an Entra owner", azure.WriteModeOwnedOnly, false, false},
		{"Owned-only, an Entra owner", azure.WriteModeOwnedOnly, true, true},
		{"Tenant-wide", azure.WriteModeTenantWide, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := o.addExpired(o.build.ObjectId, "old "+tc.name, 24*time.Hour)
			if tc.owner {
				owners(sp)
			} else {
				owners()
			}
			setMode(tc.mode)
			if !tc.ok {
				wantError(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusConflict, "no_write_access")
				if !slices.Contains(o.inEntra(o.build.ObjectId), key) {
					t.Error("a refused request deleted it")
				}
				return
			}
			if got := h.expiredCleanedUp(o.blake, o.build.Id, key); len(got.Deleted) != 1 {
				t.Fatalf("the cleanup: %+v", got)
			}
			if slices.Contains(o.inEntra(o.build.ObjectId), key) {
				t.Error("still in Entra")
			}
		})
	}
}

// TestCleanUpExpiredReadsEntraLive covers the live read before deleting
// (§10.4): a client secret the mirror has that Entra no longer lists counts
// as deleted, already gone, audited, without calling removePassword, as
// after a Clean up whose audit entry was lost; one whose expiry Entra has
// later than the mirror, or less than 5 minutes ago, is left, saying why.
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

	// Since the mirror was read: one deleted outside Lookout, unseen by
	// any sync; one Entra says expires next week; one Entra says expired a
	// minute ago.
	h.graph.RemoveClientSecretUnreported(o.contoso, obj, gone)
	nextWeek, aMinuteAgo := time.Now().Add(7*24*time.Hour), time.Now().Add(-time.Minute)
	h.graph.SetClientSecretEnd(o.contoso, obj, later, &nextWeek)
	h.graph.SetClientSecretEnd(o.contoso, obj, recent, &aMinuteAgo)
	removed := h.graph.PasswordsRemoved(o.contoso)
	last := h.lastAuditID()
	got := h.expiredCleanedUp(o.blake, o.build.Id, gone, later, recent, stays)
	if !slices.Equal(got.Deleted, []uuid.UUID{gone, stays}) || len(got.Failed) != 0 {
		t.Fatalf("the cleanup: %+v", got)
	}
	reasons := map[uuid.UUID]api.ExpiredCleanupSkippedReason{}
	for _, s := range got.Skipped {
		reasons[s.KeyId] = s.Reason
	}
	if reasons[later] != api.ExpiredCleanupSkippedReasonNotExpired || reasons[recent] != api.ExpiredCleanupSkippedReasonExpiredRecently {
		t.Errorf("left %v", got.Skipped)
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 1 {
		t.Errorf("%d removePassword calls, want only the one Entra listed as expired", n)
	}
	left := o.inEntra(obj)
	if !slices.Contains(left, later) || !slices.Contains(left, recent) || slices.Contains(left, stays) {
		t.Errorf("in Entra after the cleanup: %v", left)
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
	// The mirror's expiry of those left is the sync's to correct.
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = ANY ($1)`, []uuid.UUID{later, recent}); n != 2 {
		t.Error("the mirror lost one Lookout left")
	}
}

// TestCleanUpExpiredGraphFailures covers Graph throttling, which its client
// retries; a delete that fails partway, which leaves the rest done and
// audited and says why the other failed, which asking again does; a delete
// whose answer was lost, which a read confirms; Entra unreadable, which
// deletes nothing and answers 502; and the app registration gone from
// Entra, unseen by any sync, which answers 409.
func TestCleanUpExpiredGraphFailures(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	obj := o.build.ObjectId

	// Throttled, and retried by the Graph client.
	throttled := o.addExpired(obj, "throttled", 24*time.Hour)
	h.sync(o.contoso)
	h.graph.ThrottleNext(o.contoso, 2)
	if got := h.expiredCleanedUp(o.blake, o.build.Id, throttled); len(got.Deleted) != 1 {
		t.Fatalf("throttled: %+v", got)
	}

	// Partly done: one of three fails, Entra still lists it, and the
	// answer says so.
	var three []uuid.UUID
	for _, name := range []string{"one", "two", "three"} {
		three = append(three, o.addExpired(obj, name, 24*time.Hour))
	}
	h.sync(o.contoso)
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	last := h.lastAuditID()
	got := h.expiredCleanedUp(o.blake, o.build.Id, three...)
	if len(got.Deleted) != 2 || len(got.Failed) != 1 || !slices.Contains(o.inEntra(obj), got.Failed[0].KeyId) {
		t.Fatalf("partly done: %+v", got)
	}
	if want := "Microsoft Graph didn't delete the client secret. Ask again in a few minutes."; !strings.HasPrefix(got.Failed[0].Message, want) {
		t.Errorf("the failure says %q, want %q", got.Failed[0].Message, want)
	}
	if want := "Deleted 2 expired client secrets from Entra. Microsoft Graph didn't delete the client secret."; !strings.HasPrefix(got.Message, want) {
		t.Errorf("says %q, want it to start %q", got.Message, want)
	}
	if n := len(h.auditEntriesAfter(last)); n != 2 {
		t.Errorf("%d audit entries, want one for each deleted", n)
	}
	if again := h.expiredCleanedUp(o.blake, o.build.Id, got.Failed[0].KeyId); len(again.Deleted) != 1 {
		t.Errorf("asking again: %+v", again)
	}

	// The answer lost after Graph deleted it: the read after says it's
	// gone, so it's deleted, and audited as answerLost.
	lost := o.addExpired(obj, "lost", 24*time.Hour)
	h.sync(o.contoso)
	h.graph.LoseNextRemovePasswordAnswers(o.contoso, 1)
	if got := h.expiredCleanedUp(o.blake, o.build.Id, lost); !slices.Equal(got.Deleted, []uuid.UUID{lost}) {
		t.Errorf("a lost answer: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND details->>'answerLost' = 'true' AND details->>'alreadyGone' = 'false'`, lost.String()); n != 1 {
		t.Error("a lost answer isn't audited as answerLost")
	}

	// Entra unreadable: nothing deleted, and 502, saying what to do.
	failing := o.addExpired(obj, "failing", 24*time.Hour)
	h.sync(o.contoso)
	h.graph.FailApplicationReads(o.contoso, obj, true)
	removed := h.graph.PasswordsRemoved(o.contoso)
	res := h.cleanUpExpired(o.blake, o.build.Id, failing)
	wantError(t, res, http.StatusBadGateway, "graph_failed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "so Lookout deleted nothing.") {
		t.Errorf("Entra unreadable says %q", msg)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed || !slices.Contains(o.inEntra(obj), failing) {
		t.Error("it deleted with Entra unreadable")
	}
	h.graph.FailApplicationReads(o.contoso, obj, false)

	// Gone from Entra since the last sync.
	h.graph.RemoveApplication(o.contoso, obj)
	res = h.cleanUpExpired(o.blake, o.build.Id, failing)
	wantError(t, res, http.StatusConflict, "deleted_in_entra")
	if msg := decode[api.Error](t, res).Message; msg != bindings.ExpiredGoneMessage {
		t.Errorf("gone from Entra says %q", msg)
	}
}

// TestCleanUpExpiredGraphRefusals: Graph refusing removePassword outright,
// a 403 or a 4xx such as a 422, fails, saying Lookout left it; a 503 fails,
// saying to ask again. A 400, which we assume, undocumented, Graph answers
// for a key ID it doesn't know, fails too while Entra lists it, and counts
// as already gone once it doesn't.
func TestCleanUpExpiredGraphRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	for _, tc := range []struct {
		err  error
		says string
	}{
		{&azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "fake: Insufficient privileges."}, "so Lookout left it."},
		{&azure.GraphError{Status: 422, Code: "Request_UnprocessableEntity", Message: "fake: no."}, "so Lookout left it."},
		{&azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: Invalid keyId."}, "so Lookout left it."},
		{&azure.GraphError{Status: 503, Code: "serviceUnavailable", Message: "fake: try later"}, "Ask again in a few minutes."},
	} {
		key := o.addExpired(o.build.ObjectId, "refused", 24*time.Hour)
		h.sync(o.contoso)
		h.graph.RefuseNextRemovePasswords(o.contoso, 1, tc.err)
		got := h.expiredCleanedUp(o.blake, o.build.Id, key)
		if len(got.Failed) != 1 || !strings.Contains(got.Failed[0].Message, tc.says) || !strings.Contains(got.Failed[0].Message, "fake: ") {
			t.Errorf("%v: %+v, want it failed, saying %q and what Graph said", tc.err, got, tc.says)
		}
		if h.cleanedUpEntries(key) != 0 {
			t.Errorf("%v: audited", tc.err)
		}
		h.graph.RemoveClientSecret(o.contoso, o.build.ObjectId, key)
		h.sync(o.contoso)
	}

	// Refused, though something else deleted it meanwhile: gone, already.
	key := o.addExpired(o.build.ObjectId, "raced", 24*time.Hour)
	h.sync(o.contoso)
	h.hooks.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
		h.graph.RemoveClientSecretUnreported(o.contoso, o.build.ObjectId, key)
		return &azure.GraphError{Status: 400, Code: "Request_BadRequest", Message: "fake: Invalid keyId."}
	}
	t.Cleanup(func() { h.hooks.removePassword = nil })
	if got := h.expiredCleanedUp(o.blake, o.build.Id, key); !slices.Equal(got.Deleted, []uuid.UUID{key}) {
		t.Errorf("a 400 for one gone meanwhile: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND details->>'alreadyGone' = 'true'`, key.String()); n != 1 {
		t.Error("a 400 for one gone meanwhile isn't audited as already gone")
	}
}

// TestCleanUpExpiredRunsOutOfTime: Clean up gives Entra a bounded time, so
// it answers within the API's write timeout. A delete under way when the
// time is up finishes, and one it had no time for fails, saying to ask
// again; those deleted stay deleted, and audited.
func TestCleanUpExpiredRunsOutOfTime(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	first := o.addExpired(o.build.ObjectId, "first", 48*time.Hour)
	second := o.addExpired(o.build.ObjectId, "second", 24*time.Hour)
	h.sync(o.contoso)
	h.bindings.ExpiredTimeout = 200 * time.Millisecond
	// The first delete takes longer than the whole budget.
	h.hooks.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
		err := remove(context.WithoutCancel(ctx))
		<-ctx.Done()
		return err
	}
	t.Cleanup(func() { h.hooks.removePassword = nil })
	got := h.expiredCleanedUp(o.blake, o.build.Id, first, second)
	if len(got.Deleted) != 1 || len(got.Failed) != 1 || got.Failed[0].Message != "Lookout ran out of time before it could delete it. Ask again." {
		t.Fatalf("out of time: %+v", got)
	}
	if h.cleanedUpEntries(got.Deleted[0]) != 1 || !slices.Contains(o.inEntra(o.build.ObjectId), got.Failed[0].KeyId) {
		t.Error("out of time, it lost track of what it did")
	}
}

// TestCleanUpExpiredAuditsEachAsThePerson covers what's recorded (§10.4,
// §8.8, D22): one audit entry for each client secret deleted, with the
// person who asked as actor, in the role they asked in, naming the app
// registration, its Entra tenant and Team, and the client secret; no email;
// and a count in the next Team digest's "Since the last digest". A refused
// request records nothing.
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
	wantError(t, h.cleanUpExpired(o.dana, o.build.Id, byAvery), http.StatusForbidden, "forbidden")
	if entries := h.auditEntriesAfter(last); len(entries) != 0 {
		t.Errorf("a refused request audited %v", entries)
	}
	h.expiredCleanedUp(o.blake, o.build.Id, byBlake...)
	h.expiredCleanedUp(o.avery, o.build.Id, byAvery)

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

// TestCleanUpExpiredLosesNoDeletionItCanSee covers the trade-off of a
// synchronous cleanup (§10.9): recording what it deleted failing after
// Graph deleted it fails the request, and the client secret is gone from Entra
// unaudited; the mirror still has it, so asking again finds it gone and
// audits it then, as already gone.
func TestCleanUpExpiredLosesNoDeletionItCanSee(t *testing.T) {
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
	owner(`CREATE FUNCTION fail_expired_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = 'client_secret.cleaned_up' THEN
				RAISE EXCEPTION 'fake: the audit entry failed';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_expired_audit BEFORE INSERT ON audit_entries
			FOR EACH ROW EXECUTE FUNCTION fail_expired_audit();`)
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	// The API answers 500, which the spec leaves out: called directly.
	if _, err := h.bindings.CleanUpExpired(t.Context(), membershipOf(t, h, o.blake), o.build.Id, []uuid.UUID{key}); err == nil ||
		!strings.Contains(err.Error(), "fake: the audit entry failed") {
		t.Fatalf("recording failing: %v", err)
	}
	if slices.Contains(o.inEntra(o.build.ObjectId), key) {
		t.Fatal("Graph didn't delete it")
	}
	if h.cleanedUpEntries(key) != 0 {
		t.Fatal("audited, though recording failed")
	}

	owner(`DROP TRIGGER fail_expired_audit ON audit_entries; DROP FUNCTION fail_expired_audit();`)
	removed := h.graph.PasswordsRemoved(o.contoso)
	if got := h.expiredCleanedUp(o.blake, o.build.Id, key); !slices.Equal(got.Deleted, []uuid.UUID{key}) {
		t.Fatalf("asking again: %+v", got)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("asking again called removePassword")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND details->>'alreadyGone' = 'true' AND actor_account_id = $2`, key.String(), o.blake.accountID); n != 1 {
		t.Error("asking again didn't audit it, already gone, as Blake")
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
	if got := h.expiredCleanedUp(o.blake, o.build.Id, old); !slices.Equal(got.Deleted, []uuid.UUID{old}) {
		t.Errorf("deleted %v", got.Deleted)
	}
	if slices.Contains(o.inEntra(o.build.ObjectId), old) {
		t.Error("the deleted binding's old client secret is still in Entra")
	}
}

// TestCleanUpExpiredChecksAsItRuns covers the checks a Clean up makes as it
// runs, of what may have changed since the page was read (§10.4 steps 1
// and 4): each change leaves the client secret in Entra, says why, and
// calls no one.
func TestCleanUpExpiredChecksAsItRuns(t *testing.T) {
	// Each case makes its own harness.
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(o *bindingsOrg, key uuid.UUID)
		code   string
		says   string
	}{
		{"exempt", func(o *bindingsOrg, key uuid.UUID) {
			o.h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
				VALUES ($1, $2, $3, $4, 'The vendor rotates it.')`, o.orgID, o.build.Id, key, o.payments.Id)
		}, "nothing_to_clean_up", bindings.SkipExempt.Message()},
		{"its app registration exempt", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, team_id, reason)
				VALUES ($1, $2, $3, 'The vendor rotates them.')`, o.orgID, o.build.Id, o.payments.Id)
		}, "nothing_to_clean_up", bindings.SkipExempt.Message()},
		{"adopted into a Rotation binding", func(o *bindingsOrg, key uuid.UUID) {
			res := o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(o.h.t, res, http.StatusCreated)
			o.h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, superseded_at)
				VALUES ($1, $2, $3, 'superseded', now())`, decode[api.RotationBinding](o.h.t, res).Id, o.build.Id, key)
		}, "nothing_to_clean_up", bindings.SkipManaged.Message()},
		{"orphaned", func(o *bindingsOrg, key uuid.UUID) {
			o.h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
				o.build.Id, o.orgID, key)
		}, "nothing_to_clean_up", bindings.SkipOrphaned.Message()},
		{"named as an unresolved attempt", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.recordAttempt(o.build.Id, "old", time.Now().Add(-24*time.Hour), time.Now().Add(-25*time.Hour))
		}, "nothing_to_clean_up", bindings.SkipAttempted.Message()},
		{"released", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`DELETE FROM claims WHERE app_registration_id = $1`, o.build.Id)
		}, "not_claimed", "Claim it first."},
		{"deleted in Entra", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.build.Id)
		}, "deleted_in_entra", bindings.ExpiredDeletedInEntraMessage},
		{"a connection's", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version)
				SELECT organization_id, 'Writer', gen_random_uuid(), app_id, '\x00', 1 FROM app_registrations WHERE id = $1`, o.build.Id)
		}, "connection_app_registration", bindings.ExpiredConnectionAppMessage},
		{"Read-only", func(o *bindingsOrg, _ uuid.UUID) {
			o.h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
		}, "no_write_access", "so Lookout can't delete client secrets in it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
			h.sync(o.contoso)
			tc.change(o, key)
			removed := h.graph.PasswordsRemoved(o.contoso)
			res := h.cleanUpExpired(o.blake, o.build.Id, key)
			wantError(t, res, http.StatusConflict, tc.code)
			if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) {
				t.Errorf("says %q, want %q", msg, tc.says)
			}
			if h.graph.PasswordsRemoved(o.contoso) != removed || !slices.Contains(o.inEntra(o.build.ObjectId), key) {
				t.Error("it deleted the client secret")
			}
		})
	}
}

// TestChangesDontWaitForACleanup covers what the synchronous design gives
// up (§10.9): nothing is held while Lookout calls Entra, so a change made
// then, such as exempting the client secret, adopting it into a Rotation
// binding or deleting the Team, goes ahead at once, and the delete Lookout
// already sent goes ahead too, audited. Entra's own date says the client
// secret had expired, so nothing that worked stops working.
func TestChangesDontWaitForACleanup(t *testing.T) {
	// Each case makes its own harness.
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(o *bindingsOrg) *response
	}{
		{"exempting it", func(o *bindingsOrg) *response {
			app := o.detail(o.build.Id).AppRegistration
			return o.h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/client-secrets/"+secretID(o.h.t, app, "old").String()+"/exemption",
				api.SetExemptionRequest{Reason: "The vendor rotates it.", ExpiryWarnings: true})
		}},
		{"exempting its app registration", func(o *bindingsOrg) *response {
			return o.h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/exemption",
				api.SetExemptionRequest{Reason: "The vendor rotates them.", ExpiryWarnings: true})
		}},
		{"creating a binding from it", func(o *bindingsOrg) *response {
			return o.createBinding(o.blake, o.detail(o.build.Id).AppRegistration, "old", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
		}},
		{"releasing its app registration", func(o *bindingsOrg) *response {
			return o.h.release(o.blake, o.build.Id)
		}},
		{"deleting the claiming Team", func(o *bindingsOrg) *response {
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
			var changed *response
			h.hooks.beforeRemovePassword = func(uuid.UUID) {
				h.hooks.beforeRemovePassword = nil
				changed = tc.change(o)
			}
			t.Cleanup(func() { h.hooks.beforeRemovePassword = nil })
			got := h.expiredCleanedUp(o.blake, o.build.Id, key)
			if changed == nil || changed.StatusCode >= 300 {
				t.Fatalf("the change while Lookout called Entra: %v", changed)
			}
			if !slices.Equal(got.Deleted, []uuid.UUID{key}) || slices.Contains(o.inEntra(o.build.ObjectId), key) || h.cleanedUpEntries(key) != 1 {
				t.Errorf("the cleanup: %+v", got)
			}
		})
	}
}

// TestCleanUpExpiredSaysHowManyItLeft is the sentence the tab shows: how
// many it deleted, by name for the one asked for, then why the others were
// left.
func TestCleanUpExpiredSaysHowManyItLeft(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	a := o.addExpired(o.build.ObjectId, "a", 24*time.Hour)
	b := o.addExpired(o.build.ObjectId, "b", 24*time.Hour)
	exempt := o.addExpired(o.build.ObjectId, "vendor", 24*time.Hour)
	h.sync(o.contoso)
	h.exec(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason)
		VALUES ($1, $2, $3, $4, 'The vendor rotates it.')`, o.orgID, o.build.Id, exempt, o.payments.Id)
	got := h.expiredCleanedUp(o.blake, o.build.Id, a, b, exempt)
	if want := "Deleted 2 expired client secrets from Entra. The other one is exempt: remove the exemption, then ask again."; got.Message != want {
		t.Errorf("says %q, want %q", got.Message, want)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].KeyId != exempt || got.Skipped[0].Message != bindings.SkipExempt.Message() {
		t.Errorf("left %+v", got.Skipped)
	}
}

// TestOldUnconfirmedEntriesStillRead: nothing writes
// client_secret.cleanup_unconfirmed since Clean up expired became
// synchronous, but entries written before still list, and filter by their
// action, in the Cleanup group.
func TestOldUnconfirmedEntriesStillRead(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	if err := audit.Record(t.Context(), dbqOf(h), audit.Entry{
		Organization: &o.orgID, Actor: audit.Account(o.blake.accountID, audit.RoleTeamOwner), Action: audit.ExpiredCleanupUnconfirmed,
		TargetType: audit.TargetAppRegistration, TargetID: o.build.Id.String(),
		Details: map[string]any{"appRegistrationId": o.build.Id.String(), "appRegistration": o.build.DisplayName, "keyId": uuid.NewString(),
			"error": "Lookout couldn't tell whether this was deleted."},
		Related: audit.ForAppRegistration(o.build.Id, o.contoso, &o.payments.Id),
	}); err != nil {
		t.Fatal(err)
	}
	page := decode[api.AuditPage](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?action="+string(audit.ExpiredCleanupUnconfirmed)))
	if len(page.Entries) != 1 || page.Entries[0].Action != string(audit.ExpiredCleanupUnconfirmed) {
		t.Errorf("listing old unconfirmed entries: %+v", page.Entries)
	}
	actions := decode[api.AuditActions](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/audit/actions"))
	if !slices.ContainsFunc(actions.Groups, func(g api.AuditActionGroup) bool {
		return g.Group == string(audit.GroupCleanup) && slices.Contains(g.Actions, string(audit.ExpiredCleanupUnconfirmed))
	}) {
		t.Error("the Cleanup group no longer offers the action to filter by")
	}
}
