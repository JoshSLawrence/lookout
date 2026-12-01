package dbtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Plans of queries, for tests that check a query reads only what it needs
// at scale: they check the plan, and count what it read with EXPLAIN
// ANALYZE, not the clock, so they can't flake.

// PlanNode is a node of a plan that ran, as EXPLAIN (ANALYZE, FORMAT JSON)
// gives it.
type PlanNode struct {
	NodeType      string     `json:"Node Type"`
	Relation      string     `json:"Relation Name"`
	Index         string     `json:"Index Name"`
	Rows          float64    `json:"Actual Rows"`
	Loops         float64    `json:"Actual Loops"`
	FilterRemoved float64    `json:"Rows Removed by Filter"`
	RecheckGone   float64    `json:"Rows Removed by Index Recheck"`
	Plans         []PlanNode `json:"Plans"`
}

// Read is how many rows the scans of relation under n read, in all their
// loops: what each returned, and removed by its filter or recheck. A
// bitmap index scan has no relation of its own; the heap scan over it reads
// its rows, so they're counted once.
func (n PlanNode) Read(relation string) int {
	read := 0.0
	if n.Relation == relation {
		read = (n.Rows + n.FilterRemoved + n.RecheckGone) * n.Loops
	}
	for _, c := range n.Plans {
		read += float64(c.Read(relation))
	}
	return int(read)
}

// Uses reports whether some scan under n uses index.
func (n PlanNode) Uses(index string) bool {
	if n.Index == index {
		return true
	}
	for _, c := range n.Plans {
		if c.Uses(index) {
			return true
		}
	}
	return false
}

// Scans reports whether n scans every row of relation, by a sequential
// scan.
func (n PlanNode) Scans(relation string) bool {
	if n.NodeType == "Seq Scan" && n.Relation == relation {
		return true
	}
	for _, c := range n.Plans {
		if c.Scans(relation) {
			return true
		}
	}
	return false
}

// Explained is a query that ran, and its plan.
type Explained struct {
	SQL  string
	Plan PlanNode
	// Text is the plan as JSON, for a failure to show.
	Text string
}

// Explaining is a dbq.DBTX that runs each query that reads rows twice:
// first under EXPLAIN (ANALYZE, FORMAT JSON), keeping the plan in Plans,
// then as it is, for its caller. So a test can explain what a sqlc query
// method runs, with the arguments it gives it. Run it in a transaction that
// the test rolls back, as ANALYZE runs the query.
type Explaining struct {
	Tx    pgx.Tx
	Plans []Explained
}

// Exec implements dbq.DBTX, explaining nothing.
func (e *Explaining) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return e.Tx.Exec(ctx, sql, args...)
}

// Query implements dbq.DBTX.
func (e *Explaining) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if err := e.explain(ctx, sql, args); err != nil {
		return nil, err
	}
	return e.Tx.Query(ctx, sql, args...)
}

// QueryRow implements dbq.DBTX.
func (e *Explaining) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if err := e.explain(ctx, sql, args); err != nil {
		return errRow{err}
	}
	return e.Tx.QueryRow(ctx, sql, args...)
}

func (e *Explaining) explain(ctx context.Context, sql string, args []any) error {
	var raw []byte
	if err := e.Tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
		return fmt.Errorf("explain %s: %w", firstLine(sql), err)
	}
	var plans []struct {
		Plan PlanNode `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plans); err != nil {
		return fmt.Errorf("read the plan of %s: %w\n%s", firstLine(sql), err, raw)
	}
	if len(plans) != 1 {
		return fmt.Errorf("read the plan of %s: %d plans, want 1\n%s", firstLine(sql), len(plans), raw)
	}
	e.Plans = append(e.Plans, Explained{SQL: sql, Plan: plans[0].Plan, Text: string(raw)})
	return nil
}

// Last is the plan of the last query that ran.
func (e *Explaining) Last() Explained {
	if len(e.Plans) == 0 {
		return Explained{}
	}
	return e.Plans[len(e.Plans)-1]
}

func firstLine(sql string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(sql), "\n")
	return line
}

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }
