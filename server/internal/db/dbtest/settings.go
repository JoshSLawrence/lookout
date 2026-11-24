package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CheckServerSettings fails the test if a test's connections ask for settings
// other than the server's, or if their commits don't wait for the disk, which
// Main's don't (commitSettings). A package whose tests vacuum tables to check
// query plans or time queries calls it from a test.
func CheckServerSettings(t *testing.T) {
	t.Helper()
	for what, create := range map[string]func(testing.TB) *DB{"New": New, "Migrated": Migrated} {
		d := create(t)
		for role, pool := range map[string]*pgxpool.Pool{
			"Owner": d.Owner, "App": d.App, "Admin": d.Admin, "OtherProcess": OtherProcess(t, d.App),
		} {
			rows, _ := pool.Query(t.Context(), `SELECT name || '=' || setting FROM pg_settings
				WHERE source IN ('client', 'session', 'user', 'database', 'database user')
				  AND name NOT IN ('client_encoding', 'application_name')`)
			got, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			if len(got) > 0 {
				t.Errorf("%s: %s's connections set %v, want only the server's settings: don't call dbtest.Main in this package", what, role, got)
			}
			var commit string
			if err := pool.QueryRow(t.Context(), "SHOW synchronous_commit").Scan(&commit); err != nil {
				t.Fatal(err)
			}
			if commit == "off" {
				t.Errorf("%s: %s's commits don't wait for the disk", what, role)
			}
		}
	}
}
