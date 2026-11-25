package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// envLiveSelfRotation opts in to the live self-rotation test. Unlike the
// other live tests it creates an app registration, as the account the az
// CLI is signed in with, which must be able to create app registrations
// and grant admin consent in the tenant; and it deletes it again however
// the test ends.
const envLiveSelfRotation = "LOOKOUT_TEST_LIVE_SELF_ROTATION"

// Microsoft Graph, and the application permissions an Owned-only Entra
// connection needs, by app role ID.
const (
	msGraph                       = "https://graph.microsoft.com/v1.0/"
	msGraphAppID                  = "00000003-0000-0000-c000-000000000000"
	roleApplicationReadAll        = "9a5d68dd-52b0-4cc2-bd40-abcf44ac3a30"
	roleApplicationReadWriteOwned = "18a4783c-866b-4cc7-a460-3d5e5662c884"
)

// adminGraph calls Microsoft Graph as the az CLI's signed-in account, to
// set up and tear down the test's app registration.
type adminGraph struct {
	t     *testing.T
	token logging.Secret
}

func newAdminGraph(t *testing.T) *adminGraph {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "az", "account", "get-access-token", "--resource-type", "ms-graph", "--output", "json").Output()
	if err != nil {
		t.Skipf("the az CLI can't get a Microsoft Graph token (%v): run `az login` as an account that can create app registrations and grant admin consent", err)
	}
	var tok struct {
		AccessToken logging.Secret `json:"accessToken"`
		Tenant      string         `json:"tenant"`
	}
	err = json.Unmarshal(out, &tok)
	clear(out)
	if err != nil {
		t.Fatalf("read the az CLI's token: %v", err)
	}
	if tok.Tenant != os.Getenv(envLiveTenantID) {
		t.Fatalf("the az CLI is signed in to another tenant than %s: run `az login --tenant` with it", envLiveTenantID)
	}
	return &adminGraph{t: t, token: tok.AccessToken}
}

// call sends a request to Microsoft Graph and decodes its answer into out,
// if out isn't nil.
func (g *adminGraph) call(method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.WithoutCancel(g.t.Context()), method, msGraph+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.token.Reveal())
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	defer clear(data)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		return fmt.Errorf("%s %s answered %d %s: %s", method, path, res.StatusCode, e.Error.Code, e.Error.Message)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// retry calls fn every wait until it succeeds or timeout passes: Entra
// takes a while to make a new app registration, service principal and
// grant work everywhere.
func retry(t *testing.T, what string, wait, timeout time.Duration, fn func() error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		err := fn()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%s: %v; trying again in %s", what, err, wait)
		time.Sleep(wait)
	}
}

// TestLiveSelfRotation self-rotates a real Entra connection. It creates a
// temporary app registration, lookout-e2e-selfrot-<random>, that owns
// itself, with a client secret, and Application.Read.All and
// Application.ReadWrite.OwnedBy with admin consent: an Owned-only Entra
// connection, which may rotate its own client secret. It registers that
// as the Entra connection of a test Organization, forces a self-rotation,
// and checks that the new client secret works, that the old one is still
// there, that the stored ciphertext changed, and that a sync works with
// the new credential. It deletes the app registration at the end,
// whatever happens.
func TestLiveSelfRotation(t *testing.T) {
	c := newLiveConnection(t, envLiveSelfRotation, "lookout-e2e-selfrot-", azure.NewGraphClient(azure.GraphOptions{}))
	h, avery, g, tenantID, app, live, old := c.h, c.avery, c.admin, c.tenantID, c.app, c.live, c.old
	sr := h.entraTenant(avery, "live", tenantID).SelfRotation
	if sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown || sr.ClientSecretKeyId == nil {
		t.Fatalf("Lookout didn't match the client secret by its hint: %+v", sr)
	}
	oldKey := *sr.ClientSecretKeyId
	before, _ := h.entraConnection(tenantID)
	c.rotate(t)

	after, newCreds := h.entraConnection(tenantID)
	if bytes.Equal(after.ClientSecretCiphertext, before.ClientSecretCiphertext) || newCreds.ClientSecret == old.ClientSecret {
		t.Fatal("the stored ciphertext didn't change")
	}
	// Entra can refuse it, at random, for about 10 minutes.
	retry(t, "get a token with the new client secret", 5*time.Second, 10*time.Minute, func() error {
		return live.Tenant(newCreds).CheckToken(t.Context())
	})
	if err := live.Tenant(old).CheckToken(t.Context()); err != nil {
		t.Fatalf("the old client secret stopped working: %v", err)
	}
	var keys []uuid.UUID
	retry(t, "read the app registration's client secrets", 5*time.Second, time.Minute, func() error {
		var got struct {
			PasswordCredentials []struct {
				KeyID uuid.UUID `json:"keyId"`
			} `json:"passwordCredentials"`
		}
		if err := g.call(http.MethodGet, "applications/"+app.ID.String()+"?$select=passwordCredentials", nil, &got); err != nil {
			return err
		}
		keys = keys[:0]
		for _, p := range got.PasswordCredentials {
			keys = append(keys, p.KeyID)
		}
		return nil
	})
	sr = h.entraTenant(avery, "live", tenantID).SelfRotation
	if sr.ClientSecretKeyId == nil || !slices.Contains(keys, *sr.ClientSecretKeyId) || !slices.Contains(keys, oldKey) ||
		len(sr.SupersededClientSecrets) != 1 || sr.SupersededClientSecrets[0].KeyId != oldKey {
		t.Fatalf("after self-rotation the app registration has %v and Lookout shows %+v; want the new client secret and the old one, superseded", keys, sr)
	}

	// A full sync works with the new credential, and so does Test
	// connection.
	h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, tenantID)
	if res := h.sync(tenantID); res.Kind != entra.KindFull || res.Upserted == 0 {
		t.Fatalf("a full sync with the new client secret wrote nothing: %+v", res)
	}
	retry(t, "test the connection with the new client secret", 15*time.Second, 10*time.Minute, func() error {
		res := h.testConnection(avery, "live", tenantID)
		if !res.Ok && (res.Problem == nil || *res.Problem != api.ConnectionProblemSecretPropagating) {
			t.Fatalf("Test connection with the new client secret: %+v", res)
		}
		if !res.Ok {
			return errors.New(res.Message)
		}
		return nil
	})
}

// envLiveSecretFallback opts in to the live test of the fallback to a
// connection's previous client secret, which takes over 20 minutes: run it with
// -timeout 58m. What envLiveSelfRotation says of its app registration holds
// here too.
const envLiveSecretFallback = "LOOKOUT_TEST_LIVE_SECRET_FALLBACK"

// TestLiveSecretFallback self-rotates a real Entra connection that's signing in,
// twice. Each time it switches at the first try, and goes on being used for the 10
// minutes in which Entra may refuse its new client secret: every token request gets a token, for Microsoft Graph and for Key
// Vault, though none is cached, and syncs work. If Entra refused one, some fell
// back; that it refuses any is up to Entra.
func TestLiveSecretFallback(t *testing.T) {
	metrics, err := azure.NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	var fellBack atomic.Int64
	log := slog.New(countHandler{Handler: slog.DiscardHandler, message: "got a token with the previous one", n: &fellBack})
	c := newLiveConnection(t, envLiveSecretFallback, liveFallbackPrefix, azure.NewGraphClient(azure.GraphOptions{Metrics: metrics, Log: log}))
	h := c.h
	// No vault has this name, so a call to it fails once it has its token.
	noVault, err := azure.ParseVaultURI("https://lookout-no-such-vault.vault.azure.net/", nil)
	if err != nil {
		t.Fatal(err)
	}
	// ask makes a token request for Graph and one for Key Vault, as a process
	// that has just started does.
	ask := func() (graphErr, vaultErr error) {
		_, creds := h.entraConnection(c.tenantID)
		_, graphErr = azure.NewGraphClient(azure.GraphOptions{Metrics: metrics, Log: log}).Tenant(creds).Application(t.Context(), c.app.ID)
		_, vaultErr = azure.NewKeyVaultClient(azure.KeyVaultOptions{Metrics: metrics, Log: log}).Tenant(creds).Check(t.Context(), noVault, "x")
		if azure.KeyVaultProblemOf(vaultErr) == azure.KeyVaultUnreachable {
			vaultErr = nil
		}
		return graphErr, vaultErr
	}
	for range 10 {
		if g, v := ask(); g != nil || v != nil {
			t.Fatalf("before rotating: %v, %v", g, v)
		}
		time.Sleep(3 * time.Second)
	}
	if fellBack.Load() != 0 {
		t.Fatal("fell back before rotating")
	}
	for n := 1; n <= 2; n++ {
		if tries := c.rotate(t); tries != 1 {
			t.Errorf("self-rotation %d: switched at try %d", n, tries)
		}
		start, asked, syncs, failed, refused := time.Now(), 0, 0, 0, 0
		var lastRefused time.Duration
		for time.Since(start) < 10*time.Minute+30*time.Second {
			before := fellBack.Load()
			g, v := ask()
			for what, err := range map[string]error{"Graph": g, "Key Vault": v} {
				asked++
				if err != nil {
					failed++
					t.Errorf("self-rotation %d, %s after the switch, %s: %v", n, time.Since(start).Round(time.Second), what, err)
				}
			}
			syncs++
			if _, err := h.syncer.Sync(t.Context(), c.tenantID); err != nil {
				failed++
				t.Errorf("self-rotation %d, %s after the switch, a sync: %v", n, time.Since(start).Round(time.Second), err)
			}
			if fell := fellBack.Load() - before; fell > 0 {
				refused += int(fell)
				lastRefused = time.Since(start).Round(time.Second)
			}
			time.Sleep(5 * time.Second)
		}
		if e := h.entraTenant(c.avery, "live", c.tenantID).Sync.LastError; e != nil {
			t.Errorf("self-rotation %d: the Entra tenant shows %q", n, *e)
		}
		t.Logf("self-rotation %d: %d fresh token requests and %d syncs in %s: %d fell back, the last %s after the switch, and %d failed",
			n, asked, syncs, time.Since(start).Round(time.Second), refused, lastRefused, failed)
		if asked < 100 {
			t.Errorf("self-rotation %d: only %d token requests", n, asked)
		}
	}
	if strings.Contains(h.logs.String(), c.old.ClientSecret.Reveal()) {
		t.Error("the log holds a client secret")
	}
}

// liveFallbackPrefix starts the name of TestLiveSecretFallback's app
// registration.
const liveFallbackPrefix = "lookout-e2e-fallback-"

// countHandler counts the log lines whose message holds message.
type countHandler struct {
	slog.Handler
	message string
	n       *atomic.Int64
}

func (c countHandler) Enabled(context.Context, slog.Level) bool { return true }

func (c countHandler) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, c.message) {
		c.n.Add(1)
	}
	return nil
}

// liveApp is a temporary app registration.
type liveApp struct {
	ID    uuid.UUID `json:"id"`
	AppID uuid.UUID `json:"appId"`
}

// liveConnection is a temporary Entra connection that may rotate its own client
// secret, registered in a test Organization, and looked at once.
type liveConnection struct {
	h        *harness
	avery    *browser
	admin    *adminGraph
	tenantID uuid.UUID
	app      liveApp
	live     azure.Graph
	rotation uuid.UUID
	// old is its first client secret.
	old azure.Credentials
}

// newLiveConnection makes a liveConnection, whose app registration's name starts
// with prefix and which Lookout reaches through live, or skips the test unless
// env opts in. It's deleted at the end, whatever happens.
func newLiveConnection(t *testing.T, env, prefix string, live azure.Graph) *liveConnection {
	t.Helper()
	if os.Getenv(env) == "" {
		t.Skip(env + " isn't set: set it to 1, with " + envLiveTenantID +
			", and sign in with `az login` as an account that can create app registrations and grant admin consent, to self-rotate a temporary Entra connection")
	}
	tenantID, err := uuid.Parse(os.Getenv(envLiveTenantID))
	if err != nil {
		t.Fatalf("set %s to the tenant's ID", envLiveTenantID)
	}
	g := newAdminGraph(t)

	// The temporary app registration, deleted and purged from the deleted
	// items however the test ends.
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := prefix + hex.EncodeToString(suffix)
	var app liveApp
	if err := g.call(http.MethodPost, "applications", map[string]any{"displayName": name, "signInAudience": "AzureADMyOrg"}, &app); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.call(http.MethodDelete, "applications/"+app.ID.String(), nil, nil); err != nil {
			t.Errorf("delete the temporary app registration %s (object ID %s): %v; delete it by hand", name, app.ID, err)
			return
		}
		if err := g.call(http.MethodDelete, "directory/deletedItems/"+app.ID.String(), nil, nil); err != nil {
			t.Logf("purge the deleted app registration %s: %v; Entra purges it after 30 days anyway", name, err)
		}
		t.Logf("deleted the temporary app registration %s", name)
	})
	t.Logf("created the temporary app registration %s", name)

	// Its service principal owns its app registration and has
	// Application.Read.All and Application.ReadWrite.OwnedBy, granted with
	// admin consent.
	var sp struct {
		ID uuid.UUID `json:"id"`
	}
	retry(t, "create the service principal", 5*time.Second, 2*time.Minute, func() error {
		return g.call(http.MethodPost, "servicePrincipals", map[string]any{"appId": app.AppID}, &sp)
	})
	retry(t, "make the service principal an owner of its app registration", 5*time.Second, 2*time.Minute, func() error {
		return g.call(http.MethodPost, "applications/"+app.ID.String()+"/owners/$ref",
			map[string]any{"@odata.id": msGraph + "directoryObjects/" + sp.ID.String()}, nil)
	})
	var graphSP struct {
		Value []struct {
			ID uuid.UUID `json:"id"`
		} `json:"value"`
	}
	if err := g.call(http.MethodGet, "servicePrincipals?$filter=appId%20eq%20'"+msGraphAppID+"'&$select=id", nil, &graphSP); err != nil || len(graphSP.Value) != 1 {
		t.Fatalf("find Microsoft Graph's service principal: %v", err)
	}
	for _, role := range []string{roleApplicationReadAll, roleApplicationReadWriteOwned} {
		retry(t, "grant app role "+role+" with admin consent", 5*time.Second, 2*time.Minute, func() error {
			return g.call(http.MethodPost, "servicePrincipals/"+sp.ID.String()+"/appRoleAssignments",
				map[string]any{"principalId": sp.ID, "resourceId": graphSP.Value[0].ID, "appRoleId": role}, nil)
		})
	}

	// Its first client secret, which Lookout replaces.
	var cred struct {
		SecretText logging.Secret `json:"secretText"`
	}
	if err := g.call(http.MethodPost, "applications/"+app.ID.String()+"/addPassword", map[string]any{"passwordCredential": map[string]any{
		"displayName": "lookout-e2e initial", "endDateTime": time.Now().UTC().AddDate(0, 0, 60).Format(time.RFC3339),
	}}, &cred); err != nil {
		t.Fatal(err)
	}
	old := azure.Credentials{TenantID: tenantID, ClientID: app.AppID, ClientSecret: cred.SecretText}
	h := newHarness(t, harnessOptions{liveGraph: live})
	h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait = selfrotation.VerifyFor, selfrotation.VerifyEvery, 3*time.Second
	avery := h.signedIn("operator")
	h.createOrg(avery, "Live", "live")
	secret := cred.SecretText.Reveal()
	// Registering checks that the connection gets a token and has its
	// consent, both of which take a while to propagate.
	var registered api.EntraTenant
	retry(t, "register the temporary Entra connection", 15*time.Second, 5*time.Minute, func() error {
		res := h.call(avery, http.MethodPost, "/api/v1/orgs/live/entra-tenants", api.RegisterEntraTenantRequest{
			TenantId: tenantID, DisplayName: "Live self-rotation", ClientId: app.AppID, ClientSecret: &secret,
		})
		if res.StatusCode != http.StatusCreated {
			return fmt.Errorf("registering answered %d: %s", res.StatusCode, res.Body)
		}
		registered = decode[api.EntraTenant](t, res)
		return nil
	})
	retry(t, "see Owned-only and the self-ownership", 15*time.Second, 5*time.Minute, func() error {
		h.exec(`UPDATE entra_tenants SET delta_link = NULL, write_mode_checked_at = NULL, owners_refreshed_at = NULL WHERE tenant_id = $1`, tenantID)
		if _, err := h.syncer.Sync(t.Context(), tenantID); err != nil {
			return err
		}
		a := findApp(h.appRegistrations(avery, "live", "name="+name), name)
		mode := h.entraTenant(avery, "live", registered.TenantId).WriteMode.Mode
		if mode == nil || *mode != api.OwnedOnly || a == nil || !a.LookoutIsOwner {
			return fmt.Errorf("write mode %v, app registration %+v", mode, a)
		}
		return nil
	})
	id := h.entraSelfRotationID(tenantID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	return &liveConnection{h: h, avery: avery, admin: g, tenantID: tenantID, app: app, live: live, rotation: id, old: old}
}

// rotate forces a self-rotation. Until the grant reaches the tokens Entra
// issues, Graph refuses addPassword: the rotation fails, and is tried again. It
// returns how many tries it took.
func (c *liveConnection) rotate(t *testing.T) int {
	t.Helper()
	h, id := c.h, c.rotation
	tries := 0
	retry(t, "self-rotate", 30*time.Second, 25*time.Minute, func() error {
		tries++
		h.exec(`UPDATE connection_self_rotations SET failing_since = NULL, consecutive_failures = 0 WHERE id = $1`, id)
		out, err := h.selfRotate(id, true)
		if err != nil {
			return err
		}
		if out != selfrotation.OutcomeRotated {
			return fmt.Errorf("self-rotation %s", out)
		}
		return nil
	})
	return tries
}
