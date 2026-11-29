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
// An exemption (#339) takes a client secret out of the unmanaged ones:
// client_secret_view's exempt says which it's in force on, and
// countsAsUnmanaged leaves those out, as unmanagedClientSecretSQL and the
// summary's working client secrets do. A claimed app registration with
// none unmanaged and no Rotation binding, whose own exemption or some
// exempt client secret is all there is to it, is Exempt (D2).
type Management string

// Management statuses, in the order the master list's filter lists them.
const (
	// ManagementManaged is a claimed app registration with no unmanaged
	// client secret that counts, and not Exempt, or a connection's with
	// Self-rotation on.
	ManagementManaged Management = "managed"
	// ManagementPartiallyManaged is a claimed app registration with at
	// least one unmanaged client secret that counts.
	ManagementPartiallyManaged Management = "partially_managed"
	// ManagementExempt is a claimed app registration with no unmanaged
	// client secret that counts and no Rotation binding, that has an
	// exemption of its own or an exempt client secret that counts.
	ManagementExempt Management = "exempt"
	// ManagementUnmanaged is one no Team claims, other than a connection's
	// with Self-rotation on.
	ManagementUnmanaged Management = "unmanaged"
)

// Managements are the statuses there are.
func Managements() []Management {
	return []Management{ManagementManaged, ManagementPartiallyManaged, ManagementExempt, ManagementUnmanaged}
}

// Valid reports whether m is a status.
func (m Management) Valid() bool {
	switch m {
	case ManagementManaged, ManagementPartiallyManaged, ManagementExempt, ManagementUnmanaged:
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

// countsAsUnmanaged reports whether a client secret that counts is
// unmanaged: no Rotation binding has it, as its current or superseded
// client secret, no rotation has it pending, and no exemption is in force
// on it. An orphaned one is unmanaged: it can't be exempt.
func countsAsUnmanaged(app dbq.AppRegistrationView, cs dbq.ClientSecretView, now time.Time) bool {
	return countsTowardsManagement(app, cs, now) && (cs.Managed == nil || !*cs.Managed) && !isExempt(cs)
}

// countsAsExempt reports whether a client secret that counts is exempt.
func countsAsExempt(app dbq.AppRegistrationView, cs dbq.ClientSecretView, now time.Time) bool {
	return countsTowardsManagement(app, cs, now) && isExempt(cs)
}

// isExempt is client_secret_view's exempt: an exemption, its own or its
// app registration's, is in force on it.
func isExempt(cs dbq.ClientSecretView) bool { return cs.Exempt != nil && *cs.Exempt }

// Coverage is what ManagementOf needs to know of an app registration
// besides its client secrets.
type Coverage struct {
	// Exempt is whether it has an exemption of its own, for the whole app
	// registration.
	Exempt bool
	// Bound is whether it has a Rotation binding, in any state.
	Bound bool
}

// ManagementCounts are how many of an app registration's client secrets
// that count are unmanaged, and how many exempt.
type ManagementCounts struct {
	Unmanaged, Exempt int
}

// ManagementOf is the app registration's status, as of now, and how many
// of its client secrets that count are unmanaged and exempt, given all
// its client secrets, which must be its own, and its Coverage. The counts
// are the same whatever the status: for an unclaimed app registration,
// Unmanaged is every client secret that counts.
//
// An app registration that isn't managed, in app_registration_view's
// meaning (a Team claims it, or it's a connection's with Self-rotation
// on), is Unmanaged. A claimed one with an unmanaged client secret that
// counts is Partially managed. A claimed one with none, and no Rotation
// binding, is Exempt if it has an exemption of its own or an exempt
// client secret that counts: Lookout manages nothing on it, so Managed
// would overstate it (D2). Any other managed one, including one with no
// client secrets, is Managed.
func ManagementOf(app dbq.AppRegistrationView, secrets []dbq.ClientSecretView, c Coverage, now time.Time) (Management, ManagementCounts) {
	var n ManagementCounts
	for _, cs := range secrets {
		switch {
		case countsAsUnmanaged(app, cs, now):
			n.Unmanaged++
		case countsAsExempt(app, cs, now):
			n.Exempt++
		}
	}
	switch {
	case !app.Managed:
		return ManagementUnmanaged, n
	case app.TeamID != nil && n.Unmanaged > 0:
		return ManagementPartiallyManaged, n
	case app.TeamID != nil && !c.Bound && (c.Exempt || n.Exempt > 0):
		return ManagementExempt, n
	default:
		return ManagementManaged, n
	}
}

// isConnectionApp reports whether the app registration is a connection's:
// an Entra connection's, the Mail connection's or a Key Vault
// connection's.
func isConnectionApp(app dbq.AppRegistrationView) bool {
	return app.IsEntraConnection || app.IsMailConnection || app.IsKeyVaultConnection
}
