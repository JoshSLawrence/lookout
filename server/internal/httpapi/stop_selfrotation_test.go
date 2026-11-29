package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// ctxTokenGraph is a Graph whose token checks run onToken first, with their
// context: if it fails, that's the check's answer.
type ctxTokenGraph struct {
	azure.Graph
	onToken func(ctx context.Context) error
}

func (g *ctxTokenGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return &ctxTokenTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

type ctxTokenTenant struct {
	azure.TenantGraph
	g *ctxTokenGraph
}

func (t *ctxTokenTenant) CheckToken(ctx context.Context) error {
	if err := t.g.onToken(ctx); err != nil {
		return err
	}
	return t.TenantGraph.CheckToken(ctx)
}

// selfRotationFailures counts a self-rotation's failed rotations, as it counts
// them and as the audit log records them.
func (h *harness) selfRotationFailures(id uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT consecutive_failures FROM connection_self_rotations WHERE id = $1`, id) +
		h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.ConnectionRotationFailed))
}

// appSecrets are the client secrets of an app registration in Entra.
func (h *harness) appSecrets(tenantID, objectID uuid.UUID) []azure.ClientSecret {
	for _, a := range h.graph.Applications(tenantID) {
		if a.ObjectID == objectID {
			return a.ClientSecrets
		}
	}
	h.t.Fatalf("no app registration %s in Entra tenant %s", objectID, tenantID)
	return nil
}

// connectionSecrets counts the client secrets of an Entra tenant's Entra
// connection's app registration.
func (h *harness) connectionSecrets(tenantID uuid.UUID) int {
	return len(h.appSecrets(tenantID, connectionAppID(tenantID)))
}

// describeJobs lists the River jobs of a kind, as a failure says what it
// found: each one's ID, state, attempt, errors and when it's due.
func (h *harness) describeJobs(kind string) string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT id, state::text, attempt, coalesce(array_length(errors, 1), 0),
		extract(epoch FROM scheduled_at - now())::float8, coalesce(attempted_by, '{}'), args::text
		FROM river_job WHERE kind = $1 ORDER BY id`, kind)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var jobs []string
	for rows.Next() {
		var (
			id            int64
			state, args   string
			attempt, errs int
			dueIn         float64
			attemptedBy   []string
		)
		if err := rows.Scan(&id, &state, &attempt, &errs, &dueIn, &attemptedBy, &args); err != nil {
			h.t.Fatal(err)
		}
		jobs = append(jobs, fmt.Sprintf("%d %s, attempt %d, %d errors, due in %.1fs, attempted by %v, args %s",
			id, state, attempt, errs, dueIn, attemptedBy, args))
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	if len(jobs) == 0 {
		return "none"
	}
	return strings.Join(jobs, "; ")
}

// TestWorkerStopDuringASelfRotation covers a worker told to stop, as a signal
// stops `lookout worker`, while a self-rotation checks that Entra accepts the
// new client secret, which River's soft stop doesn't wait out: the new client
// secret is removed, the connection keeps the one it has, and nothing counts as
// a failure. The lease ends and the job runs again, with no attempt counted,
// and the next look rotates.
func TestWorkerStopDuringASelfRotation(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	_, before := h.entraConnection(contoso)
	secrets := h.connectionSecrets(contoso)
	// Due a rotation.
	h.exec(`UPDATE connection_self_rotations SET end_at = now() + interval '1 day' WHERE id = $1`, id)

	ctx, signal := context.WithCancel(t.Context())
	defer signal()
	reached := make(chan struct{})
	var once sync.Once
	r := h.selfRotatorWith(&ctxTokenGraph{Graph: hookGraph{Graph: h.graph, h: h.hooks}, onToken: func(ctx context.Context) error {
		// Entra takes its time, as it can while a new client secret
		// propagates; the stop comes meanwhile.
		once.Do(func() {
			signal()
			close(reached)
		})
		<-ctx.Done()
		return ctx.Err()
	}})
	r.VerifyFor = time.Hour
	const held = 300 * time.Millisecond
	client, err := worker.New(h.pool, slog.New(slog.DiscardHandler), prometheus.NewRegistry(), h.deliverer, nil, nil, r, nil, nil, nil,
		worker.WithSoftStopTimeout(held))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Insert(t.Context(), selfrotation.CheckArgs{SelfRotationID: id}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(30 * time.Second):
		t.Fatal("the self-rotation never checked its new client secret")
	}
	start := time.Now()
	if err := worker.Stop(t.Context(), client, held+worker.TidyUpTimeout, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("the worker didn't stop in time: %v", err)
	}
	if took := time.Since(start); took > held+worker.TidyUpTimeout {
		t.Errorf("the worker took %s to stop", took)
	}

	if _, now := h.entraConnection(contoso); now.ClientSecret != before.ClientSecret {
		t.Error("the connection switched to a client secret Entra never accepted")
	}
	if n := h.connectionSecrets(contoso); n != secrets {
		t.Errorf("%d client secrets on the connection's app registration, want %d: the new one stayed", n, secrets)
	}
	if n := h.selfRotationFailures(id); n != 0 {
		t.Errorf("%d failures counted", n)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND (lease IS NOT NULL OR started_at IS NOT NULL
		OR pending_key_id IS NOT NULL OR last_error IS NOT NULL OR failing_since IS NOT NULL)`, id); n != 0 {
		t.Error("the self-rotation kept its lease, its pending client secret, or an error")
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'connection_rotation_failed'`); n != 0 {
		t.Errorf("%d Self-rotation failed events", n)
	}
	// This self-rotation's job: the scheduler the worker runs as it starts
	// may have queued looks at the Organization's other connections, which the
	// stop left queued too.
	kind := selfrotation.CheckArgs{}.Kind()
	if all, waiting := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'selfRotationId' = $2`, kind, id.String()),
		h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'selfRotationId' = $2
			AND state IN ('scheduled', 'available') AND attempt = 0 AND coalesce(jsonb_array_length(to_jsonb(errors)), 0) = 0
			AND scheduled_at < now() + interval '1 minute'`, kind, id.String()); all != 1 || waiting != 1 {
		t.Errorf("the job isn't the one job of the self-rotation %s, waiting to run again soon with no attempt counted; the %s jobs: %s",
			id, kind, h.describeJobs(kind))
	}

	// The next look rotates.
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
	if _, now := h.entraConnection(contoso); now.ClientSecret == before.ClientSecret || h.selfRotationFailures(id) != 0 {
		t.Error("the next look didn't rotate")
	}
}

// TestRemoteJobCancelIsNoStopForASelfRotation covers a self-rotation whose job
// someone cancels, which River does by cancelling its context with
// river.ErrJobCancelledRemotely: that isn't the worker stopping, so it fails as
// before, removing the new client secret.
func TestRemoteJobCancelIsNoStopForASelfRotation(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	secrets := h.connectionSecrets(contoso)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	r := h.selfRotatorWith(&ctxTokenGraph{Graph: hookGraph{Graph: h.graph, h: h.hooks}, onToken: func(ctx context.Context) error {
		cancel(river.ErrJobCancelledRemotely)
		return ctx.Err()
	}})
	r.VerifyFor = time.Hour
	out, err := r.Check(ctx, id, true)
	var failure *selfrotation.RotationError
	if out != selfrotation.OutcomeFailed || !errors.As(err, &failure) || h.selfRotationFailures(id) == 0 ||
		!strings.HasPrefix(failure.Message, "The rotation was stopped before Entra had issued a token with the new client secret. Lookout removed it") {
		t.Errorf("a self-rotation whose job was cancelled: %s, %v, %d failures; want it failed", out, err, h.selfRotationFailures(id))
	}
	if n := h.connectionSecrets(contoso); n != secrets {
		t.Errorf("%d client secrets on the connection's app registration, want %d: the new one stayed", n, secrets)
	}
}
