package entra_test

import (
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// TestConnectionsHaveTheServersSettings checks that this package's tests
// connect as a deployment does. VACUUM can't mark pages all-visible until the
// commits that wrote them reach the disk, so with synchronous_commit off, the
// query plans that TestMasterListPerformance times could differ from run to run.
func TestConnectionsHaveTheServersSettings(t *testing.T) {
	dbtest.CheckServerSettings(t)
}
