package httpapi_test

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// masterKeys are the harness's master key, version 1, rotated to a new
// version 2 alongside it, and then on its own once version 1 is dropped.
func masterKeys(h *harness) (rotated, onlyNew *secretbox.Keyring) {
	h.t.Helper()
	newKey := testMasterKey(h.t)
	var err error
	if rotated, err = secretbox.Parse("2:" + newKey + ",1:" + h.masterKey); err != nil {
		h.t.Fatal(err)
	}
	if onlyNew, err = secretbox.Parse("2:" + newKey); err != nil {
		h.t.Fatal(err)
	}
	return rotated, onlyNew
}

// selfRotatorWithKeys is the worker's self-rotator, with its own master keys.
func (h *harness) selfRotatorWithKeys(keys *secretbox.Keyring) *selfrotation.Rotator {
	h.t.Helper()
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: keys, Graph: h.graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.VerifySpacing, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.VerifySpacing, h.selfRotator.RemoveWait
	return r
}

// interruptEntraSelfRotation leaves the Entra connection's self-rotation
// as a worker under the harness's master key does if it stops mid-rotation:
// a new client secret created in Entra and stored, sealed, as pending, under
// a lease that has expired. It returns the new client secret's value.
func (h *harness) interruptEntraSelfRotation(id, tenantID uuid.UUID) logging.Secret {
	h.t.Helper()
	ctx := h.t.Context()
	_, creds := h.entraConnection(tenantID)
	end := time.Now().AddDate(0, 0, 180).Truncate(time.Second)
	name := "Lookout: self-rotation " + time.Now().Format(time.DateOnly)
	created, err := h.graph.Tenant(creds).AddPassword(ctx, connectionAppID(tenantID), name, end)
	if err != nil {
		h.t.Fatal(err)
	}
	version, ciphertext, err := entra.SealClientSecret(h.keys, tenantID, created.Value)
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`UPDATE connection_self_rotations
		SET pending_key_id = $2, pending_end_at = $3, pending_key_version = $4, pending_ciphertext = $5,
		    lease = gen_random_uuid(), started_at = now() - interval '1 day', attempt_name = $6, attempt_end = $3
		WHERE id = $1`, id, created.KeyID, end, version, ciphertext, name)
	return created.Value
}

// wantEntraConnectionOpens checks that the Entra connection's client
// secret is value, sealed under master key version 2, that keys open it,
// and that Entra issues a token for it.
func (h *harness) wantEntraConnectionOpens(tenantID uuid.UUID, keys *secretbox.Keyring, value logging.Secret) {
	h.t.Helper()
	row, err := dbq.New(h.pool).GetEntraConnection(h.t.Context(), tenantID)
	if err != nil {
		h.t.Fatal(err)
	}
	if row.ClientSecretKeyVersion != 2 {
		h.t.Errorf("the Entra connection's client secret is sealed under master key version %d, want 2", row.ClientSecretKeyVersion)
	}
	creds, err := entra.OpenCredentials(dbqOf(h), keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		h.t.Fatalf("the Entra connection doesn't open with only the new master key: %v", err)
	}
	if creds.ClientSecret != value {
		h.t.Error("the Entra connection isn't on the client secret its self-rotation created")
	}
	if err := h.graph.Tenant(creds).CheckToken(h.t.Context()); err != nil {
		h.t.Errorf("Entra refuses the Entra connection's client secret: %v", err)
	}
}

// TestMasterKeyRotatedDuringPendingSelfRotation covers retiring a master
// key while a self-rotation is pending: the worker's start-up reseal reseals
// the pending client secrets too, of Entra connections and Mail connections,
// so once the old master key is dropped the rotation still finishes and the
// connection still works.
func TestMasterKeyRotatedDuringPendingSelfRotation(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	ctx := t.Context()
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	rotated, onlyNew := masterKeys(h)

	value := h.interruptEntraSelfRotation(id, contoso)
	mailID := h.mailSelfRotationID(o.orgID)
	mailValue := h.leaveMailPending(mailID, o.orgID)

	// The worker starts with the new master key alongside the old one.
	log := slog.New(slog.DiscardHandler)
	if err := reseal.Secrets(ctx, h.pool, rotated, log); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE pending_key_version = 2`); n != 2 {
		t.Fatalf("%d pending client secrets resealed under master key version 2, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND lease IS NOT NULL`, id); n != 1 {
		t.Fatal("resealing changed the pending self-rotation's lease")
	}

	// Then without the old one: the Mail connection's pending client secret
	// opens, and the Entra connection's rotation finishes.
	if got, err := mailconn.OpenClientSecret(onlyNew, o.orgID, 2, h.pendingCiphertext(mailID)); err != nil || got != mailValue {
		t.Fatalf("the Mail connection's pending client secret with only the new master key: %v", err)
	}
	if got, err := h.selfRotatorWithKeys(onlyNew).Check(ctx, id, false); err != nil || got != selfrotation.OutcomeRotated {
		t.Fatalf("the interrupted rotation with only the new master key: %s, %v; want rotated", got, err)
	}
	h.wantEntraConnectionOpens(contoso, onlyNew, value)
}

// TestSelfRotationSwitchResealsUnderCurrentKey covers a pending client
// secret sealed under an older master key than the rotation finishing it
// has, as a worker that hasn't restarted with the new key yet leaves it: the
// connection switches to it sealed under the current key, so dropping the
// old one doesn't lock the connection out.
func TestSelfRotationSwitchResealsUnderCurrentKey(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	rotated, onlyNew := masterKeys(h)

	value := h.interruptEntraSelfRotation(id, contoso)
	if got, err := h.selfRotatorWithKeys(rotated).Check(t.Context(), id, false); err != nil || got != selfrotation.OutcomeRotated {
		t.Fatalf("the interrupted rotation with the rotated master key: %s, %v; want rotated", got, err)
	}
	h.wantEntraConnectionOpens(contoso, onlyNew, value)
}

// leaveMailPending stores a pending client secret on the Mail connection's
// self-rotation, sealed under the harness's master key, and returns it.
func (h *harness) leaveMailPending(id, orgID uuid.UUID) logging.Secret {
	h.t.Helper()
	value := logging.Secret("pending mail value")
	version, ciphertext, err := mailconn.SealClientSecret(h.keys, orgID, value)
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = $2, pending_end_at = now() + interval '90 days',
		pending_key_version = $3, pending_ciphertext = $4 WHERE id = $1`, id, uuid.New(), version, ciphertext)
	return value
}

// sealedColumn is a column holding a value sealed by package secretbox, and
// the column holding the master key version that sealed it.
type sealedColumn struct{ table, keyVersion, ciphertext string }

// sealedColumns finds every sealed column in the schema by its key version
// column, <prefix>key_version, which pairs with <prefix>ciphertext. It
// fails the test if a ciphertext column has no key version column.
func (h *harness) sealedColumns() []sealedColumn {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `
		SELECT c.table_name, c.column_name, c.data_type
		FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE'
		  AND (c.column_name LIKE '%key\_version' OR c.column_name LIKE '%ciphertext%')
		ORDER BY 1, 2`)
	if err != nil {
		h.t.Fatal(err)
	}
	type column struct{ table, name, dataType string }
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (column, error) {
		var c column
		return c, r.Scan(&c.table, &c.name, &c.dataType)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	has := map[string]string{}
	for _, c := range found {
		has[c.table+"."+c.name] = c.dataType
	}
	var out []sealedColumn
	for _, c := range found {
		prefix, ok := strings.CutSuffix(c.name, "key_version")
		if !ok {
			continue
		}
		s := sealedColumn{table: c.table, keyVersion: c.name, ciphertext: prefix + "ciphertext"}
		if c.dataType != "integer" || has[s.table+"."+s.ciphertext] != "bytea" {
			h.t.Fatalf("%s.%s is %s, with %s.%s %q: want an integer key version column beside a bytea ciphertext column",
				s.table, s.keyVersion, c.dataType, s.table, s.ciphertext, has[s.table+"."+s.ciphertext])
		}
		out = append(out, s)
	}
	for _, c := range found {
		if strings.Contains(c.name, "ciphertext") && !slices.ContainsFunc(out, func(s sealedColumn) bool { return s.table == c.table && s.ciphertext == c.name }) {
			h.t.Fatalf("%s.%s has no key version column beside it", c.table, c.name)
		}
	}
	if len(out) == 0 {
		h.t.Fatal("found no sealed columns")
	}
	return out
}

// keyVersions counts each sealed column's values, by the master key version
// that sealed them.
func (h *harness) keyVersions(c sealedColumn) map[int32]int {
	h.t.Helper()
	q := fmt.Sprintf(`SELECT %[1]s, count(*) FROM %[2]s WHERE %[1]s IS NOT NULL GROUP BY 1`,
		pgx.Identifier{c.keyVersion}.Sanitize(), pgx.Identifier{c.table}.Sanitize())
	rows, err := h.pool.Query(h.t.Context(), q)
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[int32]int{}
	for rows.Next() {
		var v int32
		var n int
		if err := rows.Scan(&v, &n); err != nil {
			h.t.Fatal(err)
		}
		out[v] = n
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// openSealed opens every sealed value with keys, by where it's stored: each
// Entra connection's, Mail connection's and Key Vault connection's client
// secret, and each self-rotation's pending one and previous one.
func (h *harness) openSealed(keys *secretbox.Keyring) map[string]logging.Secret {
	h.t.Helper()
	ctx := h.t.Context()
	out := map[string]logging.Secret{}
	open := func(where string, value logging.Secret, err error) {
		h.t.Helper()
		if err != nil {
			h.t.Fatalf("%s doesn't open: %v", where, err)
		}
		out[where] = value
	}
	rows, err := h.pool.Query(ctx, `SELECT tenant_id, client_id, client_secret_key_version, client_secret_ciphertext FROM entra_tenants`)
	if err != nil {
		h.t.Fatal(err)
	}
	type sealed struct {
		id, clientID uuid.UUID
		version      int32
		ciphertext   []byte
	}
	tenants, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sealed, error) {
		var s sealed
		return s, r.Scan(&s.id, &s.clientID, &s.version, &s.ciphertext)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range tenants {
		c, err := entra.OpenClientSecret(keys, s.id, s.version, s.ciphertext)
		open("entra_tenants "+s.id.String(), c, err)
	}
	rows, err = h.pool.Query(ctx, `SELECT organization_id, client_secret_key_version, client_secret_ciphertext FROM mail_connections`)
	if err != nil {
		h.t.Fatal(err)
	}
	mails, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sealed, error) {
		var s sealed
		return s, r.Scan(&s.id, &s.version, &s.ciphertext)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range mails {
		v, err := mailconn.OpenClientSecret(keys, s.id, s.version, s.ciphertext)
		open("mail_connections "+s.id.String(), v, err)
	}
	rows, err = h.pool.Query(ctx, `SELECT id, client_id, client_secret_key_version, client_secret_ciphertext FROM key_vault_connections`)
	if err != nil {
		h.t.Fatal(err)
	}
	keyVaults, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sealed, error) {
		var s sealed
		return s, r.Scan(&s.id, &s.clientID, &s.version, &s.ciphertext)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range keyVaults {
		c, err := kvconn.OpenClientSecret(keys, s.id, s.version, s.ciphertext)
		open("key_vault_connections "+s.id.String(), c, err)
	}
	rows, err = h.pool.Query(ctx, `SELECT * FROM connection_self_rotations WHERE pending_ciphertext IS NOT NULL`)
	if err != nil {
		h.t.Fatal(err)
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByName[dbq.ConnectionSelfRotation])
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range pending {
		where := "connection_self_rotations " + r.ID.String()
		switch selfrotation.Connection(r.Connection) {
		case selfrotation.ConnectionMail:
			v, err := mailconn.OpenClientSecret(keys, r.OrganizationID, *r.PendingKeyVersion, r.PendingCiphertext)
			open(where, v, err)
		case selfrotation.ConnectionKeyVault:
			c, err := kvconn.OpenClientSecret(keys, *r.KeyVaultConnectionID, *r.PendingKeyVersion, r.PendingCiphertext)
			open(where, c, err)
		default:
			c, err := entra.OpenClientSecret(keys, *r.EntraTenantID, *r.PendingKeyVersion, r.PendingCiphertext)
			open(where, c, err)
		}
	}
	for where, value := range h.openPrevious(keys) {
		out[where] = value
	}
	return out
}

// leavePrevious gives every self-rotation a previous client secret, sealed for
// its connection under the harness's master key.
func (h *harness) leavePrevious() {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT * FROM connection_self_rotations`)
	if err != nil {
		h.t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByName[dbq.ConnectionSelfRotation])
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range all {
		value := logging.Secret("previous value " + r.ID.String())
		var version int32
		var ciphertext []byte
		switch selfrotation.Connection(r.Connection) {
		case selfrotation.ConnectionMail:
			version, ciphertext, err = mailconn.SealClientSecret(h.keys, r.OrganizationID, value)
		case selfrotation.ConnectionKeyVault:
			version, ciphertext, err = kvconn.SealClientSecret(h.keys, *r.KeyVaultConnectionID, value)
		default:
			version, ciphertext, err = entra.SealClientSecret(h.keys, *r.EntraTenantID, value)
		}
		if err != nil {
			h.t.Fatal(err)
		}
		if err := dbq.New(h.pool).KeepPreviousClientSecret(h.t.Context(), dbq.KeepPreviousClientSecretParams{
			SelfRotationID: r.ID, KeyVersion: version, Ciphertext: ciphertext, UsableSecs: 3600,
		}); err != nil {
			h.t.Fatal(err)
		}
	}
}

// TestResealSecretsResealsEverySealedColumn covers the worker's start-up
// reseal against the schema: with a value sealed under master key version 1
// in every sealed column, it reseals each under version 2, and each still
// opens, to the same value, with version 1 dropped. A migration that adds a
// sealed column fails it until the reseal covers the column.
func TestResealSecretsResealsEverySealedColumn(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	h.interruptEntraSelfRotation(h.entraSelfRotationID(o.contoso), o.contoso)
	h.leaveMailPending(h.mailSelfRotationID(o.orgID), o.orgID)
	h.interruptKeyVaultSelfRotation(o.addKeyVaultApp(o.contoso, "Vault writer", 90))
	h.leavePrevious()
	rotated, onlyNew := masterKeys(h)

	columns := h.sealedColumns()
	for _, c := range columns {
		if got := h.keyVersions(c); len(got) != 1 || got[1] == 0 {
			t.Fatalf("before resealing, %s.%s holds values sealed under master key versions %v: seed it with values sealed under version 1 only", c.table, c.keyVersion, got)
		}
	}
	before := h.openSealed(h.keys)
	if n := h.count(`SELECT count(DISTINCT connection) FROM connection_self_rotations WHERE pending_ciphertext IS NOT NULL`); n != 3 {
		t.Fatalf("%d kinds of connection have a pending client secret, want each of the 3", n)
	}

	if err := reseal.Secrets(t.Context(), h.pool, rotated, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	for _, c := range columns {
		if got := h.keyVersions(c); len(got) != 1 || got[2] == 0 {
			t.Errorf("after resealing, %s.%s holds values sealed under master key versions %v, want only 2", c.table, c.keyVersion, got)
		}
	}
	after := h.openSealed(onlyNew)
	if len(after) != len(before) {
		t.Fatalf("%d sealed values before resealing, %d after", len(before), len(after))
	}
	for where, value := range before {
		if after[where] != value {
			t.Errorf("%s changed value when it was resealed", where)
		}
	}
}

func (h *harness) pendingCiphertext(id uuid.UUID) []byte {
	h.t.Helper()
	row, err := dbq.New(h.pool).GetSelfRotation(h.t.Context(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return row.PendingCiphertext
}
