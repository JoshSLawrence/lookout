package httpapi_test

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// hooks let a test act in the middle of a rotation or cleanup, as another
// request or job might: each runs, if set, just before or after the call it
// names. Tests set them from the goroutine that then runs the rotation or
// cleanup.
type hooks struct {
	// beforeCheck runs before each Key Vault check, with its context, from
	// the API or the rotator.
	beforeCheck func(ctx context.Context)
	// afterCheck runs after each Key Vault check that succeeded, from the
	// API or the rotator.
	afterCheck func()
	// afterCheckToken runs after each Key Vault token check that succeeded.
	afterCheckToken func()
	// beforeSetSecret runs before each Key Vault write.
	beforeSetSecret func()
	// failSetSecret runs before each Key Vault write, after beforeSetSecret:
	// if it fails, the write isn't made, and that's its answer.
	failSetSecret func() error
	// afterSetSecret runs after each Key Vault write that succeeded, and what it
	// returns is the write's answer.
	afterSetSecret func() error
	// afterExpiredRecordLocks runs inside the transaction that records what
	// a Clean up expired deleted, once it holds its locks.
	afterExpiredRecordLocks func()
	// beforeRemovePassword runs before each removePassword, with the key
	// ID.
	beforeRemovePassword func(keyID uuid.UUID)
	// afterAddPassword runs after each addPassword Graph answered, with the
	// display name asked for, before the rotation goes on.
	afterAddPassword func(displayName string)
	// beforeApplication runs before each read of an app registration, such
	// as a rotation's when the one before was interrupted.
	beforeApplication func()
	// graphCall runs before each read of an app registration
	// ("application") and each removePassword ("removePassword"), with its
	// context.
	graphCall func(call string, ctx context.Context)
	// removePassword, if set, runs each removePassword, with its context and
	// the call to Graph that makes it, and what it returns is the answer.
	removePassword func(ctx context.Context, remove func(context.Context) error) error
	// application, if set, runs each read of an app registration, with its
	// context and the call to Graph that makes it, and what it returns is the
	// answer, as from a replica that lags.
	application func(ctx context.Context, read func(context.Context) (azure.Application, error)) (azure.Application, error)
	// addPassword, if set, runs each addPassword, with its context and the
	// call to Graph that makes it, and what it returns is the answer.
	addPassword func(ctx context.Context, add func(context.Context) (azure.NewClientSecret, error)) (azure.NewClientSecret, error)
	// setSecret, if set, runs each Key Vault write, with its context and the
	// call to Key Vault that makes it, after beforeSetSecret and
	// failSetSecret, and what it returns is the answer.
	setSecret func(ctx context.Context, write func(context.Context) error) error
}

type hookGraph struct {
	azure.Graph
	h *hooks
}

func (g hookGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return hookTenantGraph{TenantGraph: g.Graph.Tenant(c), h: g.h}
}

type hookTenantGraph struct {
	azure.TenantGraph
	h *hooks
}

func (t hookTenantGraph) RemovePassword(ctx context.Context, objectID, keyID uuid.UUID) error {
	if f := t.h.beforeRemovePassword; f != nil {
		f(keyID)
	}
	if f := t.h.graphCall; f != nil {
		f("removePassword", ctx)
	}
	if f := t.h.removePassword; f != nil {
		return f(ctx, func(ctx context.Context) error { return t.TenantGraph.RemovePassword(ctx, objectID, keyID) })
	}
	return t.TenantGraph.RemovePassword(ctx, objectID, keyID)
}

func (t hookTenantGraph) Application(ctx context.Context, objectID uuid.UUID) (azure.Application, error) {
	if f := t.h.beforeApplication; f != nil {
		f()
	}
	if f := t.h.graphCall; f != nil {
		f("application", ctx)
	}
	if f := t.h.application; f != nil {
		return f(ctx, func(ctx context.Context) (azure.Application, error) { return t.TenantGraph.Application(ctx, objectID) })
	}
	return t.TenantGraph.Application(ctx, objectID)
}

func (t hookTenantGraph) AddPassword(ctx context.Context, objectID uuid.UUID, displayName string, end time.Time) (azure.NewClientSecret, error) {
	add := func(ctx context.Context) (azure.NewClientSecret, error) {
		return t.TenantGraph.AddPassword(ctx, objectID, displayName, end)
	}
	var s azure.NewClientSecret
	var err error
	if f := t.h.addPassword; f != nil {
		s, err = f(ctx, add)
	} else {
		s, err = add(ctx)
	}
	if f := t.h.afterAddPassword; f != nil && err == nil {
		f(displayName)
	}
	return s, err
}

type hookKeyVault struct {
	azure.KeyVault
	h *hooks
}

func (v hookKeyVault) Tenant(c azure.Credentials) azure.TenantKeyVault {
	return hookTenantKeyVault{TenantKeyVault: v.KeyVault.Tenant(c), h: v.h}
}

type hookTenantKeyVault struct {
	azure.TenantKeyVault
	h *hooks
}

func (t hookTenantKeyVault) CheckToken(ctx context.Context) error {
	err := t.TenantKeyVault.CheckToken(ctx)
	if f := t.h.afterCheckToken; f != nil && err == nil {
		f()
	}
	return err
}

func (t hookTenantKeyVault) Check(ctx context.Context, vault azure.VaultURI, name string) (azure.SecretState, error) {
	if f := t.h.beforeCheck; f != nil {
		f(ctx)
	}
	s, err := t.TenantKeyVault.Check(ctx, vault, name)
	if f := t.h.afterCheck; f != nil && err == nil {
		f()
	}
	return s, err
}

func (t hookTenantKeyVault) SetSecret(ctx context.Context, vault azure.VaultURI, name string, value logging.Secret, expires time.Time, tags map[string]string) error {
	if f := t.h.beforeSetSecret; f != nil {
		f()
	}
	if f := t.h.failSetSecret; f != nil {
		if err := f(); err != nil {
			return err
		}
	}
	write := func(ctx context.Context) error {
		return t.TenantKeyVault.SetSecret(ctx, vault, name, value, expires, tags)
	}
	var err error
	if f := t.h.setSecret; f != nil {
		err = f(ctx, write)
	} else {
		err = write(ctx)
	}
	if f := t.h.afterSetSecret; f != nil && err == nil {
		return f()
	}
	return err
}

// lagging makes reads of app registrations come from a replica that doesn't
// have the client secret key yet, until the test ends.
func (h *harness) lagging(key uuid.UUID) {
	h.hooks.application = func(ctx context.Context, read func(context.Context) (azure.Application, error)) (azure.Application, error) {
		app, err := read(ctx)
		app.ClientSecrets = slices.DeleteFunc(slices.Clone(app.ClientSecrets), func(s azure.ClientSecret) bool { return s.KeyID == key })
		return app, err
	}
	h.t.Cleanup(func() { h.hooks.application = nil })
}
