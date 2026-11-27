package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// orphanDeadlines records, for the first removal of a client secret, its
// context's deadline, and that of the read of its app registration just
// before it.
type orphanDeadlines struct {
	read, removal time.Time
	removed       bool
}

func (d *orphanDeadlines) hook(call string, ctx context.Context) {
	end, ok := ctx.Deadline()
	if !ok || d.removed {
		return
	}
	switch call {
	case "application":
		d.read = end
	case "removePassword":
		d.removal, d.removed = end, true
	}
}

func (d *orphanDeadlines) check(t *testing.T) {
	t.Helper()
	if !d.removed || d.read.IsZero() {
		t.Fatalf("removed: %t, after a read with a deadline: %t", d.removed, !d.read.IsZero())
	}
	if !d.removal.Equal(d.read) {
		t.Errorf("the removal had %s more than the look it's part of", d.removal.Sub(d.read))
	}
}

// TestOrphanRemovalHasTheLooksTime covers a client secret that Graph created
// without saying so: the rotation looks for it and removes it within the look's
// own time (findOrphans), not a minute more for the removal, so what it does
// after its deadline is at most what RotateTail says.
func TestOrphanRemovalHasTheLooksTime(t *testing.T) {
	t.Parallel()
	t.Run("a Rotation binding's", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
		wantStatus(t, res, http.StatusCreated)
		b := decode[api.RotationBinding](t, res)
		d := &orphanDeadlines{}
		h.hooks.graphCall = d.hook
		h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		var failure *bindings.RotationError
		if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeFailed || !errors.As(err, &failure) ||
			!strings.Contains(failure.Message, "found and removed them") {
			t.Fatalf("rotation whose answer was lost: %s, %v", out, err)
		}
		d.check(t)
	})
	t.Run("a connection's", func(t *testing.T) {
		parallel(t)
		o := newSelfRotationOrg(t)
		h := o.h
		id := h.entraSelfRotationID(o.contoso)
		d := &orphanDeadlines{}
		h.hooks.graphCall = d.hook
		h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		_, err := h.selfRotate(id, true)
		var failure *selfrotation.RotationError
		if !errors.As(err, &failure) || !strings.Contains(failure.Message, "found and removed them") {
			t.Fatalf("rotation whose answer was lost: %v", err)
		}
		d.check(t)
	})
}

// deadlineRecorder records events as the harness's recorder does, and the
// deadline of the context an Orphan deleted event is recorded with.
type deadlineRecorder struct {
	*notify.Recorder
	deleted time.Time
}

func (r *deadlineRecorder) Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error) {
	if e.Kind == notify.KindOrphanDeleted {
		r.deleted, _ = ctx.Deadline()
	}
	return r.Recorder.Record(ctx, tx, orgID, e)
}

// Test times of a look for an orphaned client secret (OrphansFor,
// OrphanRecordFor).
const (
	testOrphansFor      = 6 * time.Second
	testOrphanRecordFor = 3 * time.Second
)

// TestOrphanRecordOutlastsTheRemoval covers a removal of a client secret that
// Graph created without saying so, which takes all the time it has, as a slow
// Graph's does: what comes of it is still recorded, in the time kept for that
// at the end of the look. One that Graph made, though its answer came only as
// the time ran out, is recorded as deleted, with its audit entry and email;
// one that failed reopens its attempt, so the next sweep tries again.
func TestOrphanRecordOutlastsTheRemoval(t *testing.T) {
	t.Parallel()
	// lateRemoval answers the first removePassword only once its time is up,
	// having made it, or with that if made is false.
	lateRemoval := func(h *harness, made bool, removal *time.Time) {
		first := true
		h.hooks.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
			if !first {
				return remove(ctx)
			}
			first = false
			*removal, _ = ctx.Deadline()
			<-ctx.Done()
			if !made {
				return ctx.Err()
			}
			return remove(context.WithoutCancel(ctx))
		}
	}
	reserved := func(t *testing.T, removal, record time.Time) {
		t.Helper()
		if removal.IsZero() || record.IsZero() {
			t.Fatalf("the removal had until %s, and the record until %s", removal, record)
		}
		if d := record.Sub(removal); d > testOrphanRecordFor || d < testOrphanRecordFor-100*time.Millisecond {
			t.Errorf("the record had %s after the removal's time was up, want %s", d, testOrphanRecordFor)
		}
	}
	deleted := func(h *harness) int {
		return h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.OrphanDeleted))
	}

	t.Run("a Rotation binding's", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
		wantStatus(t, res, http.StatusCreated)
		b := decode[api.RotationBinding](t, res)
		rec := &deadlineRecorder{Recorder: h.recorder}
		r, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
			Keys: h.keys, Graph: hookGraph{Graph: h.graph, h: h.hooks}, KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks},
			Recorder: rec, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatal(err)
		}
		r.RemoveWait, r.OrphansFor, r.OrphanRecordFor = 10*time.Millisecond, testOrphansFor, testOrphanRecordFor
		var removal time.Time
		lateRemoval(h, true, &removal)
		h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		var failure *bindings.RotationError
		if out, err := r.Rotate(t.Context(), b.Id); out != bindings.OutcomeFailed || !errors.As(err, &failure) ||
			!strings.Contains(failure.Message, "found and removed them") {
			t.Fatalf("rotation whose answer was lost: %s, %v", out, err)
		}
		if n := deleted(h); n != 1 {
			t.Errorf("%d audit entries of an orphan deleted, want 1", n)
		}
		reserved(t, removal, rec.deleted)
	})

	for _, made := range []bool{true, false} {
		t.Run(fmt.Sprintf("a connection's, made: %t", made), func(t *testing.T) {
			parallel(t)
			o := newSelfRotationOrg(t)
			h := o.h
			id := h.entraSelfRotationID(o.contoso)
			rec := &deadlineRecorder{Recorder: h.recorder}
			r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
				Keys: h.keys, Graph: hookGraph{Graph: h.graph, h: h.hooks}, KeyVault: h.keyVault, Recorder: rec, PublicBaseURL: h.base,
				Log: slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			r.VerifyFor, r.VerifyEvery, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
			r.OrphansFor, r.OrphanRecordFor = testOrphansFor, testOrphanRecordFor
			var removal time.Time
			lateRemoval(h, made, &removal)
			h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
			if _, err := r.Check(t.Context(), id, true); err == nil {
				t.Fatal("the rotation whose answer was lost succeeded")
			}
			if made {
				if n := deleted(h); n != 1 {
					t.Errorf("%d audit entries of an orphan deleted, want 1", n)
				}
				reserved(t, removal, rec.deleted)
				return
			}
			if n := h.count(`SELECT count(*) FROM client_secret_attempts WHERE resolved_at IS NULL AND key_id IS NOT NULL`); n != 1 {
				t.Errorf("%d attempts reopened with the client secret they created, want 1", n)
			}
		})
	}
}
