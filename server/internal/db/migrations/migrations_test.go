package migrations_test

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
)

// skipped are the numbers main never had, and why. Each was taken by a
// branch that renumbered its migration before it merged, so no deployment
// can have it. Add none: a new gap fails the test.
var skipped = map[int]string{
	6: "the Mail connection's migration, renumbered 00010 before it merged (#26)",
}

// migrationName is a goose migration's file name: its number, then a name.
var migrationName = regexp.MustCompile(`^(\d{5})_[a-z0-9_]+\.sql$`)

// TestMigrationsAreNumberedWithoutGaps: the migrations are 00001 to N, each
// once, but for the numbers main never had (skipped). Lookout's goose provider doesn't allow migrations out of order
// (db.Migrate), so a gap that's filled later, by a branch that merges after
// one with a higher number, would stop every deployment that already has
// the higher one from migrating.
func TestMigrationsAreNumberedWithoutGaps(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]string{}
	most := 0
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("%s isn't named like 00001_name.sql", e.Name())
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatal(err)
		}
		if other, dup := seen[n]; dup {
			t.Errorf("%s and %s have the same number: renumber yours", other, e.Name())
		}
		seen[n] = e.Name()
		most = max(most, n)
	}
	for n := 1; n <= most; n++ {
		if _, ok := seen[n]; !ok && skipped[n] == "" {
			t.Errorf("there's no migration %s, though there's one numbered %05d: number yours after the last one on main, "+
				"or rebase once the branch that takes %s has merged", fmt.Sprintf("%05d", n), most, fmt.Sprintf("%05d", n))
		}
	}
}
