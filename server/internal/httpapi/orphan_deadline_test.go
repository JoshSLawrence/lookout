package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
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
