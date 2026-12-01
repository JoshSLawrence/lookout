package db_test

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// credentialLike matches column names that may hold a credential or
// something derived from one.
var credentialLike = regexp.MustCompile(`secret|token|password|passwd|credential|cipher|key|verifier|nonce|csrf|cookie|hash|signature|bearer|auth`)

// freeFormLike matches names of text and jsonb columns that hold free-form
// content a credential could end up in by mistake: a payload, a request
// or webhook, a job's arguments, an error, what another service said.
var freeFormLike = regexp.MustCompile(`payload|webhook|body|args|metadata|details|data|header|url|uri|dsn|connection|config|blob|raw|value|error|reason|message|said`)

// freeFormTypes are the column types freeFormLike applies to.
var freeFormTypes = []string{"text", "jsonb", "json", "character varying", "ARRAY"}

// Column classes. Each classified column's description starts with one.
const (
	// sealed: the value is sealed with package secretbox under the AAD
	// named, and stored with its key version (ADR-0003).
	sealed = "sealed: "
	// keyVersion: the master key version that sealed a sealed column.
	keyVersion = "key version: "
	// hashed: only a one-way hash is stored, never the value.
	hashed = "hash: "
	// identifier: an ID or name that isn't a credential.
	identifier = "identifier: "
	// transient: a value that is secret but by design lives here briefly.
	transient = "transient: "
	// notSecret: named like a credential, but holds none.
	notSecret = "not secret: "
	// swept: free-form content Lookout writes, which must never hold a
	// value; the leak sweeps in package httpapi search it.
	swept = "swept: "
)

// classifiedColumns says what every credential-like column holds. A
// migration that adds a column whose name looks like a credential, any
// bytea column, or a text or jsonb column whose name says it holds
// free-form content, fails TestCredentialColumnsAreClassified until it's added
// here, saying why it's safe. A credential belongs in a sealed column,
// with an AAD that binds it to its row and a swap test
// (httpapi.TestSwappedCiphertextIsRefused); a generated client secret
// value belongs nowhere (ADR-0002).
var classifiedColumns = map[string]string{
	// Connection client secrets, the only credentials Lookout stores.
	"entra_tenants.client_secret_ciphertext":                sealed + "the Entra connection's client secret, AAD entra-connection:<tenant_id>",
	"entra_tenants.client_secret_key_version":               keyVersion + "of client_secret_ciphertext",
	"mail_connections.client_secret_ciphertext":             sealed + "the Mail connection's client secret, AAD mail-connection:<organization_id>",
	"mail_connections.client_secret_key_version":            keyVersion + "of client_secret_ciphertext",
	"key_vault_connections.client_secret_ciphertext":        sealed + "the Key Vault connection's client secret, AAD key-vault-connection:<id>",
	"key_vault_connections.client_secret_key_version":       keyVersion + "of client_secret_ciphertext",
	"key_vault_connections.client_secret_set_at":            notSecret + "when the client secret was entered",
	"key_vault_connections.client_secret_unreadable_at":     notSecret + "when the client secret stopped decrypting",
	"key_vault_connections.client_secret_unreadable_reason": notSecret + "why it doesn't decrypt, and what to do; never the value",
	"connection_self_rotations.pending_ciphertext":          sealed + "a self-rotation's new client secret until it's verified, with its connection's AAD",
	"connection_self_rotations.pending_key_version":         keyVersion + "of pending_ciphertext",
	"connection_previous_client_secrets.ciphertext":         sealed + "the client secret a connection had before its last self-rotation, for an hour, with its connection's AAD (ADR-0014)",
	"connection_previous_client_secrets.key_version":        keyVersion + "of ciphertext",
	"master_key_checks.check_value":                         notSecret + "a fixed check value sealed under each master key version, AAD keycheck:<version> (ADR-0011)",
	"entra_tenants.client_secret_set_at":                    notSecret + "when the client secret was entered",
	"entra_tenants.client_secret_unreadable_at":             notSecret + "when the client secret stopped decrypting",
	"entra_tenants.client_secret_unreadable_reason":         notSecret + "why it doesn't decrypt, and what to do; never the value",
	"mail_connections.client_secret_set_at":                 notSecret + "when the client secret was entered",
	"mail_connections.client_secret_unreadable_at":          notSecret + "when the client secret stopped decrypting",
	"mail_connections.client_secret_unreadable_reason":      notSecret + "why it doesn't decrypt, and what to do; never the value",
	"entra_tenants.key_vault_checked_at":                    notSecret + "when Lookout last got a Key Vault token with the Entra connection, or tried",
	"entra_tenants.key_vault_problem":                       notSecret + "why the Entra connection got no Key Vault token, as a problem code",
	"entra_tenants.key_vault_first_failure_at":              notSecret + "when it first got none, of the checks that failed in a row",
	"entra_tenants.key_vault_failing_since":                 notSecret + "since when getting none has counted as failing",
	"registered_vaults.last_test_no_token":                  notSecret + "whether Entra gave the connection no token as the vault was last tested",

	// Sessions and sign-in (ADR-0009).
	"sessions.token_hash":                             hashed + "SHA-256 of the session cookie's token",
	"sessions.csrf_token":                             notSecret + "the CSRF token, which GET /api/v1/me returns to the session's own browser; useless without the session cookie",
	"sign_in_attempts.token_hash":                     hashed + "SHA-256 of the sign-in attempt cookie's token",
	"sign_in_attempts.state":                          transient + "OIDC state, also in the authorize URL; the row is deleted when the callback takes it, or once it expires",
	"sign_in_attempts.nonce":                          transient + "OIDC nonce, also in the authorize URL; deleted with the row",
	"sign_in_attempts.code_verifier":                  transient + "PKCE verifier, useless without the authorization code, which is never stored; deleted with the row",
	"river_job.unique_key":                            hashed + "River's hash of a job's unique arguments, which never hold a value",
	"notification_deliveries.recipient_key":           identifier + "a recipient's lowercased address",
	"team_extra_addresses.address_key":                identifier + "a Team extra address, lowercased",
	"organization_digest_extra_addresses.address_key": identifier + "an Organization digest extra address, lowercased",
	"notification_deliveries.reason":                  notSecret + "why the recipient got the email: one of a fixed set of reasons, which a CHECK lists",
	"notification_deliveries.reason_team":             identifier + "the name of the Team that reason names",

	// Key IDs and names of client secrets in Entra and Key Vault.
	"client_secrets.key_id":                                    identifier + "a client secret's key ID in Entra",
	"certificates.key_id":                                      identifier + "a certificate's key ID in Entra",
	"binding_client_secrets.key_id":                            identifier + "a client secret's key ID in Entra",
	"removed_client_secrets.key_id":                            identifier + "the key ID of a client secret Lookout removed from Entra; never its value",
	"rotation_pending_client_secrets.key_id":                   identifier + "a client secret's key ID in Entra; never its value (ADR-0002)",
	"connection_self_rotations.key_id":                         identifier + "the connection's current client secret's key ID",
	"connection_self_rotations.pending_key_id":                 identifier + "the pending client secret's key ID",
	"connection_self_rotations.client_secret_saved_at":         notSecret + "when the client secret it's about was entered",
	"connection_self_rotations.key_vault_connection_id":        identifier + "Lookout's ID of the Key Vault connection",
	"connection_superseded_client_secrets.key_id":              identifier + "a superseded connection client secret's key ID",
	"notification_events.key_ids":                              identifier + "the key IDs of the client secrets an event is about",
	"lifecycle_occurrences.key_id":                             identifier + "a client secret's key ID in Entra",
	"notes.client_secret_id":                                   identifier + "the client secret a Note is on",
	"exemptions.key_id":                                        identifier + "the client secret an exemption is on, by its key ID in Entra",
	"subscriptions.client_secret_app_registration_id":          identifier + "the app registration of a subscribed client secret",
	"subscriptions.client_secret_key_id":                       identifier + "a subscribed client secret's key ID",
	"client_secret_attempts.key_id":                            identifier + "the key ID of the client secret a rotation attempt created; never its value",
	"expired_client_secret_cleanups.key_id":                    identifier + "an Expired client secret's key ID in Entra, queued for cleanup",
	"orphaned_client_secrets.key_id":                           identifier + "an orphaned client secret's key ID in Entra; Lookout no longer has its value",
	"bulk_action_items.done_key_ids":                           identifier + "the key IDs of the client secrets a bulk action's row deleted",
	"bulk_action_items.failed_key_ids":                         identifier + "the key IDs of the client secrets a bulk action's row didn't delete",
	"bulk_action_items.unconfirmed_key_ids":                    identifier + "the key IDs of the client secrets a bulk action's row may have deleted",
	"bulk_action_items.reason":                                 notSecret + "a code for why a bulk action's row was skipped",
	"app_registrations.client_secrets_reread_at":               notSecret + "when Lookout last re-read the app registration's client secrets from Entra",
	"rotation_bindings.key_vault_secret_name":                  identifier + "the Key Vault secret's name, never its value",
	"rotation_bindings.vault_key_vault_connection_id":          identifier + "the Key Vault connection recorded for an unregistered vault",
	"registered_vaults.key_vault_connection_id":                identifier + "the Key Vault connection a Registered vault is reached with",
	"organizations.unregistered_vault_key_vault_connection_id": identifier + "the Key Vault connection chosen for unregistered vaults",
	"entra_tenants.password_lifetime_days":                     notSecret + "the tenant's passwordLifetime policy",
	"entra_tenants.password_lifetime_status":                   notSecret + "whether the passwordLifetime policy could be read",
	"entra_tenants.password_max_lifetime":                      notSecret + "the passwordLifetime policy, as Entra returns it",

	// Free-form content Lookout writes. None may hold a value; the leak
	// sweeps search every one of them.
	"rotation_bindings.last_error":                    swept + "why the last rotation failed, and what to do",
	"binding_client_secrets.cleanup_error":            swept + "why removing a superseded client secret failed",
	"expired_client_secret_cleanups.cleanup_error":    swept + "why removing an Expired client secret failed",
	"expired_client_secret_cleanups.bad_request_said": swept + "what Graph said when removePassword answered 400",
	"bulk_action_items.message":                       swept + "what a bulk action's row did, or why not",
	"connection_self_rotations.last_error":            swept + "why the last self-rotation failed, and what to do",
	"entra_tenants.last_sync_error":                   swept + "why the last sync failed",
	"notification_deliveries.last_error":              swept + "why an email couldn't be sent",
	"notification_events.data":                        swept + "what an email says: names, key IDs, links and error messages",
	"audit_entries.details":                           swept + "what an audited change did: names, IDs and error messages",
	"river_job.args":                                  swept + "a job's arguments: IDs only",
	"river_job.errors":                                swept + "River's record of a job's errors",
	"river_job.metadata":                              swept + "River's own job metadata",
	"river_queue.metadata":                            swept + "River's own queue metadata",
	"river_notification.payload":                      swept + "River's LISTEN/NOTIFY payloads: queue names",
	"claim_requests.reason":                           swept + "why a claim request was decided, as a person wrote it",
	"membership_requests.message":                     swept + "what the requester told the Team owners, as a person wrote it",
	"membership_requests.reason":                      swept + "why a Membership request was decided, as a person wrote it",
	"notes.body":                                      swept + "a Note, as a person wrote it",
	"exemptions.reason":                               swept + "why a Team exempted a client secret or app registration, as a person wrote it",
	"rotation_bindings.vault_uri":                     identifier + "the vault's URI",
	"registered_vaults.vault_uri":                     identifier + "the Registered vault's URI",
	"team_rotation_defaults.vault_uri":                identifier + "the Team's default vault's URI",
	"connection_self_rotations.connection":            notSecret + "which kind of connection: entra, mail or key_vault",
}

// TestCredentialColumnsAreClassified fails when a column that may hold a
// credential isn't in classifiedColumns, or is there with a class its
// type can't hold, and when an entry names a column that no longer
// exists.
func TestCredentialColumnsAreClassified(t *testing.T) {
	d := dbtest.Migrated(t)
	for _, p := range credentialColumnProblems(t, d.Owner, classifiedColumns) {
		t.Error(p)
	}
}

// TestCredentialColumnGuardCatchesNewColumns proves the guard isn't
// vacuous: columns a migration might add, holding a credential in plain
// text or in a bytea, free-form text or jsonb a credential could land in,
// or sealed without a key version, each fail it, and so does an entry for
// a column that's gone. A plain column with a harmless name doesn't.
func TestCredentialColumnGuardCatchesNewColumns(t *testing.T) {
	d := dbtest.Migrated(t)
	for _, stmt := range []string{
		`ALTER TABLE organizations ADD COLUMN webhook_token text`,
		`ALTER TABLE organizations ADD COLUMN signing_blob bytea`,
		`ALTER TABLE accounts ADD COLUMN refresh_password text`,
		`ALTER TABLE mail_connections ADD COLUMN backup_ciphertext bytea`,
		`ALTER TABLE organizations ADD COLUMN webhook_url text`,
		`ALTER TABLE organizations ADD COLUMN sync_payload jsonb`,
		`ALTER TABLE accounts ADD COLUMN request_body text`,
		`ALTER TABLE accounts ADD COLUMN nickname text`,
		`ALTER TABLE accounts ADD COLUMN payload_count integer`,
	} {
		if _, err := d.Owner.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	classes := map[string]string{"mail_connections.backup_ciphertext": sealed + "planted", "organizations.gone_secret": notSecret + "planted"}
	for k, v := range classifiedColumns {
		classes[k] = v
	}
	got := strings.Join(credentialColumnProblems(t, d.Owner, classes), "\n")
	for _, want := range []string{
		"organizations.webhook_token (text) may hold a credential",
		"organizations.signing_blob (bytea) may hold a credential",
		"accounts.refresh_password (text) may hold a credential",
		"mail_connections.backup_ciphertext is sealed but has no key version column",
		"lists organizations.gone_secret",
		"organizations.webhook_url (text) may hold a credential",
		"organizations.sync_payload (jsonb) may hold a credential",
		"accounts.request_body (text) may hold a credential",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the guard didn't report %q; it reported:\n%s", want, got)
		}
	}
	for _, harmless := range []string{"nickname", "payload_count"} {
		if strings.Contains(got, harmless) {
			t.Errorf("the guard reported the harmless column %s:\n%s", harmless, got)
		}
	}
}

// credentialColumnProblems compares the schema's credential-like columns
// with classes, and says what's wrong.
func credentialColumnProblems(t *testing.T, pool *pgxpool.Pool, classes map[string]string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT c.table_name, c.column_name, c.data_type
		FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE'
		ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	type column struct{ table, name, dataType string }
	columns, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (column, error) {
		var c column
		err := r.Scan(&c.table, &c.name, &c.dataType)
		return c, err
	})
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	exists := map[string]string{}
	for _, c := range columns {
		key := c.table + "." + c.name
		exists[key] = c.dataType
		freeForm := slices.Contains(freeFormTypes, c.dataType) && freeFormLike.MatchString(c.name)
		if !credentialLike.MatchString(c.name) && c.dataType != "bytea" && !freeForm {
			continue
		}
		class, ok := classes[key]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s (%s) may hold a credential but isn't classified: seal it, or add it to classifiedColumns saying why it's safe", key, c.dataType))
			continue
		}
		if (strings.HasPrefix(class, sealed) || strings.HasPrefix(class, hashed)) && c.dataType != "bytea" {
			problems = append(problems, fmt.Sprintf("%s is classified %q but is %s, not bytea", key, class, c.dataType))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(classes)) {
		class := classes[key]
		if _, ok := exists[key]; !ok {
			problems = append(problems, fmt.Sprintf("classifiedColumns lists %s (%q), which no longer exists: remove it", key, class))
			continue
		}
		if !strings.HasPrefix(class, sealed) {
			continue
		}
		table, col, _ := strings.Cut(key, ".")
		version := table + "." + strings.TrimSuffix(col, "ciphertext") + "key_version"
		if _, ok := exists[version]; !ok {
			problems = append(problems, fmt.Sprintf("%s is sealed but has no key version column %s: store the version that sealed it", key, version))
		}
	}
	return problems
}
