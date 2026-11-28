package entra_test

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// TestManagementOf covers each status of an app registration, from its
// claim, its kind, whether it's in Entra and each of its client secrets'
// states (GLOSSARY, Managed and Partially managed).
func TestManagementOf(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	past, later := now.Add(-time.Microsecond), now.Add(time.Microsecond)
	app := uuid.New()
	secret := func(managed, superseded bool, end *time.Time) dbq.ClientSecretView {
		return dbq.ClientSecretView{AppRegistrationID: app, KeyID: uuid.New(), EndAt: end, Managed: &managed, Superseded: superseded}
	}
	team := uuid.New()
	claimed := dbq.AppRegistrationView{ID: app, TeamID: &team, Managed: true}
	unclaimed := dbq.AppRegistrationView{ID: app}

	t.Run("examples", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			app       dbq.AppRegistrationView
			secrets   []dbq.ClientSecretView
			want      entra.Management
			unmanaged int
		}{
			{"claimed, with no client secrets", claimed, nil, entra.ManagementManaged, 0},
			{"claimed, with every client secret bound", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(true, true, &later)}, entra.ManagementManaged, 0},
			{"claimed, with five client secrets and no Rotation binding", claimed,
				[]dbq.ClientSecretView{secret(false, false, nil), secret(false, false, &later), secret(false, false, &later),
					secret(false, false, nil), secret(false, false, &later)}, entra.ManagementPartiallyManaged, 5},
			{"claimed, with one bound and two hand-made", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(false, false, &later), secret(false, false, nil)},
				entra.ManagementPartiallyManaged, 2},
			// D7: an expired client secret is "Expired, unmanaged", and
			// needs deleting rather than managing.
			{"claimed, with one bound and one expired", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(false, false, &past)}, entra.ManagementManaged, 0},
			{"claimed, with one that expires exactly now", claimed,
				[]dbq.ClientSecretView{secret(false, false, &now)}, entra.ManagementManaged, 0},
			// Superseded client secrets are expected to expire, and are
			// cleaned up.
			{"claimed, with one superseded but not by a binding", claimed,
				[]dbq.ClientSecretView{secret(false, true, &later)}, entra.ManagementManaged, 0},
			{"claimed, with one whose managed flag is unknown", claimed,
				[]dbq.ClientSecretView{{AppRegistrationID: app, EndAt: &later}}, entra.ManagementPartiallyManaged, 1},
			{"unclaimed, with no client secrets", unclaimed, nil, entra.ManagementUnmanaged, 0},
			{"unclaimed, with two", unclaimed,
				[]dbq.ClientSecretView{secret(false, false, &later), secret(false, false, &past)}, entra.ManagementUnmanaged, 1},
			{"claimed and deleted in Entra", dbq.AppRegistrationView{ID: app, TeamID: &team, Managed: true, DeletedInEntraAt: &past},
				[]dbq.ClientSecretView{secret(false, false, &later)}, entra.ManagementManaged, 0},
			{"a connection's, self-rotated", dbq.AppRegistrationView{ID: app, Managed: true, IsEntraConnection: true},
				[]dbq.ClientSecretView{secret(false, false, &later), secret(false, false, nil)}, entra.ManagementManaged, 0},
			{"a connection's, not self-rotated", dbq.AppRegistrationView{ID: app, IsMailConnection: true},
				[]dbq.ClientSecretView{secret(false, false, &later)}, entra.ManagementUnmanaged, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, unmanaged := entra.ManagementOf(tc.app, tc.secrets, now)
				if got != tc.want || unmanaged != tc.unmanaged {
					t.Errorf("%s with %d unmanaged, want %s with %d", got, unmanaged, tc.want, tc.unmanaged)
				}
			})
		}
	})

	// Every kind of app registration, claimed or not, with each kind of
	// client secret by itself, beside another that's unmanaged and works,
	// and beside one that's bound.
	t.Run("every combination", func(t *testing.T) {
		kinds := []struct {
			what string
			set  func(*dbq.AppRegistrationView)
		}{
			{"an app registration", func(*dbq.AppRegistrationView) {}},
			{"an Entra connection's", func(a *dbq.AppRegistrationView) { a.IsEntraConnection = true }},
			{"the Mail connection's", func(a *dbq.AppRegistrationView) { a.IsMailConnection = true }},
			{"a Key Vault connection's", func(a *dbq.AppRegistrationView) { a.IsKeyVaultConnection = true }},
		}
		ends := []struct {
			what string
			at   *time.Time
		}{{"never expires", nil}, {"expired", &past}, {"expires now", &now}, {"expires later", &later}}
		n := 0
		for _, kind := range kinds {
			for _, isClaimed := range []bool{false, true} {
				for _, selfRotated := range []bool{false, true} {
					for _, deleted := range []bool{false, true} {
						a := dbq.AppRegistrationView{ID: app}
						kind.set(&a)
						connection := a.IsEntraConnection || a.IsMailConnection || a.IsKeyVaultConnection
						if selfRotated && !connection {
							// Only a connection's can be self-rotated.
							continue
						}
						if isClaimed {
							a.TeamID = &team
						}
						if deleted {
							a.DeletedInEntraAt = &past
						}
						// app_registration_view's managed.
						a.Managed = isClaimed || selfRotated
						for _, managed := range []bool{false, true} {
							for _, superseded := range []bool{false, true} {
								for _, end := range ends {
									one := secret(managed, superseded, end.at)
									works := !deleted && !connection && !superseded && (end.at == nil || end.at.After(now))
									unmanaged, besideUnmanaged := 0, 0
									if works && !managed {
										unmanaged = 1
									}
									if !deleted && !connection {
										besideUnmanaged = 1
									}
									for _, beside := range []struct {
										what      string
										secret    *dbq.ClientSecretView
										unmanaged int
									}{
										{"alone", nil, 0},
										{"beside a bound one", new(secret(true, false, &later)), 0},
										{"beside an unmanaged one that works", new(secret(false, false, &later)), besideUnmanaged},
									} {
										secrets := []dbq.ClientSecretView{one}
										if beside.secret != nil {
											secrets = append(secrets, *beside.secret)
										}
										wantUnmanaged := unmanaged + beside.unmanaged
										var want entra.Management
										switch {
										case connection && (isClaimed || selfRotated):
											want = entra.ManagementManaged
										case connection, !isClaimed:
											want = entra.ManagementUnmanaged
										case wantUnmanaged > 0:
											want = entra.ManagementPartiallyManaged
										default:
											want = entra.ManagementManaged
										}
										got, gotUnmanaged := entra.ManagementOf(a, secrets, now)
										if got != want || gotUnmanaged != wantUnmanaged {
											t.Errorf("%s, claimed %t, self-rotated %t, deleted %t; a client secret managed %t, superseded %t, %s, %s: %s with %d unmanaged, want %s with %d",
												kind.what, isClaimed, selfRotated, deleted, managed, superseded, end.what, beside.what,
												got, gotUnmanaged, want, wantUnmanaged)
										}
										n++
									}
								}
							}
						}
					}
				}
			}
		}
		// 4 kinds, claimed or not, deleted or not, and self-rotated or not
		// for the 3 connections; 16 client secrets, 3 ways each.
		if want := (1*2*2 + 3*2*2*2) * 16 * 3; n != want {
			t.Errorf("checked %d combinations, want %d", n, want)
		}
	})
}

// TestManagementAgrees: the master list's statuses, its management filter
// and the summary's counts say the same of every app registration, from
// what's stored, for every kind of client secret the summary tests know,
// on every kind of app registration, claimed or not. A single client
// secret's status is also checked against what its seed says it is.
func TestManagementAgrees(t *testing.T) {
	db := dbtest.Migrated(t)
	pool := db.App
	ctx := t.Context()
	s := newSummarySeed(t, pool)
	now := time.Now().UTC().Truncate(time.Microsecond)
	yes, no := true, false
	org := s.organization()
	team := s.team(org)
	entraApp, mailApp, vaultApp := uuid.New(), uuid.New(), uuid.New()
	tenant := s.entraTenant(org, entraApp, &yes)
	s.mailConnection(org, mailApp, nil)
	s.keyVaultConnection(org, vaultApp, &no)

	type seeded struct {
		what string
		// single is whether it has one client secret, whose state want
		// says, or one of each.
		single    bool
		want      entra.Management
		unmanaged int
	}
	seeds := map[uuid.UUID]seeded{}
	for _, kind := range []struct {
		what    string
		appID   uuid.UUID
		deleted bool
	}{
		{"an app registration", uuid.Nil, false},
		{"one deleted in Entra", uuid.Nil, true},
		{"an Entra connection's", entraApp, false},
		{"the Mail connection's", mailApp, false},
		{"a Key Vault connection's", vaultApp, false},
	} {
		for _, claimed := range []bool{false, true} {
			var claim *uuid.UUID
			if claimed {
				claim = &team
			}
			appID := func() uuid.UUID {
				if kind.appID != uuid.Nil {
					return kind.appID
				}
				return uuid.New()
			}
			// One with no client secrets.
			id, _ := s.app(org, tenant, appID(), kind.deleted, claim)
			seeds[id] = seeded{what: fmt.Sprintf("%s, claimed %t, with no client secrets", kind.what, claimed)}
			// One with one of each kind.
			all, _ := s.app(org, tenant, appID(), kind.deleted, claim)
			seeds[all] = seeded{what: fmt.Sprintf("%s, claimed %t, with one of each", kind.what, claimed)}
			for _, role := range []string{"", "current", "superseded"} {
				for pending := range 2 {
					for _, orphaned := range []bool{false, true} {
						for _, superseded := range []bool{false, true} {
							for _, end := range []struct {
								what string
								at   *time.Time
							}{
								{"never", nil},
								{"now", &now},
								{"just after now", new(now.Add(time.Microsecond))},
								{"just before now", new(now.Add(-time.Microsecond))},
							} {
								for _, app := range []uuid.UUID{uuid.Nil, all} {
									single := app == uuid.Nil
									if single {
										app, _ = s.app(org, tenant, appID(), kind.deleted, claim)
									}
									key := uuid.New()
									s.clientSecret(app, key, end.at)
									if role != "" {
										s.bound(s.binding(org, app), app, key, role, end.at)
									}
									for range pending {
										s.pending(s.binding(org, app), app, key)
									}
									if orphaned {
										s.orphan(org, app, key)
									}
									s.setSuperseded(app, key, superseded)
									if !single {
										continue
									}
									// What the seed says, without the
									// views.
									works := !kind.deleted && kind.appID == uuid.Nil && !superseded &&
										(end.at == nil || end.at.After(now))
									managed := role != "" || pending > 0
									sd := seeded{what: fmt.Sprintf("%s, claimed %t: role %q, pending %d, orphaned %t, superseded %t, expires %s",
										kind.what, claimed, role, pending, orphaned, superseded, end.what), single: true}
									if works && !managed {
										sd.unmanaged = 1
									}
									switch {
									case (kind.appID == entraApp || kind.appID == mailApp) && !claimed:
										// Self-rotated: the Entra
										// connection's is on, and the Mail
										// connection's on by default.
										sd.want = entra.ManagementManaged
									case !claimed:
										sd.want = entra.ManagementUnmanaged
									case sd.unmanaged > 0:
										sd.want = entra.ManagementPartiallyManaged
									default:
										sd.want = entra.ManagementManaged
									}
									seeds[app] = sd
								}
							}
						}
					}
				}
			}
		}
	}
	s.flush()
	analyze(t, db)

	svc := entra.New(pool, nil, nil, slog.New(slog.DiscardHandler))
	svc.Now = func() time.Time { return now }
	m := tenancy.Membership{AccountID: s.account, OrgID: org, Role: tenancy.RoleAdmin}
	list := func(f entra.Filter) map[uuid.UUID]entra.AppRegistration {
		t.Helper()
		out := map[uuid.UUID]entra.AppRegistration{}
		o := entra.ListOptions{Filter: f, Size: entra.MaxPageSize}
		for {
			page, err := svc.AppRegistrationsIn(ctx, pool, m, o)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range page.Items {
				out[a.ID] = a
			}
			if page.Next == "" {
				if len(out) != page.Total {
					t.Fatalf("listed %d of %d", len(out), page.Total)
				}
				return out
			}
			o.After = page.Next
		}
	}

	everything := list(entra.Filter{})
	if len(everything) != len(seeds) {
		t.Fatalf("listed %d app registrations, seeded %d", len(everything), len(seeds))
	}
	by := map[entra.Management][]uuid.UUID{}
	for id, a := range everything {
		sd := seeds[id]
		by[a.Management] = append(by[a.Management], id)
		if sd.single && (a.Management != sd.want || a.UnmanagedClientSecrets != sd.unmanaged) {
			t.Errorf("%s: %s with %d unmanaged, want %s with %d", sd.what, a.Management, a.UnmanagedClientSecrets, sd.want, sd.unmanaged)
		}
		// The detail reads it the same way.
		one, err := svc.AppRegistrationIn(ctx, pool, m, id)
		if err != nil {
			t.Fatal(err)
		}
		if one.Management != a.Management || one.UnmanagedClientSecrets != a.UnmanagedClientSecrets {
			t.Errorf("%s: the detail says %s with %d unmanaged, the list %s with %d",
				sd.what, one.Management, one.UnmanagedClientSecrets, a.Management, a.UnmanagedClientSecrets)
		}
	}
	for _, st := range entra.Managements() {
		if len(by[st]) == 0 {
			t.Errorf("nothing is %s, so this says nothing of it", st)
		}
	}

	// Each status, each pair and all three, as the filter keeps them.
	ids := func(m map[uuid.UUID]entra.AppRegistration) []uuid.UUID {
		return slices.SortedFunc(maps.Keys(m), func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	}
	sortIDs := func(s []uuid.UUID) []uuid.UUID {
		return slices.SortedFunc(slices.Values(s), func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	}
	all := entra.Managements()
	for _, keep := range [][]entra.Management{
		{all[0]}, {all[1]}, {all[2]}, {all[0], all[1]}, {all[0], all[2]}, {all[1], all[2]}, all, {all[1], all[1]},
	} {
		var want []uuid.UUID
		for _, st := range all {
			if slices.Contains(keep, st) {
				want = append(want, by[st]...)
			}
		}
		got := list(entra.Filter{Management: keep})
		if !slices.Equal(ids(got), sortIDs(want)) {
			t.Errorf("management %v keeps %d app registrations, but %d have those statuses", keep, len(got), len(want))
		}
		n, err := svc.CountAppRegistrations(ctx, org, entra.Filter{Management: keep})
		if err != nil || n != len(want) {
			t.Errorf("management %v counts %d (%v), want %d", keep, n, err, len(want))
		}
	}
	// It combines with the managed filter: Partially managed is managed.
	if got := list(entra.Filter{Managed: &yes, Management: []entra.Management{entra.ManagementPartiallyManaged}}); len(got) != len(by[entra.ManagementPartiallyManaged]) {
		t.Errorf("managed and Partially managed keeps %d, want %d", len(got), len(by[entra.ManagementPartiallyManaged]))
	}
	if got := list(entra.Filter{Managed: &no, Management: []entra.Management{entra.ManagementPartiallyManaged}}); len(got) != 0 {
		t.Errorf("unmanaged and Partially managed keeps %d, want none", len(got))
	}
	if _, err := svc.CountAppRegistrations(ctx, org, entra.Filter{Management: []entra.Management{"exempt"}}); err == nil {
		t.Error("an unknown status filters")
	}

	// The summary, for the Organization and for the Team.
	sum, err := svc.Summary(ctx, m, nil, entra.DefaultSummaryExpiryDays)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sum.AppRegistrations.PartiallyManaged, len(by[entra.ManagementPartiallyManaged]); got != want {
		t.Errorf("the summary counts %d Partially managed, the list %d", got, want)
	}
	if got, want := sum.AppRegistrations.Unmanaged, len(by[entra.ManagementUnmanaged]); got != want {
		t.Errorf("the summary counts %d unmanaged, the list %d", got, want)
	}
	teamSum, err := svc.Summary(ctx, m, &team, entra.DefaultSummaryExpiryDays)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := teamSum.AppRegistrations.PartiallyManaged, len(by[entra.ManagementPartiallyManaged]); got != want {
		t.Errorf("the Team's summary counts %d Partially managed, the list %d", got, want)
	}
}
