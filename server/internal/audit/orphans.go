package audit

// Actions on orphaned client secrets, those Lookout created on an app
// registration but no longer has the value of, and on the Organization's
// Orphan handling. An orphaned client secret's entries target its app
// registration, and name the client secret in details.keyId and
// details.clientSecret. details.foundBy says what found it: a rotation of
// a Rotation binding, a self-rotation, or a cleanup run's sweep.
const (
	// OrphanHandlingChanged is an Organization admin changing the
	// Organization's Orphan handling. details.from and details.to are the
	// old and new handling: delete or report_only.
	OrphanHandlingChanged Action = "organization.orphan_handling_changed"
	// OrphanDeleted is the system deleting an orphaned client secret from
	// Entra, under Orphan handling Delete.
	OrphanDeleted Action = "client_secret.orphan_deleted"
	// OrphanReported is the system finding an orphaned client secret under
	// Orphan handling Report only, leaving it in Entra and emailing its
	// app registration's Recipients about it. Each is reported once.
	OrphanReported Action = "client_secret.orphan_reported"
	// OrphanAmbiguous is the system finding several client secrets with the
	// display name one of its addPassword attempts asked for, so it can't
	// tell which it created, and deleting or reporting none of them.
	// details.keyIds lists them. Each attempt is audited once.
	OrphanAmbiguous Action = "client_secret.orphan_ambiguous"
)

// ExpiredCleanedUp is a Team owner of the claiming Team, or an Organization
// admin, having Lookout delete an Expired client secret from Entra: an
// unmanaged one, not exempt, that has expired (#400). The person who asked
// is its actor, as Lookout deletes it while they wait, or a bulk action's
// row does as them. It targets the
// app registration and names the client secret in details.keyId,
// details.clientSecret and details.hint, with details.expiresAt;
// details.alreadyGone says Entra no longer had it, and details.bulkActionId,
// if set, is the bulk action it was part of; details.answerLost says
// removePassword failed and a read then showed it gone. A try that fails
// changes nothing, so it has no entry of its own.
const ExpiredCleanedUp Action = "client_secret.cleaned_up"

// ExpiredCleanupUnconfirmed was a cleanup of an Expired client secret
// (ExpiredCleanedUp) that Lookout gave up on without knowing what came of
// it: it may have deleted it from Entra, but couldn't confirm it (#400).
// As ExpiredCleanedUp, as the person who asked, with details.error saying
// why Lookout couldn't tell, or stopped. Nothing writes it since Clean up
// expired became synchronous; older entries keep it, so it still lists and
// filters.
const ExpiredCleanupUnconfirmed Action = "client_secret.cleanup_unconfirmed"
