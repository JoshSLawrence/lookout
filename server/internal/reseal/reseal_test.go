package reseal_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
)

// Every ciphertext column in the schema is one Secrets reseals, with its
// key version column, so a master key can't be retired while a value it
// sealed is left behind.
func TestColumnsCoverEverySealedColumn(t *testing.T) {
	pool := dbtest.Pool(t)
	rows, err := pool.Query(t.Context(), `
		SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND data_type = 'bytea' AND column_name LIKE '%ciphertext%'
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	inSchema, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var covered []string
	for _, c := range reseal.Columns {
		covered = append(covered, c.Table+"."+c.Ciphertext)
		var versionType string
		if err := pool.QueryRow(t.Context(), `
			SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`, c.Table, c.KeyVersion).Scan(&versionType); err != nil {
			t.Errorf("%s.%s: %v", c.Table, c.KeyVersion, err)
		} else if versionType != "integer" {
			t.Errorf("%s.%s is %s, want integer", c.Table, c.KeyVersion, versionType)
		}
	}
	slices.Sort(covered)
	if !slices.Equal(inSchema, covered) {
		t.Errorf("sealed columns in the schema:\n  %s\nreseal.Columns:\n  %s\nReseal every sealed column at worker start, and list it in reseal.Columns.",
			strings.Join(inSchema, "\n  "), strings.Join(covered, "\n  "))
	}
}
