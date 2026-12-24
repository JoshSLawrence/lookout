package httpapi_test

// The Rotation bindings that differ from the current defaults
// (defaults-grandfathering.md §2 and §4): the list, its filters, search and
// pages, the counts, and who may see them.

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// schedule5 is a Rotation schedule's five values, in its order: Lifetime,
// Heads-up email, Rotation, Deletion warning email, Grace period.
type schedule5 [5]int

func (s schedule5) api() api.RotationSchedule {
	return api.RotationSchedule{
		LifetimeDays: s[0], HeadsUpOffsetDays: s[1], RotationThresholdDays: s[2], DeletionWarningOffsetDays: s[3], GracePeriodDays: s[4],
	}
}

// differingOrg is a bindingsOrg whose new Rotation bindings start with 90,
// 60, 45, 15 and 0 days, the longest Lifetime allowed being 200, and those
// of Operations, Dana's, with a Lifetime of 150. Payments, Blake's, claims HR
// Portal and Build Pipeline, and Operations Data Export.
type differingOrg struct{ *bindingsOrg }

func newDifferingOrg(t *testing.T) *differingOrg {
	t.Helper()
	o := &differingOrg{newBindingsOrg(t)}
	wantStatus(t, o.h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	d := builtinDefaults()
	d.Lifetime = api.LifetimeDefault{Days: 90, MaxDays: 200}
	d.HeadsUpOffset.Days, d.RotationThreshold.Days = 60, 45
	wantStatus(t, o.h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{LifetimeDays: new(150)}), http.StatusOK)
	return o
}

// bind adds a Rotation binding with the schedule s, whose current client
// secret expires in days, as the database has it: it's never rotated here.
func (o *differingOrg) bind(app api.AppRegistration, secret string, s schedule5, days int) uuid.UUID {
	o.h.t.Helper()
	var id uuid.UUID
	if err := o.h.pool.QueryRow(o.h.t.Context(), `INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name,
			extra_recipients, created_by, lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		VALUES ($1, $2, $3, $4, '{oncall@contoso.example}', $5, $6, $7, $8, $9, $10) RETURNING id`,
		o.orgID, app.Id, testVault, secret, o.avery.accountID, s[0], s[1], s[2], s[3], s[4]).Scan(&id); err != nil {
		o.h.t.Fatal(err)
	}
	o.h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at)
		VALUES ($1, $2, gen_random_uuid(), 'current', now() + make_interval(days => $3, mins => 1))`, id, app.Id, days)
	return id
}

const differingPath = "/api/v1/orgs/contoso/rotation-bindings"

func (o *differingOrg) differing(b *browser, query string) api.DifferingBindingList {
	o.h.t.Helper()
	res := o.h.get(b.Client, differingPath+"?"+query)
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.DifferingBindingList](o.h.t, res)
}

func (o *differingOrg) differingCounts(b *browser, query string) api.DifferingBindingCounts {
	o.h.t.Helper()
	res := o.h.get(b.Client, differingPath+"/counts?"+query)
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.DifferingBindingCounts](o.h.t, res)
}

func secretNames(l api.DifferingBindingList) []string {
	out := make([]string, len(l.Bindings))
	for i, b := range l.Bindings {
		out[i] = b.KeyVaultSecretName
	}
	return out
}

// TestListDifferingBindings covers which bindings differ, by each filter and
// a search, for an Organization admin and a Team owner; that a bulk action's
// selection of the same filter holds exactly the same ones; the pages; and
// the counts.
func TestListDifferingBindings(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	o.bind(o.hr, "a-same", schedule5{90, 60, 45, 15, 0}, 80)
	lifetime := o.bind(o.hr, "b-lifetime", schedule5{180, 60, 45, 15, 0}, 80)
	o.bind(o.build, "c-over-longest", schedule5{365, 60, 45, 15, 0}, 80)
	o.bind(o.build, "d-rotation", schedule5{90, 60, 30, 15, 0}, 40)
	o.bind(o.hr, "e-heads-up", schedule5{90, 50, 45, 15, 0}, 80)
	o.bind(o.hr, "f-deletion", schedule5{90, 60, 45, 20, 0}, 80)
	// Operations' own Lifetime is what its bindings are compared with.
	o.bind(o.export, "g-ops-same", schedule5{150, 60, 45, 15, 0}, 80)
	o.bind(o.export, "h-ops-lifetime", schedule5{90, 60, 45, 15, 0}, 80)
	grace := o.bind(o.export, "i-ops-grace", schedule5{150, 60, 45, 15, 3}, 80)
	vault := o.registerVault("Shared vault", "https://contoso-shared.vault.azure.net/", o.contoso)
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = $1, vault_uri = 'https://contoso-shared.vault.azure.net/' WHERE id = $2`, vault, grace)

	payments, ops := "teamId="+o.payments.Id.String(), "teamId="+o.ops.Id.String()
	for _, tc := range []struct {
		who   *browser
		query string
		want  []string
	}{
		// By vault, its Registered vault's name or its host, then name.
		{o.avery, "", []string{"b-lifetime", "c-over-longest", "d-rotation", "e-heads-up", "f-deletion", "h-ops-lifetime", "i-ops-grace"}},
		{o.avery, "differs=any", []string{"b-lifetime", "c-over-longest", "d-rotation", "e-heads-up", "f-deletion", "h-ops-lifetime", "i-ops-grace"}},
		{o.avery, "differs=lifetimeDays", []string{"b-lifetime", "c-over-longest", "h-ops-lifetime"}},
		{o.avery, "differs=lifetimeOverLongest", []string{"c-over-longest"}},
		{o.avery, "differs=headsUpOffsetDays", []string{"e-heads-up"}},
		{o.avery, "differs=rotationThresholdDays", []string{"d-rotation"}},
		{o.avery, "differs=deletionWarningOffsetDays", []string{"f-deletion"}},
		{o.avery, "differs=gracePeriodDays", []string{"i-ops-grace"}},
		{o.avery, ops, []string{"h-ops-lifetime", "i-ops-grace"}},
		{o.avery, ops + "&differs=lifetimeDays", []string{"h-ops-lifetime"}},
		{o.avery, "teamId=" + uuid.NewString(), []string{}},
		{o.avery, "q=lifetime", []string{"b-lifetime", "h-ops-lifetime"}},
		{o.avery, "q=" + url.QueryEscape("lifetime data"), []string{"h-ops-lifetime"}},
		{o.avery, "q=pipeline&differs=lifetimeDays", []string{"c-over-longest"}},
		{o.avery, "q=" + url.QueryEscape("shared vault"), []string{"i-ops-grace"}},
		{o.avery, "q=contoso-payments&" + ops, []string{"h-ops-lifetime"}},
		{o.blake, "", []string{"b-lifetime", "c-over-longest", "d-rotation", "e-heads-up", "f-deletion"}},
		{o.blake, payments + "&differs=lifetimeDays", []string{"b-lifetime", "c-over-longest"}},
		{o.blake, "q=ops", []string{}},
		{o.dana, "", []string{"h-ops-lifetime", "i-ops-grace"}},
	} {
		l := o.differing(tc.who, tc.query+"&limit=100")
		if got := secretNames(l); !slices.Equal(got, tc.want) || l.Total != len(tc.want) || l.CloseMatches {
			t.Errorf("%q as %s: %v of %d, want %v", tc.query, tc.who.accountID, got, l.Total, tc.want)
		}
		// A bulk action of all that match has the same rows, in that order.
		if len(tc.want) > 0 {
			v, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			q := api.DifferingBindingListQuery{}
			if v.Has("q") {
				q.Q = new(v.Get("q"))
			}
			if v.Has("differs") {
				q.Differs = new(api.BindingDiffers(v.Get("differs")))
			}
			if v.Has("teamId") {
				q.TeamId = new(uuid.MustParse(v.Get("teamId")))
			}
			a := h.prepareUpdate(tc.who, api.BulkSelection{BindingQuery: &q})
			ids := []uuid.UUID{}
			for _, it := range h.bulkItems(tc.who, a.Id, "waiting", 100) {
				ids = append(ids, it.ObjectId)
			}
			want := []uuid.UUID{}
			for _, b := range l.Bindings {
				want = append(want, b.Id)
			}
			if !slices.Equal(ids, want) {
				t.Errorf("%q: the bulk action's rows aren't the list's: %v, want %v", tc.query, ids, want)
			}
		}
	}

	// Nothing matches, so what's nearest is shown, and never as a total.
	if l := o.differing(o.avery, "q=lifetimme"); !l.CloseMatches || l.Total != 0 || !slices.Contains(secretNames(l), "b-lifetime") {
		t.Errorf("close matches: %v of %d, %t", secretNames(l), l.Total, l.CloseMatches)
	}

	// What a row says.
	b := o.differing(o.avery, "q=b-lifetime").Bindings[0]
	if b.Id != lifetime || b.AppRegistrationId != o.hr.Id || b.AppRegistrationName != o.hr.DisplayName || b.TeamId != o.payments.Id ||
		b.TeamName != "Payments" || b.VaultUri != testVault || b.RegisteredVault != nil || b.Schedule != (schedule5{180, 60, 45, 15, 0}).api() ||
		b.Defaults.LifetimeDays.Days != 90 || b.Defaults.RotationThresholdDays.Days != 45 || b.Defaults.MaxLifetimeDays != 200 ||
		b.CurrentEndsAt == nil || b.RotatesStraightAway {
		t.Errorf("b-lifetime: %+v", b)
	}
	if b := o.differing(o.avery, "q=i-ops-grace").Bindings[0]; b.RegisteredVault == nil || b.RegisteredVault.Name != "Shared vault" || b.RegisteredVault.Id != vault {
		t.Errorf("i-ops-grace's vault: %+v", b.RegisteredVault)
	}
	// It expires in 40 days: due with a new binding's 45, not its own 30, if
	// that's what the filter is about.
	if !o.differing(o.avery, "q=d-rotation").Bindings[0].RotatesStraightAway || !o.differing(o.avery, "differs=rotationThresholdDays").Bindings[0].RotatesStraightAway {
		t.Error("d-rotation wouldn't rotate straight away, want that it would")
	}

	// The pages, two at a time, hold each once, in order.
	for _, query := range []string{"", "q=lifetime&", "differs=lifetimeDays&"} {
		want := secretNames(o.differing(o.avery, query+"limit=100"))
		var got []string
		next := ""
		for range want {
			l := o.differing(o.avery, query+"limit=2"+next)
			got = append(got, secretNames(l)...)
			if l.Total != len(want) {
				t.Errorf("%q: a page's total is %d, want %d", query, l.Total, len(want))
			}
			if l.NextCursor == nil {
				break
			}
			next = "&cursor=" + url.QueryEscape(*l.NextCursor)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q, two at a time: %v, want %v", query, got, want)
		}
	}
	cursor := url.QueryEscape(*o.differing(o.avery, "limit=2").NextCursor)
	for _, query := range []string{"differs=lifetimeDays&cursor=" + cursor, ops + "&cursor=" + cursor, "q=a&cursor=" + cursor, "cursor=nonsense"} {
		wantError(t, h.get(o.avery.Client, differingPath+"?"+query), http.StatusBadRequest, "invalid_cursor")
	}
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	for _, query := range []string{"limit=0", "limit=101", "differs=nonsense", "teamId=nonsense"} {
		wantStatus(t, loose.get(o.avery.Client, differingPath+"?"+query), http.StatusBadRequest)
	}

	// The footers' counts, and who may ask.
	for _, tc := range []struct {
		who              *browser
		query            string
		differing, total int
	}{
		{o.avery, "", 7, 9}, {o.avery, payments, 5, 6}, {o.avery, ops, 2, 3},
		{o.blake, "", 5, 6}, {o.blake, payments, 5, 6}, {o.dana, ops, 2, 3},
	} {
		if got := o.differingCounts(tc.who, tc.query); got != (api.DifferingBindingCounts{Differing: tc.differing, Total: tc.total}) {
			t.Errorf("counts %q: %+v, want %d of %d", tc.query, got, tc.differing, tc.total)
		}
	}
	gale := h.browserFor(h.seedAccount("contoso", "Gale Guest", "gale@contoso.example", ""))
	h.onTeam(o.payments.Id, gale.accountID, api.TeamRoleMember)
	for _, path := range []string{differingPath, differingPath + "/counts"} {
		wantError(t, h.get(gale.Client, path), http.StatusForbidden, "forbidden")
		wantError(t, h.get(gale.Client, path+"?"+payments), http.StatusForbidden, "forbidden")
		wantError(t, h.get(o.blake.Client, path+"?"+ops), http.StatusForbidden, "forbidden")
	}

	// A Locked Lifetime may be over the longest allowed: a binding that has
	// it is as a new one would be, so it isn't over the longest here.
	d := builtinDefaults()
	d.Lifetime = api.LifetimeDefault{Days: 300, MaxDays: 200, Locked: true}
	d.HeadsUpOffset.Days, d.RotationThreshold.Days = 60, 45
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	o.bind(o.hr, "j-locked", schedule5{300, 60, 45, 15, 0}, 80)
	if got := secretNames(o.differing(o.avery, "differs=lifetimeOverLongest")); !slices.Equal(got, []string{"c-over-longest"}) {
		t.Errorf("over the longest allowed, with a longer Lifetime Locked: %v, want c-over-longest alone", got)
	}
	if got := o.differingCounts(o.avery, ""); got != (api.DifferingBindingCounts{Differing: 9, Total: 10}) {
		t.Errorf("counts with the Lifetime Locked: %+v, want 9 of 10", got)
	}
}

// TestDifferingDefaultsAreForTeams holds the SQL that finds a new binding's
// values, coalesce(the Team's, the Organization's, the built-in), to
// rotationpolicy.ForTeam, which everything else uses: with each default
// built in, set by the Organization or the Team, and Locked by either, as
// the API leaves them.
func TestDifferingDefaultsAreForTeams(t *testing.T) {
	parallel(t)
	o := &differingOrg{newBindingsOrg(t)}
	h := o.h
	ctx, m := t.Context(), h.membership("contoso", o.avery)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	// No default has these, so both always differ in every value.
	odd := schedule5{333, 77, 66, 55, 7}
	o.bind(o.hr, "payments", odd, 300)
	o.bind(o.export, "operations", odd, 300)
	svc := tenancy.New(h.pool, nil, nil)
	check := func(when string) {
		t.Helper()
		d, err := svc.Defaults(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		list, err := svc.ListDifferingBindings(ctx, m, tenancy.DifferingFilter{Limit: 25})
		if err != nil || len(list.Bindings) != 2 {
			t.Fatalf("%s: %d bindings, %v", when, len(list.Bindings), err)
		}
		for _, b := range list.Bindings {
			team, err := tenancy.LoadTeamDefaults(ctx, dbqOf(h), m.OrgID, &b.TeamID)
			if err != nil {
				t.Fatal(err)
			}
			want := rotationpolicy.ForTeam(d.Defaults, team)
			for what, v := range map[string][2]rotationpolicy.Value{
				"Lifetime": {b.Defaults.Lifetime, want.Lifetime}, "Heads-up email": {b.Defaults.HeadsUpOffset, want.HeadsUpOffset},
				"Rotation": {b.Defaults.RotationThreshold, want.RotationThreshold}, "Grace period": {b.Defaults.GracePeriod, want.GracePeriod},
				"Deletion warning email": {b.Defaults.DeletionWarningOffset, want.DeletionWarningOffset},
			} {
				if v[0].Days != v[1].Days || v[0].LockedBy != v[1].LockedBy {
					t.Errorf("%s, %s's %s: the list has %d days, Locked by %q, and ForTeam %d, by %q",
						when, b.TeamName, what, v[0].Days, v[0].LockedBy, v[1].Days, v[1].LockedBy)
				}
			}
			if b.MaxLifetimeDays != d.Lifetime.MaxDays {
				t.Errorf("%s: the longest Lifetime is %d, want %d", when, b.MaxLifetimeDays, d.Lifetime.MaxDays)
			}
		}
	}
	check("nothing set")
	all := api.TeamDefaultValues{LifetimeDays: new(150), HeadsUpOffsetDays: new(50), RotationThresholdDays: new(35), DeletionWarningOffsetDays: new(20), GracePeriodDays: new(5)}
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, all), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{GracePeriodDays: new(0)}), http.StatusOK)
	check("the Teams' own, over the built-in ones")
	wantStatus(t, o.lockTeamDefaults(o.blake, o.payments.Id, all,
		api.TeamDefaultLocks{LifetimeDays: true, HeadsUpOffsetDays: true, RotationThresholdDays: true, DeletionWarningOffsetDays: true, GracePeriodDays: true}), http.StatusOK)
	check("the Team Locks its own")
	d := builtinDefaults()
	d.Lifetime = api.LifetimeDefault{Days: 160, MaxDays: 300}
	d.HeadsUpOffset.Days, d.RotationThreshold.Days, d.DeletionWarningOffset.Days, d.GracePeriod.Days = 55, 40, 25, 2
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	check("the Organization's changed too")
	d.Lifetime.Locked, d.GracePeriod.Locked = true, true
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	check("the Organization Locks some")
	d.HeadsUpOffset.Locked, d.RotationThreshold.Locked, d.DeletionWarningOffset.Locked = true, true, true
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	check("the Organization Locks every one")
}

// ofTheTeams asks for the path under rotation-bindings of the role matrix's
// Team's: a persona may own a Team of their own by the time it asks.
func ofTheTeams(path string) requestBuilder {
	return func(tg target) opRequest {
		return tg.at(http.MethodGet, "/rotation-bindings"+path+"?teamId="+tg.o.team.Id.String(), nil)
	}
}
