package audit_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// objectRows are rows of every kind of object an audit entry can name that
// has a place, for one Organization, by ID. members are Accounts that are
// its members; the first owns its Teams, made its claim and Membership
// requests, has its Subscriptions and prepared its bulk actions. Its app
// registrations are in its first Entra tenant, and its Rotation bindings,
// Registered vaults and
// client secrets (secrets, by key ID) spread over them and it, as its claim
// requests, Transfer requests (transfers, from each Team), Membership
// requests and Team extra addresses (teamExtras) do over its Teams. orgExtras are the Organization digest's extra addresses,
// and adminExtras Organization admin email's.
type objectRows struct {
	members, teams, tenants, apps, bindings, kvConnections, vaults   []uuid.UUID
	secrets, claims, memberships, invitations, teamExtras, orgExtras []uuid.UUID
	adminExtras, subscriptions, bulkActions, transfers               []uuid.UUID
	mail                                                             bool
}

// insertOrganization makes an Organization with ID id, created by a new
// Account that isn't its member.
func insertOrganization(t testing.TB, pool *pgxpool.Pool, id uuid.UUID, slug string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		WITH creator AS (
			INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
			VALUES (gen_random_uuid(), gen_random_uuid(), 'Creator') RETURNING id
		)
		INSERT INTO organizations (id, slug, name, created_by) SELECT $1, $2, $2, id FROM creator`, id, slug); err != nil {
		t.Fatalf("insert Organization %s: %v", slug, err)
	}
}

// insertObjectRows writes r's rows for org, in one transaction, as a Team
// needs its Team owner from the start.
func insertObjectRows(t testing.TB, pool *pgxpool.Pool, org uuid.UUID, r objectRows) {
	t.Helper()
	ctx := t.Context()
	steps := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO accounts (id, entra_tenant_id, entra_object_id, display_name)
			SELECT id, gen_random_uuid(), gen_random_uuid(), 'Member' FROM unnest($1::uuid[]) AS id`, []any{r.members}},
		{`INSERT INTO organization_members (organization_id, account_id, role)
			SELECT $1, id, 'member' FROM unnest($2::uuid[]) AS id`, []any{org, r.members}},
		{`INSERT INTO teams (id, organization_id, name, created_by)
			SELECT id, $1, 'Team ' || id, ($3::uuid[])[1] FROM unnest($2::uuid[]) AS id`, []any{org, r.teams, r.members}},
		{`INSERT INTO team_members (team_id, organization_id, account_id, role)
			SELECT id, $1, ($3::uuid[])[1], 'owner' FROM unnest($2::uuid[]) AS id`, []any{org, r.teams, r.members}},
		{`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
			SELECT id, $1, 'Tenant ' || id, gen_random_uuid(), 1, '\x00' FROM unnest($2::uuid[]) AS id`, []any{org, r.tenants}},
		{`INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name)
			SELECT id, $1, ($3::uuid[])[1], gen_random_uuid(), gen_random_uuid(), 'App ' || id FROM unnest($2::uuid[]) AS id`,
			[]any{org, r.apps, r.tenants}},
		{`INSERT INTO rotation_bindings (id, organization_id, app_registration_id, vault_uri, key_vault_secret_name,
				lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
			SELECT id, $1, ($3::uuid[])[1 + (n - 1) % cardinality($3::uuid[])], 'https://contoso.vault.azure.net/', 'secret-' || n,
				180, 40, 30, 15, 0
			FROM unnest($2::uuid[]) WITH ORDINALITY AS b (id, n)`, []any{org, r.bindings, r.apps}},
		{`INSERT INTO key_vault_connections (id, organization_id, display_name, tenant_id, client_id, client_secret_ciphertext, client_secret_key_version)
			SELECT id, $1, 'Writer ' || id, gen_random_uuid(), gen_random_uuid(), '\x00', 1 FROM unnest($2::uuid[]) AS id`,
			[]any{org, r.kvConnections}},
		{`INSERT INTO registered_vaults (id, organization_id, name, vault_uri, entra_tenant_id)
			SELECT id, $1, 'Vault ' || n, 'https://vault-' || n || '.vault.azure.net/', ($3::uuid[])[1]
			FROM unnest($2::uuid[]) WITH ORDINALITY AS v (id, n)`, []any{org, r.vaults, r.tenants}},
		{`INSERT INTO client_secrets (key_id, app_registration_id, display_name)
			SELECT id, ($2::uuid[])[1 + (n - 1) % cardinality($2::uuid[])], 'secret ' || n
			FROM unnest($1::uuid[]) WITH ORDINALITY AS s (id, n)`, []any{r.secrets, r.apps}},
		// Decided, as most requests an entry names are, so that one
		// requester may have several of a Team's.
		{`INSERT INTO claim_requests (id, organization_id, app_registration_id, team_id, team_name, requested_by, justification,
				status, decided_at)
			SELECT id, $1, ($3::uuid[])[1 + (n - 1) % cardinality($3::uuid[])], ($4::uuid[])[1 + (n - 1) % cardinality($4::uuid[])],
				'Team', ($5::uuid[])[1], 'Ours', 'denied', now()
			FROM unnest($2::uuid[]) WITH ORDINALITY AS c (id, n)`, []any{org, r.claims, r.apps, r.teams, r.members}},
		// Declined, so a receiving Team needn't differ from the giving one:
		// a decided request may have lost either.
		{`INSERT INTO transfer_requests (id, organization_id, app_registration_id, from_team_id, from_team_name, to_team_name,
				requested_by, status, decided_at)
			SELECT id, $1, ($3::uuid[])[1 + (n - 1) % cardinality($3::uuid[])], ($4::uuid[])[1 + (n - 1) % cardinality($4::uuid[])],
				'Team', 'Elsewhere', ($5::uuid[])[1], 'declined', now()
			FROM unnest($2::uuid[]) WITH ORDINALITY AS c (id, n)`, []any{org, r.transfers, r.apps, r.teams, r.members}},
		{`INSERT INTO membership_requests (id, organization_id, team_id, team_name, requested_by, status, decided_at)
			SELECT id, $1, ($3::uuid[])[1 + (n - 1) % cardinality($3::uuid[])], 'Team', ($4::uuid[])[1], 'denied', now()
			FROM unnest($2::uuid[]) WITH ORDINALITY AS m (id, n)`, []any{org, r.memberships, r.teams, r.members}},
		{`INSERT INTO invitations (id, organization_id, email, invited_by, expires_at)
			SELECT id, $1, 'invitee-' || n || '@contoso.example', ($3::uuid[])[1], now() + interval '7 days'
			FROM unnest($2::uuid[]) WITH ORDINALITY AS i (id, n)`, []any{org, r.invitations, r.members}},
		{`INSERT INTO team_extra_addresses (id, organization_id, team_id, address, address_key)
			SELECT id, $1, ($3::uuid[])[1 + (n - 1) % cardinality($3::uuid[])], 'ops-' || n || '@contoso.example', 'ops-' || n || '@contoso.example'
			FROM unnest($2::uuid[]) WITH ORDINALITY AS x (id, n)`, []any{org, r.teamExtras, r.teams}},
		{`INSERT INTO organization_digest_extra_addresses (id, organization_id, address, address_key)
			SELECT id, $1, 'digest-' || n || '@contoso.example', 'digest-' || n || '@contoso.example'
			FROM unnest($2::uuid[]) WITH ORDINALITY AS x (id, n)`, []any{org, r.orgExtras}},
		{`INSERT INTO organization_admin_extra_addresses (id, organization_id, address, address_key)
			SELECT id, $1, 'admins-' || n || '@contoso.example', 'admins-' || n || '@contoso.example'
			FROM unnest($2::uuid[]) WITH ORDINALITY AS x (id, n)`, []any{org, r.adminExtras}},
		{`INSERT INTO subscriptions (id, organization_id, account_id, event_kinds)
			SELECT id, $1, ($3::uuid[])[1], ARRAY['rotated'] FROM unnest($2::uuid[]) AS id`, []any{org, r.subscriptions, r.members}},
		{`INSERT INTO bulk_actions (id, organization_id, account_id, action, selection, expired_before, status, started_at, ended_at)
			SELECT id, $1, ($3::uuid[])[1], 'app_registrations.clean_up_expired', '{}', now(), 'finished', now(), now()
			FROM unnest($2::uuid[]) AS id`, []any{org, r.bulkActions, r.members}},
	}
	if r.mail {
		steps = append(steps, struct {
			sql  string
			args []any
		}{`INSERT INTO mail_connections (organization_id, tenant_id, client_id, sender_mailbox, client_secret_ciphertext,
				client_secret_key_version, updated_by)
			VALUES ($1, gen_random_uuid(), gen_random_uuid(), 'lookout@contoso.example', '\x00', 1, ($2::uuid[])[1])`, []any{org, r.members}})
	}
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, s := range steps {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("insert the objects of %s: %v", org, err)
	}
}

// newObjectRows is objectRows of n of each kind but the Entra tenant, of
// which there's one, and the Mail connection.
func newObjectRows(n int) objectRows {
	ids := func(n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.New()
		}
		return out
	}
	return objectRows{
		members: ids(n), teams: ids(n), tenants: ids(1), apps: ids(n), bindings: ids(n),
		kvConnections: ids(n), vaults: ids(n), secrets: ids(n), claims: ids(n), memberships: ids(n),
		invitations: ids(n), teamExtras: ids(n), orgExtras: ids(n), adminExtras: ids(n), subscriptions: ids(n), bulkActions: ids(n),
		transfers: ids(n),
		mail:      true,
	}
}
