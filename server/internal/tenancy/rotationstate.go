package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// rotationState is what says whether updating some of a binding's values to
// the current defaults would make it rotate, by the scheduler's rules
// (ListBindingsDueForRotation, and package bindings' Rotate). Saved and New
// are its five values and a new binding's, in rotationpolicy.Fields' order.
type rotationState struct {
	Saved []int32 `db:"saved"`
	New   []int32 `db:"new"`
	// Runs is whether it may rotate at all: it isn't paused, as one whose
	// app registration was just found deleted in Entra is about to be, nor
	// Broken unless a rotation was asked for since, to repair it, nor
	// rotating now.
	Runs bool `db:"runs"`
	// Due is whether a rotation is due with the Rotation it has, and DueNew
	// with a new binding's.
	Due    bool `db:"due"`
	DueNew bool `db:"due_new"`
	// PolicyDays is the longest Lifetime its Entra tenant accepts, if
	// Lookout knows of one.
	PolicyDays *int `db:"policy_days"`
}

// dueWithin is whether a rotation is due with the Rotation days: one was
// asked for, or its current client secret expires within them.
func dueWithin(days string) string {
	return "(b.rotation_requested_at IS NOT NULL OR coalesce(cs.end_at <= now() + make_interval(hours => 24 * " + days + "), false))"
}

// rotationStateSQL is a rotationState's columns, from differingFrom.
var rotationStateSQL = fiveValues(func(f rotationpolicy.Field) string { return "b." + valueColumns[f] + "_days" }) + ` AS saved,
	` + fiveValues(newDays) + ` AS new,
	(b.paused_at IS NULL AND a.deleted_in_entra_at IS NULL AND (b.broken_at IS NULL OR coalesce(b.rotation_requested_at > b.broken_at, false))
		AND NOT coalesce(b.rotation_started_at > now() - make_interval(secs => b.rotation_lease_secs), false)) AS runs,
	` + dueWithin("b.rotation_threshold_days") + ` AS due,
	` + dueWithin(newDays(rotationpolicy.FieldRotationThreshold)) + ` AS due_new,
	CASE WHEN et.password_lifetime_status = 'set' THEN et.password_lifetime_days END AS policy_days`

var errNotFiveValues = errors.New("read a Rotation binding's values: not five of them")

func (s rotationState) check() error {
	if len(s.Saved) != len(rotationpolicy.Fields) || len(s.New) != len(rotationpolicy.Fields) {
		return errNotFiveValues
	}
	return nil
}

// schedule is days, one of s's, as a Schedule.
func (rotationState) schedule(days []int32) rotationpolicy.Schedule {
	var out rotationpolicy.Schedule
	for i, f := range rotationpolicy.Fields {
		out = out.With(f, int(days[i]))
	}
	return out
}

// rotatesWith is whether updating fields would make it rotate when it won't
// now: it's then due, and its values fit together and with its Entra
// tenant, which stop a rotation otherwise. One whose values wouldn't fit
// isn't saved, so it doesn't.
func (s rotationState) rotatesWith(fields []rotationpolicy.Field) bool {
	saved, next, due := s.schedule(s.Saved), s.schedule(s.Saved), s.Due
	for _, f := range fields {
		next = next.With(f, s.schedule(s.New).Days(f))
		if f == rotationpolicy.FieldRotationThreshold {
			due = s.DueNew
		}
	}
	policy := rotationpolicy.TenantPolicy{MaxPasswordLifetimeDays: s.PolicyDays}
	return s.Runs && due && next.Check(policy) == nil && (!s.Due || saved.Check(policy) != nil)
}

// RotationCount is how many of a prepared bulk action's Rotation bindings
// would rotate straight away with just Fields updated.
type RotationCount struct {
	Fields []rotationpolicy.Field
	Count  int
}

// CountRotationsIfUpdated counts, for each choice of values to update that
// makes any rotate, how many of the waiting Rotation bindings of the
// Organization's bulk action id would, as things are now.
func CountRotationsIfUpdated(ctx context.Context, db dbq.DBTX, org, id uuid.UUID) ([]RotationCount, error) {
	args := differingArgs(org)
	args["bulk_action"] = id
	rows, err := db.Query(ctx, `SELECT saved, new, runs, due, due_new, policy_days, count(*)::integer AS bindings
FROM (
	SELECT `+rotationStateSQL+`
	`+differingFrom+`
	JOIN bulk_action_items i ON i.object_id = b.id AND i.bulk_action_id = @bulk_action AND i.state = 'waiting'
	WHERE b.organization_id = @org
) x
WHERE runs AND (due OR due_new)
GROUP BY saved, new, runs, due, due_new, policy_days`, args)
	if err != nil {
		return nil, fmt.Errorf("count the rotations of a bulk action: %w", err)
	}
	groups, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		rotationState
		Bindings int `db:"bindings"`
	}])
	if err != nil {
		return nil, fmt.Errorf("count the rotations of a bulk action: %w", err)
	}
	var out []RotationCount
	for choice := 1; choice < 1<<len(rotationpolicy.Fields); choice++ {
		c := RotationCount{}
		for i, f := range rotationpolicy.Fields {
			if choice&(1<<i) != 0 {
				c.Fields = append(c.Fields, f)
			}
		}
		for _, g := range groups {
			if err := g.check(); err != nil {
				return nil, err
			}
			if g.rotatesWith(c.Fields) {
				c.Count += g.Bindings
			}
		}
		if c.Count > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}
