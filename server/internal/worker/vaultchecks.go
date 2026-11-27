package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// VaultCheckTimeout bounds the job of one health check, whose calls are each
// bounded by azure.RequestTimeout.
const VaultCheckTimeout = time.Minute

// VaultCheckSchedule is when the worker looks for what's due a check.
var VaultCheckSchedule = river.PeriodicInterval(vaulthealth.ScheduleInterval)

// VaultChecks makes the health checks.
type VaultChecks struct {
	Vaults      *keyvaults.Service
	Connections *kvconn.Service
}

// ScheduleVaultChecksArgs are the (empty) arguments of the periodic job that
// queues a check of each Registered vault, Key Vault connection and Entra
// connection's Key Vault token due one.
type ScheduleVaultChecksArgs struct{}

// Kind implements river.JobArgs.
func (ScheduleVaultChecksArgs) Kind() string { return "schedule_vault_checks" }

// ScheduleVaultChecksWorker queues a check of each Registered vault, Key Vault
// connection and Entra connection's Key Vault token that's due one.
type ScheduleVaultChecksWorker struct {
	river.WorkerDefaults[ScheduleVaultChecksArgs]
	Checks VaultChecks
	Log    *slog.Logger
}

// Work implements river.Worker.
func (w *ScheduleVaultChecksWorker) Work(ctx context.Context, _ *river.Job[ScheduleVaultChecksArgs]) error {
	vaults, err := w.Checks.Vaults.DueVaults(ctx)
	if err != nil {
		return err
	}
	connections, err := w.Checks.Connections.Due(ctx)
	if err != nil {
		return err
	}
	tenants, err := w.Checks.Connections.DueEntra(ctx)
	if err != nil {
		return err
	}
	var params []river.InsertManyParams
	// Connections first: a vault whose connection gets no token is listed
	// under it.
	for _, id := range connections {
		params = append(params, river.InsertManyParams{Args: vaulthealth.CheckConnectionArgs{ConnectionID: id, IfDue: true}})
	}
	for _, id := range tenants {
		params = append(params, river.InsertManyParams{Args: vaulthealth.CheckEntraConnectionArgs{TenantID: id, IfDue: true}})
	}
	for _, id := range vaults {
		params = append(params, river.InsertManyParams{Args: vaulthealth.CheckVaultArgs{VaultID: id, IfDue: true}})
	}
	if len(params) == 0 {
		return nil
	}
	// One whose check is still queued or running is skipped.
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue health checks: %w", err)
	}
	w.Log.DebugContext(ctx, "queued health checks", "registered_vaults", len(vaults), "key_vault_connections", len(connections),
		"entra_connections", len(tenants))
	return nil
}

// CheckVaultWorker checks one Registered vault.
type CheckVaultWorker struct {
	river.WorkerDefaults[vaulthealth.CheckVaultArgs]
	Checks VaultChecks
}

// Timeout implements river.Worker.
func (w *CheckVaultWorker) Timeout(*river.Job[vaulthealth.CheckVaultArgs]) time.Duration {
	return VaultCheckTimeout
}

// Work implements river.Worker. A check that finds a problem is recorded on the
// vault, where Organization admins see it, so it isn't a failed job. Nor is one
// that was stopped: the vault is still due.
func (w *CheckVaultWorker) Work(ctx context.Context, job *river.Job[vaulthealth.CheckVaultArgs]) error {
	return unlessStopped(ctx, w.Checks.Vaults.CheckVault(ctx, job.Args.VaultID, job.Args.IfDue))
}

// CheckConnectionWorker checks one Key Vault connection.
type CheckConnectionWorker struct {
	river.WorkerDefaults[vaulthealth.CheckConnectionArgs]
	Checks VaultChecks
}

// Timeout implements river.Worker.
func (w *CheckConnectionWorker) Timeout(*river.Job[vaulthealth.CheckConnectionArgs]) time.Duration {
	return VaultCheckTimeout
}

// Work implements river.Worker, as CheckVaultWorker's.
func (w *CheckConnectionWorker) Work(ctx context.Context, job *river.Job[vaulthealth.CheckConnectionArgs]) error {
	return unlessStopped(ctx, w.Checks.Connections.Check(ctx, job.Args.ConnectionID, job.Args.IfDue))
}

// CheckEntraConnectionWorker checks one Entra connection's Key Vault token.
type CheckEntraConnectionWorker struct {
	river.WorkerDefaults[vaulthealth.CheckEntraConnectionArgs]
	Checks VaultChecks
}

// Timeout implements river.Worker.
func (w *CheckEntraConnectionWorker) Timeout(*river.Job[vaulthealth.CheckEntraConnectionArgs]) time.Duration {
	return VaultCheckTimeout
}

// Work implements river.Worker, as CheckVaultWorker's.
func (w *CheckEntraConnectionWorker) Work(ctx context.Context, job *river.Job[vaulthealth.CheckEntraConnectionArgs]) error {
	return unlessStopped(ctx, w.Checks.Connections.CheckEntra(ctx, job.Args.TenantID, job.Args.IfDue))
}

// unlessStopped is err, unless the worker is stopping.
func unlessStopped(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}
