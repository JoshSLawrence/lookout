package httpapi_test

import (
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// TestSelfRotationLocksTheOrganizationFirst covers a self-rotation recording
// what it did while an Organization admin or Team owner changes something
// under the Organization's lock that needs the connection's row, or its
// self-rotation's. Each takes the Organization first, so one waits for the
// other. With the self-rotation holding either row first, and its
// notification event then needing the Organization, they deadlocked.
func TestSelfRotationLocksTheOrganizationFirst(t *testing.T) {
	t.Parallel()
	settings := func(o *bindingsOrg) *response {
		return o.h.call(o.avery, http.MethodPatch, settingsPath, api.UpdateKeyVaultSettingsRequest{
			UnregisteredVaults: api.UnregisteredVaultsRegisteredOnly, Version: o.h.keyVaultSettings(o.avery, "contoso").Version,
			UnregisteredVaultConnection: &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: o.contoso},
		})
	}
	toggle := func(on bool) func(o *bindingsOrg) *response {
		return func(o *bindingsOrg) *response {
			return o.h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: on})
		}
	}
	entraID := func(o *bindingsOrg) uuid.UUID { return o.h.entraSelfRotationID(o.contoso) }
	keyVaultID := func(o *bindingsOrg) uuid.UUID { return o.addKeyVaultApp(o.contoso, "Vault writer", 90).rotation }
	keyVaultOff := func(o *bindingsOrg) *response {
		return o.h.call(o.avery, http.MethodPut, keyVaultConnectionPath(o.h.keyVaultConnectionNamed("Vault writer"))+"/self-rotation", api.SetSelfRotationRequest{Enabled: false})
	}
	for _, tc := range []struct {
		what string
		// id is the self-rotation; prepare readies it once it's been looked
		// at; change is what happens meanwhile.
		id      func(o *bindingsOrg) uuid.UUID
		prepare func(o *bindingsOrg, id uuid.UUID)
		change  func(o *bindingsOrg) *response
		force   bool
		outcome selfrotation.Outcome
	}{
		{"it rotated, and the setting for unregistered vaults names the connection", entraID, nil, settings, true, selfrotation.OutcomeRotated},
		{"it rotated, and a Rotation binding records the connection", entraID, func(o *bindingsOrg, _ uuid.UUID) {
			o.orders()
			o.set(api.UnregisteredVaultsAllowed, &o.contoso)
		}, func(o *bindingsOrg) *response {
			return o.onOrders(o.detail(o.fabrOrders.Id).AppRegistration, api.CreateRotationBindingRequest{})
		}, true, selfrotation.OutcomeRotated},
		{"it failed, and it's turned off", entraID, func(o *bindingsOrg, id uuid.UUID) {
			o.h.graph.RejectNewClientSecrets(o.contoso, true)
			o.h.exec(`UPDATE connection_self_rotations SET consecutive_failures = $2 WHERE id = $1`, id, selfrotation.MaxFailures-1)
		}, toggle(false), true, selfrotation.OutcomeFailed},
		{"it warned of an expiry, and it's turned on", entraID, func(o *bindingsOrg, id uuid.UUID) {
			o.h.exec(`UPDATE connection_self_rotations SET enabled = false WHERE id = $1`, id)
			o.h.shiftClock(160)
		}, toggle(true), false, selfrotation.OutcomeChecked},
		{"its expiry is unknown, and it's turned off", entraID, func(o *bindingsOrg, _ uuid.UUID) {
			app := connectionAppID(o.contoso)
			o.h.graph.RemoveClientSecret(o.contoso, app, o.h.fakeApp(o.contoso, app).ClientSecrets[0].KeyID)
			o.h.sync(o.contoso)
		}, toggle(false), false, selfrotation.OutcomeChecked},
		{"it's stuck, and it's turned off", entraID, func(o *bindingsOrg, id uuid.UUID) {
			(&selfRotationOrg{masterListOrg: o.masterListOrg, orgID: o.orgID}).leavePending(id)
			o.h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
			o.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, o.contoso)
			o.h.sync(o.contoso)
		}, toggle(false), false, selfrotation.OutcomeChecked},
		{"the Mail connection rotated, and it's turned off", func(o *bindingsOrg) uuid.UUID {
			(&selfRotationOrg{masterListOrg: o.masterListOrg, orgID: o.orgID}).mailApp(90, true)
			return o.h.mailSelfRotationID(o.orgID)
		}, nil, func(o *bindingsOrg) *response {
			return o.h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection/self-rotation", api.SetSelfRotationRequest{Enabled: false})
		}, true, selfrotation.OutcomeRotated},
		{"a Key Vault connection rotated, and it's turned off", keyVaultID, nil, keyVaultOff, true, selfrotation.OutcomeRotated},
		{"a Key Vault connection rotated, and its client secret is replaced", keyVaultID, nil, func(o *bindingsOrg) *response {
			return o.patchKeyVaultConnection(o.h.keyVaultConnectionNamed("Vault writer"), api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: new("entered-by-hand")})
		}, true, selfrotation.OutcomeRotated},
		{"a Key Vault connection failed, and it's turned off", keyVaultID, func(o *bindingsOrg, id uuid.UUID) {
			o.h.graph.FailNextAddPasswords(o.contoso, 1)
			o.h.exec(`UPDATE connection_self_rotations SET consecutive_failures = $2 WHERE id = $1`, id, selfrotation.MaxFailures-1)
		}, keyVaultOff, true, selfrotation.OutcomeFailed},
		{"a Key Vault connection is stuck, and it's turned off", keyVaultID, func(o *bindingsOrg, id uuid.UUID) {
			o.h.exec(`UPDATE connection_self_rotations SET pending_key_id = gen_random_uuid(), pending_key_version = 1, pending_ciphertext = '\x00' WHERE id = $1`, id)
			o.h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
			o.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, o.contoso)
			o.h.sync(o.contoso)
		}, keyVaultOff, false, selfrotation.OutcomeChecked},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			id := tc.id(o)
			h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
			if tc.prepare != nil {
				tc.prepare(o, id)
			}
			process := dbtest.OtherProcess(t, h.pool)
			// Just before the event is written, whatever else the
			// self-rotation locks is locked.
			hook := &queryHook{name: "InsertNotificationEvent"}
			cfg := h.pool.Config()
			cfg.MaxConns, cfg.ConnConfig.Tracer = 4, hook
			pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			rotator, err := selfrotation.NewRotator(pool, selfrotation.RotatorOptions{
				Keys: h.keys, Graph: h.graph, KeyVault: h.keyVault, Recorder: h.recorder, Log: slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			rotator.Now = h.selfRotator.Now
			rotator.VerifyFor, rotator.VerifyEvery, rotator.VerifySpacing, rotator.RemoveWait = 300*time.Millisecond, 50*time.Millisecond, 5*time.Millisecond, 10*time.Millisecond
			var changed *response
			var done sync.WaitGroup
			hook.do = func() {
				done.Go(func() { changed = tc.change(o) })
				o.waitForLock(process)
			}
			got, err := rotator.Check(t.Context(), id, tc.force)
			done.Wait()
			if hook.do != nil {
				t.Fatal("it wrote no event")
			}
			if got != tc.outcome || (err != nil) != (tc.outcome == selfrotation.OutcomeFailed) {
				t.Errorf("self-rotation: %s, %v; want %s", got, err, tc.outcome)
			}
			if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND lease IS NULL`, id); n != 1 {
				t.Error("it didn't record what it did")
			}
			if changed.StatusCode/100 != 2 {
				t.Errorf("the change: status %d\n%s", changed.StatusCode, changed.Body)
			}
		})
	}
}
