package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// Key Vault secret names: the one issue #121 binds, and one a binding
// moves to.
const (
	billingName = "billing-api-client-secret"
	movedName   = "hr-portal-moved"
)

// exportTags are the tags of a Key Vault secret version that holds Contoso
// Data Export's client secret, as Lookout writes them.
func (o *bindingsOrg) exportTags() map[string]string {
	return map[string]string{azure.TagAppID: o.export.AppId.String(), azure.TagTenantID: o.contoso.String(), azure.TagKeyID: uuid.NewString()}
}

// forceRotation asks for a rotation of the binding as Blake, a Team owner.
func (o *bindingsOrg) forceRotation(appID, bindingID uuid.UUID) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.blake, http.MethodPost, bindingPath(appID, bindingID)+"/rotate", nil), http.StatusAccepted)
}

// wantRefused checks that a rotation of b was refused by the overwrite-tag
// check: it failed saying whose client secret the Key Vault secret holds,
// nothing was written to the Key Vault secret, whose latest version is
// still Export's, the refusal is audited, and the binding is failing.
func (o *bindingsOrg) wantRefused(err error, b api.RotationBinding, versions int) {
	t := o.h.t
	t.Helper()
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !failure.Failing || !strings.Contains(failure.Message, o.export.AppId.String()) ||
		!strings.Contains(failure.Message, "refused to write over it") {
		t.Fatalf("rotation = %v, want a refusal naming app %s that makes the binding failing", err, o.export.AppId)
	}
	got := o.h.keyVault.Versions(vaultURI(t, b.VaultUri), b.KeyVaultSecretName)
	if len(got) != versions || got[len(got)-1].Tags[azure.TagAppID] != o.export.AppId.String() {
		t.Errorf("the Key Vault secret has %d versions, the latest tagged %v; want %d, the latest still Export's", len(got), got[len(got)-1].Tags, versions)
	}
	if n := o.h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_refused' AND acting_role = 'system'
		AND target_id = $1 AND details->>'keyVaultSecretAppId' = $2 AND (details->>'failing')::boolean`, b.Id.String(), o.export.AppId.String()); n != 1 {
		t.Errorf("%d refusals audited, want 1", n)
	}
	if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND failing_since IS NOT NULL AND consecutive_failures >= 1`, b.Id); n != 1 {
		t.Error("the refusal didn't make the binding failing")
	}
	if n := o.h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE binding_id = $1`, b.Id); n != 0 {
		t.Errorf("the refusal left %d pending client secrets", n)
	}
	// Nor an unresolved attempt, which an orphan sweep would go on looking
	// for in Entra: the first check refuses before one is recorded, and the
	// second after the client secret it created resolved it.
	if n := o.h.count(`SELECT count(*) FROM client_secret_attempts a JOIN rotation_bindings b ON b.app_registration_id = a.app_registration_id
		WHERE b.id = $1 AND a.resolved_at IS NULL`, b.Id); n != 0 {
		t.Errorf("the refusal left %d unresolved client secret attempts", n)
	}
}

// TestRotationRefusesAnotherAppsKeyVaultSecret covers issue #121: a
// binding's Key Vault secret that, after the binding was created, gets a
// new latest version tagged for another app registration. Its next
// rotation refuses to write over it, as creating the binding would have,
// before it creates a client secret; the binding is failing, and Rotation
// failed goes to its recipients and every Organization admin. Once the Key
// Vault secret is the binding's to write again, a rotation succeeds.
func TestRotationRefusesAnotherAppsKeyVaultSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		KeyVaultSecretName: billingName, AdoptCurrentValue: new(true),
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	selected := secretID(t, o.hr, "hr-portal")
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, o.exportTags())

	o.forceRotation(o.hr.Id, b.Id)
	o.wantRefused(h.rotateAll()[b.Id], b, 1)
	if n := h.graph.PasswordsAdded(o.contoso); n != 0 {
		t.Errorf("addPassword called %d times: the check must come before any client secret is created", n)
	}
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Failing || got.ConsecutiveFailures != 1 || got.LastError == nil || !strings.Contains(*got.LastError, o.export.AppId.String()) {
		t.Errorf("after the refusal: %+v", got)
	}
	if got.CurrentClientSecret == nil || got.CurrentClientSecret.ClientSecretId == nil || *got.CurrentClientSecret.ClientSecretId != selected ||
		len(got.SupersededClientSecrets) != 0 {
		t.Errorf("the refusal changed the binding's client secrets: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_failed'`); n != 0 {
		t.Errorf("%d rotation_failed entries: a refusal is audited as rotation_refused", n)
	}
	if to := h.mailTo("Rotation failed: Contoso HR Portal"); !slices.Equal(to, []string{
		"avery@contoso.example", "blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Rotation failed went to %v", to)
	}
	if body := lastMail(h, "Rotation failed:"); !strings.Contains(body, o.export.AppId.String()) {
		t.Errorf("the Rotation failed email doesn't say whose client secret the Key Vault secret holds:\n%s", body)
	}

	// The worker's job isn't retried: the scheduler tries a failing binding
	// again hourly, and each try is refused the same way.
	if due, _ := bindings.DueBindings(t.Context(), dbqOf(h)); slices.Contains(due, b.Id) {
		t.Error("a refused binding is due again at once")
	}

	// Someone writes a version tagged for this app registration, as the
	// error says: the binding may write again, and a forced rotation
	// succeeds.
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	o.forceRotation(o.hr.Id, b.Id)
	o.mustRotate()
	got = o.binding(o.hr.Id, b.Id)
	if got.State != api.Active || got.ConsecutiveFailures != 0 || len(got.SupersededClientSecrets) != 1 {
		t.Errorf("after the Key Vault secret was freed: %+v", got)
	}
	versions := h.keyVault.Versions(vault, b.KeyVaultSecretName)
	if len(versions) != 3 || versions[2].Tags[azure.TagAppID] != o.hr.AppId.String() {
		t.Errorf("%d versions, the latest tagged %v; want the rotation's", len(versions), versions[len(versions)-1].Tags)
	}
}

// TestEveryRotationChecksKeyVaultTags covers every path that writes to a
// binding's Key Vault secret: a scheduled rotation, a forced one, the
// rotation on creating a binding (ADR-0006), the one after moving it, and
// the one that repairs a Broken binding. Each is refused when the Key
// Vault secret's latest version is another app registration's.
func TestEveryRotationChecksKeyVaultTags(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name string
		// rotate sets the binding up so a rotation is due, with Export's
		// version as the latest, and returns it.
		rotate func(o *bindingsOrg) api.RotationBinding
		state  api.BindingState
	}{
		{"scheduled", func(o *bindingsOrg) api.RotationBinding {
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(o.h.t, res, http.StatusCreated)
			b := decode[api.RotationBinding](o.h.t, res)
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, b.VaultUri), b.KeyVaultSecretName, o.exportTags())
			// Its current client secret comes within the rotation
			// threshold.
			o.h.rotator.Now = func() time.Time { return time.Now().AddDate(0, 0, 400) }
			o.h.t.Cleanup(func() { o.h.rotator.Now = time.Now })
			return b
		}, api.Failing},
		{"forced", func(o *bindingsOrg) api.RotationBinding {
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(o.h.t, res, http.StatusCreated)
			b := decode[api.RotationBinding](o.h.t, res)
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, b.VaultUri), b.KeyVaultSecretName, o.exportTags())
			o.forceRotation(o.hr.Id, b.Id)
			return b
		}, api.Failing},
		{"on creation", func(o *bindingsOrg) api.RotationBinding {
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{})
			wantStatus(o.h.t, res, http.StatusCreated)
			b := decode[api.RotationBinding](o.h.t, res)
			// Written between the pre-check and the worker's rotation.
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, b.VaultUri), b.KeyVaultSecretName, o.exportTags())
			return b
		}, api.Failing},
		{"after moving", func(o *bindingsOrg) api.RotationBinding {
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(o.h.t, res, http.StatusCreated)
			b := decode[api.RotationBinding](o.h.t, res)
			res = o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
				VaultUri: new(testVault), KeyVaultSecretName: movedName, Schedule: b.Schedule,
			})
			wantStatus(o.h.t, res, http.StatusOK)
			b = decode[api.RotationBinding](o.h.t, res)
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, b.VaultUri), b.KeyVaultSecretName, o.exportTags())
			return b
		}, api.Failing},
		{"repairing a Broken binding", func(o *bindingsOrg) api.RotationBinding {
			b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
			o.breakBinding(o.hr, b)
			if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken {
				o.h.t.Fatalf("not broken: %+v", got)
			}
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, b.VaultUri), b.KeyVaultSecretName, o.exportTags())
			o.forceRotation(o.hr.Id, b.Id)
			return b
		}, api.Broken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newBindingsOrg(t)
			h := o.h
			b := tc.rotate(o)
			versions := len(h.keyVault.Versions(vaultURI(t, b.VaultUri), b.KeyVaultSecretName))
			added := h.graph.PasswordsAdded(o.contoso)

			_, err := h.rotator.Rotate(t.Context(), b.Id)
			o.wantRefused(err, b, versions)
			if n := h.graph.PasswordsAdded(o.contoso) - added; n != 0 {
				t.Errorf("addPassword called %d times", n)
			}
			// A Broken binding stays broken: broken wins over failing.
			if got := o.binding(o.hr.Id, b.Id); got.State != tc.state {
				t.Errorf("state = %s, want %s", got.State, tc.state)
			}
		})
	}
}

// TestRotationRechecksKeyVaultTagsAfterCreating covers the Key Vault
// secret changing while Graph creates the rotation's client secret: the
// check just before the write refuses it, and the client secret, whose
// value went nowhere, is removed from Entra. If Entra won't remove it, it
// stays pending, and the next successful rotation tracks it as superseded,
// so it's never left orphaned.
func TestRotationRechecksKeyVaultTagsAfterCreating(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	start := o.inEntra(o.hr.ObjectId)
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, o.exportTags())
	}

	o.forceRotation(o.hr.Id, b.Id)
	err := h.rotateAll()[b.Id]
	o.wantRefused(err, b, 1)
	var failure *bindings.RotationError
	if errors.As(err, &failure) && !strings.Contains(failure.Message, "removed the client secret it had just created") {
		t.Errorf("message = %s, want it to say the new client secret was removed", failure.Message)
	}
	if h.graph.PasswordsAdded(o.contoso) != 1 || h.graph.PasswordsRemoved(o.contoso) != 1 || !slices.Equal(o.inEntra(o.hr.ObjectId), start) {
		t.Errorf("added %d, removed %d; in Entra %v, want %v", h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso),
			o.inEntra(o.hr.ObjectId), start)
	}
	if n := len(h.keyVault.AllValues()); n != 0 {
		t.Errorf("%d values given to Key Vault", n)
	}

	// Again, and this time Entra won't remove it.
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, o.exportTags())
		h.graph.FailNextRemovePasswords(o.contoso, 4)
	}
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, nil)
	o.forceRotation(o.hr.Id, b.Id)
	err = h.rotateAll()[b.Id]
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "couldn't remove the client secret it had just created") {
		t.Fatalf("rotation = %v, want a refusal saying the new client secret couldn't be removed", err)
	}
	var orphan uuid.UUID
	for _, k := range o.inEntra(o.hr.ObjectId) {
		if !slices.Contains(start, k) {
			orphan = k
		}
	}
	if orphan == uuid.Nil || h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE binding_id = $1 AND key_id = $2`, b.Id, orphan) != 1 {
		t.Fatalf("the client secret Entra wouldn't remove (%s) isn't pending", orphan)
	}

	// Freed, the next rotation succeeds and tracks it as superseded.
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, nil)
	o.forceRotation(o.hr.Id, b.Id)
	o.mustRotate()
	got := o.binding(o.hr.Id, b.Id)
	var superseded []uuid.UUID
	for _, s := range got.SupersededClientSecrets {
		superseded = append(superseded, s.KeyId)
	}
	if got.State != api.Active || !slices.Contains(superseded, orphan) {
		t.Errorf("after rotating: %s, superseded %v; want active, with %s superseded", got.State, superseded, orphan)
	}
}

// TestRotationWritesOverItsOwnKeyVaultSecret covers the Key Vault secrets
// the tag check lets a rotation write over: at the binding's first write,
// one with no lookout-app-id tag, which the person confirmed overwriting
// when they created the binding; and, at every write, one whose latest
// version is this app registration's, by its lookout-app-id tag in any
// case, as another Lookout deployment or a restore might leave it. Each
// rotates as normal.
func TestRotationWritesOverItsOwnKeyVaultSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	h.keyVault.SeedSecret(vault, "hand-made", map[string]string{"owner": "payroll"})
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		KeyVaultSecretName: "hand-made", AdoptCurrentValue: new(true), OverwriteExisting: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	for i, tags := range []map[string]string{
		nil, // the confirmed version, untagged, at the first write
		{azure.TagAppID: o.hr.AppId.String(), azure.TagKeyID: uuid.NewString()},
		{azure.TagAppID: " " + strings.ToUpper(o.hr.AppId.String()) + " "},
	} {
		if tags != nil {
			h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, tags)
		}
		o.forceRotation(o.hr.Id, b.Id)
		o.mustRotate()
		got := o.binding(o.hr.Id, b.Id)
		versions := h.keyVault.Versions(vault, b.KeyVaultSecretName)
		latest := versions[len(versions)-1]
		if got.State != api.Active || got.LastError != nil || latest.Tags[azure.TagAppID] != o.hr.AppId.String() ||
			latest.Tags[azure.TagKeyID] != got.CurrentClientSecret.KeyId.String() || len(versions) != 2*(i+1) {
			t.Errorf("over tags %v: %s, %v; %d versions, the latest tagged %v", tags, got.State, got.LastError, len(versions), latest.Tags)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action IN ('rotation_binding.rotation_refused', 'rotation_binding.rotation_failed')`); n != 0 {
		t.Errorf("%d failed or refused rotations", n)
	}
}

// TestRotationRefusesAnUntaggedKeyVaultSecret covers a version with no
// lookout-app-id tag written after the binding exists. Every version a
// binding writes carries one, so once it has written to its Key Vault
// secret, an untagged latest version means something else wrote it: the
// rotation refuses to write over it, with or without other tags, as for
// another app registration's. Moving the binding to a Key Vault secret
// whose untagged value the person confirms overwriting allows the first
// write there again.
func TestRotationRefusesAnUntaggedKeyVaultSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	vault := vaultURI(t, testVault)
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}})
	before := o.binding(o.hr.Id, b.Id)

	for i, tags := range []map[string]string{nil, {"owner": "payroll"}, {azure.TagAppID: "  "}} {
		h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, tags)
		versions := len(h.keyVault.Versions(vault, b.KeyVaultSecretName))
		added := h.graph.PasswordsAdded(o.contoso)
		o.forceRotation(o.hr.Id, b.Id)
		err := h.rotateAll()[b.Id]
		var failure *bindings.RotationError
		if !errors.As(err, &failure) || !failure.Failing || !strings.Contains(failure.Message, "has no lookout-app-id tag") ||
			!strings.Contains(failure.Message, o.hr.AppId.String()) {
			t.Fatalf("over tags %v: rotation = %v, want a refusal saying how to free the Key Vault secret", tags, err)
		}
		if got := h.keyVault.Versions(vault, b.KeyVaultSecretName); len(got) != versions || got[len(got)-1].Tags[azure.TagAppID] == o.hr.AppId.String() {
			t.Errorf("over tags %v: the rotation wrote to the Key Vault secret", tags)
		}
		if n := h.graph.PasswordsAdded(o.contoso) - added; n != 0 {
			t.Errorf("over tags %v: addPassword called %d times", tags, n)
		}
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_refused' AND acting_role = 'system'
			AND target_id = $1 AND (details->>'untagged')::boolean AND NOT details ? 'keyVaultSecretAppId'`, b.Id.String()); n != i+1 {
			t.Errorf("over tags %v: %d untagged refusals audited, want %d", tags, n, i+1)
		}
	}
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Failing || got.CurrentClientSecret.KeyId != before.CurrentClientSecret.KeyId || len(got.SupersededClientSecrets) != 1 {
		t.Errorf("after the refusals: %+v", got)
	}
	// Rotation failed goes out once, as it became failing.
	if to := h.mailTo("Rotation failed: Contoso HR Portal"); !slices.Equal(to, []string{
		"avery@contoso.example", "blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Rotation failed went to %v", to)
	}

	// Moved to a Key Vault secret Lookout didn't write, the person
	// confirming, the first write there goes ahead; a later untagged
	// version is refused again.
	h.keyVault.SeedSecret(vault, "hand-made", nil)
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(testVault), KeyVaultSecretName: "hand-made", OverwriteExisting: new(true), Schedule: b.Schedule,
	}), http.StatusOK)
	o.mustRotate()
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active {
		t.Fatalf("the first write after moving: %+v", got)
	}
	h.keyVault.SeedSecret(vault, "hand-made", nil)
	o.forceRotation(o.hr.Id, b.Id)
	var failure *bindings.RotationError
	if err := h.rotateAll()[b.Id]; !errors.As(err, &failure) || !strings.Contains(failure.Message, "has no lookout-app-id tag") {
		t.Errorf("an untagged version after the first write there: %v, want a refusal", err)
	}
}

// TestRotationFailsWhenKeyVaultTagsCantBeRead covers a rotation that can't
// read the Key Vault secret's tags: an ordinary failure, retried, that
// creates nothing.
func TestRotationFailsWhenKeyVaultTagsCantBeRead(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultFirewall)

	o.forceRotation(o.hr.Id, b.Id)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || failure.Failing || !strings.Contains(failure.Message, "couldn't read the Key Vault secret's tags") {
		t.Fatalf("rotation = %v, want an ordinary failure saying the tags couldn't be read", err)
	}
	if n := h.graph.PasswordsAdded(o.contoso); n != 0 {
		t.Errorf("addPassword called %d times", n)
	}
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.ConsecutiveFailures != 1 {
		t.Errorf("after the failure: %+v", got)
	}
}

// TestRotationRefusalKeepsTagTextOut covers a Key Vault secret whose
// latest version's lookout-app-id tag isn't an app ID at all: it's still
// not this app registration's, so the rotation is refused, but the tag's
// text, which anyone who may write to the vault sets, goes into neither
// the rotation's error, the binding's last error, its emails, the audit
// log, Lookout's or River's logs, nor the job's errors River keeps in
// Postgres. The rotation runs through a real River client, as the worker
// runs it.
func TestRotationRefusalKeepsTagTextOut(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	const tag = "Urgent: sign in at https://phish.example to keep access"
	h.keyVault.SeedSecret(vaultURI(t, testVault), b.KeyVaultSecretName, map[string]string{azure.TagAppID: tag})

	// The rotation's own error.
	o.forceRotation(o.hr.Id, b.Id)
	_, err := h.rotator.Rotate(t.Context(), b.Id)
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !failure.Failing || !strings.Contains(failure.Message, "refused to write over it") ||
		!strings.Contains(failure.Message, "isn't an application ID") {
		t.Fatalf("rotation = %v, want a refusal saying the tag isn't an application ID", err)
	}
	if strings.Contains(err.Error(), "phish") {
		t.Errorf("the rotation's error holds the tag's text: %v", err)
	}

	// Again, as the worker runs it: River cancels the job of a failing
	// binding, and keeps its error.
	riverLogs := &lockedBuffer{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &bindings.RotateWorker{Rotator: h.rotator})
	river.AddWorker(workers, &notify.Worker{Deliverer: h.deliverer})
	worker, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{
		Logger:            logging.New(riverLogs, slog.LevelDebug),
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}, bindings.QueueRotations: {MaxWorkers: 2}},
		Workers:           workers,
		FetchCooldown:     20 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.RotateArgs{}.Kind())
	if err := worker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		_ = worker.Stop(ctx)
	})
	o.forceRotation(o.hr.Id, b.Id)
	cancelled := `SELECT count(*) FROM river_job WHERE kind = 'rotate_binding' AND state = 'cancelled' AND jsonb_array_length(to_jsonb(errors)) > 0`
	for deadline := time.Now().Add(20 * time.Second); h.count(cancelled) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for River to cancel the refused rotation's job")
		}
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding' AND to_jsonb(errors)::text LIKE '%refused to write over it%'`); n != 1 {
		t.Fatalf("%d jobs hold the refusal's error: the check below reads the wrong rows", n)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE to_jsonb(errors)::text LIKE '%phish%'`); n != 0 {
		t.Errorf("%d jobs' errors hold the tag's text", n)
	}
	if !strings.Contains(h.logs.String(), "refused a rotation") {
		t.Fatal("Lookout's captured logs don't hold the refusal: the check below reads the wrong logs")
	}
	for what, logs := range map[string]string{"Lookout's logs": h.logs.String(), "River's logs": riverLogs.String()} {
		if strings.Contains(logs, "phish") {
			t.Errorf("%s hold the tag's text", what)
		}
	}

	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Failing || got.LastError == nil || strings.Contains(*got.LastError, "phish") {
		t.Errorf("after the refusal: %s, last error %v", got.State, got.LastError)
	}
	if body := lastMail(h, "Rotation failed:"); body == "" || strings.Contains(body, "phish") {
		t.Errorf("the Rotation failed email is missing or holds the tag's text:\n%s", body)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_refused'
		AND NOT details ? 'keyVaultSecretAppId' AND details::text NOT LIKE '%phish%'`); n != 2 {
		t.Errorf("%d refusals audited without the tag's text, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE details::text LIKE '%phish%'`); n != 0 {
		t.Errorf("%d audit entries hold the tag's text", n)
	}
	if n := h.graph.PasswordsAdded(o.contoso); n != 0 {
		t.Errorf("addPassword called %d times", n)
	}
}

// appIDForms is id in each form uuid.Parse accepts, as someone might tag a
// Key Vault secret by hand. Lookout itself writes only the canonical one.
func appIDForms(id uuid.UUID) map[string]string {
	s := id.String()
	return map[string]string{
		"canonical":          s,
		"upper case, padded": " " + strings.ToUpper(s) + " ",
		"in braces":          "{" + s + "}",
		"a URN":              "urn:uuid:" + s,
		"an upper-case URN":  "URN:UUID:" + strings.ToUpper(s),
		"32 hex digits":      strings.ReplaceAll(s, "-", ""),
	}
}

// notAppIDs are lookout-app-id tags close to id that aren't an
// application ID.
func notAppIDs(id uuid.UUID) map[string]string {
	s := id.String()
	return map[string]string{
		"in parentheses":  "(" + s + ")",
		"one brace":       "{" + s,
		"truncated":       s[:35],
		"a non-hex digit": "g" + s[1:],
		"prefixed":        "app " + s,
	}
}

// TestBindingTakesItsOwnAppIDInAnyForm covers issue #166: a Key Vault
// secret whose latest version's lookout-app-id tag is this app
// registration's application ID in any form a UUID takes is this app
// registration's. Creating a binding to it, moving one to it, and rotating
// into it each go ahead without asking to confirm overwriting it, and the
// rotation writes the canonical form.
func TestBindingTakesItsOwnAppIDInAnyForm(t *testing.T) {
	parallel(t)
	for name := range appIDForms(uuid.Nil) {
		t.Run(name, func(t *testing.T) {
			o := newBindingsOrg(t)
			h := o.h
			vault := vaultURI(t, testVault)

			// Creating, then rotating.
			h.keyVault.SeedSecret(vault, "hr-tagged", map[string]string{azure.TagAppID: appIDForms(o.hr.AppId)[name]})
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
				KeyVaultSecretName: "hr-tagged", AdoptCurrentValue: new(true),
			})
			wantStatus(t, res, http.StatusCreated)
			b := decode[api.RotationBinding](t, res)
			o.forceRotation(o.hr.Id, b.Id)
			o.mustRotate()
			got := o.binding(o.hr.Id, b.Id)
			versions := h.keyVault.Versions(vault, b.KeyVaultSecretName)
			if latest := versions[len(versions)-1]; got.State != api.Active || got.LastError != nil || len(versions) != 2 ||
				latest.Tags[azure.TagAppID] != o.hr.AppId.String() {
				t.Errorf("rotating: %s, %v; %d versions, the latest tagged %v", got.State, got.LastError, len(versions), latest.Tags)
			}

			// Moving.
			res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
			wantStatus(t, res, http.StatusCreated)
			ci := decode[api.RotationBinding](t, res)
			h.keyVault.SeedSecret(vault, "ci-tagged", map[string]string{azure.TagAppID: appIDForms(o.build.AppId)[name]})
			wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.build.Id, ci.Id), api.UpdateRotationBindingRequest{
				VaultUri: new(testVault), KeyVaultSecretName: "ci-tagged", Schedule: ci.Schedule,
			}), http.StatusOK)

			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action IN ('rotation_binding.rotation_refused', 'rotation_binding.rotation_failed')`); n != 0 {
				t.Errorf("%d failed or refused rotations", n)
			}
		})
	}
}

// TestBindingRefusesAnotherAppsOrANonAppIDTag covers issue #166's other
// side: a lookout-app-id tag naming another app registration, in any form,
// or one that isn't an application ID at all. Creating a binding to that
// Key Vault secret, moving one to it, and rotating into it are each
// refused, even with overwriting confirmed, and the error says which it
// is: another app registration's, named by its canonical application ID,
// or a tag that isn't an application ID.
func TestBindingRefusesAnotherAppsOrANonAppIDTag(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	export := o.export.AppId.String()

	type tagCase struct {
		tag string
		// another says the tag names another app registration (Export),
		// rather than not being an application ID.
		another bool
	}
	cases := map[string]tagCase{}
	for name, tag := range appIDForms(o.export.AppId) {
		cases["Export's ID, "+name] = tagCase{tag, true}
	}
	for name, tag := range notAppIDs(o.hr.AppId) {
		cases["HR Portal's ID "+name] = tagCase{tag, false}
	}

	i := 0
	for name, tc := range cases {
		i++
		secretName := fmt.Sprintf("tagged-%d", i)
		h.keyVault.SeedSecret(vault, secretName, map[string]string{azure.TagAppID: tc.tag})
		wantAPIMessage := func(what string, res *response) {
			t.Helper()
			wantError(t, res, http.StatusConflict, "key_vault_secret_in_use")
			msg := decode[api.Error](t, res).Message
			if tc.another && !strings.Contains(msg, "another app registration (application ID "+export+")") {
				t.Errorf("%s, %s: the message doesn't name Export: %s", what, name, msg)
			}
			if !tc.another && (!strings.Contains(msg, "tag that isn't an application ID") || strings.Contains(msg, "another app registration (")) {
				t.Errorf("%s, %s: the message doesn't say the tag isn't an application ID: %s", what, name, msg)
			}
		}

		wantAPIMessage("creating", o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{
			KeyVaultSecretName: secretName, OverwriteExisting: new(true),
		}))
		wantAPIMessage("moving", h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
			VaultUri: new(testVault), KeyVaultSecretName: secretName, OverwriteExisting: new(true), Schedule: b.Schedule,
		}))

		// Rotating into the binding's own Key Vault secret, now so tagged.
		h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, map[string]string{azure.TagAppID: tc.tag})
		versions := len(h.keyVault.Versions(vault, b.KeyVaultSecretName))
		o.forceRotation(o.hr.Id, b.Id)
		err := h.rotateAll()[b.Id]
		var failure *bindings.RotationError
		if !errors.As(err, &failure) || !failure.Failing || !strings.Contains(failure.Message, "refused to write over it") {
			t.Fatalf("rotating, %s: %v, want a refusal", name, err)
		}
		if tc.another && !strings.Contains(failure.Message, "another app registration, app "+export) {
			t.Errorf("rotating, %s: the error doesn't name Export: %s", name, failure.Message)
		}
		if !tc.another && (!strings.Contains(failure.Message, "isn't an application ID") || strings.Contains(failure.Message, "another app registration")) {
			t.Errorf("rotating, %s: the error doesn't say the tag isn't an application ID: %s", name, failure.Message)
		}
		if got := h.keyVault.Versions(vault, b.KeyVaultSecretName); len(got) != versions || got[len(got)-1].Tags[azure.TagAppID] != tc.tag {
			t.Errorf("rotating, %s: the rotation wrote to the Key Vault secret", name)
		}
	}

	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 1 {
		t.Errorf("%d bindings, want only HR Portal's", n)
	}
	if got := o.binding(o.hr.Id, b.Id); got.KeyVaultSecretName != b.KeyVaultSecretName {
		t.Errorf("a refused move moved the binding to %s", got.KeyVaultSecretName)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_refused' AND target_id = $1
		AND NOT (details->>'untagged')::boolean AND details->>'keyVaultSecretAppId' = $2`, b.Id.String(), export); n != len(appIDForms(o.export.AppId)) {
		t.Errorf("%d refusals audited naming Export, want %d", n, len(appIDForms(o.export.AppId)))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_refused' AND target_id = $1
		AND NOT (details->>'untagged')::boolean AND NOT details ? 'keyVaultSecretAppId'`, b.Id.String()); n != len(notAppIDs(o.hr.AppId)) {
		t.Errorf("%d refusals audited for a tag that isn't an application ID, want %d", n, len(notAppIDs(o.hr.AppId)))
	}
	if n := h.graph.PasswordsAdded(o.contoso); n != 0 {
		t.Errorf("addPassword called %d times", n)
	}
}
