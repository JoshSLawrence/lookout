package audit

// Actions on orphaned client secrets, those Lookout created on an app
// registration but never received the value of, and on the Organization's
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
