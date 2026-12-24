package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// TestDigestNeedsAttentionForConnectionOrphans: an orphaned client secret
// on a connection's app registration, such as a self-rotation leaves, is
// no app registration's line in Needs attention, so an Organization
// admin's Organization digest lists it with the connection's problems,
// under either Orphan handling, while it's still orphaned and in Entra. A
// member's Organization digest doesn't.
func TestDigestNeedsAttentionForConnectionOrphans(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"Entra connection", "Key Vault connection"} {
		t.Run(kind, func(t *testing.T) {
			parallel(t)
			testConnectionOrphanDigest(t, kind)
		})
	}
}

func testConnectionOrphanDigest(t *testing.T, kind string) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	// Its row opens the connection's page: an Entra connection's is its
	// Entra tenant's.
	app, name, link := o.conn, "Contoso", h.base+"/o/contoso/entra-tenants/"+o.contoso.String()
	if kind == "Key Vault connection" {
		c := h.addKeyVaultConnection(o.avery, "Vault writer", o.contoso, o.export.AppId, "writer")
		// Another with its client ID, which doesn't make it two lines.
		h.addKeyVaultConnection(o.avery, "A writer elsewhere", uuid.New(), o.export.AppId, "writer")
		// Nor is it another Organization's, of the same app registration, in the
		// same Entra tenant, whose name comes first.
		h.createOrg(o.avery, "Fabrikam Holdings", "holdings")
		wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/holdings/key-vault-connections", api.CreateKeyVaultConnectionRequest{
			DisplayName: "A holdings writer", TenantId: o.contoso, ClientId: o.export.AppId, ClientSecret: new("writer"),
		}), http.StatusCreated)
		app, name, link = o.export, "Vault writer", h.base+"/o/contoso/key-vaults/connections/"+c.Id.String()
	}
	key := uuid.New()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at)
		VALUES ($1, $2, 'Lookout: contoso-connection 2026-11-14', now() + interval '180 days')`, app.Id, key)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
		VALUES ($1, $2, $3, now() - interval '1 day')`, app.Id, o.orgID, key)
	line := "Orphaned client secret: " + name + " (" + kind + ", Lookout: contoso-connection 2026-11-14, still in Entra)"
	orgAttention := func(b *browser) notify.DigestData {
		t.Helper()
		wantStatus(t, h.sendOrganizationDigest(b, api.Self), http.StatusOK)
		return h.lastDigest(notify.KindOrganizationDigest)
	}
	isOrphan := func(s string) bool { return strings.HasPrefix(s, "Orphaned client secret") }

	for _, handling := range []api.OrphanHandlingHandling{api.Delete, api.ReportOnly} {
		h.setOrphanHandling(o.avery, handling)
		d := orgAttention(o.avery)
		got := attentionOf(d)
		if n := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s != line })); n != 1 {
			t.Errorf("under %s, Avery's Organization digest needs attention for %v, want %q", handling, got, line)
		}
		for _, it := range d.Attention.Items {
			if isOrphan(it.What) && (it.Danger || it.URL != link) {
				t.Errorf("under %s, the connection's orphan: %+v", handling, it)
			}
		}
		if got := attentionOf(orgAttention(o.dana)); slices.ContainsFunc(got, isOrphan) {
			t.Errorf("under %s, Dana's Organization digest has the connection's orphan: %v", handling, got)
		}
	}

	// A second on the same connection reads apart, by its key ID when it
	// has no display name.
	nameless := uuid.New()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, end_at) VALUES ($1, $2, now() + interval '180 days')`, app.Id, nameless)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`, app.Id, o.orgID, nameless)
	second := "Orphaned client secret: " + name + " (" + kind + ", " + nameless.String() + ", still in Entra)"
	if got := attentionOf(orgAttention(o.avery)); !slices.Contains(got, line) || !slices.Contains(got, second) {
		t.Errorf("with two orphans on the connection, Avery's needs attention for %v, want %q and %q", got, line, second)
	}
	h.exec(`DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, app.Id, nameless)

	// Once it's no longer orphaned, as once a self-rotation has superseded
	// it, it isn't listed.
	h.exec(`UPDATE client_secrets SET superseded = true WHERE app_registration_id = $1 AND key_id = $2`, app.Id, key)
	if got := attentionOf(orgAttention(o.avery)); slices.ContainsFunc(got, isOrphan) {
		t.Errorf("no longer orphaned, it's still listed: %v", got)
	}
	// Nor once it's gone from Entra, though Lookout hasn't forgotten it.
	h.exec(`UPDATE client_secrets SET superseded = false WHERE app_registration_id = $1 AND key_id = $2`, app.Id, key)
	if got := attentionOf(orgAttention(o.avery)); !slices.Contains(got, line) {
		t.Fatalf("orphaned again, it isn't listed: %v", got)
	}
	h.exec(`DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, app.Id, key)
	if got := attentionOf(orgAttention(o.avery)); slices.ContainsFunc(got, isOrphan) {
		t.Errorf("gone from Entra, it's still listed: %v", got)
	}
}

// TestDigestRanksConnectionProblemsBySeverity pins where a connection's
// problems fall in an Organization admin's Needs attention, by the
// severity ListConnectionAttention gives each: a sync failure stops the
// connection, so it comes first, however recent; an orphaned client
// secret on the connection's app registration ranks with the other
// orphans, after an app registration's expired client secret, however
// long it's been there; and before a client secret that only expires
// soon.
func TestDigestRanksConnectionProblemsBySeverity(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	orphan := uuid.New()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at)
		VALUES ($1, $2, 'Lookout: contoso-connection 2026-11-14', now() + interval '180 days')`, o.conn.Id, orphan)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
		VALUES ($1, $2, $3, now() - interval '1 day')`, o.conn.Id, o.orgID, orphan)
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'Entra refused the token', last_sync_error_at = now() - interval '1 minute',
		last_sync_succeeded_at = now() - interval '1 day', last_sync_problem = 'invalid_secret', first_sync_failure_at = now() - interval '1 minute',
		sync_failing_since = now() - interval '1 minute' WHERE tenant_id = $1`, o.contoso)
	// Payroll API's payroll-old has expired already; ci-next expires
	// before the next digest, and ci long after.
	h.exec(`UPDATE client_secrets SET end_at = now() + interval '10 minutes' WHERE key_id = $1`, sc.otherKey)
	h.exec(`UPDATE client_secrets SET end_at = now() + interval '300 days' WHERE key_id = $1`, sc.ciKey)

	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	got := attentionOf(h.lastDigest(notify.KindOrganizationDigest))
	want := []string{
		"Sync failing: Contoso (Entra connection)",
		"Client secret expired: Contoso Payroll API (payroll-old, unmanaged)",
		"Orphaned client secret: Contoso (Entra connection, Lookout: contoso-connection 2026-11-14, still in Entra)",
		"Client secret expiring: Contoso Build Pipeline (ci-next, unmanaged)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Avery's Organization digest needs attention for\n%q\nwant\n%q", got, want)
	}
}

// TestDigestComingUpIncludesItsEnd: "Coming up before the next digest"
// counts scheduled rotations and cleanups due exactly at the next digest,
// as it does unmanaged client secrets expiring then.
func TestDigestComingUpIncludesItsEnd(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	q := dbq.New(h.pool)
	far := time.Now().AddDate(10, 0, 0)

	rotations := func(until time.Time) []dbq.ListUpcomingRotationsRow {
		t.Helper()
		rows, err := q.ListUpcomingRotations(t.Context(), dbq.ListUpcomingRotationsParams{
			OrganizationID: o.orgID, Until: until, BuiltinThresholdDays: 30, MaxRows: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	all := rotations(far)
	if len(all) != 1 {
		t.Fatalf("%d scheduled rotations, want 1", len(all))
	}
	due := all[0].DueAt
	if n := len(rotations(due)); n != 1 {
		t.Errorf("a rotation due exactly at the next digest: %d coming up, want 1", n)
	}
	if n := len(rotations(due.Add(-time.Microsecond))); n != 0 {
		t.Errorf("a rotation due just after the next digest: %d coming up, want 0", n)
	}

	// The Organization's Grace period moves the cleanup, not the expiry.
	defaults := builtinDefaults()
	defaults.GracePeriod.Days = 3
	wantStatus(t, h.setDefaults(o.avery, "contoso", defaults), http.StatusOK)
	cleanups := func(until time.Time) []dbq.ListUpcomingCleanupsRow {
		t.Helper()
		rows, err := q.ListUpcomingCleanups(t.Context(), dbq.ListUpcomingCleanupsParams{OrganizationID: o.orgID, Until: until, BuiltinGracePeriodDays: rotationpolicy.BuiltinGracePeriodDays, MaxRows: 10})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	all2 := cleanups(far)
	if len(all2) != 1 {
		t.Fatalf("%d scheduled cleanups, want 1", len(all2))
	}
	end := all2[0].CleanupAt
	if !end.Equal(all2[0].EndAt.Add(3 * 24 * time.Hour)) {
		t.Errorf("the cleanup is at %s, want 3 days after %s", end, all2[0].EndAt)
	}
	if n := len(cleanups(end)); n != 1 {
		t.Errorf("a cleanup due exactly at the next digest: %d coming up, want 1", n)
	}
	if n := len(cleanups(end.Add(-time.Microsecond))); n != 0 {
		t.Errorf("a cleanup due just after the next digest: %d coming up, want 0", n)
	}
}
