package entra

import (
	"errors"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// A re-read stops at the first app registration that fails because of the
// connection, and goes on past one that Graph fails.
func TestConnectionFailing(t *testing.T) {
	for p, want := range map[azure.ConnectionProblem]bool{
		azure.ProblemInvalidSecret: true, azure.ProblemSecretPropagating: true, azure.ProblemSecretExpired: true,
		azure.ProblemTenantNotFound: true, azure.ProblemAppNotFound: true, azure.ProblemConsentMissing: true,
		azure.ProblemUnreachable: false, azure.ProblemFailed: false,
	} {
		if got := connectionFailing(&azure.ConnectionError{Problem: p}); got != want {
			t.Errorf("%s: %t", p, got)
		}
	}
	if connectionFailing(errors.New("decode")) {
		t.Error("any other error counts as the connection's")
	}
}
