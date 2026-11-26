package vaulthealth

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Queue is the River queue that checks run on, and Workers how many run at
// once in a worker. One of a vault that doesn't answer holds its worker for
// azure.RequestTimeout, so on the default queue a network outage would hold up
// every other job.
const (
	Queue   = "vault_checks"
	Workers = 10
)

// insertOpts: there's at most one check of a vault, or of a connection, queued
// or running at a time, whoever asked for it. It isn't retried: what it finds is
// recorded, and the next one is scheduled when it's due.
func insertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       Queue,
		MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateRetryable,
				rivertype.JobStateScheduled,
			},
		},
	}
}

// CheckVaultArgs are the arguments of the job that checks one Registered vault.
type CheckVaultArgs struct {
	VaultID uuid.UUID `json:"vaultId" river:"unique"`
	// IfDue means it's checked only if it's still due when the job runs:
	// someone may have tested it while the job was queued. Without it, something
	// said that what's recorded may be wrong. It's no part of what's unique, so
	// either kind of job stands for both.
	IfDue bool `json:"ifDue,omitempty"`
}

// Kind implements river.JobArgs.
func (CheckVaultArgs) Kind() string { return "check_vault" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (CheckVaultArgs) InsertOpts() river.InsertOpts { return insertOpts() }

// CheckConnectionArgs are the arguments of the job that checks one Key Vault
// connection, as CheckVaultArgs.
type CheckConnectionArgs struct {
	ConnectionID uuid.UUID `json:"connectionId" river:"unique"`
	IfDue        bool      `json:"ifDue,omitempty"`
}

// Kind implements river.JobArgs.
func (CheckConnectionArgs) Kind() string { return "check_key_vault_connection" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (CheckConnectionArgs) InsertOpts() river.InsertOpts { return insertOpts() }

// CheckEntraConnectionArgs are the arguments of the job that checks an Entra
// connection's Key Vault token, as CheckVaultArgs. Its syncs check the rest.
type CheckEntraConnectionArgs struct {
	TenantID uuid.UUID `json:"tenantId" river:"unique"`
	IfDue    bool      `json:"ifDue,omitempty"`
}

// Kind implements river.JobArgs.
func (CheckEntraConnectionArgs) Kind() string { return "check_entra_connection" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (CheckEntraConnectionArgs) InsertOpts() river.InsertOpts { return insertOpts() }

// QueueVaults asks, in tx, for a check of each of some Registered vaults now.
// With no client, it does nothing.
func QueueVaults(ctx context.Context, jobs *river.Client[pgx.Tx], tx pgx.Tx, ids ...uuid.UUID) error {
	if jobs == nil || len(ids) == 0 {
		return nil
	}
	params := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		params[i] = river.InsertManyParams{Args: CheckVaultArgs{VaultID: id}}
	}
	if _, err := jobs.InsertManyTx(ctx, tx, params); err != nil {
		return fmt.Errorf("queue checks of Registered vaults: %w", err)
	}
	return nil
}

// QueueConnection asks, in tx, for a check of a Key Vault connection now. With
// no client, it does nothing.
func QueueConnection(ctx context.Context, jobs *river.Client[pgx.Tx], tx pgx.Tx, id uuid.UUID) error {
	if jobs == nil {
		return nil
	}
	if _, err := jobs.InsertTx(ctx, tx, CheckConnectionArgs{ConnectionID: id}, nil); err != nil {
		return fmt.Errorf("queue a check of a Key Vault connection: %w", err)
	}
	return nil
}

// QueueEntraConnection asks, in tx, for a check of an Entra connection's Key
// Vault token now. With no client, it does nothing.
func QueueEntraConnection(ctx context.Context, jobs *river.Client[pgx.Tx], tx pgx.Tx, tenantID uuid.UUID) error {
	if jobs == nil {
		return nil
	}
	if _, err := jobs.InsertTx(ctx, tx, CheckEntraConnectionArgs{TenantID: tenantID}, nil); err != nil {
		return fmt.Errorf("queue a check of an Entra connection's Key Vault token: %w", err)
	}
	return nil
}
