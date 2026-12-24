package httpapi_test

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// A Rotation binding that starts with a new client secret (#298, slices 2
// and 3): Create saves it with no current client secret and queues a
// rotation, and that first rotation, in the worker, creates the client
// secret and writes it to the Key Vault secret as any rotation does.

// hrName is the Key Vault secret name createBinding gives HR Portal's
// bindings.
const hrName = "contoso-hr-portal-client-secret"

// startFresh is a request to create a binding with a new client secret.
func startFresh() api.CreateRotationBindingRequest {
	return api.CreateRotationBindingRequest{StartFrom: new(api.New)}
}

// hrInEntra are the key IDs of HR Portal's client secrets in Entra.
func (o *bindingsOrg) hrInEntra() []uuid.UUID {
	for _, a := range o.h.graph.Applications(o.contoso) {
		if a.ObjectID == o.hr.ObjectId {
			ids := make([]uuid.UUID, len(a.ClientSecrets))
			for i, s := range a.ClientSecrets {
				ids[i] = s.KeyID
			}
			return ids
		}
	}
	return nil
}

// wantAwaitingFirst checks b has no client secret yet.
func wantAwaitingFirst(t *testing.T, what string, b api.RotationBinding) {
	t.Helper()
	if !b.AwaitingFirstClientSecret || b.CurrentClientSecret != nil || len(b.SupersededClientSecrets) != 0 || !b.RotationQueued {
		t.Errorf("%s: awaiting %v, current %+v, %d superseded, queued %v; want it to await its first client secret, queued",
			what, b.AwaitingFirstClientSecret, b.CurrentClientSecret, len(b.SupersededClientSecrets), b.RotationQueued)
	}
}

// newFreshOrg is a waitingOrg whose binding of HR Portal starts with a new
// client secret, into a Key Vault secret that has a version tagged as HR
// Portal's if versioned, and that doesn't exist otherwise.
func newFreshOrg(t *testing.T, versioned bool) *waitingOrg {
	t.Helper()
	o := &waitingOrg{bindingsOrg: newBindingsOrg(t)}
	h := o.h
	o.graph = &selfRotationGraph{Graph: h.graph}
	h.rotator = o.rotatorWith(propagationWait)
	h.bindings.PropagationWait = propagationWait
	if versioned {
		h.keyVault.SeedSecret(vaultURI(t, testVault), hrName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	}
	res := o.createBinding(o.blake, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	o.b = decode[api.RotationBinding](t, res)
	wantAwaitingFirst(t, "created", o.b)
	return o
}

// TestCreateBindingWithANewClientSecret covers the whole of it: Create calls
// neither Entra nor the vault's write, and leaves HR Portal's client secret
// alone; the worker's first rotation creates one, writes it to the new Key
// Vault secret at once, and makes it current, superseding nothing. Each
// step is audited, and Rotated says it's the first.
func TestCreateBindingWithANewClientSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	since := h.lastAuditID()
	existing := secretID(t, o.hr, "hr-portal")
	before := o.hrInEntra()

	res := o.createBinding(o.blake, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	wantAwaitingFirst(t, "created", b)
	if b.State != api.Active || b.LastError != nil || b.Rotation != nil || b.KeyVaultSecretName != hrName {
		t.Errorf("created = %+v", b)
	}
	if h.graph.PasswordsAdded(o.contoso) != 0 || len(h.keyVault.AllValues()) != 0 {
		t.Error("creating the binding called Graph or wrote to Key Vault: that's the worker's first rotation")
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding'`); n != 1 {
		t.Errorf("%d rotations queued, want 1", n)
	}
	// HR Portal's client secret stays unmanaged.
	d := o.detail(o.hr.Id)
	if len(d.AppRegistration.ClientSecrets) != 1 || d.AppRegistration.ClientSecrets[0].Id != existing || d.AppRegistration.ClientSecrets[0].Managed {
		t.Errorf("client secrets after creating = %+v, want hr-portal, unmanaged", d.AppRegistration.ClientSecrets)
	}
	if len(d.Bindings) != 1 || !d.Bindings[0].AwaitingFirstClientSecret {
		t.Errorf("the app registration lists %+v", d.Bindings)
	}
	created := h.lastDetails(audit.BindingCreated, since)
	if created["startedFrom"] != "new" || created["adopted"] != false || created["clientSecretKeyId"] != nil || created["clientSecret"] != nil ||
		created["keyVaultSecretName"] != hrName {
		t.Errorf("rotation_binding.created details = %v", created)
	}

	// The worker's first rotation.
	o.mustRotate()
	now := time.Now().UTC()
	got := o.binding(o.hr.Id, b.Id)
	if got.AwaitingFirstClientSecret || got.CurrentClientSecret == nil || got.RotationQueued || got.LastRotatedAt == nil ||
		len(got.SupersededClientSecrets) != 0 || got.State != api.Active || got.Warning != nil {
		t.Fatalf("after the first rotation: %+v", got)
	}
	current := *got.CurrentClientSecret
	wantName := regexp.MustCompile(`^Lookout: ` + hrName + ` ` + now.Format(time.DateOnly) + ` · [0-9a-f]{8}$`)
	if current.DisplayName == nil || !wantName.MatchString(*current.DisplayName) || current.ClientSecretId == nil ||
		current.EndAt == nil || current.EndAt.Sub(now.AddDate(0, 0, 180)).Abs() > time.Minute {
		t.Errorf("first client secret = %+v, want %q expiring in 180 days, mirrored", current, wantName)
	}
	// One client secret added in Entra, and hr-portal left there.
	after := o.hrInEntra()
	if len(after) != len(before)+1 || !slices.Contains(after, current.KeyId) || h.graph.PasswordsAdded(o.contoso) != 1 || h.graph.PasswordsRemoved(o.contoso) != 0 {
		t.Errorf("Entra has %v, was %v; added %d, removed %d", after, before, h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso))
	}
	d = o.detail(o.hr.Id)
	for _, s := range d.AppRegistration.ClientSecrets {
		if s.Managed != (s.KeyId == current.KeyId) {
			t.Errorf("client secret %v managed: %v", s.DisplayName, s.Managed)
		}
	}
	versions := h.keyVault.Versions(vaultURI(t, testVault), hrName)
	if len(versions) != 1 || versions[0].Value.Reveal() == "" || versions[0].Tags[azure.TagKeyID] != current.KeyId.String() ||
		versions[0].Tags[azure.TagAppID] != o.hr.AppId.String() || !versions[0].Expires.Equal(*current.EndAt) {
		t.Errorf("the Key Vault secret has %d versions: %+v", len(versions), versions)
	}
	rotated := h.lastDetails(audit.BindingRotated, since)
	if rotated["first"] != true || rotated["supersededKeyId"] != nil || rotated["newKeyId"] != current.KeyId.String() || rotated["waited"] != false {
		t.Errorf("rotation_binding.rotated details = %v", rotated)
	}

	// Rotated says it's the first, and replaced nothing.
	// Its subject names the binding vault first, as the app does (#502).
	vault := strings.TrimSuffix(strings.TrimPrefix(got.VaultUri, "https://"), "/")
	if got.RegisteredVault != nil {
		vault = got.RegisteredVault.Name
	}
	if to := h.mailTo("First client secret: Contoso HR Portal → " + vault + " / " + hrName); !slices.Equal(to, []string{"blake@contoso.example"}) {
		t.Errorf("the first Rotated went to %v", to)
	}
	text := strings.Join(strings.Fields(h.lastText("First client secret: Contoso HR Portal")), " ")
	for _, never := range []string{"replaced", "superseded", "Superseded", "forced"} {
		if strings.Contains(text, never) {
			t.Errorf("the first Rotated says %q:\n%s", never, text)
		}
	}
	if !strings.Contains(text, "Lookout created a client secret for the Rotation binding, which started with a new one, and its value is in the Key Vault secret "+hrName) {
		t.Errorf("the first Rotated says:\n%s", text)
	}

	// The next rotation is an ordinary one: it supersedes the first.
	o.forceRotation(o.hr.Id, b.Id)
	o.mustRotate()
	got = o.binding(o.hr.Id, b.Id)
	if len(got.SupersededClientSecrets) != 1 || got.SupersededClientSecrets[0].KeyId != current.KeyId {
		t.Errorf("after a second rotation, superseded = %+v", got.SupersededClientSecrets)
	}
	if d := h.lastDetails(audit.BindingRotated, since); d["first"] != nil || d["supersededKeyId"] != current.KeyId.String() {
		t.Errorf("the second rotation's details = %v", d)
	}
}

// TestCreateBindingWithANewClientSecretRefusals covers what starting with a
// new client secret is refused for: what it starts with must add up, and
// every rule of creating a binding applies as for one that adopts, with
// nothing created in Entra.
func TestCreateBindingWithANewClientSecretRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)

	// What it starts with must add up.
	for _, tc := range []struct {
		req  api.CreateRotationBindingRequest
		says string
	}{
		{api.CreateRotationBindingRequest{StartFrom: new(api.New), ClientSecretId: new(secretID(t, o.hr, "hr-portal"))}, "no client secret to start from"},
		{api.CreateRotationBindingRequest{StartFrom: new(api.New), AdoptCurrentValue: new(true)}, "no value in the vault to adopt"},
	} {
		res := o.createBinding(o.blake, o.hr, "", tc.req)
		wantError(t, res, http.StatusBadRequest, "invalid_start")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) || !strings.Contains(msg, "Send startFrom new") {
			t.Errorf("invalid_start says %q", msg)
		}
	}
	// An existing client secret must be named: never a new one by mistake.
	res := h.call(o.blake, http.MethodPost, bindingsPath(o.hr.Id), api.CreateRotationBindingRequest{
		VaultUri: new(testVault), KeyVaultSecretName: hrName, Schedule: builtinSchedule(),
	})
	wantError(t, res, http.StatusBadRequest, "invalid_start")
	res = h.call(o.blake, http.MethodPost, bindingsPath(o.hr.Id), api.CreateRotationBindingRequest{
		StartFrom: new(api.Existing), VaultUri: new(testVault), KeyVaultSecretName: hrName, Schedule: builtinSchedule(),
	})
	wantError(t, res, http.StatusBadRequest, "invalid_start")

	// Who may: the claiming Team's owners and Organization admins, not
	// another Team's owner, nor one of its own members.
	wantError(t, o.createBinding(o.dana, o.hr, "", startFresh()), http.StatusForbidden, "forbidden")
	o.addDana()
	wantError(t, o.createBinding(o.dana, o.hr, "", startFresh()), http.StatusForbidden, "forbidden")

	// The app registration must be claimed, writable, and in Entra.
	wantError(t, o.createBinding(o.avery, o.export, "", startFresh()), http.StatusConflict, "not_claimed")
	wantError(t, o.createBinding(o.avery, o.conn, "", startFresh()), http.StatusConflict, "connection_app_registration")
	wantStatus(t, h.claim(o.avery, o.website.Id, o.payments.Id), http.StatusOK)
	wantError(t, o.createBinding(o.blake, o.website, "", startFresh()), http.StatusConflict, "no_write_access")

	// An existing Key Vault secret: today's rules.
	h.keyVault.SeedSecret(vault, "untagged", nil)
	req := startFresh()
	req.KeyVaultSecretName = "untagged"
	wantError(t, o.createBinding(o.blake, o.hr, "", req), http.StatusConflict, "key_vault_secret_exists")
	h.keyVault.SeedSecret(vault, "exports", o.exportTags())
	req.KeyVaultSecretName = "exports"
	wantError(t, o.createBinding(o.blake, o.hr, "", req), http.StatusConflict, "key_vault_secret_in_use")

	if n := len(o.detail(o.hr.Id).Bindings); n != 0 || h.graph.PasswordsAdded(o.contoso) != 0 {
		t.Fatalf("refusals left %d bindings, and added %d client secrets", n, h.graph.PasswordsAdded(o.contoso))
	}

	// Confirmed, the untagged one may be overwritten; and an Organization
	// admin may create one as a Team owner may, alongside it.
	req.KeyVaultSecretName, req.OverwriteExisting = "untagged", new(true)
	wantStatus(t, o.createBinding(o.blake, o.hr, "", req), http.StatusCreated)
	res = o.createBinding(o.avery, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	wantAwaitingFirst(t, "an Organization admin's", decode[api.RotationBinding](t, res))
	if h.graph.PasswordsAdded(o.contoso) != 0 {
		t.Error("creating called Graph")
	}
}

// TestCreateBindingRefusesAnUnknownStart covers a startFrom that's neither
// existing nor new, which the spec forbids: it's refused as invalid_start,
// with or without a client secret, and never taken for either.
func TestCreateBindingRefusesAnUnknownStart(t *testing.T) {
	parallel(t)
	o := newBindingsOrgWith(t, harnessOptions{invalidRequests: true})
	h := o.h
	for _, body := range []map[string]any{
		{"startFrom": "fresh", "vaultUri": testVault, "keyVaultSecretName": hrName, "schedule": builtinSchedule()},
		{"startFrom": "NEW", "vaultUri": testVault, "keyVaultSecretName": hrName, "schedule": builtinSchedule()},
		{"startFrom": "fresh", "clientSecretId": secretID(t, o.hr, "hr-portal"), "vaultUri": testVault, "keyVaultSecretName": hrName, "schedule": builtinSchedule()},
	} {
		res := h.call(o.blake, http.MethodPost, bindingsPath(o.hr.Id), body)
		wantError(t, res, http.StatusBadRequest, "invalid_start")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "startFrom must be existing") {
			t.Errorf("%v: %q", body, msg)
		}
	}
	if n := len(o.detail(o.hr.Id).Bindings); n != 0 || h.keyVault.Checks() != 0 {
		t.Errorf("%d bindings created, %d vault pre-checks; want none", n, h.keyVault.Checks())
	}
}

// TestNewClientSecretFollowsTeamDefaults covers a binding that starts with a
// new client secret taking its Team's defaults, Locks and default Key Vault
// exactly as one that adopts does, and its first client secret the Team's
// Lifetime.
func TestNewClientSecretFollowsTeamDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDefaultsPath(o.payments.Id), api.SetTeamRotationDefaultsRequest{
		Own:    api.TeamDefaultValues{LifetimeDays: new(90), RotationThresholdDays: new(21)},
		Locked: &api.TeamDefaultLocks{RotationThresholdDays: true}, Vault: byID(v.Id), VaultLocked: new(true),
		Version: h.teamDefaultsVersion(o.payments.Id),
	}), http.StatusOK)

	// The Locked threshold can't be changed, nor the Locked vault left.
	req := startFresh()
	req.RegisteredVaultId, req.Schedule = &v.Id, days{Rotation: new(25)}.in(o.startingSchedule(o.hr.Id))
	res := o.createBinding(o.blake, o.hr, "", req)
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.Locked {
		t.Errorf("violations = %+v", e.Violations)
	}
	req = startFresh()
	req.VaultUri = new(otherVault)
	wantError(t, o.createBinding(o.blake, o.hr, "", req), http.StatusConflict, "vault_locked_by_team")

	req = startFresh()
	req.RegisteredVaultId = &v.Id
	res = o.createBinding(o.blake, o.hr, "", req)
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	wantAwaitingFirst(t, "created", b)
	if b.RegisteredVault == nil || b.RegisteredVault.Id != v.Id ||
		b.Schedule != (days{Lifetime: new(90), Rotation: new(21)}.in(builtinSchedule())) {
		t.Errorf("created on %+v with %+v", b.RegisteredVault, b.Schedule)
	}
	o.mustRotate()
	got := o.binding(o.hr.Id, b.Id)
	if got.CurrentClientSecret == nil || got.CurrentClientSecret.EndAt == nil || got.CurrentClientSecret.EndAt.Sub(time.Now().UTC().AddDate(0, 0, 90)).Abs() > time.Minute {
		t.Errorf("first client secret = %+v, want it to expire in the Team's 90 days", got.CurrentClientSecret)
	}
	if len(h.keyVault.Versions(vaultURI(t, testVault), hrName)) != 1 {
		t.Error("the first client secret isn't in the Team's vault")
	}
}

// TestFirstRotationRefusedByGraph covers Graph refusing the first client
// secret, as an app registration at its cap of client secrets would: the
// last error ends with what Graph said, nothing is created in Entra or
// written, and the binding stays with no client secret, retried, failing
// after MaxFailures, until a rotation succeeds.
func TestFirstRotationRefusedByGraph(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	since := h.lastAuditID()
	before := o.hrInEntra()
	h.graph.RefuseNextAddPasswords(o.contoso, bindings.MaxFailures, graphRefusal)

	want := "Microsoft Graph didn't create the client secret. Lookout tries again. " + graphRefusalSaid
	for attempt := 1; attempt <= bindings.MaxFailures; attempt++ {
		if attempt > 1 {
			o.forceRotation(o.hr.Id, b.Id)
		}
		var failure *bindings.RotationError
		if err := h.rotateAll()[b.Id]; !errors.As(err, &failure) || failure.Message != want {
			t.Fatalf("attempt %d: %v, want a RotationError saying %q", attempt, err, want)
		}
		got := o.binding(o.hr.Id, b.Id)
		wantAwaitingFirst(t, "refused", got)
		wantState := api.Active
		if attempt == bindings.MaxFailures {
			wantState = api.Failing
		}
		if got.State != wantState || got.LastError == nil || *got.LastError != want || got.ConsecutiveFailures != attempt {
			t.Fatalf("attempt %d: %s, %d failures, last error %v", attempt, got.State, got.ConsecutiveFailures, got.LastError)
		}
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationFailed, since), want)
	if h.graph.PasswordsAdded(o.contoso) != 0 || !slices.Equal(o.hrInEntra(), before) || len(h.keyVault.AllValues()) != 0 {
		t.Errorf("a refused first rotation left something: added %d, in Entra %v, %d values in Key Vault",
			h.graph.PasswordsAdded(o.contoso), o.hrInEntra(), len(h.keyVault.AllValues()))
	}
	if text := strings.Join(strings.Fields(h.lastText("Rotation failed: Contoso HR Portal")), " "); !strings.Contains(text, want) {
		t.Errorf("Rotation failed doesn't say %q:\n%s", want, text)
	}

	// Fixed, a forced rotation writes the first client secret.
	o.forceRotation(o.hr.Id, b.Id)
	o.mustRotate()
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Active || got.AwaitingFirstClientSecret || got.CurrentClientSecret == nil || got.LastError != nil {
		t.Errorf("after fixing: %+v", got)
	}
	if d := h.lastDetails(audit.BindingRotated, since); d["first"] != true {
		t.Errorf("rotated details = %v", d)
	}
}

// TestFirstRotationKeyVaultWriteFails covers the vault refusing the first
// write: the client secret just created is removed from Entra, and the
// binding stays with none, to try again.
func TestFirstRotationKeyVaultWriteFails(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	before := o.hrInEntra()
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)

	var failure *bindings.RotationError
	if err := h.rotateAll()[b.Id]; !errors.As(err, &failure) {
		t.Fatalf("rotation = %v, want a RotationError", err)
	}
	got := o.binding(o.hr.Id, b.Id)
	wantAwaitingFirst(t, "after a failed write", got)
	if got.LastError == nil || !strings.Contains(*got.LastError, "removed the client secret it had just created") || strings.Contains(*got.LastError, "Graph said") {
		t.Errorf("last error %v", got.LastError)
	}
	if h.graph.PasswordsAdded(o.contoso) != 1 || h.graph.PasswordsRemoved(o.contoso) != 1 || !slices.Equal(o.hrInEntra(), before) {
		t.Errorf("added %d, removed %d, in Entra %v; want the new one removed", h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso), o.hrInEntra())
	}
	if n := len(h.keyVault.Versions(vaultURI(t, testVault), hrName)); n != 0 {
		t.Errorf("the Key Vault secret has %d versions", n)
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
		t.Errorf("%d pending client secrets left", n)
	}
}

// TestFirstRotationRefusedByTheTagCheck covers a Key Vault secret that
// another app registration's client secret was written to after the binding
// was created: the first rotation refuses it before creating anything, and
// the binding is failing at once.
func TestFirstRotationRefusedByTheTagCheck(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "", startFresh())
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.SeedSecret(vaultURI(t, testVault), hrName, o.exportTags())

	o.wantRefused(h.rotateAll()[b.Id], b, 1)
	got := o.binding(o.hr.Id, b.Id)
	wantAwaitingFirst(t, "refused", got)
	if got.State != api.Failing || h.graph.PasswordsAdded(o.contoso) != 0 {
		t.Errorf("%s, %d client secrets added; want failing, none", got.State, h.graph.PasswordsAdded(o.contoso))
	}
}

// TestFirstRotationWaits covers the first write following the rule of any
// rotation: into a Key Vault secret with no version, at once; into one that
// has one, after the propagation wait, which Write now cuts short.
func TestFirstRotationWaits(t *testing.T) {
	t.Parallel()
	t.Run("no version", func(t *testing.T) {
		parallel(t)
		o := newFreshOrg(t, false)
		o.rotate(bindings.OutcomeRotated)
		if len(o.waits) != 0 || o.versions() != 1 || o.rotated()["waited"] != false || o.rotated()["first"] != true {
			t.Errorf("%d waits, %d versions, Rotated %v; want it written at once", len(o.waits), o.versions(), o.rotated())
		}
	})
	t.Run("a version, and Write now", func(t *testing.T) {
		parallel(t)
		o := newFreshOrg(t, true)
		o.during = func(poll func() bool) bool {
			got := o.binding()
			if got.Rotation == nil || got.Rotation.CreatedAt == nil || got.Rotation.WritesAt == nil {
				t.Errorf("in the wait, rotation = %+v", got.Rotation)
			}
			wantAwaitingFirst(t, "in the wait", got)
			if o.versions() != 1 {
				t.Error("written before the wait")
			}
			wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
			return poll()
		}
		o.rotate(bindings.OutcomeRotated)
		if len(o.waits) != 1 || o.waits[0] != propagationWait || o.versions() != 2 {
			t.Errorf("waits %v, %d versions; want one wait, then the write", o.waits, o.versions())
		}
		d := o.rotated()
		if d["first"] != true || d["waited"] != true || d["writeNowBy"] != o.blake.accountID.String() || d["supersededKeyId"] != nil {
			t.Errorf("Rotated says %v", d)
		}
		if got := o.binding(); got.AwaitingFirstClientSecret || got.CurrentClientSecret == nil {
			t.Errorf("after the wait: %+v", got)
		}
		if n := o.leftover(); n != 0 {
			t.Errorf("%d left over", n)
		}
	})
}

// TestDeletingABindingAwaitingItsFirstClientSecret covers the binding going
// while its first rotation is pending: released before the rotation starts,
// nothing is created; deleted in its wait, the client secret it created is
// removed, and nothing is written.
func TestDeletingABindingAwaitingItsFirstClientSecret(t *testing.T) {
	t.Parallel()
	t.Run("released while queued", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		res := o.createBinding(o.blake, o.hr, "", startFresh())
		wantStatus(t, res, http.StatusCreated)
		b := decode[api.RotationBinding](t, res)
		wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
		if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
			t.Errorf("rotating the released binding: %s, %v", out, err)
		}
		if h.graph.PasswordsAdded(o.contoso) != 0 || len(h.keyVault.AllValues()) != 0 {
			t.Error("a released binding's first rotation created or wrote something")
		}
	})
	t.Run("deleted in the wait", func(t *testing.T) {
		parallel(t)
		o := newFreshOrg(t, true)
		before := o.hrInEntra()
		o.during = func(func() bool) bool {
			if len(o.hrInEntra()) != len(before)+1 {
				t.Error("no client secret was created before the wait")
			}
			// Release waits for the lease (TestReleaseWaitsForARotation), so
			// it's deleted under the rotation, as TestBindingChangedDuringTheWait
			// deletes one.
			o.h.exec(`DELETE FROM rotation_bindings WHERE id = $1`, o.b.Id)
			return false
		}
		o.requestRotation()
		if out, err := o.h.rotator.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeSkipped || err != nil {
			t.Fatalf("rotation: %s, %v; want it skipped", out, err)
		}
		if !slices.Equal(o.hrInEntra(), before) || o.versions() != 1 {
			t.Errorf("in Entra %v, was %v; %d versions: want the new client secret removed and nothing written", o.hrInEntra(), before, o.versions())
		}
	})
}

// TestInterruptedFirstRotationOfANewBinding covers a worker that dies in a
// binding's first rotation, which has no current client secret to fall back
// on. Dying once Graph created the client secret, or in the wait, nothing
// went to the vault: the next rotation creates another, writes it, and
// tracks the first as superseded, never as current. Dying once it wrote,
// the next rotation finds the value in the vault by its tags and records it
// as the binding's first client secret, creating nothing.
func TestInterruptedFirstRotationOfANewBinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		at      crashAt
		written bool
	}{
		{crashCreated, false},
		{crashWaiting, false},
		{crashWriting, false},
		{crashWritten, true},
	} {
		t.Run(string(tc.at), func(t *testing.T) {
			parallel(t)
			o := newFreshOrg(t, true)
			key := o.crashed(tc.at)
			wantAwaitingFirst(t, "after the worker died", o.binding())
			added := o.added()
			o.next(bindings.OutcomeRotated)
			b := o.binding()
			if b.AwaitingFirstClientSecret || b.CurrentClientSecret == nil || b.State != api.Active || o.leftover() != 0 {
				t.Fatalf("after the next rotation: %+v, left over %d", b, o.leftover())
			}
			d := o.rotated()
			if d["first"] != true || d["supersededKeyId"] != nil {
				t.Errorf("Rotated says %v", d)
			}
			if tc.written {
				if o.added() != added || b.CurrentClientSecret.KeyId != key || len(b.SupersededClientSecrets) != 0 || d["interrupted"] != true {
					t.Errorf("%d created, current %s, superseded %v; want %s current, nothing created", o.added()-added,
						b.CurrentClientSecret.KeyId, keysOf(b.SupersededClientSecrets), key)
				}
				return
			}
			if o.added() != added+1 || b.CurrentClientSecret.KeyId == key || !o.supersedes(key) || o.recorded(key) {
				t.Errorf("%d created, current %s, superseded %v; want another current, and %s superseded, never current", o.added()-added,
					b.CurrentClientSecret.KeyId, keysOf(b.SupersededClientSecrets), key)
			}
			if !o.exists(key) {
				t.Error("the interrupted rotation's client secret was removed: a late write of it can't be ruled out")
			}
		})
	}
}

// TestFirstRotationWriteFailsAndTheRemovalToo covers a first write that Key
// Vault refuses, where Graph won't remove the client secret just created
// either: it stays in Entra, pending, and the binding still has none. Once
// the vault takes a write, the next rotation writes another, and tracks the
// first as superseded, never as current.
func TestFirstRotationWriteFailsAndTheRemovalToo(t *testing.T) {
	parallel(t)
	o := newFreshOrg(t, false)
	h := o.h
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	h.graph.FailNextRemovePasswords(o.contoso, 10)
	before := o.bindingsOrg.inEntra(o.hr.ObjectId)
	err := o.nextFails()
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "couldn't remove the client secret it had just created") {
		t.Fatalf("rotation = %v, want it to say the client secret stays", err)
	}
	var key uuid.UUID
	for _, k := range o.bindingsOrg.inEntra(o.hr.ObjectId) {
		if !slices.Contains(before, k) {
			key = k
		}
	}
	if key == uuid.Nil || o.pending() != 1 || o.versions() != 0 {
		t.Fatalf("key %s, %d pending, %d versions; want the new client secret in Entra, pending, and nothing written", key, o.pending(), o.versions())
	}
	wantAwaitingFirst(t, "after the failed write", o.binding())

	h.keyVault.FailWrites(vaultURI(t, testVault).Name, "")
	h.graph.FailNextRemovePasswords(o.contoso, 0)
	o.later(bindings.RotateTimeout(propagationWait) + 3*time.Minute)
	o.next(bindings.OutcomeRotated)
	b := o.binding()
	if b.AwaitingFirstClientSecret || b.CurrentClientSecret == nil || b.CurrentClientSecret.KeyId == key || !o.supersedes(key) || o.recorded(key) ||
		o.pending() != 0 || o.versions() != 1 {
		t.Errorf("current %+v, superseded %v, %d pending, %d versions; want another current and %s superseded",
			b.CurrentClientSecret, keysOf(b.SupersededClientSecrets), o.pending(), o.versions(), key)
	}
	if d := o.rotated(); d["first"] != true {
		t.Errorf("Rotated says %v", d)
	}
}
