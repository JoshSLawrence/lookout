package entra_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// TestConnectionsHaveTheServersSettings checks that this package's tests,
// which don't run under dbtest.Main, connect with the server's own settings,
// synchronous_commit among them, as a deployment does. With it off, as Main
// has it, VACUUM may leave pages that it can't yet mark all-visible, which
// changes the query plans that TestMasterListPerformance times.
func TestConnectionsHaveTheServersSettings(t *testing.T) {
	const asked = `SELECT name || '=' || setting FROM pg_settings
		WHERE source IN ('client', 'session', 'user', 'database', 'database user')
		  AND name NOT IN ('client_encoding', 'application_name')`
	for what, make := range map[string]func(testing.TB) *dbtest.DB{"New": dbtest.New, "Migrated": dbtest.Migrated} {
		d := make(t)
		for role, pool := range map[string]*pgxpool.Pool{
			"Owner": d.Owner, "App": d.App, "Admin": d.Admin, "OtherProcess": dbtest.OtherProcess(t, d.App),
		} {
			rows, _ := pool.Query(t.Context(), asked)
			got, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			if len(got) > 0 {
				t.Errorf("%s: %s's connections set %v, want only the server's settings", what, role, got)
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
