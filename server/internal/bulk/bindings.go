package bulk

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Rotation bindings, in bulk (defaults-grandfathering.md §2, "Update many"):
// rotation_bindings.update_to_defaults updates the values chosen as it
// starts, of each binding that differs from the current defaults, to what a
// new binding of its own Team would start with. It selects from the list of
// those bindings, which package tenancy has (ListDifferingBindings).

// updateItems stores an update's rows: every Rotation binding the selection
// holds (%s, tenancy.DifferingMatchingSQL), in the list's order. One the
// person may not edit is skipped (forbidden), and so is one that no longer
// differs from the current defaults (nothing_to_update). Which values are
// updated is chosen as it starts, so whether they fit together is known only
// as each row runs, which checks all of it again.
const updateItems = `INSERT INTO bulk_action_items (bulk_action_id, position, object_id, name, state, reason, message)
SELECT @bulk_action_id, c.position, c.id, c.name,
    CASE WHEN c.skip IS NULL THEN 'waiting' ELSE 'skipped' END,
    c.skip,
    CASE c.skip WHEN 'forbidden' THEN format(@forbidden::text, c.team_name) WHEN 'nothing_to_update' THEN @nothing::text END
FROM (
    SELECT m.*, CASE WHEN NOT m.editable THEN 'forbidden' WHEN NOT m.differs THEN 'nothing_to_update' END AS skip
    FROM (%s) m
) c`

const (
	updateForbidden = "Only the %s Team's Team owners and Organization admins can update it."
	nothingToUpdate = "Nothing to update."
	leftAsItIs      = "Left as it is. "
)

// insertUpdateItems stores the rows of update id, as Prepare says, in one
// statement, and returns how many.
func insertUpdateItems(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id uuid.UUID, m tenancy.Membership, sel Selection) (int64, error) {
	ds := tenancy.DifferingSelection{IDs: sel.IDs, Except: sel.Except}
	if sel.Bindings != nil {
		ds.Filter = &sel.Bindings.Filter
	}
	matching, args, err := tenancy.DifferingMatchingSQL(ctx, q, m, ds)
	if err != nil {
		return 0, err
	}
	args = maps.Clone(args)
	for k, v := range map[string]any{"bulk_action_id": id, "forbidden": updateForbidden, "nothing": nothingToUpdate} {
		if _, clash := args[k]; clash {
			return 0, fmt.Errorf("prepare the rows: the list's query already has an argument %q", k)
		}
		args[k] = v
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(updateItems, matching), args)
	if err != nil {
		return 0, fmt.Errorf("prepare the rows: %w", err)
	}
	return tag.RowsAffected(), nil
}

// updateValues are the values an update is started with, checked: at least
// one of the five, in rotationpolicy.Fields' order, each once.
func updateValues(values []string) ([]string, error) {
	var out []string
	for _, f := range rotationpolicy.Fields {
		if slices.Contains(values, string(f)) {
			out = append(out, string(f))
		}
	}
	for _, v := range values {
		if !rotationpolicy.Field(v).Valid() {
			return nil, ErrValuesRequired
		}
	}
	if len(out) == 0 {
		return nil, ErrValuesRequired
	}
	return out, nil
}

// updated is what a row says of what it updated.
func updated(changed []bindings.ValueChange) string {
	each := make([]string, len(changed))
	for i, c := range changed {
		each[i] = fmt.Sprintf("%s from %d to %d days", c.Field.Name(), c.From, c.To)
	}
	return "Updated " + tenancy.JoinAnd(each) + "."
}

// updateBinding updates one Rotation binding, as the person, now
// (bindings.Rotator.UpdateToDefaultsForBulk): it's saved only if an edit by
// them would be, with everything but the values chosen as it is at that
// moment. It updates only while its bulk action runs, checked under the
// bulk action's lock, and records on its row that it did, in the edit's
// transaction. A row whose values chosen all match by then is skipped
// (nothing_to_update), and one an edit would refuse, as its values wouldn't
// fit together or its Entra tenant would refuse them, is left as it is
// (left_as_it_is), with why. One the person may no longer edit fails.
func (r *Runner) updateBinding(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	if it.AskedAt != nil {
		// It updated in a take whose outcome wasn't recorded, as when its
		// job died.
		return outcome{state: StateDone, message: "Updated."}
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	if r.BeforeAct != nil {
		ctx = tenancy.WithBeforeBulkAct(ctx, func() { r.BeforeAct(int(it.Position)) })
	}
	fields := make([]rotationpolicy.Field, len(action.UpdateValues))
	for i, v := range action.UpdateValues {
		fields[i] = rotationpolicy.Field(v)
	}
	left := func(why string) outcome {
		return outcome{state: StateSkipped, reason: "left_as_it_is", message: leftAsItIs + why}
	}
	changed, err := r.rotator.UpdateToDefaultsForBulk(ctx, m, it.ObjectID, action.ID, fields)
	if v, ok := errors.AsType[rotationpolicy.Violations](err); ok {
		why := make([]string, len(v))
		for i, x := range v {
			why[i] = x.Message
		}
		return left(strings.Join(why, " "))
	}
	if wm, ok := errors.AsType[*bindings.WriteModeError](err); ok {
		return left(bindings.WriteModeAdvice(wm.Mode))
	}
	switch {
	case err == nil && len(changed) == 0:
		return outcome{state: StateSkipped, reason: "nothing_to_update", message: nothingToUpdate}
	case err == nil:
		return outcome{state: StateDone, message: updated(changed)}
	case errors.Is(err, tenancy.ErrBulkActionStopped):
		return notStarted
	case errors.Is(err, bindings.ErrBindingNotFound):
		return outcome{state: StateSkipped, reason: "already_deleted", message: "Already deleted."}
	case errors.Is(err, bindings.ErrDeletedInEntra):
		return left("Its app registration was deleted in Entra.")
	case errors.Is(err, bindings.ErrConnectionApp):
		return left("Its app registration is a connection's now, whose client secret Lookout keeps itself.")
	case errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: "The person who started this bulk action is no longer a Team owner of its Team or an Organization admin, so Lookout left it."}
	}
	return r.unexpected(ctx, log, it, err)
}
