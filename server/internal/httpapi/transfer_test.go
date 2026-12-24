package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Transfers (#408): a claimed app registration moving from one Team to
// another, with its Rotation bindings, exemptions and Notes.

func transferPreviewPath(appID, teamID uuid.UUID) string {
	return appPath(appID) + "/transfer-preview?teamId=" + teamID.String()
}

// transferPreview previews transferring the app registration to the Team,
// as b, and fails the test unless it's answered.
func (o *bindingsOrg) transferPreview(b *browser, appID, teamID uuid.UUID) api.TransferPreview {
	o.h.t.Helper()
	res := o.h.get(b.Client, transferPreviewPath(appID, teamID))
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.TransferPreview](o.h.t, res)
}

func (o *bindingsOrg) transfer(b *browser, appID, teamID uuid.UUID, fingerprint string) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPost, appPath(appID)+"/transfer", api.TransferAppRegistrationRequest{TeamId: teamID, Fingerprint: fingerprint})
}

// ownsOperations makes Blake a Team owner of Operations too, so he can
// manage both Teams.
func (o *bindingsOrg) ownsOperations() {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.addTeamMember(o.dana, "contoso", o.ops.Id, o.blake.accountID, api.TeamRoleOwner), http.StatusCreated)
}

// lockedOperations gives Operations a Lifetime of 90 days and a Locked
// heads-up offset of 50 days.
func (o *bindingsOrg) lockedOperations() {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.dana, http.MethodPut, teamDefaultsPath(o.ops.Id), api.SetTeamRotationDefaultsRequest{
		Own:     api.TeamDefaultValues{LifetimeDays: new(90), HeadsUpOffsetDays: new(50)},
		Locked:  &api.TeamDefaultLocks{HeadsUpOffsetDays: true},
		Version: o.h.teamDefaultsVersion(o.ops.Id),
	}), http.StatusOK)
}

func (h *harness) emailOf(accountID uuid.UUID) string {
	h.t.Helper()
	var email string
	if err := h.pool.QueryRow(h.t.Context(), `SELECT lower(email) FROM accounts WHERE id = $1`, accountID).Scan(&email); err != nil {
		h.t.Fatal(err)
	}
	return email
}

// TestTransfer covers a Team owner of both Teams transferring an app
// registration: its binding, on a Registered vault the receiving Team
// isn't shared, its exemption and its Note go with it. The binding keeps
// its values, whatever the receiving Team's defaults and Locks. The entry is
// in both Teams' Activity, and both Teams' owners are emailed.
func TestTransfer(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	own := days{HeadsUp: new(45)}.in(b.Schedule)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id, Schedule: own}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/exemption",
		api.SetExemptionRequest{Reason: "Rotated by the vendor", ExpiryWarnings: true}), http.StatusOK)
	wantStatus(t, h.setNote(o.blake, "contoso", o.hr.Id, nil, "Pager: platform on-call.", 0), http.StatusOK)
	o.lockedOperations()
	o.ownsOperations()

	p := o.transferPreview(o.blake, o.hr.Id, o.ops.Id)
	if !p.Immediate || p.FromTeam.Id != o.payments.Id || p.ToTeam.Name != "Operations" || p.Exemptions != 1 || !p.SettingsShown {
		t.Fatalf("preview: %+v", p)
	}
	if len(p.Bindings) != 1 || p.Bindings[0].Id != b.Id || p.Bindings[0].VaultShared == nil || *p.Bindings[0].VaultShared ||
		p.Bindings[0].RegisteredVault == nil || p.Bindings[0].RegisteredVault.Name != "Payments production" {
		t.Fatalf("preview's binding: %+v", p.Bindings)
	}

	res := o.transfer(o.blake, o.hr.Id, o.ops.Id, p.Fingerprint)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.TransferResult](t, res)
	a := got.AppRegistration
	if got.Outcome != api.TransferOutcomeTransferred || got.Bindings != 1 || a.AppRegistration.TeamId == nil || *a.AppRegistration.TeamId != o.ops.Id {
		t.Errorf("transfer result: %+v", got)
	}
	if a.Note.Body != "Pager: platform on-call." || a.AppRegistration.Exemption == nil {
		t.Errorf("the Note or the exemption didn't stay: %+v, %+v", a.Note, a.AppRegistration.Exemption)
	}
	if len(a.Bindings) != 1 || a.Bindings[0].Id != b.Id || a.Bindings[0].Schedule != own || a.Bindings[0].InvalidReason != nil ||
		a.Bindings[0].Defaults.LifetimeDays.Days != 90 || a.Bindings[0].Defaults.HeadsUpOffsetDays.Days != 50 {
		t.Errorf("the binding after the transfer: %+v", a.Bindings)
	}
	if n := h.count(`SELECT count(*) FROM exemptions WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.ops.Id); n != 1 {
		t.Errorf("%d exemptions moved to Operations, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2 AND method = 'transfer' AND claimed_by = $3`,
		o.hr.Id, o.ops.Id, o.blake.accountID); n != 1 {
		t.Error("the claim isn't Operations' by transfer")
	}
	// It keeps rotating into a vault Operations isn't shared (ADR-0013).
	if err := o.rotateNow(b.Id); err != nil {
		t.Errorf("rotate after the transfer: %v", err)
	}

	// One entry, in both Teams' Activity and the app registration's.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.transferred' AND target_id = $1
		AND acting_role = 'team_owner' AND team_id = $2 AND other_team_id = $3 AND NOT details ? 'ownValuesCleared'
		AND details->'team'->>'from' = 'Payments' AND details->'team'->>'to' = 'Operations' AND details->>'exemptions' = '1'
		AND details->'bindings'->0->>'registeredVault' = 'Payments production' AND details->'bindings'->0->>'vaultShared' = 'false'`,
		o.hr.Id.String(), o.ops.Id, o.payments.Id); n != 1 {
		t.Errorf("%d audit entries for the transfer, want 1", n)
	}
	for _, team := range []uuid.UUID{o.payments.Id, o.ops.Id} {
		res := h.get(o.blake.Client, teamPath("contoso", team)+"/activity?action=app_registration.transferred")
		wantStatus(t, res, http.StatusOK)
		if page := decode[api.AuditPage](t, res); len(page.Entries) != 1 {
			t.Errorf("%d transfer entries in %s's Activity, want 1", len(page.Entries), team)
		}
	}
	res = h.get(o.dana.Client, appPath(o.hr.Id)+"/activity?action=app_registration.transferred")
	wantStatus(t, res, http.StatusOK)
	page := decode[api.AuditPage](t, res)
	if len(page.Entries) != 1 {
		t.Fatalf("%d transfer entries in the app registration's Activity, want 1", len(page.Entries))
	}
	var d struct {
		Bindings []map[string]any `json:"bindings"`
	}
	raw, _ := json.Marshal(page.Entries[0].Details)
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Bindings) != 1 || d.Bindings[0]["registeredVault"] != "Payments production" {
		t.Errorf("Operations' member doesn't see the binding's vault: %s", raw)
	}
	if _, ok := d.Bindings[0]["vaultConnection"]; ok {
		t.Errorf("a member who isn't an Organization admin sees the vault's connection: %s", raw)
	}

	// Each Team's Team owners: Blake, of both, gets each Team's.
	blake, dana := h.emailOf(o.blake.accountID), h.emailOf(o.dana.accountID)
	if got, want := h.mailTo("now belongs to Operations"), []string{blake, blake, dana}; !slices.Equal(got, want) {
		t.Errorf("emailed %v, want %v", got, want)
	}
	if got := h.mailTo("Contoso HR Portal now belongs"); len(got) != 3 {
		t.Errorf("the email names %v", got)
	}
}

// TestTransferAuthorization covers who may transfer at once: someone who
// can manage both Teams. Someone who manages only the claiming Team sees
// the preview as a Transfer request's sender, which says they can't
// transfer at once.
func TestTransferAuthorization(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// HR Portal's client secret goes to a Registered vault that isn't shared
	// with Operations.
	o.onVault(o.paymentsVault(selectedTeams(o.payments.Id)))

	// Dana owns only Operations: not the claiming Team.
	wantError(t, h.get(o.dana.Client, transferPreviewPath(o.hr.Id, o.ops.Id)), http.StatusForbidden, "forbidden")
	wantError(t, o.transfer(o.dana, o.hr.Id, o.ops.Id, "x"), http.StatusForbidden, "forbidden")
	// Blake owns only Payments: not the receiving Team, whose vault sharing
	// the preview doesn't show him, and to which he can only send a Transfer
	// request (TestTransferRequest). The full preview's fingerprint isn't his.
	if p := o.transferPreview(o.blake, o.hr.Id, o.ops.Id); p.Immediate || p.SettingsShown {
		t.Errorf("the preview of someone who can't manage the receiving Team: %+v", p)
	}
	p := o.transferPreview(o.avery, o.hr.Id, o.ops.Id)
	wantError(t, o.transfer(o.blake, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusConflict, "transfer_changed")
	// Not to its own Team, nor one that doesn't exist; nor an app
	// registration nobody claims.
	wantError(t, h.get(o.blake.Client, transferPreviewPath(o.hr.Id, o.payments.Id)), http.StatusBadRequest, "bad_request")
	wantError(t, h.get(o.blake.Client, transferPreviewPath(o.hr.Id, uuid.New())), http.StatusNotFound, "team_not_found")
	wantError(t, h.get(o.avery.Client, transferPreviewPath(o.export.Id, o.ops.Id)), http.StatusConflict, "not_claimed")
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.payments.Id); n != 1 {
		t.Fatal("a refused transfer moved the claim")
	}

	// An Organization admin may, for any two Teams.
	p = o.transferPreview(o.avery, o.hr.Id, o.ops.Id)
	if !p.Immediate {
		t.Error("the preview says an Organization admin can't transfer at once")
	}
	wantStatus(t, o.transfer(o.avery, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.transferred' AND target_id = $1
		AND acting_role = 'organization_admin'`, o.hr.Id.String()); n != 1 {
		t.Errorf("%d audit entries as Organization admin, want 1", n)
	}
	// Blake no longer manages it.
	wantError(t, h.get(o.blake.Client, transferPreviewPath(o.hr.Id, o.payments.Id)), http.StatusForbidden, "forbidden")

	// One deleted in Entra is released, not transferred.
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.build.Id)
	wantError(t, h.get(o.avery.Client, transferPreviewPath(o.build.Id, o.ops.Id)), http.StatusConflict, "deleted_in_entra")
}

// TestTransferRefusals covers a transfer that the preview no longer
// describes, which changes nothing. The receiving Team's defaults never
// refuse one, nor change its preview, even when its binding's values
// couldn't be chosen there; nor does a rotation in progress.
func TestTransferRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.ownsOperations()
	own := days{Rotation: new(100), HeadsUp: new(120)}.in(builtinSchedule())
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{Schedule: own})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	// A binding it doesn't show is added after the preview.
	p := o.transferPreview(o.blake, o.hr.Id, o.ops.Id)
	req := startFresh()
	req.VaultUri, req.KeyVaultSecretName = new(otherVault), "hr-portal-second"
	wantStatus(t, o.createBinding(o.blake, o.hr, "", req), http.StatusCreated)
	wantError(t, o.transfer(o.blake, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusConflict, "transfer_changed")
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.payments.Id); n != 1 {
		t.Fatal("a refused transfer moved the claim")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.transferred'`); n != 0 {
		t.Fatalf("%d entries for refused transfers", n)
	}

	// Its threshold, 100 days, isn't under Operations' Lifetime, 90, which
	// Operations sets once the preview is made.
	p = o.transferPreview(o.blake, o.hr.Id, o.ops.Id)
	wantStatus(t, o.lockTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{LifetimeDays: new(90)}, api.TeamDefaultLocks{LifetimeDays: true}), http.StatusOK)
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() WHERE id = $1`, b.Id)
	wantStatus(t, o.transfer(o.blake, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusOK)
	if got := o.binding(o.hr.Id, b.Id); got.Schedule != own || got.InvalidReason != nil {
		t.Errorf("after the transfer: %+v, invalid %v", got.Schedule, got.InvalidReason)
	}
}

// TestCleanUpExpiredRacingATransfer covers a Clean up of an Expired client
// secret that a transfer overtakes while Lookout deletes it from Entra:
// the transfer doesn't wait for it, and the cleanup's entry is filed under
// the Team that claims the app registration when it's recorded, in that
// Team's Activity, not the Team that asked.
func TestCleanUpExpiredRacingATransfer(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.ownsOperations()
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	var transferred *response
	h.hooks.beforeRemovePassword = func(uuid.UUID) {
		h.hooks.beforeRemovePassword = nil
		p := o.transferPreview(o.blake, o.build.Id, o.ops.Id)
		transferred = o.transfer(o.blake, o.build.Id, o.ops.Id, p.Fingerprint)
	}
	t.Cleanup(func() { h.hooks.beforeRemovePassword = nil })
	got := h.expiredCleanedUp(o.blake, o.build.Id, key)
	if transferred == nil || transferred.StatusCode != http.StatusOK {
		t.Fatalf("the transfer while Lookout called Entra: %v", transferred)
	}
	if !slices.Equal(got.Deleted, []uuid.UUID{key}) {
		t.Fatalf("the cleanup: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1
		AND team_id = $2 AND details->>'team' = 'Operations'`, key.String(), o.ops.Id); n != 1 {
		t.Errorf("%d cleanup entries under Operations, which claims it now, want 1", n)
	}
}

// TestCleanUpExpiredRecordWaitsForNoChange covers the locks of a Clean up
// expired's record against a transfer and a release that another API
// replica starts while it holds them: each waits for the record to commit,
// with no deadlock, so the cleanup's entry is under the Team that claimed
// the app registration as it was recorded, and the change's entry comes
// after it.
func TestCleanUpExpiredRecordWaitsForNoChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		action string
		change func(svc *claims.Service, m tenancy.Membership, o *bindingsOrg, fingerprint string) error
	}{
		{"a transfer", "app_registration.transferred", func(svc *claims.Service, m tenancy.Membership, o *bindingsOrg, fingerprint string) error {
			_, err := svc.Transfer(context.Background(), m, o.build.Id, o.ops.Id, fingerprint, "")
			return err
		}},
		{"a release", "app_registration.released", func(svc *claims.Service, m tenancy.Membership, o *bindingsOrg, _ string) error {
			_, err := svc.Release(context.Background(), m, o.build.Id)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			o.ownsOperations()
			key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
			h.sync(o.contoso)
			fingerprint := o.transferPreview(o.blake, o.build.Id, o.ops.Id).Fingerprint
			// Another replica, with connections of its own.
			process := dbtest.OtherProcess(t, h.pool)
			replica := claims.New(process, nil, h.recorder, h.base, nil)
			m := h.membership("contoso", o.blake)
			changed := make(chan error, 1)
			h.hooks.afterExpiredRecordLocks = func() {
				h.hooks.afterExpiredRecordLocks = nil
				go func() { changed <- tc.change(replica, m, o, fingerprint) }()
				if err := waitForWaiter(context.Background(), process); err != nil {
					t.Errorf("the change never waited for the cleanup's record: %v", err)
				}
			}
			t.Cleanup(func() { h.hooks.afterExpiredRecordLocks = nil })
			got := h.expiredCleanedUp(o.blake, o.build.Id, key)
			if !slices.Equal(got.Deleted, []uuid.UUID{key}) {
				t.Errorf("the cleanup: %+v", got)
			}
			if err := <-changed; err != nil {
				t.Fatalf("the change that waited: %v", err)
			}
			var cleaned, change int64
			if err := h.pool.QueryRow(t.Context(), `SELECT
				(SELECT id FROM audit_entries WHERE action = 'client_secret.cleaned_up' AND details->>'keyId' = $1 AND team_id = $2),
				(SELECT id FROM audit_entries WHERE action = $3 AND target_id = $4)`,
				key.String(), o.payments.Id, tc.action, o.build.Id.String()).Scan(&cleaned, &change); err != nil {
				t.Fatalf("the cleanup's entry under Payments, and the change's: %v", err)
			}
			if cleaned >= change {
				t.Errorf("the cleanup's entry, %d, isn't before the change's, %d", cleaned, change)
			}
		})
	}
}
