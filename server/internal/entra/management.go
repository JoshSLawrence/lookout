package entra

import (
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Management is an app registration's management status (GLOSSARY): how
// much of it Lookout manages.
//
// Each status has one definition here, for one app registration and its
// client secrets (ManagementOf), and the same again in SQL, for the
// master list's management filter (Filter.build) and the summary's counts
// (GetAppRegistrationSummary). TestManagementAgrees holds the three to
// each other.
//
// Exemptions (#339, slices 3 to 5) add a fourth status, Exempt. They plug
// in without changing the others: countsAsUnmanaged leaves out an exempt
// client secret, so it stops counting as unmanaged, and
// unmanagedClientSecretSQL and the summary's partially managed count add
// the same condition; ManagementOf returns ManagementExempt for a claimed
// app registration with none unmanaged and no Rotation binding, whose
// exemption is in force on it or on each client secret that counts; and
// managementSQL gains its condition.
type Management string

// Management statuses, in the order the master list's filter lists them.
const (
	// ManagementManaged is a claimed app registration with no unmanaged
	// client secret that counts, or a connection's with Self-rotation on.
	ManagementManaged Management = "managed"
	// ManagementPartiallyManaged is a claimed app registration with at
	// least one unmanaged client secret that counts.
	ManagementPartiallyManaged Management = "partially_managed"
	// ManagementUnmanaged is one no Team claims, other than a connection's
	// with Self-rotation on.
	ManagementUnmanaged Management = "unmanaged"
)

// Managements are the statuses there are.
func Managements() []Management {
	return []Management{ManagementManaged, ManagementPartiallyManaged, ManagementUnmanaged}
}

// Valid reports whether m is a status.
func (m Management) Valid() bool {
	switch m {
	case ManagementManaged, ManagementPartiallyManaged, ManagementUnmanaged:
		return true
	}
	return false
}

// countsTowardsManagement reports whether a client secret counts towards
// its app registration's status: whether it still works. That's one that
// hasn't expired by now, and isn't superseded, on an app registration
// that's still in Entra and isn't a connection's. An expired one is
// counted as expired instead, and needs deleting rather than managing; a
// connection's are Lookout's own, and no Team manages them.
func countsTowardsManagement(app dbq.AppRegistrationView, cs dbq.ClientSecretView, now time.Time) bool {
	return app.DeletedInEntraAt == nil && !isConnectionApp(app) &&
		!cs.Superseded && (cs.EndAt == nil || cs.EndAt.After(now))
}

// countsAsUnmanaged reports whether a client secret that
// counts is unmanaged: no Rotation binding has it, as its current or
// superseded client secret, and no rotation has it pending. An orphaned
// one is unmanaged.
func countsAsUnmanaged(app dbq.AppRegistrationView, cs dbq.ClientSecretView, now time.Time) bool {
	return countsTowardsManagement(app, cs, now) && (cs.Managed == nil || !*cs.Managed)
}

// ManagementOf is the app registration's status, as of now, and how many
// of its client secrets that count are unmanaged, given all its client
// secrets, which must be its own. The count is the same whatever the
// status: for an unclaimed app registration, it's every client secret
// that counts.
//
// An app registration that isn't managed, in app_registration_view's
// meaning (a Team claims it, or it's a connection's with Self-rotation
// on), is Unmanaged. A claimed one with an unmanaged client secret that
// counts is Partially managed; any other managed one, including one with
// no client secrets, is Managed.
func ManagementOf(app dbq.AppRegistrationView, secrets []dbq.ClientSecretView, now time.Time) (Management, int) {
	unmanaged := 0
	for _, cs := range secrets {
		if countsAsUnmanaged(app, cs, now) {
			unmanaged++
		}
	}
	switch {
	case !app.Managed:
		return ManagementUnmanaged, unmanaged
	case app.TeamID != nil && unmanaged > 0:
		return ManagementPartiallyManaged, unmanaged
	default:
		return ManagementManaged, unmanaged
	}
}

// isConnectionApp reports whether the app registration is a connection's:
// an Entra connection's, the Mail connection's or a Key Vault
// connection's.
func isConnectionApp(app dbq.AppRegistrationView) bool {
	return app.IsEntraConnection || app.IsMailConnection || app.IsKeyVaultConnection
}
