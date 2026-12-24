package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// gracePeriodMigration is the migration that adds the Grace period.
const gracePeriodMigration = 88

// setGracePeriod sets the Organization's Grace period.
func (o *bindingsOrg) setGracePeriod(days int, locked bool) {
	o.h.t.Helper()
	d := o.h.defaults(o.avery, "contoso")
	d.GracePeriod = api.GracePeriodDefault{Days: days, Locked: locked}
	wantStatus(o.h.t, o.h.setDefaults(o.avery, "contoso", d), http.StatusOK)
}

// TestCleanupWaitsForTheGracePeriod covers the Grace period: cleanup leaves
// an expired superseded client secret in Entra until it has passed, by the
// value in force at each run, so lowering it takes effect at the next one.
func TestCleanupWaitsForTheGracePeriod(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	ci := b.SupersededClientSecrets[0]
	if ci.CleanupAt == nil || !ci.CleanupAt.Equal(*ci.EndAt) || b.CurrentClientSecret.CleanupAt != nil {
		t.Errorf("with no Grace period: superseded %+v, current %+v", ci, b.CurrentClientSecret)
	}
	o.setGracePeriod(3, false)
	end := *ci.EndAt
	want := end.Add(3 * day)
	if got := o.binding(o.build.Id, b.Id).SupersededClientSecrets[0]; got.CleanupAt == nil || !got.CleanupAt.Equal(want) || !got.EndAt.Equal(end) {
		t.Errorf("with a Grace period of 3 days: %+v, want a cleanup at %s", got, want)
	}
	for _, s := range o.detail(o.build.Id).AppRegistration.ClientSecrets {
		if s.KeyId == ci.KeyId && (s.CleanupAt == nil || !s.CleanupAt.Equal(want)) || s.KeyId != ci.KeyId && s.CleanupAt != nil {
			t.Errorf("the app registration's client secret %+v, want only the superseded one's cleanup, at %s", s, want)
		}
	}

	clean := func(at time.Time, removed int) {
		t.Helper()
		h.rotator.Now = func() time.Time { return at }
		ids, err := bindings.DueCleanups(t.Context(), dbqOf(h), at)
		if err != nil || slices.Contains(ids, b.Id) != (removed > 0) {
			t.Errorf("due at %s: %v, %v", at, ids, err)
		}
		// Asked anyway, as by a job queued before the value changed.
		res, err := h.rotator.Cleanup(t.Context(), b.Id)
		if err != nil || res.Removed != removed {
			t.Errorf("cleanup at %s: %+v, %v; want %d removed", at, res, err, removed)
		}
		if slices.Contains(o.inEntra(o.build.ObjectId), ci.KeyId) != (removed == 0) {
			t.Errorf("at %s, whether it's still in Entra is wrong", at)
		}
	}
	t.Cleanup(func() { h.rotator.Now = time.Now })
	clean(end.Add(2*day), 0)
	clean(want.Add(-time.Minute), 0)
	o.setGracePeriod(1, false)
	clean(end.Add(2*day), 1)

	if body := flatText(lastMail(h, "Deleted: a superseded client secret of Contoso Build Pipeline")); !strings.Contains(body,
		"It expired on "+end.UTC().Format("2 Jan 2006, 15:04 UTC")+", and Lookout deleted it now that its grace period has passed.") {
		t.Errorf("the Deleted email doesn't say it waited:\n%s", body)
	}
}

// TestForcedCleanupIgnoresTheGracePeriod: forced, a superseded client secret
// goes at once, expired or not.
func TestForcedCleanupIgnoresTheGracePeriod(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{Overrides: &api.BindingOverrides{GracePeriodDays: new(7)}})
	old := b.SupersededClientSecrets[0]
	at := old.EndAt.Add(day)
	h.rotator.Now = func() time.Time { return at }
	t.Cleanup(func() { h.rotator.Now = time.Now })
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 0 {
		t.Fatalf("cleanup in the Grace period: %+v, %v", res, err)
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 1 || slices.Contains(o.inEntra(o.hr.ObjectId), old.KeyId) {
		t.Fatalf("forced cleanup in the Grace period: %+v, %v", res, err)
	}
	if body := flatText(lastMail(h, "Deleted: a superseded client secret of Contoso HR Portal")); !strings.Contains(body, "without waiting for its grace period") ||
		strings.Contains(body, "before it expired") {
		t.Errorf("the Deleted email of one forced after it expired:\n%s", body)
	}
}

// TestDeletionWarningSaysBothDates: with a Grace period, the Deletion
// warning still counts from expiry, and says when it expires and when
// Lookout deletes it.
func TestDeletionWarningSaysBothDates(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.adoptHRPortal()
	o.setGracePeriod(3, false)
	key, end := b.CurrentClientSecret.KeyId, *b.CurrentClientSecret.EndAt
	clock := h.useClock()
	clock.Set(end.Add(-29 * day))
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotate: %s, %v", out, err)
	}
	clock.Set(end.Add(-15*day - time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Fatalf("more than 15 days before expiry: %v", got)
	}
	clock.Set(end.Add(-15*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"deletion_warning:15"}) {
		t.Fatalf("15 days before expiry: %v", got)
	}
	const at = "2 Jan 2006, 15:04 UTC"
	if body := flatText(lastMail(h, "Deletion warning: a superseded client secret of Contoso HR Portal expires on")); !strings.Contains(body,
		"It expires on "+end.UTC().Format(at)+", and Lookout deletes it on "+end.Add(3*day).UTC().Format(at)+".") {
		t.Errorf("the Deletion warning doesn't say both dates:\n%s", body)
	}
}

// TestGracePeriodAtEveryLevel covers the Grace period as a Team's default
// and a binding's own value: what a transfer to a Team that Locks it
// changes, and what an Organization Lock clears and records.
func TestGracePeriodAtEveryLevel(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{GracePeriodDays: new(2)}), http.StatusOK)
	b := o.adoptHRPortal()
	if !sameValue(b.Sources.GracePeriodDays, value(2, api.SourceTeam)) {
		t.Errorf("a new binding's Grace period = %s", valueString(b.Sources.GracePeriodDays))
	}
	res := h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName, Overrides: &api.BindingOverrides{GracePeriodDays: new(5)},
	})
	wantStatus(t, res, http.StatusOK)
	if b = decode[api.RotationBinding](t, res); b.Effective == nil || b.Effective.GracePeriodDays != 5 || *b.Overrides.GracePeriodDays != 5 {
		t.Errorf("a binding with its own = %+v, %+v", b.Effective, b.Overrides)
	}

	// Operations Locks its own, 0, so a transfer clears the binding's.
	wantStatus(t, h.call(o.dana, http.MethodPut, teamDefaultsPath(o.ops.Id), api.SetTeamRotationDefaultsRequest{
		Own: api.TeamDefaultValues{GracePeriodDays: new(0)}, Locked: &api.TeamDefaultLocks{GracePeriodDays: true},
	}), http.StatusOK)
	p := o.transferPreview(o.avery, o.hr.Id, o.ops.Id)
	if len(p.Bindings) != 1 || len(p.Bindings[0].Changes) != 1 {
		t.Fatalf("transfer preview: %+v", p.Bindings)
	}
	if c := p.Bindings[0].Changes[0]; c.Value != api.TransferValueGracePeriod || c.From.Days != 5 || c.To.Days != 0 || !c.OwnValueCleared {
		t.Errorf("a transfer changes %+v", c)
	}
	wantStatus(t, o.transfer(o.avery, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusOK)
	if got := o.binding(o.hr.Id, b.Id); got.Overrides.GracePeriodDays != nil || !sameValue(got.Sources.GracePeriodDays, value(0, api.SourceTeam, api.LockedByTeam)) {
		t.Errorf("after the transfer: %+v, %s", got.Overrides, valueString(got.Sources.GracePeriodDays))
	}

	// The Organization Locks it: both Teams' go, and the audit log says so.
	o.setGracePeriod(3, true)
	for _, team := range []uuid.UUID{o.payments.Id, o.ops.Id} {
		if n := h.count(`SELECT count(*) FROM team_rotation_defaults WHERE team_id = $1 AND grace_period_days IS NULL AND NOT grace_period_locked`, team); n != 1 {
			t.Errorf("Team %s keeps its Grace period", team)
		}
	}
	if got := o.binding(o.hr.Id, b.Id); !sameValue(got.Sources.GracePeriodDays, value(3, api.SourceOrganization, api.LockedByOrganization)) {
		t.Errorf("under the Organization's Lock: %s", valueString(got.Sources.GracePeriodDays))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.changed'
		AND details->'from'->'gracePeriod' = '{"days": 0, "locked": false}' AND details->'to'->'gracePeriod' = '{"days": 3, "locked": true}'
		AND jsonb_path_query_array(details->'clearedTeamDefaults', '$[*].field') = '["gracePeriodDays", "gracePeriodDays"]'`); n != 1 {
		t.Errorf("%d entries for the Organization's Lock", n)
	}
}

// TestGracePeriodMigration covers migration 00088: existing data gets the
// 0 days Lookout had before it, and nothing is lost but a Grace period, up
// or down.
func TestGracePeriodMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	d := builtinDefaults()
	d.RotationThreshold.Days = 28
	d.GracePeriod = api.GracePeriodDefault{Days: 3}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDefaultsPath(o.payments.Id), api.SetTeamRotationDefaultsRequest{
		Own: api.TeamDefaultValues{GracePeriodDays: new(2), DeletionWarningOffsetDays: new(10)}, Locked: &api.TeamDefaultLocks{GracePeriodDays: true},
	}), http.StatusOK)
	b := o.adoptHRPortal()
	latest := schemaOf(t, h.db.Owner)

	h.migrateTo(gracePeriodMigration - 1)
	if n := h.count(`SELECT count(*) FROM binding_policy_view WHERE rotation_threshold_days = 28 AND deletion_warning_offset_days = 10`); n != 1 {
		t.Error("migrated down, the binding's values changed")
	}
	h.migrateToLatest()
	wantSameSchema(t, "migrated up again", schemaOf(t, h.db.Owner), latest)
	d.GracePeriod.Days = 0
	if got := h.defaults(o.avery, "contoso"); !sameDefaults(got, d) {
		t.Errorf("migrated up, the Organization defaults are %+v, want a Grace period of 0 and nothing else changed", got)
	}
	if own := o.teamDefaults(o.blake, o.payments.Id); own.Own.GracePeriodDays != nil || own.Locked.GracePeriodDays || *own.Own.DeletionWarningOffsetDays != 10 {
		t.Errorf("migrated up, the Team's defaults are %+v", own)
	}
	if got := o.binding(o.hr.Id, b.Id).Sources.GracePeriodDays; !sameValue(got, value(0, api.SourceOrganization)) {
		t.Errorf("migrated up, the binding's Grace period = %s", valueString(got))
	}
}
