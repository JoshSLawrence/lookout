package mail_test

import (
	"os"
	"testing"

	"github.com/JoshSLawrence/lookout/server/internal/azure/graphtest"
)

func TestMain(m *testing.M) { os.Exit(graphtest.RunCapturingStdLog(m)) }
