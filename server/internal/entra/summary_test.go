package entra_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// summaryFromViews counts what GetAppRegistrationSummary counts, in the same
// columns, but reads the definitions from the views, which say what each
// means: app_registration_view, client_secret_view and the attention views.
// It's the meaning GetAppRegistrationSummary must keep, not a query to copy:
// its plan is why GetAppRegistrationSummary restates the views.
const summaryFromViews = `
WITH apps AS (
    SELECT a.id, a.entra_tenant_id, a.managed, a.team_id IS NOT NULL AS claimed,
        (a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection) AS in_entra,
        EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id) AS bound,
        EXISTS (SELECT 1 FROM exemptions x WHERE x.app_registration_id = a.id AND x.key_id IS NULL) AS whole_exempt
    FROM app_registration_view a
    WHERE a.organization_id = @organization_id
      AND (@team_id::uuid IS NULL OR a.team_id = @team_id::uuid)
), secrets AS (
    SELECT s.app_registration_id, s.managed, s.exempt, s.expiry_warnings, s.end_at
    FROM client_secret_view s
    JOIN apps a ON a.id = s.app_registration_id
    WHERE a.in_entra AND NOT s.superseded
), attention AS (
    SELECT c.app_registration_id, c.end_at <= @now::timestamptz AS expired
    FROM attention_client_secret_view c
    WHERE c.organization_id = @organization_id
      AND (@team_id::uuid IS NULL OR c.team_id = @team_id::uuid)
      AND c.end_at <= @until::timestamptz
), orphans AS (
    SELECT o.app_registration_id
    FROM attention_orphaned_client_secret_view o
    WHERE o.organization_id = @organization_id
      AND (@team_id::uuid IS NULL OR o.team_id = @team_id::uuid)
), superseded AS (
    SELECT c.app_registration_id
    FROM binding_client_secrets c
    JOIN apps a ON a.id = c.app_registration_id
    WHERE a.in_entra AND c.role = 'superseded'
      AND EXISTS (
          SELECT 1 FROM client_secrets s
          WHERE s.app_registration_id = c.app_registration_id AND s.key_id = c.key_id
            AND (s.end_at IS NULL OR s.end_at > @now::timestamptz))
), rotating AS (
    SELECT b.app_registration_id
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    JOIN binding_client_secrets c ON c.binding_id = b.id AND c.role = 'current'
    LEFT JOIN organization_defaults d ON d.organization_id = b.organization_id
    WHERE b.organization_id = @organization_id
      AND c.end_at IS NOT NULL AND b.paused_at IS NULL AND b.broken_at IS NULL
      AND c.end_at - make_interval(hours => 24 * CASE WHEN d.rotation_threshold_locked THEN d.rotation_threshold_days
          ELSE coalesce(b.rotation_threshold_days, d.rotation_threshold_days, @builtin_threshold_days::integer)
          END) <= @until::timestamptz
), bindings AS (
    SELECT b.app_registration_id, b.state
    FROM rotation_bindings b
    JOIN apps a ON a.id = b.app_registration_id
    WHERE b.organization_id = @organization_id
)
SELECT
    (SELECT count(*) FROM secrets)::integer AS client_secrets,
    (SELECT count(*) FROM attention WHERE expired)::integer AS expired_unmanaged,
    (SELECT count(*) FROM attention WHERE NOT expired)::integer AS expiring_unmanaged,
    (SELECT count(*) FROM secrets WHERE end_at IS NULL OR end_at > @now::timestamptz)::integer AS active,
    (SELECT count(*) FROM secrets WHERE NOT managed AND NOT exempt AND (end_at IS NULL OR end_at > @now::timestamptz))::integer AS unmanaged_active,
    (SELECT count(*) FROM secrets WHERE exempt AND (end_at IS NULL OR end_at > @now::timestamptz))::integer AS exempt_active,
    (SELECT count(*) FROM secrets
        WHERE exempt AND NOT expiry_warnings AND (end_at IS NULL OR end_at > @now::timestamptz))::integer AS exempt_without_warnings,
    (SELECT count(*) FROM orphans)::integer AS orphaned,
    (SELECT count(*) FROM superseded)::integer AS superseded,
    (SELECT count(*) FROM apps)::integer AS app_registrations,
    (SELECT count(*) FROM apps WHERE NOT managed)::integer AS unmanaged_app_registrations,
    (SELECT count(*) FROM apps a WHERE a.claimed AND EXISTS (
        SELECT 1 FROM secrets s
        WHERE s.app_registration_id = a.id AND NOT s.managed AND NOT s.exempt AND (s.end_at IS NULL OR s.end_at > @now::timestamptz)
    ))::integer AS partially_managed_app_registrations,
    (SELECT count(DISTINCT app_registration_id) FROM secrets
        WHERE NOT managed AND NOT exempt AND (end_at IS NULL OR end_at > @now::timestamptz))::integer AS with_unmanaged_active,
    (SELECT count(*) FROM apps a WHERE a.claimed AND NOT a.bound AND NOT EXISTS (
        SELECT 1 FROM secrets s
        WHERE s.app_registration_id = a.id AND NOT s.managed AND NOT s.exempt AND (s.end_at IS NULL OR s.end_at > @now::timestamptz)
    ) AND (a.whole_exempt OR EXISTS (
        SELECT 1 FROM secrets s
        WHERE s.app_registration_id = a.id AND s.exempt AND (s.end_at IS NULL OR s.end_at > @now::timestamptz)
    )))::integer AS exempt_app_registrations,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE expired)::integer AS with_expired_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM attention WHERE NOT expired)::integer AS with_expiring_unmanaged,
    (SELECT count(DISTINCT app_registration_id) FROM orphans)::integer AS with_orphaned,
    (SELECT count(DISTINCT app_registration_id) FROM bindings WHERE state IN ('broken', 'failing', 'paused'))::integer AS with_binding_attention,
    (SELECT count(DISTINCT app_registration_id) FROM superseded)::integer AS with_superseded,
    (SELECT count(DISTINCT app_registration_id) FROM rotating)::integer AS with_rotating,
    (SELECT count(*) FROM bindings)::integer AS rotation_bindings,
    (SELECT count(*) FROM rotating)::integer AS rotating,
    (SELECT count(*) FROM bindings WHERE state = 'broken')::integer AS broken,
    (SELECT count(*) FROM bindings WHERE state = 'failing')::integer AS failing,
    (SELECT count(*) FROM bindings WHERE state = 'paused')::integer AS paused,
    (SELECT count(DISTINCT entra_tenant_id) FROM apps)::integer AS entra_tenants,
    (@team_id::uuid IS NULL OR EXISTS (
        SELECT 1 FROM teams t WHERE t.id = @team_id::uuid AND t.organization_id = @organization_id
    ))::boolean AS team_found`

// summaryCheck compares GetAppRegistrationSummary with summaryFromViews, and
// keeps the most it saw of each column, so a test can tell that it compared
// something.
type summaryCheck struct {
	pool       *pgxpool.Pool
	now, until time.Time
	seen       map[string]int
	compared   int
}

// compare fails the test if the two differ in any column for the
// Organization, or the Team if it isn't nil. what says what it compares.
func (c *summaryCheck) compare(t *testing.T, what string, org uuid.UUID, team *uuid.UUID) {
	t.Helper()
	got, err := dbq.New(c.pool).GetAppRegistrationSummary(t.Context(), dbq.GetAppRegistrationSummaryParams{
		OrganizationID: org, TeamID: team, Now: c.now, Until: c.until, BuiltinThresholdDays: 30,
		AttentionStates: entra.AttentionBindingStates(),
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.pool.Query(t.Context(), summaryFromViews, pgx.NamedArgs{
		"organization_id": org, "team_id": team, "now": c.now, "until": c.until, "builtin_threshold_days": 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	// By name, so every column is compared with the same one.
	want, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[dbq.GetAppRegistrationSummaryRow])
	if err != nil {
		t.Fatal(err)
	}
	g, w := reflect.ValueOf(got), reflect.ValueOf(want)
	for i := range g.NumField() {
		name := g.Type().Field(i).Name
		if g.Field(i).Interface() != w.Field(i).Interface() {
			t.Errorf("%s: %s is %v, but the views say %v", what, name, g.Field(i), w.Field(i))
		}
		if w.Field(i).CanInt() {
			c.seen[name] = max(c.seen[name], int(w.Field(i).Int()))
		}
	}
	c.compared++
}

// populated fails the test if any column was always 0.
func (c *summaryCheck) populated(t *testing.T) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(c.seen)) {
		if c.seen[name] == 0 {
			t.Errorf("%s was 0 in all %d comparisons, so they say nothing of it", name, c.compared)
		}
	}
	t.Logf("%d comparisons; the most of each: %v", c.compared, c.seen)
}

// summarySeed writes rows for a summaryCheck.
type summarySeed struct {
	t       *testing.T
	pool    *pgxpool.Pool
	account uuid.UUID
	n       int
	batch   pgx.Batch
}

func newSummarySeed(t *testing.T, pool *pgxpool.Pool) *summarySeed {
	t.Helper()
	s := &summarySeed{t: t, pool: pool, account: uuid.New()}
	s.add(`INSERT INTO accounts (id, entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, gen_random_uuid(), gen_random_uuid(), 'Summary')`, s.account)
	return s
}

func (s *summarySeed) add(sql string, args ...any) { s.batch.Queue(sql, args...) }

// flush writes the rows added, in one transaction.
func (s *summarySeed) flush() {
	s.t.Helper()
	if err := s.pool.SendBatch(s.t.Context(), &s.batch).Close(); err != nil {
		s.t.Fatalf("seed: %v", err)
	}
	s.batch = pgx.Batch{}
}

// name is a name nothing else has.
func (s *summarySeed) name(kind string) string {
	s.n++
	return kind + "-" + strconv.Itoa(s.n)
}

func (s *summarySeed) organization() uuid.UUID {
	id := uuid.New()
	s.add(`INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, $2, $2, $3)`, id, s.name("org"), s.account)
	s.add(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, id, s.account)
	return id
}

func (s *summarySeed) team(org uuid.UUID) uuid.UUID {
	id := uuid.New()
	s.add(`INSERT INTO teams (id, organization_id, name, created_by) VALUES ($1, $2, $3, $4)`, id, org, s.name("team"), s.account)
	s.add(`INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'owner')`, id, org, s.account)
	return id
}

// entraTenant registers an Entra tenant whose Entra connection is clientID,
// self-rotated unless selfRotated is false; nil leaves it to the default.
func (s *summarySeed) entraTenant(org, clientID uuid.UUID, selfRotated *bool) uuid.UUID {
	id := uuid.New()
	s.add(`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, $3, $4, 1, '\x00')`, id, org, s.name("tenant"), clientID)
	if selfRotated != nil {
		s.add(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, enabled) VALUES ($1, 'entra', $2, $3)`,
			org, id, *selfRotated)
	}
	return id
}

func (s *summarySeed) mailConnection(org, clientID uuid.UUID, selfRotated *bool) {
	s.add(`INSERT INTO mail_connections (organization_id, tenant_id, client_id, sender_mailbox, client_secret_ciphertext,
			client_secret_key_version, updated_by)
		VALUES ($1, gen_random_uuid(), $2, 'lookout@example.com', '\x00', 1, $3)`, org, clientID, s.account)
	if selfRotated != nil {
		s.add(`INSERT INTO connection_self_rotations (organization_id, connection, mail_organization_id, enabled) VALUES ($1, 'mail', $1, $2)`,
			org, *selfRotated)
	}
}

func (s *summarySeed) keyVaultConnection(org, clientID uuid.UUID, selfRotated *bool) {
	id := uuid.New()
	s.add(`INSERT INTO key_vault_connections (id, organization_id, display_name, tenant_id, client_id, client_secret_ciphertext,
			client_secret_key_version)
		VALUES ($1, $2, $3, gen_random_uuid(), $4, '\x00', 1)`, id, org, s.name("vaults"), clientID)
	if selfRotated != nil {
		s.add(`INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, enabled) VALUES ($1, 'key_vault', $2, $3)`,
			org, id, *selfRotated)
	}
}

func (s *summarySeed) app(org, tenant, appID uuid.UUID, deleted bool, team *uuid.UUID) (id, objectID uuid.UUID) {
	id, objectID = uuid.New(), uuid.New()
	s.add(`INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name, deleted_in_entra_at)
		VALUES ($1, $2, $3, $4, $5, $6, CASE WHEN $7 THEN now() END)`, id, org, tenant, objectID, appID, s.name("app"), deleted)
	if team != nil {
		s.add(`INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`, id, org, *team)
	}
	return id, objectID
}

func (s *summarySeed) clientSecret(app, key uuid.UUID, end *time.Time) {
	s.add(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at) VALUES ($1, $2, 'secret', $3)`, app, key, end)
}

func (s *summarySeed) binding(org, app uuid.UUID) uuid.UUID {
	id := uuid.New()
	s.add(`INSERT INTO rotation_bindings (id, organization_id, app_registration_id, vault_uri, key_vault_secret_name)
		VALUES ($1, $2, $3, 'https://example.vault.azure.net/', $4)`, id, org, app, s.name("secret"))
	return id
}

func (s *summarySeed) bound(binding, app, key uuid.UUID, role string, end *time.Time) {
	s.add(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
		VALUES ($1, $2, $3, $4, $5, CASE WHEN $4 = 'superseded' THEN now() END)`, binding, app, key, role, end)
}

func (s *summarySeed) pending(binding, app, key uuid.UUID) {
	s.add(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id) VALUES ($1, $2, $3)`, binding, app, key)
}

func (s *summarySeed) orphan(org, app, key uuid.UUID) {
	s.add(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`, app, org, key)
}

// exempt exempts the client secret key, or the whole app registration if
// key is nil, under team's claim.
func (s *summarySeed) exempt(org, app, team uuid.UUID, key *uuid.UUID, expiryWarnings bool) {
	s.add(`INSERT INTO exemptions (organization_id, app_registration_id, key_id, team_id, reason, expiry_warnings)
		VALUES ($1, $2, $3, $4, 'Rotated by hand', $5)`, org, app, key, team, expiryWarnings)
}

// setSuperseded sets the client secret's flag, whatever the triggers that
// keep it think of it.
func (s *summarySeed) setSuperseded(app, key uuid.UUID, superseded bool) {
	s.add(`UPDATE client_secrets SET superseded = $3 WHERE app_registration_id = $1 AND key_id = $2`, app, key, superseded)
}

// TestSummaryMatchesViews: GetAppRegistrationSummary restates what the views
// define, so that Postgres plans it well, and must keep their meaning: every
// column is what summaryFromViews counts through the views. It's what fails
// if what those views say is managed, exempt, superseded, in Entra, a
// connection's app registration or in need of attention changes and the
// summary doesn't.
// Neither reads client_secret_view's orphaned:
// TestAttentionViewsMatchClientSecretView holds the attention views to it.
func TestSummaryMatchesViews(t *testing.T) {
	// Every state a client secret can be in, by itself: one per Team, so
	// no two mistakes cancel out.
	t.Run("every kind of client secret", func(t *testing.T) {
		db := dbtest.Migrated(t)
		pool := db.App
		s := newSummarySeed(t, pool)
		now := time.Now().UTC().Truncate(time.Microsecond)
		c := &summaryCheck{pool: pool, now: now, until: now.AddDate(0, 0, 30), seen: map[string]int{}}
		yes, no := true, false
		org := s.organization()
		entraApp, mailApp, vaultApp := uuid.New(), uuid.New(), uuid.New()
		tenant := s.entraTenant(org, entraApp, &yes)
		s.mailConnection(org, mailApp, nil)
		s.keyVaultConnection(org, vaultApp, &no)
		// Each connection's is in another Organization too, where it's an
		// app registration like any other.
		other := s.organization()
		otherTenant := s.entraTenant(other, uuid.New(), nil)
		for _, id := range []uuid.UUID{entraApp, mailApp, vaultApp} {
			app, _ := s.app(other, otherTenant, id, false, nil)
			s.clientSecret(app, uuid.New(), &now)
		}
		type scope struct {
			what string
			team uuid.UUID
		}
		var scopes []scope
		for _, app := range []struct {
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
			for _, role := range []string{"", "current", "superseded"} {
				for pending := range 3 {
					for _, orphaned := range []bool{false, true} {
						for _, superseded := range []bool{false, true} {
							for _, end := range []struct {
								what string
								at   *time.Time
							}{
								{"never", nil},
								{"now", &c.now},
								{"just after now", new(c.now.Add(time.Microsecond))},
								{"at the horizon", &c.until},
								{"just past the horizon", new(c.until.Add(time.Microsecond))},
							} {
								for _, exemption := range []string{"", "its own", "its app registration's, warnings off", "its own, over its app registration's, warnings off"} {
									team := s.team(org)
									appID := app.appID
									if appID == uuid.Nil {
										appID = uuid.New()
									}
									id, _ := s.app(org, tenant, appID, app.deleted, &team)
									key := uuid.New()
									s.clientSecret(id, key, end.at)
									switch exemption {
									case "its own":
										s.exempt(org, id, team, &key, true)
									case "its app registration's, warnings off":
										s.exempt(org, id, team, nil, false)
									case "its own, over its app registration's, warnings off":
										// Its own holds, with warnings off; its app registration's
										// keeps them.
										s.exempt(org, id, team, &key, false)
										s.exempt(org, id, team, nil, true)
									}
									if role != "" {
										s.bound(s.binding(org, id), id, key, role, end.at)
									}
									// Nothing stops two bindings having the
									// same one pending.
									for range pending {
										s.pending(s.binding(org, id), id, key)
									}
									if orphaned {
										s.orphan(org, id, key)
									}
									s.setSuperseded(id, key, superseded)
									scopes = append(scopes, scope{fmt.Sprintf("%s, exemption %q: role %q, pending %d, orphaned %t, superseded %t, expires %s",
										app.what, exemption, role, pending, orphaned, superseded, end.what), team})
								}
							}
						}
					}
				}
			}
			s.flush()
		}
		analyze(t, db)
		for _, sc := range scopes {
			c.compare(t, sc.what, org, &sc.team)
		}
		c.compare(t, "the Organization", org, nil)
		c.compare(t, "the other Organization", other, nil)
		c.compare(t, "another Organization's Team", other, &scopes[0].team)
		if len(scopes) != 5*3*3*2*2*5*4 {
			t.Errorf("compared %d kinds", len(scopes))
		}
	})

	// Organizations of any shape side by side, sharing connections' client
	// IDs and client secrets' key IDs, with what a sync, rotation or cleanup
	// may leave half done.
	t.Run("generated Organizations", func(t *testing.T) {
		db := dbtest.Migrated(t)
		pool := db.App
		now := time.Now().UTC().Truncate(time.Microsecond)
		c := &summaryCheck{pool: pool, now: now, until: now.AddDate(0, 0, 30), seen: map[string]int{}}
		for seed := range 40 {
			s := newSummarySeed(t, pool)
			s.n = seed * 1_000_000
			orgs := generateOrganizations(s, &dice{seed: seed}, now, c.until)
			s.flush()
			if seed%4 == 0 {
				analyze(t, db)
			}
			for i, o := range orgs {
				what := fmt.Sprintf("seed %d, Organization %d", seed, i)
				c.compare(t, what, o.id, nil)
				for j, team := range o.teams {
					c.compare(t, fmt.Sprintf("%s, Team %d", what, j), o.id, &team)
					c.compare(t, what+", another's Team", orgs[(i+1)%len(orgs)].id, &team)
				}
				c.compare(t, what+", no such Team", o.id, new(uuid.New()))
			}
		}
		c.populated(t)
	})
}

// analyze gives Postgres the tables' statistics. Only the owner role may.
func analyze(t *testing.T, d *dbtest.DB) {
	t.Helper()
	if _, err := d.Owner.Exec(t.Context(), `ANALYZE`); err != nil {
		t.Fatal(err)
	}
}

// dice makes choices that are the same for the same seed.
type dice struct{ seed, rolls int }

// roll is from 0 to n-1.
func (d *dice) roll(n int) int {
	d.rolls++
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %d", d.seed, d.rolls))
	return int(binary.BigEndian.Uint32(sum[:])) % n
}

// in is true one time in n.
func (d *dice) in(n int) bool { return d.roll(n) == 0 }

// maybe is true, false or nil, which leaves something to its default.
func (d *dice) maybe() *bool {
	switch d.roll(3) {
	case 0:
		return nil
	case 1:
		return new(true)
	}
	return new(false)
}

func pick[T any](d *dice, from ...T) T { return from[d.roll(len(from))] }

type generatedOrganization struct {
	id    uuid.UUID
	teams []uuid.UUID
}

// generateOrganizations adds three Organizations that share a few client IDs
// between them, for their connections and app registrations, and a few key
// IDs, for their client secrets.
func generateOrganizations(s *summarySeed, d *dice, now, until time.Time) []generatedOrganization {
	shared := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	sharedKeys := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	clientID := func() uuid.UUID {
		if d.in(3) {
			return uuid.New()
		}
		return pick(d, shared...)
	}
	end := func() *time.Time {
		return pick(d, nil, &now, &until, new(now.AddDate(0, 0, -d.roll(400))), new(now.Add(time.Microsecond)),
			new(until.Add(time.Microsecond)), new(now.AddDate(0, 0, d.roll(60))), new(now.AddDate(0, 0, d.roll(700))))
	}
	var orgs []generatedOrganization
	for range 3 {
		o := generatedOrganization{id: s.organization()}
		for range d.roll(3) {
			o.teams = append(o.teams, s.team(o.id))
		}
		type entraTenant struct{ id, clientID uuid.UUID }
		var tenants []entraTenant
		for range 1 + d.roll(3) {
			id := clientID()
			tenants = append(tenants, entraTenant{s.entraTenant(o.id, id, d.maybe()), id})
		}
		if d.in(2) {
			s.mailConnection(o.id, clientID(), d.maybe())
		}
		for range d.roll(3) {
			s.keyVaultConnection(o.id, clientID(), d.maybe())
		}
		if d.in(2) {
			s.add(`INSERT INTO organization_defaults (organization_id, lifetime_days, lifetime_locked, allowed_lifetime_days,
					rotation_threshold_days, rotation_threshold_locked, heads_up_offset_days, heads_up_offset_locked,
					deletion_warning_offset_days, deletion_warning_offset_locked, unmanaged_expiry_warning_offset_days)
				VALUES ($1, 90, false, '{90}', $2, $3, 7, false, 7, false, '{30}')`, o.id, 1+d.roll(90), d.in(2))
		}
		for range d.roll(25) {
			tenant := pick(d, tenants...)
			var team *uuid.UUID
			if len(o.teams) > 0 && d.in(2) {
				team = &o.teams[d.roll(len(o.teams))]
			}
			appID := uuid.New()
			switch d.roll(6) {
			case 0:
				appID = tenant.clientID
			case 1, 2:
				appID = clientID()
			}
			app, objectID := s.app(o.id, tenant.id, appID, d.in(6), team)
			// Exempt as a whole, under the claim, keeping expiry warnings
			// or not.
			if team != nil && d.in(4) {
				s.exempt(o.id, app, *team, nil, d.in(2))
			}
			var bindings []uuid.UUID
			for range pick(d, 0, 0, 1, 1, 2) {
				bindings = append(bindings, s.binding(o.id, app))
				s.add(`UPDATE rotation_bindings SET
						paused_at = CASE WHEN $2 THEN now() END, broken_at = CASE WHEN $3 THEN now() END,
						failing_since = CASE WHEN $4 THEN now() END, rotation_threshold_days = $5,
						rotation_requested_at = CASE WHEN $6 THEN now() END
					WHERE id = $1`, bindings[len(bindings)-1], d.in(5), d.in(5), d.in(4),
					pick(d, nil, new(1+d.roll(120))), d.in(4))
				// A rotation that holds the lease, waits for Entra, or was
				// asked not to: the summary counts none of it.
				if d.in(3) {
					s.add(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(),
							rotation_created_at = now(), rotation_writes_at = CASE WHEN $2 THEN now() + interval '5 minutes' END,
							rotation_write_now_at = CASE WHEN $3 THEN now() END, rotation_write_now_by = CASE WHEN $3 THEN $4::uuid END
						WHERE id = $1`, bindings[len(bindings)-1], d.in(2), d.in(2), s.account)
				}
			}
			hasCurrent := map[uuid.UUID]bool{}
			// Key IDs that other app registrations have too, here and in the
			// other Organizations: only with its app registration does one
			// name a client secret.
			keys := slices.Clone(sharedKeys)
			for range d.roll(6) {
				at := end()
				key := uuid.New()
				if d.in(2) && len(keys) > 0 {
					key, keys = keys[0], keys[1:]
				}
				// Gone from Entra, or not mirrored yet, one time in six.
				if !d.in(6) {
					s.clientSecret(app, key, at)
					// Exempt by itself, under the claim, which a binding or
					// an orphan below may outlast.
					if team != nil && d.in(3) {
						s.exempt(o.id, app, *team, &key, d.in(2))
					}
				}
				if len(bindings) > 0 && d.in(2) {
					b := pick(d, bindings...)
					role := "superseded"
					if !hasCurrent[b] && d.in(2) {
						role, hasCurrent[b] = "current", true
					}
					// The binding may know another expiry than the mirror.
					s.bound(b, app, key, role, pick(d, at, at, end()))
				}
				for _, b := range bindings {
					if d.in(6) {
						s.pending(b, app, key)
					}
				}
				if d.in(4) {
					s.orphan(o.id, app, key)
				}
				if appID == tenant.clientID && d.in(3) {
					s.add(`INSERT INTO connection_superseded_client_secrets (self_rotation_id, entra_tenant_id, object_id, key_id)
						SELECT id, $1, $2, $3 FROM connection_self_rotations WHERE entra_tenant_id = $1
						ON CONFLICT DO NOTHING`, tenant.id, objectID, key)
				}
				// Superseded without a binding, as once a connection's
				// released, or out of step with one.
				if d.in(8) {
					s.setSuperseded(app, key, d.in(2))
				}
			}
		}
		orgs = append(orgs, o)
	}
	return orgs
}

// checkSummaryPlan fails the test if Postgres's plan for the Organization's
// or the Team's summary costs so much that the Organization growing
// somewhat, or its tables not being vacuumed, would have Postgres compile it
// (JIT), which takes longer than running it; or if it runs a subquery for
// each app registration. It checks the plan for these values, and the
// generic plan, which Postgres may use once a connection has run it often.
func checkSummaryPlan(ctx context.Context, t *testing.T, pool *pgxpool.Pool, m tenancy.Membership, team *uuid.UUID) {
	t.Helper()
	var above float64
	if err := pool.QueryRow(ctx, `SELECT current_setting('jit_above_cost')::float8`).Scan(&above); err != nil {
		t.Fatal(err)
	}
	if above <= 0 {
		t.Fatalf("jit_above_cost is %.0f, so this checks nothing: leave the test server's at its default", above)
	}

	// The query as Summary sends it.
	cfg := pool.Config()
	sent := &sentQuery{}
	cfg.ConnConfig.Tracer = sent
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer traced.Close()
	if _, err := entra.New(traced, nil, nil, slog.New(slog.DiscardHandler)).Summary(ctx, m, team, entra.DefaultSummaryExpiryDays); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent.sql, "unmanaged_active") {
		t.Fatalf("Summary last sent another query, so this doesn't check its plan:\n%s", sent.sql)
	}

	rows, err := pool.Query(ctx, "EXPLAIN (VERBOSE) "+sent.sql, sent.args...)
	if err != nil {
		t.Fatal(err)
	}
	forValues, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for name, lines := range map[string][]string{
		"the plan for these values": forValues,
		"the generic plan":          explainGeneric(ctx, t, pool, sent.sql),
	} {
		text := strings.Join(lines, "\n")
		found := planCost.FindStringSubmatch(lines[0])
		if found == nil {
			t.Fatalf("%s has no cost:\n%s", name, text)
		}
		cost, err := strconv.ParseFloat(found[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s costs %.0f, and Postgres compiles one above %.0f", name, cost, above)
		if cost > above/4 {
			t.Errorf("%s costs %.0f, over a quarter of jit_above_cost, %.0f, above which Postgres compiles it:\n%s",
				name, cost, above, text)
		}
		if strings.Contains(text, "EXISTS(SubPlan") {
			t.Errorf("%s runs a subquery for each row:\n%s", name, text)
		}
	}
}

// explainGeneric is Postgres's plan for query whatever its parameters' values.
// EXPLAIN takes none then, so this sends it as it is.
func explainGeneric(ctx context.Context, t *testing.T, pool *pgxpool.Pool, query string) []string {
	t.Helper()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	results, err := conn.Conn().PgConn().Exec(ctx, "EXPLAIN (VERBOSE, GENERIC_PLAN) "+query).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range results {
		for _, row := range r.Rows {
			lines = append(lines, string(row[0]))
		}
	}
	if len(lines) == 0 {
		t.Fatal("EXPLAIN returned no generic plan")
	}
	return lines
}

// planCost is a plan's total cost, from the first line of EXPLAIN's text.
var planCost = regexp.MustCompile(`\.\.([0-9.]+) rows=`)

// sentQuery is a tracer that keeps the last query sent.
type sentQuery struct {
	sql  string
	args []any
}

func (s *sentQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.sql, s.args = data.SQL, data.Args
	return ctx
}

func (s *sentQuery) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
