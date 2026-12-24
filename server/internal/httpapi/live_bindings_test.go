package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Opting in to the live rotation test, which, unlike the other live tests,
// writes: it adds client secrets to lookout-test-03 and Key Vault secrets
// named lookout-e2e-* to the vault, and removes them again when it's done.
const (
	envLiveRotation = "LOOKOUT_TEST_LIVE_ROTATION"
	envLiveVault    = "LOOKOUT_DEV_KEY_VAULT_URI"
	liveRotationApp = "lookout-test-03"
)

// recordingGraph is a Graph that records every client secret it creates,
// so the test can remove each one again whatever happens, and how often it
// was asked to create one.
type recordingGraph struct {
	azure.Graph
	mu      sync.Mutex
	created map[uuid.UUID]uuid.UUID // key ID to app registration object ID
	asked   int
}

func (g *recordingGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return &recordingTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

func (g *recordingGraph) keys() []uuid.UUID {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []uuid.UUID
	for k := range g.created {
		out = append(out, k)
	}
	return out
}

// addPasswords is how often it was asked to create a client secret,
// including those it didn't answer.
func (g *recordingGraph) addPasswords() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asked
}

// The live tests that write: how long cleanUp may take, and how much time one
// needs at its start, for its waits for Entra and then cleaning up.
const (
	cleanUpTimeout = 5 * time.Minute
	liveTestTime   = 28 * time.Minute
)

// needTimeToCleanUp fails a live test that writes, before it has, if go test
// could time out during it: that skips the test's cleanup.
func needTimeToCleanUp(t *testing.T) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok && time.Until(deadline) < liveTestTime {
		t.Fatalf("go test times out in %s, which could be before this test has cleaned up what it creates in Entra: run it with -run '^%s$' -timeout 30m",
			time.Until(deadline).Round(time.Second), t.Name())
	}
}

// sweepLive removes the client secrets that earlier runs left on app: those
// Lookout created over an hour ago, so that they aren't a concurrent run's,
// whose name ours matches. It returns app as Lookout has it afterwards, with
// no client secret that's gone from Entra: those it removed, or that an
// earlier run did, which a sync of a list that lagged can still find.
func (h *harness) sweepLive(b *browser, tg azure.TenantGraph, app *api.AppRegistration, ours func(name string) bool) *api.AppRegistration {
	h.t.Helper()
	read := func() azure.Application {
		h.t.Helper()
		a, err := tg.Application(h.t.Context(), app.ObjectId)
		if err != nil {
			h.t.Fatalf("read %s: %v", app.DisplayName, err)
		}
		return a
	}
	a := read()
	var left []uuid.UUID
	for _, s := range a.ClientSecrets {
		if s.DisplayName == nil || !ours(*s.DisplayName) || s.Start == nil || time.Since(*s.Start) < time.Hour {
			continue
		}
		if err := tg.RemovePassword(h.t.Context(), app.ObjectId, s.KeyID); err != nil && !strings.Contains(err.Error(), "No password credential found") {
			h.t.Fatalf("remove client secret %s, which an earlier run left on %s: %v", s.KeyID, app.DisplayName, err)
		}
		left = append(left, s.KeyID)
	}
	if len(left) > 0 {
		if !waitForEntra(h.t, tg, app.ObjectId, func(a azure.Application) bool {
			return !slices.ContainsFunc(a.ClientSecrets, func(s azure.ClientSecret) bool { return slices.Contains(left, s.KeyID) })
		}) {
			h.t.Fatalf("%s still has some of the client secrets an earlier run left on it: %v", app.DisplayName, left)
		}
		h.t.Logf("removed the client secrets an earlier run left on %s: %v", app.DisplayName, left)
	}
	live := func(a azure.Application, keys []uuid.UUID) bool {
		return !slices.ContainsFunc(keys, func(k uuid.UUID) bool {
			return slices.Contains(left, k) || !slices.ContainsFunc(a.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == k })
		})
	}
	if live(a, keyIDs(app)) {
		return app
	}
	h.t.Logf("Lookout has client secrets of %s that are gone from Entra: syncing until it doesn't", app.DisplayName)
	return h.syncUntil(b, app, "syncs still found client secrets that are gone from Entra", func(keys []uuid.UUID) bool { return live(read(), keys) })
}

// keyIDs are the key IDs of the client secrets Lookout has for app.
func keyIDs(app *api.AppRegistration) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range app.ClientSecrets {
		out = append(out, s.KeyId)
	}
	return out
}

// syncUntil syncs app's Entra tenant in full until ok takes the key IDs of
// the client secrets Lookout has for it, and returns it as Lookout then has
// it. Graph's lists can lag its other reads. After two minutes it fails the
// test, saying otherwise.
func (h *harness) syncUntil(b *browser, app *api.AppRegistration, otherwise string, ok func(keys []uuid.UUID) bool) *api.AppRegistration {
	h.t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(5 * time.Second) {
		h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, app.EntraTenantId)
		h.sync(app.EntraTenantId)
		var keys []uuid.UUID
		got := findApp(h.appRegistrations(b, "live", "name="+app.DisplayName), app.DisplayName)
		if got != nil {
			if keys = keyIDs(got); ok(keys) {
				return got
			}
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%s: Lookout has the client secrets %v for %s (found: %v)", otherwise, keys, app.DisplayName, got != nil)
		}
	}
}

// cleanUp removes every client secret g recorded creating, and any listed
// on the app registration whose name says it's for keyVaultName, which is
// unique to the run, as one whose answer was lost would be. It touches no
// other. Graph's reads, and its removals, can lag its writes, so neither a
// read that doesn't list a client secret nor a removal that doesn't find it
// shows it's gone: it keeps reading, and removing, until none has been listed
// for a while, and for longer if Graph hasn't said it removed each one, or
// didn't say what it created. It fails the test if any still is when
// cleanUpTimeout has passed.
func (g *recordingGraph) cleanUp(ctx context.Context, t *testing.T, tg azure.TenantGraph, objectID uuid.UUID, keyVaultName string) {
	t.Helper()
	const every, quietIfSure, quietIfNot = 5 * time.Second, 30 * time.Second, 2 * time.Minute
	ctx, cancel := context.WithTimeout(ctx, cleanUpTimeout)
	defer cancel()
	removed := map[uuid.UUID]bool{} // false for one Graph hasn't said it removed
	for _, k := range g.keys() {
		removed[k] = false
	}
	unanswered := g.addPasswords() > len(removed)
	start, clean := time.Now(), time.Time{}
	for {
		a, err := tg.Application(ctx, objectID)
		var listed []uuid.UUID
		for _, s := range a.ClientSecrets {
			_, ours := removed[s.KeyID]
			if ours || (s.DisplayName != nil && strings.HasPrefix(*s.DisplayName, "Lookout: "+keyVaultName+" ")) {
				if !ours {
					removed[s.KeyID] = false
				}
				listed = append(listed, s.KeyID)
			}
		}
		for k, done := range removed {
			if done && !slices.Contains(listed, k) {
				continue
			}
			switch rerr := tg.RemovePassword(ctx, objectID, k); {
			case rerr == nil:
				removed[k] = true
				t.Logf("cleanup: removed client secret %s after %s; Graph listed it: %v", k, time.Since(start).Round(time.Second), slices.Contains(listed, k))
			case strings.Contains(rerr.Error(), "No password credential found"):
				// Removed already, or Graph doesn't know of it yet.
				if slices.Contains(listed, k) {
					t.Logf("cleanup: Graph lists client secret %s but didn't find it to remove", k)
				}
			case err == nil:
				err = fmt.Errorf("remove client secret %s: %w", k, rerr)
			}
		}
		quiet := quietIfSure
		if unanswered || slices.Contains(slices.Collect(maps.Values(removed)), false) {
			quiet = quietIfNot
		}
		switch {
		case err != nil || len(listed) > 0:
			clean = time.Time{}
		case clean.IsZero():
			clean = time.Now()
		case time.Since(clean) >= quiet:
			return
		}
		select {
		case <-time.After(every):
		case <-ctx.Done():
			t.Errorf("cleanup: can't show that the client secrets this test created are gone from the app registration %s: still listed: %v; last error: %v; remove any of %v by hand",
				objectID, listed, err, slices.Collect(maps.Keys(removed)))
			return
		}
	}
}

type recordingTenant struct {
	azure.TenantGraph
	g *recordingGraph
}

func (t *recordingTenant) AddPassword(ctx context.Context, objectID uuid.UUID, name string, end time.Time) (azure.NewClientSecret, error) {
	t.g.mu.Lock()
	t.g.asked++
	t.g.mu.Unlock()
	s, err := t.TenantGraph.AddPassword(ctx, objectID, name, end)
	if err == nil {
		t.g.mu.Lock()
		t.g.created[s.KeyID] = objectID
		t.g.mu.Unlock()
	}
	return s, err
}

// liveVaultSecret is a Key Vault secret as the data plane returns it. The
// value is a logging.Secret, so it never prints.
type liveVaultSecret struct {
	Value       logging.Secret `json:"value"`
	ContentType string         `json:"contentType"`
	Attributes  struct {
		Exp int64 `json:"exp"`
	} `json:"attributes"`
	Tags map[string]string `json:"tags"`
}

// liveVault reads and deletes Key Vault secrets with the Entra connection,
// for checking and cleaning up after the test.
type liveVault struct {
	uri    azure.VaultURI
	tokens oauth2.TokenSource
}

// newLiveVault reaches the vault with the Entra connection's credentials.
func newLiveVault(uri azure.VaultURI, tenantID, clientID uuid.UUID, secret string) liveVault {
	return liveVault{uri: uri, tokens: (&clientcredentials.Config{
		ClientID: clientID.String(), ClientSecret: secret, Scopes: []string{"https://vault.azure.net/.default"},
		TokenURL: "https://login.microsoftonline.com/" + tenantID.String() + "/oauth2/v2.0/token", AuthStyle: oauth2.AuthStyleInParams,
	}).TokenSource(context.Background())}
}

func (v liveVault) do(ctx context.Context, method, name string) (*http.Response, error) {
	tok, err := v.tokens.Token()
	if err != nil {
		return nil, fmt.Errorf("get a Key Vault token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.uri.String()+"secrets/"+url.PathEscape(name)+"?api-version=7.5", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	return http.DefaultClient.Do(req)
}

func (v liveVault) get(ctx context.Context, name string) (liveVaultSecret, error) {
	res, err := v.do(ctx, http.MethodGet, name)
	if err != nil {
		return liveVaultSecret{}, err
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return liveVaultSecret{}, fmt.Errorf("reading the Key Vault secret answered %d", res.StatusCode)
	}
	var s liveVaultSecret
	err = json.Unmarshal(body, &s)
	clear(body)
	return s, err
}

func (v liveVault) delete(ctx context.Context, name string) error {
	res, err := v.do(ctx, http.MethodDelete, name)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNotFound {
		return fmt.Errorf("deleting the Key Vault secret answered %d", res.StatusCode)
	}
	return nil
}

// TestLiveRotation rotates a real client secret into a real Key Vault: it
// binds lookout-test-03 to a new Key Vault secret, rotates, and checks
// that Entra has the new client secret, named and expiring as it should,
// beside the old one; that the vault holds a value that gets a token for
// lookout-test-03, with the right expiry and tags; and that a rotation
// into a vault that doesn't exist, which Lookout checks first, fails without
// creating anything in Entra, and says why. What removes a client secret
// whose Key Vault write failed is covered with fakes
// (TestRotationRollsBackOnKeyVaultFailure).
// It removes every client secret it created and soft-deletes its Key
// Vault secrets afterwards. It never prints a value.
func TestLiveRotation(t *testing.T) {
	if os.Getenv(envLiveRotation) == "" || os.Getenv(envLiveGraph) == "" {
		t.Skip(envLiveRotation + " and " + envLiveGraph + " aren't both set: set them to 1, with " + envLiveTenantID + ", " + envLiveClientID +
			", LOOKOUT_DEV_CONN_CLIENT_SECRET and " + envLiveVault + ", to rotate a real client secret of " + liveRotationApp + " into a real Key Vault")
	}
	needTimeToCleanUp(t)
	tenantID, err1 := uuid.Parse(os.Getenv(envLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(envLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	vaultURI, err3 := azure.ParseVaultURI(os.Getenv(envLiveVault), nil)
	if err1 != nil || err2 != nil || err3 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret, and %s to the vault's URI",
			envLiveTenantID, envLiveClientID, envLiveVault)
	}
	conn := azure.Credentials{TenantID: tenantID, ClientID: clientID, ClientSecret: logging.Secret(secret)}
	var liveGraph azure.Graph = azure.NewGraphClient(azure.GraphOptions{})
	graph := &recordingGraph{Graph: liveGraph, created: map[uuid.UUID]uuid.UUID{}}
	vault := newLiveVault(vaultURI, tenantID, clientID, secret)
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "lookout-e2e-test-03-" + hex.EncodeToString(suffix)

	h := newHarness(t, harnessOptions{liveGraph: graph, liveKeyVault: azure.NewKeyVaultClient(azure.KeyVaultOptions{})})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Live", "live")
	h.allowUnregisteredVaults(avery, "live")
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/entra-tenants", api.RegisterEntraTenantRequest{
		TenantId: tenantID, DisplayName: "Live test tenant", ClientId: clientID, ClientSecret: &secret,
	}), http.StatusCreated)
	h.sync(tenantID)
	app := findApp(h.appRegistrations(avery, "live", "name="+liveRotationApp), liveRotationApp)
	if app == nil || !app.WriteAccess {
		t.Fatalf("the live tenant has no writable %s: %+v", liveRotationApp, app)
	}
	objectID := app.ObjectId

	// Clean up whatever happens: every client secret this test created, and
	// its Key Vault secret, which it soft-deletes.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), cleanUpTimeout+time.Minute)
		defer cancel()
		graph.cleanUp(ctx, t, liveGraph.Tenant(conn), objectID, name)
		if err := vault.delete(ctx, name); err != nil {
			t.Errorf("cleanup: couldn't delete the Key Vault secret %s: %v", name, err)
			return
		}
		t.Logf("cleanup: deleted the Key Vault secret %s (soft-delete)", name)
	})
	app = h.sweepLive(avery, liveGraph.Tenant(conn), app, func(name string) bool {
		return strings.HasPrefix(name, "Lookout: lookout-e2e-test-03-")
	})
	if len(app.ClientSecrets) == 0 {
		t.Fatalf("%s has no client secret: add one for this test to rotate", liveRotationApp)
	}
	team := h.createTeam(avery, "live", "Platform")
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/app-registrations/"+app.Id.String()+"/claim",
		api.ClaimAppRegistrationRequest{TeamId: team.Id}), http.StatusOK)
	old := app.ClientSecrets[0]

	// Bind it, with a real Key Vault pre-check, and rotate.
	res := h.call(avery, http.MethodPost, "/api/v1/orgs/live/app-registrations/"+app.Id.String()+"/bindings", api.CreateRotationBindingRequest{
		ClientSecretId: new(old.Id), VaultUri: new(vaultURI.String()), KeyVaultSecretName: name, Schedule: builtinSchedule(),
	})
	wantStatus(t, res, http.StatusCreated)
	binding := decode[api.RotationBinding](t, res)
	start := time.Now().UTC()
	out, err := h.rotator.Rotate(t.Context(), binding.Id)
	if out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotation: %s, %v", out, err)
	}
	created := graph.keys()
	if len(created) != 1 {
		t.Fatalf("the rotation created %d client secrets, want 1", len(created))
	}
	newKey := created[0]

	// Entra has the new client secret, named and expiring as it should,
	// and still the old one. Graph's reads can lag its writes by a few
	// seconds.
	var fresh *azure.ClientSecret
	oldThere := false
	waitForEntra(t, liveGraph.Tenant(conn), app.ObjectId, func(a azure.Application) bool {
		fresh, oldThere = nil, false
		for _, s := range a.ClientSecrets {
			if s.KeyID == newKey {
				fresh = &s
			}
			oldThere = oldThere || s.KeyID == old.KeyId
		}
		return fresh != nil
	})
	wantName := "Lookout: " + name + " " + start.Format(time.DateOnly) + " · "
	switch {
	case fresh == nil:
		t.Fatal("Entra doesn't have the new client secret")
	case fresh.DisplayName == nil || !strings.HasPrefix(*fresh.DisplayName, wantName):
		t.Errorf("new client secret's displayName = %v, want %q and its attempt's ID", fresh.DisplayName, wantName)
	case fresh.End == nil || fresh.End.Sub(start.AddDate(0, 0, 180)).Abs() > 5*time.Minute:
		t.Errorf("new client secret ends %v, want about %s", fresh.End, start.AddDate(0, 0, 180))
	}
	if !oldThere {
		t.Error("the old client secret is gone from Entra; it should stay valid until it expires")
	}
	t.Logf("Entra: new client secret %s %q, ends %s; the old one, %s, is still there", newKey, wantName, fresh.End.Format(time.RFC3339), old.KeyId)

	// The vault holds its value, as text, expiring with it, tagged.
	kv, err := vault.get(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	wantTags := map[string]string{"lookout-app-id": app.AppId.String(), "lookout-tenant-id": tenantID.String(), "lookout-key-id": newKey.String()}
	if kv.ContentType != "text/plain" || kv.Attributes.Exp != fresh.End.Unix() || fmt.Sprint(kv.Tags) != fmt.Sprint(wantTags) {
		t.Errorf("Key Vault secret: contentType %q, exp %d (want %d), tags %v (want %v)", kv.ContentType, kv.Attributes.Exp, fresh.End.Unix(), kv.Tags, wantTags)
	}
	t.Logf("Key Vault: %s holds a %d-character value, contentType %s, exp %s, tags %v", name, len(kv.Value.Reveal()), kv.ContentType,
		time.Unix(kv.Attributes.Exp, 0).UTC().Format(time.RFC3339), kv.Tags)

	// The value works: it gets lookout-test-03 a token. A new client secret
	// can take a little while to work everywhere in Entra.
	cc := clientcredentials.Config{
		ClientID: app.AppId.String(), ClientSecret: kv.Value.Reveal(), Scopes: []string{"https://graph.microsoft.com/.default"},
		TokenURL: "https://login.microsoftonline.com/" + tenantID.String() + "/oauth2/v2.0/token", AuthStyle: oauth2.AuthStyleInParams,
	}
	var tokenErr error
	for deadline := time.Now().Add(2 * time.Minute); ; {
		var tok *oauth2.Token
		tok, tokenErr = cc.Token(t.Context())
		if tokenErr == nil && tok.AccessToken != "" {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Second)
	}
	if tokenErr != nil {
		// The error is Entra's; it never holds the value.
		t.Errorf("the value in Key Vault doesn't get %s a token: %v", liveRotationApp, tokenErr)
	} else {
		t.Logf("the value in Key Vault gets %s a client-credentials token", liveRotationApp)
	}
	if strings.Contains(h.logs.String(), kv.Value.Reveal()) {
		t.Error("the value appears in Lookout's logs")
	}

	// A rotation into a vault that doesn't exist fails before it asks Graph
	// for a client secret, and the binding records why.
	missing := "https://lookout-e2e-" + hex.EncodeToString(suffix) + "x.vault.azure.net/"
	var brokenID uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO rotation_bindings
		(organization_id, app_registration_id, vault_uri, key_vault_secret_name, rotation_requested_at,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, id, $2, $3, now(), 180, 40, 30, 15, 0 FROM app_registrations WHERE id = $1 RETURNING id`,
		app.Id, missing, name).Scan(&brokenID); err != nil {
		t.Fatal(err)
	}
	if out, err := h.rotator.Rotate(t.Context(), brokenID); out != bindings.OutcomeFailed || err == nil {
		t.Fatalf("rotating into a vault that doesn't exist: %s, %v", out, err)
	}
	if asked, created := graph.addPasswords(), graph.keys(); asked != 1 || !slices.Equal(created, []uuid.UUID{newKey}) {
		t.Errorf("after rotating into a vault that doesn't exist, Graph was asked for %d client secrets in all and created %v, want only the first rotation's, %s",
			asked, created, newKey)
	}
	if n := h.count(`SELECT count(*) FROM client_secret_attempts WHERE app_registration_id = $1`, app.Id); n != 1 {
		t.Errorf("%d attempts to create a client secret recorded, want only the first rotation's", n)
	}
	if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE binding_id = $1`, brokenID); n != 0 {
		t.Errorf("the failed binding has %d client secrets, want none", n)
	}
	// Nor does Entra have another client secret. Its reads can lag, so read
	// it for a while rather than once.
	for i := range 5 {
		if i > 0 {
			time.Sleep(3 * time.Second)
		}
		a, err := liveGraph.Tenant(conn).Application(t.Context(), app.ObjectId)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range a.ClientSecrets {
			had := slices.ContainsFunc(app.ClientSecrets, func(c api.ClientSecret) bool { return c.KeyId == s.KeyID })
			if s.KeyID != newKey && !had {
				t.Fatalf("%s has another client secret, %s, after rotating into a vault that doesn't exist", liveRotationApp, s.KeyID)
			}
		}
	}
	var lastError string
	var failures int
	if err := h.pool.QueryRow(t.Context(), `SELECT last_error, consecutive_failures FROM rotation_bindings WHERE id = $1`, brokenID).
		Scan(&lastError, &failures); err != nil {
		t.Fatal(err)
	}
	if failures != 1 || !strings.HasPrefix(lastError, "Lookout couldn't read the Key Vault secret's tags before writing to it. Lookout can't reach this vault: ") ||
		strings.Contains(lastError, "just created") {
		t.Errorf("%d consecutive failures, last error = %q", failures, lastError)
	}
	t.Logf("a vault that doesn't exist: nothing was created in Entra: %s", lastError)
}

// waitForEntra reads the app registration from Graph until ok says it's as
// expected, for up to two minutes: Graph's reads can lag its writes. It
// reports whether it got there.
func waitForEntra(t *testing.T, tg azure.TenantGraph, objectID uuid.UUID, ok func(azure.Application) bool) bool {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(3 * time.Second) {
		a, err := tg.Application(t.Context(), objectID)
		if err != nil {
			t.Fatal(err)
		}
		if ok(a) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}
