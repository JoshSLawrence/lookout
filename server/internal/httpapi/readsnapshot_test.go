package httpapi_test

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// afterQuery is a pgx tracer that runs a function, once, when a query
// named name (sqlc's "-- name:" line) has been read, before the code that
// sent it goes on: what the function commits lands between that read and
// the next. It records which queries started after the function returned,
// so a test can tell that the read it checks came after the commit, and
// not before it, where it would agree without a shared snapshot.
type afterQuery struct {
	name string
	fn   atomic.Pointer[func()]
	ran  atomic.Bool

	mu    sync.Mutex
	after map[string]bool
}

type afterQueryKey struct{}

// queryName is sqlc's name for sql, or "".
func queryName(sql string) string {
	rest, ok := strings.CutPrefix(sql, "-- name: ")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, " ")
	return name
}

func (a *afterQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	name := queryName(data.SQL)
	if a.ran.Load() {
		a.mu.Lock()
		a.after[name] = true
		a.mu.Unlock()
	}
	if name == a.name {
		return context.WithValue(ctx, afterQueryKey{}, true)
	}
	return ctx
}

func (a *afterQuery) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(afterQueryKey{}) == nil {
		return
	}
	if fn := a.fn.Swap(nil); fn != nil {
		(*fn)()
		a.ran.Store(true)
	}
}

// once arms the tracer to run fn after the next such query, and forgets
// which queries started after the last.
func (a *afterQuery) once(fn func()) {
	a.ran.Store(false)
	a.mu.Lock()
	a.after = map[string]bool{}
	a.mu.Unlock()
	a.fn.Store(&fn)
}

// startedAfter reports whether a query named name started after the
// function once armed returned.
func (a *afterQuery) startedAfter(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.after[name]
}

// wantReadAfter fails the test unless each of the queries named started
// after the function once armed ran: otherwise the answer could agree only
// because it was read before the commit.
func (a *afterQuery) wantReadAfter(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if !a.startedAfter(name) {
			t.Errorf("%s didn't start after the commit between the reads, so the answer agreeing proves no shared snapshot", name)
		}
	}
}

// tracedPool is a pool to a new database, traced by tracer, with
// connections enough for what the tracer runs while the request it
// interrupts holds one.
func tracedPool(t *testing.T, tracer pgx.QueryTracer) *pgxpool.Pool {
	t.Helper()
	cfg := dbtest.Migrated(t).App.Config().Copy()
	cfg.MaxConns = 4
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// TestAppRegistrationReadsOneSnapshot commits a rotation between the
// detail's read of the client secrets and of the Rotation bindings. The
// answer is still from one moment, before the rotation: one client secret,
// the binding's current one, and nothing superseded. Read apart, it was the
// old client secrets with the new bindings, which named a current client
// secret the app registration didn't have, with nothing rotating, so the
// page stopped polling (#273).
func TestAppRegistrationReadsOneSnapshot(t *testing.T) {
	parallel(t)
	tracer := &afterQuery{name: "ListClientSecretsOf"}
	o := newBindingsOrgWith(t, harnessOptions{pool: tracedPool(t, tracer)})
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	before := secretID(t, o.hr, "hr-portal")

	type rotated struct {
		outcome bindings.Outcome
		err     error
	}
	done := make(chan rotated, 1)
	tracer.once(func() {
		outcome, err := h.rotator.Rotate(context.WithoutCancel(t.Context()), b.Id)
		done <- rotated{outcome, err}
	})
	d := o.detail(o.hr.Id)
	select {
	case r := <-done:
		if r.err != nil || r.outcome != bindings.OutcomeRotated {
			t.Fatalf("the rotation between the reads: %s, %v", r.outcome, r.err)
		}
	default:
		t.Fatal("nothing rotated between the reads, so this tests nothing")
	}
	tracer.wantReadAfter(t, "ListBindingsOf")

	if len(d.Bindings) != 1 {
		t.Fatalf("%d bindings, want 1", len(d.Bindings))
	}
	got := d.Bindings[0]
	ids := map[uuid.UUID]bool{}
	for _, cs := range d.AppRegistration.ClientSecrets {
		ids[cs.Id] = true
	}
	switch {
	case got.CurrentClientSecret == nil || got.CurrentClientSecret.ClientSecretId == nil:
		t.Errorf("the binding has no current client secret: %+v", got.CurrentClientSecret)
	case !ids[*got.CurrentClientSecret.ClientSecretId]:
		t.Errorf("the binding's current client secret %s isn't among the app registration's %v: they're from different moments",
			*got.CurrentClientSecret.ClientSecretId, clientSecretIDs(d.AppRegistration))
	case *got.CurrentClientSecret.ClientSecretId != before || len(d.AppRegistration.ClientSecrets) != 1 || len(got.SupersededClientSecrets) != 0:
		t.Errorf("current %s, %d client secrets, %d superseded: want hr-portal, 1 and 0, as before the rotation",
			*got.CurrentClientSecret.ClientSecretId, len(d.AppRegistration.ClientSecrets), len(got.SupersededClientSecrets))
	}
	if d.AppRegistration.RotationBindings != (api.AppRegistrationBindingCounts{Total: 1}) {
		t.Errorf("rotationBindings = %+v, want 1, none needing attention or rotating", d.AppRegistration.RotationBindings)
	}

	// The next read has the rotation, whole.
	d = o.detail(o.hr.Id)
	if n := len(d.AppRegistration.ClientSecrets); n != 2 || len(d.Bindings[0].SupersededClientSecrets) != 1 {
		t.Errorf("after the rotation: %d client secrets and %d superseded, want 2 and 1", n, len(d.Bindings[0].SupersededClientSecrets))
	}
}

// TestMasterListReadsOneSnapshot pauses a Rotation binding between the
// master list's read of the page's client secrets and its count of their
// Rotation bindings. The row is still from one moment, before the pause.
func TestMasterListReadsOneSnapshot(t *testing.T) {
	parallel(t)
	tracer := &afterQuery{name: "ListClientSecretsOf"}
	pool := tracedPool(t, tracer)
	o := newBindingsOrgWith(t, harnessOptions{pool: pool})
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	paused := make(chan error, 1)
	tracer.once(func() {
		_, err := pool.Exec(context.WithoutCancel(t.Context()), `UPDATE rotation_bindings SET paused_at = now() WHERE id = $1`, b.Id)
		paused <- err
	})
	row := findApp(h.appRegistrations(o.blake, "contoso", ""), o.hr.DisplayName)
	select {
	case err := <-paused:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("nothing changed between the reads, so this tests nothing")
	}
	tracer.wantReadAfter(t, "CountBindingsOf")
	if row == nil {
		t.Fatal("the master list has no HR Portal")
	}
	if row.RotationBindings != (api.AppRegistrationBindingCounts{Total: 1}) {
		t.Errorf("rotationBindings = %+v, want 1 and none needing attention, as when its client secrets were read", row.RotationBindings)
	}

	// The next read has the pause.
	row = findApp(h.appRegistrations(o.blake, "contoso", ""), o.hr.DisplayName)
	if row == nil || row.RotationBindings.NeedingAttention != 1 {
		t.Errorf("after the pause: %+v, want 1 needing attention", row)
	}
}

// TestSelfRotationReadsOneSnapshot changes the Entra connection's
// self-rotation between the reads of its app registration's client secrets
// and of the self-rotation, in the detail and on the master list, as a
// self-rotation committing would. Each answer is still from one moment,
// before the change: the client secret the self-rotation names is one of
// the app registration's.
func TestSelfRotationReadsOneSnapshot(t *testing.T) {
	parallel(t)
	tracer := &afterQuery{name: "ListClientSecretsOf"}
	pool := tracedPool(t, tracer)
	o := newMasterListOrgWith(t, harnessOptions{pool: pool})
	h := o.h
	connection := func(apps []api.AppRegistration) *api.AppRegistration {
		for i, a := range apps {
			if a.EntraTenantId == o.contoso && a.IsEntraConnection {
				return &apps[i]
			}
		}
		t.Fatalf("Contoso's Entra connection has no app registration among %d", len(apps))
		return nil
	}
	conn := connection(o.apps)
	if len(conn.ClientSecrets) == 0 {
		t.Fatalf("%s has no client secrets", azure.FakeConnectionAppName)
	}
	current := conn.ClientSecrets[0].KeyId
	const selfRotation = `connection = 'entra' AND entra_tenant_id = $1`
	// The worker makes each connection's self-rotation, as this does.
	if _, err := dbqOf(h).EnsureSelfRotations(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE `+selfRotation, o.contoso); n != 1 {
		t.Fatalf("Contoso's Entra connection has %d self-rotations, want 1", n)
	}

	for _, read := range []struct {
		name string
		get  func() *api.AppRegistration
	}{
		{"the detail", func() *api.AppRegistration {
			d := h.appRegistration(o.avery, "contoso", conn.Id)
			return &d.AppRegistration
		}},
		{"the master list", func() *api.AppRegistration { return connection(h.appRegistrations(o.avery, "contoso", "")) }},
	} {
		h.exec(`UPDATE connection_self_rotations SET key_id = $2 WHERE `+selfRotation, o.contoso, current)
		changed := make(chan error, 1)
		tracer.once(func() {
			_, err := pool.Exec(context.WithoutCancel(t.Context()),
				`UPDATE connection_self_rotations SET key_id = gen_random_uuid() WHERE `+selfRotation, o.contoso)
			changed <- err
		})
		a := read.get()
		select {
		case err := <-changed:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("%s: nothing changed between the reads, so this tests nothing", read.name)
		}
		tracer.wantReadAfter(t, "ListSelfRotationsOfOrganization")
		keys := map[uuid.UUID]bool{}
		for _, cs := range a.ClientSecrets {
			keys[cs.KeyId] = true
		}
		switch sr := a.SelfRotation; {
		case sr == nil || sr.ClientSecretKeyId == nil:
			t.Errorf("%s: the connection's self-rotation names no client secret: %+v", read.name, sr)
		case !keys[*sr.ClientSecretKeyId] || *sr.ClientSecretKeyId != current:
			t.Errorf("%s: the self-rotation names key ID %s, want %s, which is among the app registration's %v, as before the change",
				read.name, *sr.ClientSecretKeyId, current, slices.Collect(maps.Keys(keys)))
		}
	}
}

// clientSecretIDs are the IDs of the app registration's client secrets.
func clientSecretIDs(a api.AppRegistration) []uuid.UUID {
	out := make([]uuid.UUID, len(a.ClientSecrets))
	for i, cs := range a.ClientSecrets {
		out[i] = cs.Id
	}
	return out
}
