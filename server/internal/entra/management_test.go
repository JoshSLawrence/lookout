package entra_test

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// TestManagementOf covers each status of an app registration, from its
// claim, its kind, whether it's in Entra, its exemption and Rotation
// bindings, and each of its client secrets' states (GLOSSARY, Managed,
// Partially managed and Exempt).
func TestManagementOf(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	past, later := now.Add(-time.Microsecond), now.Add(time.Microsecond)
	app := uuid.New()
	secret := func(managed, superseded bool, end *time.Time) dbq.ClientSecretView {
		no := false
		return dbq.ClientSecretView{AppRegistrationID: app, KeyID: uuid.New(), EndAt: end, Managed: &managed, Superseded: superseded, Exempt: &no}
	}
	// exempt is one an exemption is in force on: client_secret_view says
	// so only of one that's neither managed, superseded nor orphaned.
	exempt := func(end *time.Time) dbq.ClientSecretView {
		cs, yes := secret(false, false, end), true
		cs.Exempt = &yes
		return cs
	}
	team := uuid.New()
	claimed := dbq.AppRegistrationView{ID: app, TeamID: &team, Managed: true}
	unclaimed := dbq.AppRegistrationView{ID: app}
	none, wholeApp, bound, both := entra.Coverage{}, entra.Coverage{Exempt: true}, entra.Coverage{Bound: true}, entra.Coverage{Exempt: true, Bound: true}

	t.Run("examples", func(t *testing.T) {
		for _, tc := range []struct {
			name              string
			app               dbq.AppRegistrationView
			secrets           []dbq.ClientSecretView
			coverage          entra.Coverage
			want              entra.Management
			unmanaged, exempt int
		}{
			{"claimed, with no client secrets", claimed, nil, none, entra.ManagementManaged, 0, 0},
			{"claimed, with every client secret bound", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(true, true, &later)}, bound, entra.ManagementManaged, 0, 0},
			{"claimed, with five client secrets and no Rotation binding", claimed,
				[]dbq.ClientSecretView{secret(false, false, nil), secret(false, false, &later), secret(false, false, &later),
					secret(false, false, nil), secret(false, false, &later)}, none, entra.ManagementPartiallyManaged, 5, 0},
			{"claimed, with one bound and two hand-made", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(false, false, &later), secret(false, false, nil)},
				bound, entra.ManagementPartiallyManaged, 2, 0},
			// D7: an expired client secret is "Expired, unmanaged", and
			// needs deleting rather than managing.
			{"claimed, with one bound and one expired", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), secret(false, false, &past)}, bound, entra.ManagementManaged, 0, 0},
			{"claimed, with one that expires exactly now", claimed,
				[]dbq.ClientSecretView{secret(false, false, &now)}, none, entra.ManagementManaged, 0, 0},
			// Superseded client secrets are expected to expire, and are
			// cleaned up.
			{"claimed, with one superseded but not by a binding", claimed,
				[]dbq.ClientSecretView{secret(false, true, &later)}, none, entra.ManagementManaged, 0, 0},
			{"claimed, with one whose managed flag is unknown", claimed,
				[]dbq.ClientSecretView{{AppRegistrationID: app, EndAt: &later}}, none, entra.ManagementPartiallyManaged, 1, 0},
			{"unclaimed, with no client secrets", unclaimed, nil, none, entra.ManagementUnmanaged, 0, 0},
			{"unclaimed, with two", unclaimed,
				[]dbq.ClientSecretView{secret(false, false, &later), secret(false, false, &past)}, none, entra.ManagementUnmanaged, 1, 0},
			{"claimed and deleted in Entra", dbq.AppRegistrationView{ID: app, TeamID: &team, Managed: true, DeletedInEntraAt: &past},
				[]dbq.ClientSecretView{secret(false, false, &later)}, none, entra.ManagementManaged, 0, 0},
			{"a connection's, self-rotated", dbq.AppRegistrationView{ID: app, Managed: true, IsEntraConnection: true},
				[]dbq.ClientSecretView{secret(false, false, &later), secret(false, false, nil)}, none, entra.ManagementManaged, 0, 0},
			{"a connection's, not self-rotated", dbq.AppRegistrationView{ID: app, IsMailConnection: true},
				[]dbq.ClientSecretView{secret(false, false, &later)}, none, entra.ManagementUnmanaged, 0, 0},

			// An exempt client secret stops counting as unmanaged.
			{"claimed, with one exempt and one hand-made", claimed,
				[]dbq.ClientSecretView{exempt(&later), secret(false, false, nil)}, none, entra.ManagementPartiallyManaged, 1, 1},
			// D2: nothing bound and everything exempt is Exempt, not Managed.
			{"D2: claimed, with every client secret exempt and nothing bound", claimed,
				[]dbq.ClientSecretView{exempt(&later), exempt(nil)}, none, entra.ManagementExempt, 0, 2},
			{"D2: claimed and exempt as a whole, with no client secrets", claimed, nil, wholeApp, entra.ManagementExempt, 0, 0},
			// The whole app registration's exemption covers client secrets
			// added later: client_secret_view says they're exempt.
			{"claimed and exempt as a whole, with one added later", claimed,
				[]dbq.ClientSecretView{exempt(&later)}, wholeApp, entra.ManagementExempt, 0, 1},
			// Bindings and a whole-app exemption together: the bindings keep
			// rotating, the rest is exempt, and it reads Managed.
			{"claimed, exempt as a whole, with a binding", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), exempt(&later)}, both, entra.ManagementManaged, 0, 1},
			{"claimed, with one bound and one exempt", claimed,
				[]dbq.ClientSecretView{secret(true, false, &later), exempt(&later)}, bound, entra.ManagementManaged, 0, 1},
			// A Broken binding is still a binding.
			{"claimed, exempt as a whole, with a binding and no client secret", claimed, nil, both, entra.ManagementManaged, 0, 0},
			// D7: an expired exempt client secret doesn't count either.
			{"D7: claimed, with one exempt that's expired", claimed,
				[]dbq.ClientSecretView{exempt(&past)}, none, entra.ManagementManaged, 0, 0},
			// D6: an exemption takes it out of the coverage counts whatever
			// it says of expiry warnings (slice 5), which aren't read here.
			// D8: an unclaimed app registration can't be exempt; were a
			// client secret on one exempt, it would still read Unmanaged.
			{"D8: unclaimed, with one exempt", unclaimed, []dbq.ClientSecretView{exempt(&later)}, none, entra.ManagementUnmanaged, 0, 1},
			// D9: a release ends its exemptions, and it's unclaimed: so it
			// reads Unmanaged, with its client secrets unmanaged.
			{"D9: released, its exemptions ended", unclaimed,
				[]dbq.ClientSecretView{secret(false, false, &later)}, none, entra.ManagementUnmanaged, 1, 0},
			{"claimed and deleted in Entra, exempt as a whole", dbq.AppRegistrationView{ID: app, TeamID: &team, Managed: true, DeletedInEntraAt: &past},
				[]dbq.ClientSecretView{exempt(&later)}, wholeApp, entra.ManagementExempt, 0, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, n := entra.ManagementOf(tc.app, tc.secrets, tc.coverage, now)
				if got != tc.want || n.Unmanaged != tc.unmanaged || n.Exempt != tc.exempt {
					t.Errorf("%s with %d unmanaged and %d exempt, want %s with %d and %d", got, n.Unmanaged, n.Exempt, tc.want, tc.unmanaged, tc.exempt)
				}
			})
		}
	})

	// Every kind of app registration, claimed or not, exempt as a whole or
	// not, with each kind of client secret by itself, beside another that's
	// unmanaged and works, beside one that's exempt and works, and beside
	// one that's bound.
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
		n, want := 0, 0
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
						for _, wholeExempt := range []bool{false, true} {
							// Only a claimed app registration that isn't a
							// connection's can be exempt.
							if wholeExempt && (!isClaimed || connection) {
								continue
							}
							for _, otherBinding := range []bool{false, true} {
								for _, managed := range []bool{false, true} {
									for _, superseded := range []bool{false, true} {
										for _, isExempt := range []bool{false, true} {
											// Only an unmanaged one can be exempt,
											// and only on a claimed app registration.
											if isExempt && (managed || superseded || !isClaimed || connection) {
												continue
											}
											for _, end := range ends {
												one := secret(managed, superseded, end.at)
												one.Exempt = &isExempt
												works := !deleted && !connection && !superseded && (end.at == nil || end.at.After(now))
												unmanaged, exempted := 0, 0
												switch {
												case works && !managed && !isExempt:
													unmanaged = 1
												case works && isExempt:
													exempted = 1
												}
												besideWorks := 0
												if !deleted && !connection {
													besideWorks = 1
												}
												for _, beside := range []struct {
													what              string
													secret            *dbq.ClientSecretView
													unmanaged, exempt int
												}{
													{"alone", nil, 0, 0},
													{"beside a bound one", new(secret(true, false, &later)), 0, 0},
													{"beside an unmanaged one that works", new(secret(false, false, &later)), besideWorks, 0},
													{"beside an exempt one that works", new(exempt(&later)), 0, besideWorks},
												} {
													if beside.secret != nil && *beside.secret.Exempt && (!isClaimed || connection) {
														continue
													}
													secrets := []dbq.ClientSecretView{one}
													if beside.secret != nil {
														secrets = append(secrets, *beside.secret)
													}
													// A managed client secret is a binding's.
													isBound := otherBinding || managed || (beside.secret != nil && *beside.secret.Managed)
													wantUnmanaged, wantExempt := unmanaged+beside.unmanaged, exempted+beside.exempt
													var wantStatus entra.Management
													switch {
													case connection && (isClaimed || selfRotated):
														wantStatus = entra.ManagementManaged
													case connection, !isClaimed:
														wantStatus = entra.ManagementUnmanaged
													case wantUnmanaged > 0:
														wantStatus = entra.ManagementPartiallyManaged
													case !isBound && (wholeExempt || wantExempt > 0):
														wantStatus = entra.ManagementExempt
													default:
														wantStatus = entra.ManagementManaged
													}
													got, gotN := entra.ManagementOf(a, secrets, entra.Coverage{Exempt: wholeExempt, Bound: isBound}, now)
													if got != wantStatus || gotN.Unmanaged != wantUnmanaged || gotN.Exempt != wantExempt {
														t.Errorf("%s, claimed %t, self-rotated %t, deleted %t, exempt as a whole %t, another binding %t; a client secret managed %t, superseded %t, exempt %t, %s, %s: %s with %d unmanaged and %d exempt, want %s with %d and %d",
															kind.what, isClaimed, selfRotated, deleted, wholeExempt, otherBinding, managed, superseded, isExempt, end.what, beside.what,
															got, gotN.Unmanaged, gotN.Exempt, wantStatus, wantUnmanaged, wantExempt)
													}
													n++
												}
												want++
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if n < 3*want || n > 4*want {
			t.Errorf("checked %d combinations of %d client secrets", n, want)
		}
		t.Logf("checked %d combinations", n)
	})
}

// TestManagementAgrees: the master list's statuses, its management filter
// and the summary's counts say the same of every app registration, from
// what's stored, for every kind of client secret the summary tests know,
// on every kind of app registration, claimed or not, exempt as a whole or
// not, with its client secrets exempt or not. A single client secret's
// status is also checked against what its seed says it is, and the
// counts of unmanaged and exempt client secrets, and their filters,
// against each other.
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
		single            bool
		want              entra.Management
		unmanaged, exempt int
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
			// Exemptions need a claim (D8).
			exemptions := []string{""}
			apps := []uuid.UUID{uuid.Nil, all}
			if claimed {
				exemptions = []string{"", "its own", "its app registration's", "both", "both, its own off", "both off"}
				// One with no client secrets, and one with one of each,
				// exempt as a whole.
				none, _ := s.app(org, tenant, appID(), kind.deleted, claim)
				s.exempt(org, none, team, nil, true)
				want := entra.ManagementExempt
				seeds[none] = seeded{what: fmt.Sprintf("%s, exempt as a whole, with no client secrets", kind.what), single: true, want: want}
				allExempt, _ := s.app(org, tenant, appID(), kind.deleted, claim)
				s.exempt(org, allExempt, team, nil, false)
				seeds[allExempt] = seeded{what: fmt.Sprintf("%s, exempt as a whole, with one of each", kind.what)}
				apps = append(apps, allExempt)
			}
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
								for _, into := range apps {
									for _, exemption := range exemptions {
										// A new app registration for each
										// single one; one of each, for the
										// rest, with no exemption variants.
										single, app := into == uuid.Nil, into
										if !single && exemption != "" {
											continue
										}
										if single {
											app, _ = s.app(org, tenant, appID(), kind.deleted, claim)
										}
										key := uuid.New()
										s.clientSecret(app, key, end.at)
										own := exemption == "its own" || strings.HasPrefix(exemption, "both")
										whole := exemption == "its app registration's" || strings.HasPrefix(exemption, "both")
										// Expiry warnings, each way round: its own alone
										// turns them off, its app registration's alone
										// keeps them; with both, its own, which holds,
										// keeps them over its app registration's off, or
										// turns them off over its app registration's on,
										// or both turn them off.
										ownWarns := exemption == "both"
										wholeWarns := exemption == "its app registration's" || exemption == "both, its own off"
										if own {
											s.exempt(org, app, team, &key, ownWarns)
										}
										if whole {
											s.exempt(org, app, team, nil, wholeWarns)
										}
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
										// An exemption is in force only on an
										// unmanaged one, and never an orphaned
										// one.
										isExempt := (own || whole) && !managed && !superseded && !orphaned
										sd := seeded{what: fmt.Sprintf("%s, claimed %t, exemption %q: role %q, pending %d, orphaned %t, superseded %t, expires %s",
											kind.what, claimed, exemption, role, pending, orphaned, superseded, end.what), single: true}
										switch {
										case works && isExempt:
											sd.exempt = 1
										case works && !managed:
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
										// managed is a binding's.
										case !managed && (whole || sd.exempt > 0):
											sd.want = entra.ManagementExempt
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
		if sd.single && (a.Management != sd.want || a.UnmanagedClientSecrets != sd.unmanaged || a.ExemptClientSecrets != sd.exempt) {
			t.Errorf("%s: %s with %d unmanaged and %d exempt, want %s with %d and %d",
				sd.what, a.Management, a.UnmanagedClientSecrets, a.ExemptClientSecrets, sd.want, sd.unmanaged, sd.exempt)
		}
		// The detail reads it the same way.
		one, err := svc.AppRegistrationIn(ctx, pool, m, id)
		if err != nil {
			t.Fatal(err)
		}
		if one.Management != a.Management || one.UnmanagedClientSecrets != a.UnmanagedClientSecrets || one.ExemptClientSecrets != a.ExemptClientSecrets {
			t.Errorf("%s: the detail says %s with %d unmanaged and %d exempt, the list %s with %d and %d",
				sd.what, one.Management, one.UnmanagedClientSecrets, one.ExemptClientSecrets, a.Management, a.UnmanagedClientSecrets, a.ExemptClientSecrets)
		}
	}
	for _, st := range entra.Managements() {
		if len(by[st]) == 0 {
			t.Errorf("nothing is %s, so this says nothing of it", st)
		}
	}

	// Each status, and every set of them, as the filter keeps them.
	ids := func(m map[uuid.UUID]entra.AppRegistration) []uuid.UUID {
		return slices.SortedFunc(maps.Keys(m), func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	}
	sortIDs := func(s []uuid.UUID) []uuid.UUID {
		return slices.SortedFunc(slices.Values(s), func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	}
	all := entra.Managements()
	sets := [][]entra.Management{{all[1], all[1]}}
	for bits := 1; bits < 1<<len(all); bits++ {
		var keep []entra.Management
		for i, st := range all {
			if bits&(1<<i) != 0 {
				keep = append(keep, st)
			}
		}
		sets = append(sets, keep)
	}
	for _, keep := range sets {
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
	if _, err := svc.CountAppRegistrations(ctx, org, entra.Filter{Management: []entra.Management{"ignored"}}); err == nil {
		t.Error("an unknown status filters")
	}

	// The client secrets each row counts, and the filters for them.
	unmanaged, exempt := 0, 0
	var withUnmanaged, withExempt []uuid.UUID
	for id, a := range everything {
		unmanaged += a.UnmanagedClientSecrets
		exempt += a.ExemptClientSecrets
		if a.ExemptClientSecrets > 0 {
			withExempt = append(withExempt, id)
		}
		// hasUnmanagedClientSecrets reads no app registration's kind, so
		// it's the unmanaged ones of every app registration, as the rows
		// count them for those in Entra that aren't a connection's.
		if a.UnmanagedClientSecrets > 0 {
			withUnmanaged = append(withUnmanaged, id)
		}
	}
	if exempt == 0 || unmanaged == 0 {
		t.Fatalf("%d unmanaged and %d exempt, so this says nothing of them", unmanaged, exempt)
	}
	if got := list(entra.Filter{HasExemptClientSecrets: &yes}); !slices.Equal(ids(got), sortIDs(withExempt)) {
		t.Errorf("hasExemptClientSecrets keeps %d, but %d count an exempt client secret", len(got), len(withExempt))
	}
	if got := list(entra.Filter{HasExemptClientSecrets: &no}); len(got)+len(withExempt) != len(everything) {
		t.Errorf("hasExemptClientSecrets=false keeps %d, want %d", len(got), len(everything)-len(withExempt))
	}
	// hasClientSecretsWithoutExpiryWarnings restates client_secret_view's
	// exempt and expiry_warnings as joins: it keeps exactly the app
	// registrations in Entra, not a connection's, with a client secret
	// that expires and that the view says is exempt with warnings off.
	var silenced []uuid.UUID
	for id, a := range everything {
		if a.DeletedInEntraAt != nil || a.IsEntraConnection || a.IsMailConnection || a.IsKeyVaultConnection {
			continue
		}
		for _, cs := range a.ClientSecrets {
			if cs.EndAt != nil && cs.Exempt != nil && *cs.Exempt && cs.ExpiryWarnings != nil && !*cs.ExpiryWarnings {
				silenced = append(silenced, id)
				break
			}
		}
	}
	if len(silenced) == 0 {
		t.Fatal("no client secret has its expiry warnings off, so this says nothing of them")
	}
	if got := list(entra.Filter{HasClientSecretsWithoutExpiryWarnings: &yes}); !slices.Equal(ids(got), sortIDs(silenced)) {
		t.Errorf("hasClientSecretsWithoutExpiryWarnings keeps %d, but %d have a client secret without them", len(got), len(silenced))
	}
	var warned []uuid.UUID
	for id := range everything {
		if !slices.Contains(silenced, id) {
			warned = append(warned, id)
		}
	}
	if got := list(entra.Filter{HasClientSecretsWithoutExpiryWarnings: &no}); !slices.Equal(ids(got), sortIDs(warned)) {
		t.Errorf("hasClientSecretsWithoutExpiryWarnings=false keeps %d, but %d have no client secret without them", len(got), len(warned))
	}
	hasUnmanaged := list(entra.Filter{HasUnmanagedClientSecrets: &yes})
	for _, id := range withUnmanaged {
		if _, ok := hasUnmanaged[id]; !ok {
			t.Errorf("%s: it counts %d unmanaged, but hasUnmanagedClientSecrets leaves it out", seeds[id].what, everything[id].UnmanagedClientSecrets)
		}
	}
	for id := range hasUnmanaged {
		for _, cs := range everything[id].ClientSecrets {
			if cs.Exempt != nil && *cs.Exempt && len(everything[id].ClientSecrets) == 1 {
				t.Errorf("%s: hasUnmanagedClientSecrets keeps it for an exempt client secret", seeds[id].what)
			}
		}
	}

	// The summary, for the Organization and for the Team.
	sum, err := svc.Summary(ctx, m, nil, entra.DefaultSummaryExpiryDays)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sum.AppRegistrations.PartiallyManaged, len(by[entra.ManagementPartiallyManaged]); got != want {
		t.Errorf("the summary counts %d Partially managed, the list %d", got, want)
	}
	if got, want := sum.AppRegistrations.Exempt, len(by[entra.ManagementExempt]); got != want {
		t.Errorf("the summary counts %d Exempt, the list %d", got, want)
	}
	if got, want := sum.AppRegistrations.Unmanaged, len(by[entra.ManagementUnmanaged]); got != want {
		t.Errorf("the summary counts %d unmanaged, the list %d", got, want)
	}
	if sum.ClientSecrets.UnmanagedActive != unmanaged || sum.ClientSecrets.ExemptActive != exempt {
		t.Errorf("the summary counts %d unmanaged and %d exempt client secrets, the list %d and %d",
			sum.ClientSecrets.UnmanagedActive, sum.ClientSecrets.ExemptActive, unmanaged, exempt)
	}
	teamSum, err := svc.Summary(ctx, m, &team, entra.DefaultSummaryExpiryDays)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := teamSum.AppRegistrations.PartiallyManaged, len(by[entra.ManagementPartiallyManaged]); got != want {
		t.Errorf("the Team's summary counts %d Partially managed, the list %d", got, want)
	}
	if got, want := teamSum.AppRegistrations.Exempt, len(by[entra.ManagementExempt]); got != want {
		t.Errorf("the Team's summary counts %d Exempt, the list %d", got, want)
	}
}
