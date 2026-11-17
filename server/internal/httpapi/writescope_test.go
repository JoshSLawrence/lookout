package httpapi_test

// Write scope: Lookout only writes where it should. Every addPassword and
// removePassword goes to an app registration a Team has claimed and bound,
// or to a connection's own app registration for self-rotation; every Key
// Vault call goes to a vault on the allow-list; and client secrets Lookout
// didn't create survive its rotations and cleanups.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// knownGap marks a test of a property that current code is known not to
// hold: an expected failure. violations are what the test found. While
// there are some, the test is skipped, saying so; once there are none, it
// fails, so whoever closes the gap turns the marker into a real guard.
func knownGap(t *testing.T, gap, reason string, violations []string) {
	t.Helper()
	if len(violations) == 0 {
		t.Fatalf("known gap %q no longer reproduces, so the property holds now: remove the knownGap call so this test guards it", gap)
	}
	t.Skipf("KNOWN GAP %s (expected failure): %s\n  %s", gap, reason, strings.Join(violations, "\n  "))
}

// writeRecorder records every call Lookout makes to Entra's addPassword
// and removePassword, and to Key Vault, from the API, the rotator and the
// self-rotator alike. The harness puts it between them and the fakes.
type writeRecorder struct {
	mu    sync.Mutex
	graph []graphWrite
	vault []vaultCall
	flow  string
	// created are the key IDs addPassword answered with, by app
	// registration object ID.
	created map[uuid.UUID][]uuid.UUID
	// judge, if set, says, as each Graph write is made, why it's outside
	// Lookout's write scope, or "".
	judge func(ctx context.Context, w graphWrite) string
	// report, if set, hears of each write the judge finds out of scope, as
	// it's made, so a later Fatal can't hide it.
	report func(w graphWrite)
}

// graphWrite is one addPassword or removePassword call.
type graphWrite struct {
	op string
	// tenantID and clientID are the connection it went through.
	tenantID, clientID uuid.UUID
	objectID           uuid.UUID
	// keyID is removePassword's, or the one addPassword created.
	keyID     uuid.UUID
	flow      string
	violation string
}

func (w graphWrite) String() string {
	return fmt.Sprintf("%s on %s/%s (key %s) through client %s, in %q", w.op, w.tenantID, w.objectID, w.keyID, w.clientID, w.flow)
}

// vaultCall is one Key Vault call, without any value.
type vaultCall struct {
	op, host, name string
	tags           map[string]string
	flow           string
}

func (r *writeRecorder) setFlow(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flow = name
}

func (r *writeRecorder) graphWrites() []graphWrite {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.graph)
}

func (r *writeRecorder) vaultCalls() []vaultCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.vault)
}

// begin judges and records a Graph write before it's made, and returns its
// index.
func (r *writeRecorder) begin(ctx context.Context, op string, c azure.Credentials, objectID, keyID uuid.UUID) int {
	r.mu.Lock()
	w := graphWrite{op: op, tenantID: c.TenantID, clientID: c.ClientID, objectID: objectID, keyID: keyID, flow: r.flow}
	judge, report := r.judge, r.report
	ours := slices.Contains(r.created[objectID], keyID)
	r.mu.Unlock()
	// Removing a client secret this deployment created is always in scope:
	// that's a rotation undoing its own work.
	if judge != nil && (op != "removePassword" || !ours) {
		w.violation = judge(context.WithoutCancel(ctx), w)
	}
	if w.violation != "" && report != nil {
		report(w)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.graph = append(r.graph, w)
	return len(r.graph) - 1
}

func (r *writeRecorder) judging() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.judge != nil
}

// createdKey records a client secret the addPassword call i created: the
// one it answered with, or one it created though its answer was lost.
func (r *writeRecorder) createdKey(i int, objectID, keyID uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.graph[i].keyID == uuid.Nil {
		r.graph[i].keyID = keyID
	}
	if r.created == nil {
		r.created = map[uuid.UUID][]uuid.UUID{}
	}
	r.created[objectID] = append(r.created[objectID], keyID)
}

func (r *writeRecorder) vaultCall(op string, v azure.VaultURI, name string, tags map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.vault = append(r.vault, vaultCall{op: op, host: v.Host(), name: name, tags: maps.Clone(tags), flow: r.flow})
}

type scopeGraph struct {
	azure.Graph
	r *writeRecorder
}

func (g scopeGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return scopeTenantGraph{TenantGraph: g.Graph.Tenant(c), creds: c, r: g.r}
}

type scopeTenantGraph struct {
	azure.TenantGraph
	creds azure.Credentials
	r     *writeRecorder
}

// AddPassword records the client secret it creates. While judging, it also
// reads the app registration before and after, so that when Graph creates
// one but loses the answer, the recorder still knows Lookout created it.
// Tests run their flows one at a time, so nothing else adds one between.
func (t scopeTenantGraph) AddPassword(ctx context.Context, objectID uuid.UUID, displayName string, end time.Time) (azure.NewClientSecret, error) {
	i := t.r.begin(ctx, "addPassword", t.creds, objectID, uuid.Nil)
	var before []uuid.UUID
	judging := t.r.judging()
	if judging {
		if app, err := t.Application(ctx, objectID); err == nil {
			before = clientSecretKeyIDs(app)
		}
	}
	s, err := t.TenantGraph.AddPassword(ctx, objectID, displayName, end)
	switch {
	case err == nil:
		t.r.createdKey(i, objectID, s.KeyID)
	case judging && before != nil:
		if app, readErr := t.Application(context.WithoutCancel(ctx), objectID); readErr == nil {
			for _, k := range clientSecretKeyIDs(app) {
				if !slices.Contains(before, k) {
					t.r.createdKey(i, objectID, k)
				}
			}
		}
	}
	return s, err
}

func (t scopeTenantGraph) RemovePassword(ctx context.Context, objectID, keyID uuid.UUID) error {
	t.r.begin(ctx, "removePassword", t.creds, objectID, keyID)
	return t.TenantGraph.RemovePassword(ctx, objectID, keyID)
}

type scopeKeyVault struct {
	azure.KeyVault
	r *writeRecorder
}

func (k scopeKeyVault) Tenant(c azure.Credentials) azure.TenantKeyVault {
	return scopeTenantKeyVault{TenantKeyVault: k.KeyVault.Tenant(c), r: k.r}
}

type scopeTenantKeyVault struct {
	azure.TenantKeyVault
	r *writeRecorder
}

func (t scopeTenantKeyVault) Check(ctx context.Context, v azure.VaultURI, name string) (azure.SecretState, error) {
	t.r.vaultCall("check", v, name, nil)
	return t.TenantKeyVault.Check(ctx, v, name)
}

func (t scopeTenantKeyVault) SetSecret(ctx context.Context, v azure.VaultURI, name string, value logging.Secret, expires time.Time, tags map[string]string) error {
	t.r.vaultCall("setSecret", v, name, tags)
	return t.TenantKeyVault.SetSecret(ctx, v, name, value, expires, tags)
}

// graphWriteScope says why a Graph write is outside Lookout's write scope,
// from the database as it is when the write is made, or "" if it's in
// scope: through the Entra connection of the app registration's own Entra
// tenant, to an app registration that's either a connection's own (for
// self-rotation) or claimed by a Team and bound by a Rotation binding. A
// removePassword must also name a client secret Lookout tracks as
// superseded there, by a Rotation binding or a self-rotation. The recorder
// doesn't ask about client secrets this deployment created itself: they're
// always Lookout's to remove.
func (h *harness) graphWriteScope(ctx context.Context, w graphWrite) string {
	if app := h.appWriteScope(ctx, w); app != "" {
		return app
	}
	if w.op != "removePassword" {
		return ""
	}
	var tracked bool
	err := h.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM binding_client_secrets m JOIN app_registrations a ON a.id = m.app_registration_id
				WHERE a.entra_tenant_id = $1 AND a.object_id = $2 AND m.key_id = $3 AND m.role = 'superseded')
			OR EXISTS (SELECT 1 FROM connection_superseded_client_secrets x
				WHERE x.entra_tenant_id = $1 AND x.object_id = $2 AND x.key_id = $3)`,
		w.tenantID, w.objectID, w.keyID,
	).Scan(&tracked)
	switch {
	case err != nil:
		return "couldn't check: " + err.Error()
	case !tracked:
		return "removes a client secret Lookout neither created nor tracks as superseded"
	}
	return ""
}

// appWriteScope is graphWriteScope's check of the app registration.
func (h *harness) appWriteScope(ctx context.Context, w graphWrite) string {
	var s struct {
		throughConnection, claimed, bound, entraConnection, mailConnection bool
	}
	err := h.pool.QueryRow(ctx, `
		SELECT t.client_id = $2,
			EXISTS (SELECT 1 FROM claims c WHERE c.app_registration_id = a.id AND c.organization_id = a.organization_id),
			EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id AND b.organization_id = a.organization_id),
			a.app_id = t.client_id,
			EXISTS (SELECT 1 FROM mail_connections m WHERE m.organization_id = a.organization_id
				AND m.tenant_id = a.entra_tenant_id AND m.client_id = a.app_id)
		FROM app_registrations a
		JOIN entra_tenants t ON t.tenant_id = a.entra_tenant_id AND t.organization_id = a.organization_id
		WHERE a.entra_tenant_id = $1 AND a.object_id = $3`,
		w.tenantID, w.clientID, w.objectID,
	).Scan(&s.throughConnection, &s.claimed, &s.bound, &s.entraConnection, &s.mailConnection)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "no Organization mirrors this app registration in a registered Entra tenant"
	case err != nil:
		return "couldn't check: " + err.Error()
	case !s.throughConnection:
		return "not through the Entra connection of the app registration's own Entra tenant"
	case s.entraConnection || s.mailConnection:
		return ""
	case !s.claimed:
		return "no Team claims the app registration"
	case !s.bound:
		return "no Rotation binding binds the app registration"
	}
	return ""
}

// workerSweep does everything the worker would do now: the jobs queued so
// far, then each rotation, cleanup and self-rotation look the schedulers
// find due.
func (h *harness) workerSweep() {
	h.t.Helper()
	ctx := h.t.Context()
	h.rotateAll()
	h.cleanAll()
	due, err := bindings.DueBindings(ctx, dbqOf(h))
	if err != nil {
		h.t.Fatal(err)
	}
	for _, id := range due {
		_, _ = h.rotator.Rotate(ctx, id)
	}
	cleanups, err := bindings.DueCleanups(ctx, dbqOf(h), h.rotator.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, id := range cleanups {
		_, _ = h.rotator.Cleanup(ctx, id)
	}
	looks, err := selfrotation.Due(ctx, dbqOf(h))
	if err != nil {
		h.t.Fatal(err)
	}
	for _, id := range looks {
		_, _ = h.selfRotator.Check(ctx, id, false)
	}
}

// wantRefused checks that a request was refused, whatever the reason.
func wantRefused(t *testing.T, res *response) {
	t.Helper()
	if res.StatusCode < 400 {
		t.Errorf("%s %s: status %d, want a refusal\n%s", res.method, res.path, res.StatusCode, res.Body)
	}
}

// TestEveryGraphWriteIsOnAClaimedAppRegistration runs every flow that
// writes to Entra, and requests that try to make Lookout write where it
// mustn't, through one recorder. Each addPassword and removePassword is
// judged as it's made: it must go through the Entra connection of the app
// registration's own Entra tenant, to an app registration a Team claims
// and a Rotation binding binds, or to a connection's own app registration.
// Removing a client secret Lookout itself created is always allowed. Each
// flow must make Graph writes, or, for the refused ones and those whose
// binding went away, none at all.
func TestEveryGraphWriteIsOnAClaimedAppRegistration(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	h.writes.judge = h.graphWriteScope
	h.writes.report = func(w graphWrite) { t.Errorf("out of scope: %s: %s", w, w.violation) }
	vault := vaultURI(t, testVault)

	flow := func(name string, wantWrites bool, run func()) {
		t.Helper()
		before := len(h.writes.graphWrites())
		h.writes.setFlow(name)
		run()
		h.workerSweep()
		made := h.writes.graphWrites()[before:]
		switch {
		case wantWrites && len(made) == 0:
			t.Errorf("flow %q made no Graph write, so it no longer exercises what it should", name)
		case !wantWrites && len(made) > 0:
			t.Errorf("flow %q made %d Graph write(s), want none: %v", name, len(made), made)
		}
		h.writes.setFlow("")
	}

	var b api.RotationBinding
	rotate := func(appID, bindingID uuid.UUID) {
		t.Helper()
		wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(appID, bindingID)+"/rotate", nil), http.StatusAccepted)
	}

	// --- Flows that write ----------------------------------------------
	flow("create a binding, which rotates at once", true, func() {
		b = o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	})
	flow("forced rotation", true, func() {
		rotate(o.hr.Id, b.Id)
		o.mustRotate()
	})
	flow("scheduled cleanup of expired superseded client secrets", true, func() {
		h.rotator.Now = func() time.Time { return time.Now().AddDate(0, 0, 210) }
		h.workerSweep()
		h.rotator.Now = time.Now
	})
	flow("forced cleanup", true, func() {
		rotate(o.hr.Id, b.Id)
		o.mustRotate()
		old := o.binding(o.hr.Id, b.Id).SupersededClientSecrets[0]
		wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId),
			api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	})
	flow("a Key Vault write fails, so the rotation removes its client secret", true, func() {
		h.keyVault.FailWrites(vault.Name, azure.KeyVaultForbidden)
		rotate(o.hr.Id, b.Id)
		if err := h.rotateAll()[b.Id]; err == nil {
			t.Error("the rotation succeeded though its Key Vault write failed")
		}
		h.keyVault.FailWrites(vault.Name, "")
	})
	flow("Graph's addPassword answer is lost, so the rotation finds and removes its client secret", true, func() {
		h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		rotate(o.hr.Id, b.Id)
		if err := h.rotateAll()[b.Id]; err == nil {
			t.Error("the rotation succeeded though addPassword's answer was lost")
		}
	})
	flow("repair a broken binding", true, func() {
		rotate(o.hr.Id, b.Id)
		o.mustRotate()
		o.breakBinding(o.hr, o.binding(o.hr.Id, b.Id))
		if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken {
			t.Fatalf("the binding didn't break: %+v", got)
		}
		rotate(o.hr.Id, b.Id)
		o.mustRotate()
	})

	// --- Requests that must make Lookout write nowhere -----------------
	flow("bind an app registration no Team claims", false, func() {
		wantRefused(t, o.createBinding(o.avery, o.export, "export", api.CreateRotationBindingRequest{}))
		wantRefused(t, o.createBinding(o.avery, o.website, "website", api.CreateRotationBindingRequest{}))
	})
	flow("bind a connection's app registration", false, func() {
		wantRefused(t, o.createBinding(o.avery, o.conn, "Lookout connection", api.CreateRotationBindingRequest{}))
	})
	flow("bind another Team's app registration", false, func() {
		wantRefused(t, o.createBinding(o.dana, o.hr, "hr-portal", api.CreateRotationBindingRequest{
			ClientSecretId: o.detail(o.hr.Id).AppRegistration.ClientSecrets[0].Id,
		}))
	})
	flow("claim without Entra ownership, then bind", false, func() {
		wantError(t, h.claim(o.blake, o.export.Id, o.payments.Id), http.StatusForbidden, "not_entra_owner")
		wantRefused(t, o.createBinding(o.blake, o.export, "export", api.CreateRotationBindingRequest{}))
	})
	flow("rotate or clean up a binding through another app registration", false, func() {
		wantRefused(t, h.call(o.avery, http.MethodPost, bindingPath(o.payroll.Id, b.Id)+"/rotate", nil))
		wantRefused(t, h.call(o.avery, http.MethodPost, bindingPath(o.export.Id, b.Id)+"/rotate", nil))
		current := o.binding(o.hr.Id, b.Id).CurrentClientSecret.KeyId
		confirm := api.ForceCleanupRequest{ConfirmAppRegistrationName: o.payroll.DisplayName}
		wantRefused(t, h.call(o.avery, http.MethodPost, cleanupPath(o.payroll.Id, b.Id, current), confirm))
	})
	flow("force a cleanup of a client secret no binding supersedes", false, func() {
		confirm := api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}
		current := o.binding(o.hr.Id, b.Id).CurrentClientSecret.KeyId
		for _, key := range []uuid.UUID{current, keyOf(t, o.build, "ci-next"), keyOf(t, o.payroll, "payroll-prod"), uuid.New()} {
			wantRefused(t, h.call(o.avery, http.MethodPost, cleanupPath(o.hr.Id, b.Id, key), confirm))
		}
	})
	flow("release with a rotation queued", false, func() {
		wantStatus(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{}), http.StatusCreated)
		wantStatus(t, h.release(o.blake, o.build.Id), http.StatusOK)
	})
	flow("delete a Team with a rotation queued", false, func() {
		wantStatus(t, h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)
		wantStatus(t, o.createBinding(o.dana, o.payroll, "payroll-prod", api.CreateRotationBindingRequest{}), http.StatusCreated)
		wantStatus(t, h.call(o.dana, http.MethodPost, teamPath("contoso", o.ops.Id)+"/delete",
			api.DeleteTeamRequest{ConfirmName: "Operations"}), http.StatusNoContent)
	})

	// --- Self-rotation -------------------------------------------------
	flow("Entra connection self-rotation, and removing what it superseded", true, func() {
		id := h.entraSelfRotationID(o.contoso)
		h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
		h.shiftClock(200)
		if _, err := h.selfRotate(id, false); err != nil {
			t.Errorf("self-rotation after the old client secret expired: %v", err)
		}
		h.selfRotator.Now = time.Now
	})
	flow("Mail connection self-rotation", true, func() {
		mailApp := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: "Lookout mail"})
		created, err := h.graph.Tenant(azure.FakeConnection(o.contoso)).AddPassword(t.Context(), mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
		if err != nil {
			t.Fatal(err)
		}
		value := created.Value.Reveal()
		wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
			TenantId: o.contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
		}), http.StatusOK)
		h.sync(o.contoso)
		h.mustSelfRotate(h.mailSelfRotationID(o.orgID), true, selfrotation.OutcomeRotated)
	})

	// Each out-of-scope write was reported as it was made.
	writes := h.writes.graphWrites()
	ops := map[string]int{}
	stray := 0
	for _, w := range writes {
		ops[w.op]++
		if w.violation != "" {
			stray++
		}
	}
	if ops["addPassword"] == 0 || ops["removePassword"] == 0 {
		t.Errorf("Graph writes seen: %v, want both addPassword and removePassword", ops)
	}
	vaultCalls := h.writes.vaultCalls()
	for _, c := range vaultCalls {
		if _, err := azure.ParseVaultURI("https://"+c.host+"/", nil); err != nil {
			stray++
			t.Errorf("Key Vault %s of %s/%s, in %q, isn't on the allow-list: %v", c.op, c.host, c.name, c.flow, err)
		}
	}
	t.Logf("%d Graph writes (%v) and %d Key Vault calls; %d out of scope", len(writes), ops, len(vaultCalls), stray)
}

// TestWriteScopeJudgeCatchesStrayWrites checks the judge itself, so
// TestEveryGraphWriteIsOnAClaimedAppRegistration can't pass by accepting
// everything: writes made past Lookout's services, straight through the
// recorder, to app registrations outside the write scope, are each caught.
func TestWriteScopeJudgeCatchesStrayWrites(t *testing.T) {
	o := newClaimsOrg(t)
	h := o.h
	h.writes.judge = h.graphWriteScope
	ctx := t.Context()
	end := time.Now().AddDate(0, 0, 30)
	through := func(tenantID uuid.UUID) azure.TenantGraph {
		return scopeGraph{Graph: h.graph, r: h.writes}.Tenant(azure.FakeConnection(tenantID))
	}
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	for _, tc := range []struct {
		name     string
		tenant   uuid.UUID
		objectID uuid.UUID
		want     string
	}{
		{"unclaimed", o.contoso, o.export.ObjectId, "no Team claims"},
		{"claimed but not bound", o.contoso, o.hr.ObjectId, "no Rotation binding"},
		{"not mirrored", o.contoso, uuid.New(), "no Organization mirrors"},
		{"another tenant's connection", azure.FakeTenants[1].TenantID, o.hr.ObjectId, "no Organization mirrors"},
	} {
		before := len(h.writes.graphWrites())
		_, _ = through(tc.tenant).AddPassword(ctx, tc.objectID, "stray", end)
		_ = through(tc.tenant).RemovePassword(ctx, tc.objectID, uuid.New())
		made := h.writes.graphWrites()[before:]
		if len(made) != 2 {
			t.Fatalf("%s: recorded %d writes, want 2", tc.name, len(made))
		}
		for _, w := range made {
			if !strings.Contains(w.violation, tc.want) {
				t.Errorf("%s: %s judged %q, want %q", tc.name, w, w.violation, tc.want)
			}
		}
	}
	// Through credentials other than the tenant's Entra connection, such
	// as the Mail connection's.
	before := len(h.writes.graphWrites())
	other := azure.Credentials{TenantID: o.contoso, ClientID: uuid.New(), ClientSecret: logging.Secret("not-a-real-secret")}
	_, _ = scopeGraph{Graph: h.graph, r: h.writes}.Tenant(other).AddPassword(ctx, o.conn.ObjectId, "stray", end)
	if w := h.writes.graphWrites()[before]; !strings.Contains(w.violation, "not through the Entra connection") {
		t.Errorf("a write through other credentials judged %q", w.violation)
	}
	// The connection's own app registration is in scope, and so is removing
	// what Lookout created there.
	before = len(h.writes.graphWrites())
	created, err := through(o.contoso).AddPassword(ctx, o.conn.ObjectId, "self", end)
	if err != nil {
		t.Fatal(err)
	}
	if err := through(o.contoso).RemovePassword(ctx, o.conn.ObjectId, created.KeyID); err != nil {
		t.Fatal(err)
	}
	for _, w := range h.writes.graphWrites()[before:] {
		if w.violation != "" {
			t.Errorf("%s judged %q, want in scope", w, w.violation)
		}
	}

	// Per client secret: on an app registration in scope, removing one
	// Lookout neither created nor tracks as superseded isn't: the
	// connection's stored client secret, or a bound app registration's
	// current one.
	res := h.call(o.blake, http.MethodPost, bindingsPath(o.hr.Id), api.CreateRotationBindingRequest{
		ClientSecretId: secretID(t, o.hr, "hr-portal"), VaultUri: testVault, KeyVaultSecretName: "hr-portal", AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	for name, target := range map[string]struct{ objectID, keyID uuid.UUID }{
		"the connection's stored client secret": {o.conn.ObjectId, keyOf(t, o.conn, "Lookout connection")},
		"a binding's current client secret":     {o.hr.ObjectId, keyOf(t, o.hr, "hr-portal")},
	} {
		before := len(h.writes.graphWrites())
		_ = through(o.contoso).RemovePassword(ctx, target.objectID, target.keyID)
		if w := h.writes.graphWrites()[before]; !strings.Contains(w.violation, "neither created nor tracks") {
			t.Errorf("removing %s judged %q", name, w.violation)
		}
	}
}

// TestRotationRechecksTheVaultAllowList covers a binding whose vault URI
// stopped being allowed after it was created, such as when an extra DNS
// suffix is taken out of the config: its next rotation calls neither Graph
// nor that vault.
func TestRotationRechecksTheVaultAllowList(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	// A URI the database's own check accepts, under a suffix Lookout
	// doesn't allow.
	h.exec(`UPDATE rotation_bindings SET vault_uri = 'https://contoso-payments.vault.example.net/' WHERE id = $1`, b.Id)

	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "no longer allows this vault URI") {
		t.Errorf("rotation = %v, want a failure saying the vault URI isn't allowed", err)
	}
	if n := len(h.writes.graphWrites()); n != 0 {
		t.Errorf("%d Graph writes for a binding whose vault isn't allowed", n)
	}
	for _, c := range h.writes.vaultCalls() {
		if c.op == "setSecret" || strings.HasSuffix(c.host, ".example.net") {
			t.Errorf("Key Vault %s of %s/%s for a binding whose vault isn't allowed", c.op, c.host, c.name)
		}
	}
}

// TestRotationRechecksKeyVaultTagsBeforeWriting covers a Key Vault secret
// that, after its binding was created, gets a new latest version tagged
// for another app registration: by another Lookout deployment, another
// tool, or a person. Writing over it would replace that app
// registration's credential, which the binding refused to do when it was
// created or moved (409 key_vault_secret_in_use), so the property is that
// every write checks it, not only the first.
func TestRotationRechecksKeyVaultTagsBeforeWriting(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	other := map[string]string{azure.TagAppID: o.export.AppId.String(), azure.TagTenantID: o.contoso.String(), azure.TagKeyID: uuid.NewString()}
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, other)

	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	_ = h.rotateAll()

	var violations []string
	versions := h.keyVault.Versions(vault, b.KeyVaultSecretName)
	if latest := versions[len(versions)-1]; latest.Tags[azure.TagAppID] != o.export.AppId.String() {
		violations = append(violations, fmt.Sprintf("the rotation wrote a new version (lookout-app-id %s) over the latest one, tagged for %s",
			latest.Tags[azure.TagAppID], o.export.AppId))
	}
	knownGap(t, "rotation-skips-key-vault-tag-check",
		"bindings.Rotator.Rotate calls SetSecret without checking the latest version's lookout-app-id tag; only creating or moving a binding checks it (bindings.Service.precheck)",
		violations)
}

// lookalike adds a client secret to an app registration that Lookout
// didn't create, named as a rotation of keyVaultSecretName today would
// name its own, and expiring when that rotation's would, with the
// built-in 180-day Lifetime.
func (o *bindingsOrg) lookalike(objectID uuid.UUID, keyVaultSecretName string) azure.ClientSecret {
	o.h.t.Helper()
	return o.h.graph.AddClientSecret(o.contoso, objectID, azure.FakeCredential{
		DisplayName: "Lookout: " + keyVaultSecretName + " " + time.Now().UTC().Format(time.DateOnly), Lifetime: 180 * 24 * time.Hour,
	})
}

// TestRotationAndCleanupSpareLookalikes covers client secrets on a bound
// app registration that look like Lookout's, by name and expiry, but that
// Lookout didn't create: ordinary rotations and cleanups, scheduled or
// forced, never touch them, even once they've expired.
func TestRotationAndCleanupSpareLookalikes(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	same := o.lookalike(o.hr.ObjectId, b.KeyVaultSecretName)
	expired := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "Lookout: " + b.KeyVaultSecretName + " 2020-01-01", Lifetime: -time.Hour})
	h.sync(o.contoso)

	for range 2 {
		wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
		o.mustRotate()
	}
	old := o.binding(o.hr.Id, b.Id).SupersededClientSecrets[0]
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	h.workerSweep()
	h.rotator.Now = func() time.Time { return time.Now().AddDate(0, 0, 400) }
	defer func() { h.rotator.Now = time.Now }()
	h.workerSweep()

	left := o.inEntra(o.hr.ObjectId)
	for name, key := range map[string]uuid.UUID{"named and expiring like a rotation's": same.KeyID, "named like an old rotation's, expired": expired.KeyID} {
		if !slices.Contains(left, key) {
			t.Errorf("the client secret %s, which Lookout didn't create, was removed", name)
		}
	}
	for _, w := range h.writes.graphWrites() {
		if w.op == "removePassword" && (w.keyID == same.KeyID || w.keyID == expired.KeyID) {
			t.Errorf("removePassword on a lookalike: %s", w)
		}
	}
	if len(h.writes.graphWrites()) == 0 {
		t.Fatal("no Graph writes: the test exercised nothing")
	}
}

// TestOrphanHandlingSparesLookalikes covers the orphan handling of a
// rotation whose addPassword answer Graph lost: it looks for the client
// secret it may have created, by the display name and expiry it asked
// for, and removes it. A client secret someone else made on the same app
// registration, with that name and a similar expiry, isn't Lookout's, so
// it isn't an Orphaned client secret (GLOSSARY) and must survive.
//
// Current main matches on the name and an expiry within an hour, so it
// removes the lookalike too. PR #95 (Orphaned client secrets) matches
// recorded addPassword attempts instead, and also requires the client
// secret to start within minutes of the attempt; the lookalike here
// started a day earlier, so after #95 this should pass, and knownGap will
// say so.
func TestOrphanHandlingSparesLookalikes(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	look := o.lookalike(o.hr.ObjectId, b.KeyVaultSecretName)
	// The judge, which also lets the recorder learn the client secret
	// Graph creates without saying so.
	h.writes.judge = h.graphWriteScope
	others := slices.DeleteFunc(o.inEntra(o.hr.ObjectId), func(k uuid.UUID) bool { return k == look.KeyID })

	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	if err := h.rotateAll()[b.Id]; err == nil {
		t.Fatal("the rotation succeeded though addPassword's answer was lost")
	}

	// Orphan handling works for the real orphan: the client secret Graph
	// created without saying so is removed.
	writes := h.writes.graphWrites()
	if len(writes) == 0 || writes[0].op != "addPassword" || writes[0].keyID == uuid.Nil {
		t.Fatalf("Graph writes = %v, want first an addPassword whose client secret the recorder found", writes)
	}
	orphan := writes[0].keyID
	left := o.inEntra(o.hr.ObjectId)
	if slices.Contains(left, orphan) {
		t.Errorf("the orphan %s, which Graph created without saying so, is still in Entra", orphan)
	}
	// Every other client secret is untouched, and the only removals are
	// of the orphan and, the known gap, the lookalike.
	for _, k := range others {
		if !slices.Contains(left, k) {
			t.Errorf("client secret %s, neither the orphan nor the lookalike, was removed", k)
		}
	}
	var violations []string
	for _, w := range writes[1:] {
		switch {
		case w.op == "removePassword" && w.keyID == orphan:
			if w.violation != "" {
				t.Errorf("removing the orphan judged out of scope: %s", w.violation)
			}
		case w.op == "removePassword" && w.keyID == look.KeyID:
			violations = append(violations, fmt.Sprintf("removePassword on the lookalike %s, named %q (%s)", look.KeyID, *look.DisplayName, w.violation))
		default:
			t.Errorf("unexpected Graph write: %s", w)
		}
	}
	if !slices.Contains(left, look.KeyID) && len(violations) == 0 {
		t.Errorf("the lookalike %s is gone from Entra, though Lookout never removed it", look.KeyID)
	}
	knownGap(t, "orphan-handling-removes-lookalikes",
		"bindings.Rotator.findOrphans treats any untracked client secret with the attempt's display name and an expiry within an hour as the rotation's own (fixed by PR #95's attempt records and start-time window)",
		violations)
}

// TestInterruptedRotationSparesLookalikes covers a rotation that was
// interrupted after addPassword: the next one looks for what it created,
// by the display name and expiry it recorded, and tracks it as
// superseded, so a cleanup deletes it from Entra once it expires, or at
// once if a Team owner forces it. A lookalike Lookout didn't create must
// never be tracked, and so never deleted.
//
// Current main tracks the lookalike. PR #95's attempt records and
// start-time window change how the interrupted attempt's client secret is
// found; recheck this test once it lands.
func TestInterruptedRotationSparesLookalikes(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	look := o.lookalike(o.hr.ObjectId, b.KeyVaultSecretName)
	// A rotation took its lease an hour ago, asking for that name and
	// expiry, and was interrupted before it called Graph.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 hour',
		rotation_attempt_name = $2, rotation_attempt_end = $3, rotation_requested_at = now() - interval '1 hour' WHERE id = $1`,
		b.Id, *look.DisplayName, look.End.Add(-10*time.Minute))

	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotation after the interruption: %s, %v", out, err)
	}
	var violations []string
	for _, s := range o.binding(o.hr.Id, b.Id).SupersededClientSecrets {
		if s.KeyId == look.KeyID {
			violations = append(violations, fmt.Sprintf("the lookalike %s is tracked as superseded", look.KeyID))
			// A Team owner may now delete it from Entra at once.
			wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, look.KeyID),
				api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
			h.cleanAll()
		}
	}
	if !slices.Contains(o.inEntra(o.hr.ObjectId), look.KeyID) {
		violations = append(violations, "and a forced cleanup removed it from Entra")
	}
	knownGap(t, "interrupted-rotation-adopts-lookalikes",
		"bindings.Rotator.findOrphans, recovering an interrupted rotation, tracks any untracked client secret with the recorded display name and an expiry within an hour as superseded, so cleanup later deletes it",
		violations)
}

// TestClaimRulesGateEveryWrite covers ADR-0004 end to end: a Team owner
// who isn't one of an app registration's Entra owners can't claim it, so
// can't bind it or make Lookout write to it, whichever app registration,
// Entra tenant or Team they name; the mirrored owners don't count once
// Entra says otherwise; and a claim request approved after the app
// registration was claimed by another Team, or deleted in Entra, or after
// the requesting Team was deleted, claims nothing.
func TestClaimRulesGateEveryWrite(t *testing.T) {
	o := newClaimsOrg(t)
	h := o.h
	h.writes.judge = h.graphWriteScope
	h.writes.report = func(w graphWrite) { t.Errorf("out of scope: %s: %s", w, w.violation) }

	// Blake owns Payments, and is an Entra owner of HR Portal, Build
	// Pipeline and Legacy CRM; Dana owns Operations, and of these is an
	// Entra owner of none.
	for _, tc := range []struct {
		who  *browser
		team uuid.UUID
		app  api.AppRegistration
	}{
		{o.blake, o.payments.Id, o.payroll},
		{o.blake, o.payments.Id, o.export},
		{o.blake, o.payments.Id, o.fabrOrders},
		{o.blake, o.payments.Id, o.website},
		{o.dana, o.ops.Id, o.hr},
		{o.dana, o.ops.Id, o.build},
		{o.dana, o.ops.Id, o.payroll},
		{o.dana, o.ops.Id, o.fabrOrders},
	} {
		res := h.claim(tc.who, tc.app.Id, tc.team)
		if res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusConflict {
			t.Errorf("claim of %s for %s: status %d, want a refusal\n%s", tc.app.DisplayName, tc.team, res.StatusCode, res.Body)
		}
	}
	// Blake's Entra ownership of Legacy CRM was removed since the last
	// sync, so the mirror is stale: refused.
	h.graph.SetOwners(o.contoso, o.crm.ObjectId, nil)
	wantError(t, h.claim(o.blake, o.crm.Id, o.payments.Id), http.StatusForbidden, "not_entra_owner")
	if n := h.count(`SELECT count(*) FROM claims`); n != 0 {
		t.Fatalf("%d claims after refused claims", n)
	}

	// Approving claim requests that no longer hold.
	request := func(b *browser, app api.AppRegistration, team uuid.UUID) uuid.UUID {
		t.Helper()
		res := h.requestClaim(b, app.Id, team, "We run it.")
		wantStatus(t, res, http.StatusCreated)
		return decode[api.ClaimRequest](t, res).Id
	}
	// Claimed by another Team meanwhile.
	exportReq := request(o.dana, o.export, o.ops.Id)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.payments.Id), http.StatusOK)
	wantRefused(t, h.decideClaimRequest(o.avery, exportReq, "approve", ""))
	// Deleted in Entra meanwhile.
	payrollReq := request(o.dana, o.payroll, o.ops.Id)
	h.graph.RemoveApplication(o.contoso, o.payroll.ObjectId)
	h.sync(o.contoso)
	wantRefused(t, h.decideClaimRequest(o.avery, payrollReq, "approve", ""))
	// The requesting Team was deleted meanwhile.
	crmReq := request(o.dana, o.crm, o.ops.Id)
	wantStatus(t, h.call(o.dana, http.MethodPost, teamPath("contoso", o.ops.Id)+"/delete",
		api.DeleteTeamRequest{ConfirmName: "Operations"}), http.StatusNoContent)
	wantRefused(t, h.decideClaimRequest(o.avery, crmReq, "approve", ""))

	var claimed []string
	rows, err := h.pool.Query(t.Context(), `SELECT a.display_name || ' by ' || t.name FROM claims c
		JOIN app_registrations a ON a.id = c.app_registration_id JOIN teams t ON t.id = c.team_id ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(claimed, []string{"Contoso Data Export by Payments"}) {
		t.Errorf("claims = %v, want only the Organization admin's", claimed)
	}
	h.workerSweep()
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
		t.Errorf("%d Rotation bindings", n)
	}
	if w := h.writes.graphWrites(); len(w) != 0 {
		t.Errorf("Graph writes: %v", w)
	}
}
