package httpapi_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// TestSelfRotationLooksAgainAfterFirstSync: the worker may look at a newly
// registered Entra tenant's connections before the Entra tenant's first
// sync has mirrored their app registrations. That look says self-rotation
// isn't checked yet, not that Lookout can't rotate, and the first sync
// queues another look at once, without waiting for the scheduler, which
// finds them scheduled.
func TestSelfRotationLooksAgainAfterFirstSync(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	ctx := t.Context()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	contoso := contosoSeed.TenantID
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")

	// A Mail connection whose app registration is in Contoso too, so the
	// Entra connection of Contoso rotates it.
	mailApp := h.graph.AddApplication(contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	created, err := h.graph.Tenant(azure.FakeConnection(contoso)).AddPassword(ctx, mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	value := created.Value.Reveal()
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
	}), http.StatusOK)

	entraID := h.entraSelfRotationID(contoso)
	var orgID uuid.UUID
	if err := h.pool.QueryRow(ctx, `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	mailID := h.mailSelfRotationID(orgID)
	mailSelfRotation := func() api.SelfRotation {
		t.Helper()
		res := h.get(avery.Client, "/api/v1/orgs/contoso/mail-connection")
		wantStatus(t, res, http.StatusOK)
		return decode[api.MailConnection](t, res).SelfRotation
	}

	// The looks before the first sync.
	for _, id := range []uuid.UUID{entraID, mailID} {
		if _, err := h.selfRotate(id, false); err != nil {
			t.Fatal(err)
		}
	}
	for name, sr := range map[string]api.SelfRotation{
		"the Entra connection": h.entraTenant(avery, "contoso", contoso).SelfRotation,
		"the Mail connection":  mailSelfRotation(),
	} {
		if sr.Status != api.SelfRotationStatusPending || sr.ExpiryStatus != api.SelfRotationExpiryStatusUnchecked || sr.Problem != nil {
			t.Fatalf("self-rotation of %s before the first sync = %+v, want pending, with no problem", name, sr)
		}
	}
	// Until the first sync, the scheduler keeps them due, in case nothing
	// else queues a look.
	due, err := selfrotation.Due(ctx, dbq.New(h.pool))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(due, entraID) || !slices.Contains(due, mailID) {
		t.Fatalf("due self-rotations = %v, want %s and %s", due, entraID, mailID)
	}
	if n := h.count(`SELECT count(*) FROM notification_events`); n != 0 {
		t.Fatalf("the looks before the first sync recorded %d notification events", n)
	}

	// The first sync queues a look at each at once.
	h.sync(contoso)
	looked := h.selfRotateQueued()
	if len(looked) != 2 || !slices.Contains(looked, entraID) || !slices.Contains(looked, mailID) {
		t.Fatalf("the first sync queued looks at %v, want %s and %s", looked, entraID, mailID)
	}
	seeded := h.fakeApp(contoso, connectionAppID(contoso)).ClientSecrets[0]
	for name, want := range map[string]struct {
		sr    api.SelfRotation
		keyID uuid.UUID
	}{
		"the Entra connection": {h.entraTenant(avery, "contoso", contoso).SelfRotation, seeded.KeyID},
		"the Mail connection":  {mailSelfRotation(), created.KeyID},
	} {
		if sr := want.sr; sr.Status != api.SelfRotationStatusScheduled || sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != want.keyID {
			t.Fatalf("self-rotation of %s after the first sync = %+v, want scheduled with %s", name, sr, want.keyID)
		}
	}
	// The master list says so too.
	apps := h.appRegistrations(avery, "contoso", "")
	for _, name := range []string{azure.FakeConnectionAppName, "Lookout mail"} {
		a := findApp(apps, name)
		if a == nil || a.SelfRotation == nil || a.SelfRotation.Status != api.SelfRotationStatusScheduled {
			t.Fatalf("the master list's %s = %+v, want self-rotation scheduled", name, a)
		}
	}

	// Later syncs don't queue looks at connections the worker has looked at.
	h.sync(contoso)
	if looked := h.selfRotateQueued(); len(looked) != 0 {
		t.Fatalf("a later sync queued looks at %v", looked)
	}
}

// TestSelfRotationAfterFailedFirstSync: once an Entra tenant's first sync
// has failed, a look no longer waits for it, and says what stops Lookout
// rotating.
func TestSelfRotationAfterFailedFirstSync(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	contoso := contosoSeed.TenantID
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	id := h.entraSelfRotationID(contoso)

	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now(), last_sync_error = 'The sync failed.', last_sync_error_at = now()
		WHERE tenant_id = $1`, contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if sr := h.entraTenant(avery, "contoso", contoso).SelfRotation; sr.Status != api.SelfRotationStatusBlocked || sr.Problem == nil {
		t.Fatalf("self-rotation after a failed first sync = %+v, want blocked, with a problem", sr)
	}

	// A sync that then succeeds queues another look at once.
	h.sync(contoso)
	if looked := h.selfRotateQueued(); !slices.Equal(looked, []uuid.UUID{id}) {
		t.Fatalf("the sync queued looks at %v, want %s", looked, id)
	}
	if sr := h.entraTenant(avery, "contoso", contoso).SelfRotation; sr.Status != api.SelfRotationStatusScheduled {
		t.Fatalf("self-rotation after the first sync that succeeded = %+v, want scheduled", sr)
	}
}
