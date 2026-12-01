package audit

// TargetBulkAction is a bulk action (package bulk): one action a person
// applies to many rows of a list at once. Its result page comes with the web
// app's selection (bulk-actions.md §9.3), so no sentence links it yet.
const TargetBulkAction = "bulk_action"

// Bulk actions. Each object a bulk action changes has its own entry, written
// by the single action's code as the person, with bulkActionId in its
// details; these are the action's own, for Organization admins, in the
// audit log.
const (
	// BulkActionStarted is a person starting a bulk action they prepared:
	// details.action, details.rows (how many it acts on), details.skipped,
	// details.clientSecrets (how many expired client secrets it deletes, for
	// a cleanup) and details.selection (the list's search and filters, or how
	// many rows were ticked).
	BulkActionStarted Action = "bulk_action.started"
	// BulkActionStopped is a person stopping a running bulk action: the rows
	// done stay done, those not started are marked so, and those running
	// finish. details has the counts as it stopped.
	BulkActionStopped Action = "bulk_action.stopped"
	// BulkActionFinished is Lookout, as the system, recording that a bulk
	// action has no rows left to do, with the counts.
	BulkActionFinished Action = "bulk_action.finished"
)
