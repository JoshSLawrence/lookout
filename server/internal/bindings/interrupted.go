package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// removeTime is the time that removing a client secret may take, and more: a
// rotation that has less of its lease left doesn't remove one it may have
// written (mayRemoveWritten).
const removeTime = 2 * time.Minute

// left is a client secret that an earlier rotation of a binding wrote to its
// Key Vault secret and never recorded, as it was killed first.
type left struct {
	secret azure.ClientSecret
	// createdAt is when it was created: the write was soon after.
	createdAt time.Time
	// leaseStartedAt is when the lease of the rotation that created it began,
	// or createdAt if that isn't known: a rotation asked for after it is for
	// the rotation after that one.
	leaseStartedAt time.Time
}

// findWritten finds, among the client secrets that earlier rotations of the
// binding left pending, the one that's in the latest version of its Key Vault
// secret, by the lookout-key-id tag the tag check just read (state). It's the
// binding's current client secret, for succeed to record, with what Entra says
// of it now. It's none if:
//
//   - The tag names another, or is missing or isn't a key ID. A pending one may
//     still be in use, or be written late, so it stays valid until it expires:
//     the next rotation that succeeds tracks it as superseded.
//   - The latest version is disabled, so no application can read it: the
//     rotation writes one they can.
//   - Entra no longer has it, or it has expired: the application needs another.
//   - The binding moved since the rotation that created it took its lease: the
//     old vault, or the old connection, was written with.
//   - It's so recent that the rotation that created it may still be removing
//     it.
//
// It only fails, saying why for people too, if it can't tell: creating another
// would supersede the one in use.
func (r *Rotator) findWritten(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, state azure.SecretState) (*left, string, error) {
	latest, ok := state.KeyID()
	if !ok || state.Disabled {
		return nil, "", nil
	}
	p, err := r.q.GetPendingClientSecret(ctx, dbq.GetPendingClientSecretParams{
		BindingID: row.ID, KeyID: latest, MinAgeSecs: (RotateTimeout(r.propagationWait) + removeTime).Seconds(),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, "", nil
	case err != nil:
		return nil, "Lookout couldn't read from its database whether an earlier rotation was interrupted. It tries again.",
			fmt.Errorf("look for the client secret an earlier rotation left pending: %w", err)
	}
	since := leaseBegan(p.CreatedAt, p.LeaseStartedAt)
	if movedSince(row, since) {
		return nil, "", nil
	}
	app, err := tg.Application(ctx, row.ObjectID)
	if err != nil {
		return nil, "An earlier rotation was interrupted after it wrote its client secret to Key Vault, and Lookout couldn't read the app registration " +
			"from Microsoft Graph to record that client secret as current. " + describeGraphRead(err), err
	}
	i := slices.IndexFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == latest })
	if i < 0 || (app.ClientSecrets[i].End != nil && !app.ClientSecrets[i].End.After(r.Now())) {
		log.WarnContext(ctx, "an interrupted rotation wrote its client secret to Key Vault, but it has expired or is gone from Entra, so another replaces it", "key_id", latest)
		return nil, "", nil
	}
	return &left{secret: app.ClientSecrets[i], createdAt: p.CreatedAt, leaseStartedAt: since}, "", nil
}

// leaseBegan is when the lease of the rotation that created a pending client
// secret began: leaseStartedAt, or, for one tracked before Lookout kept its
// lease's start or found by its name, createdAt.
func leaseBegan(createdAt time.Time, leaseStartedAt *time.Time) time.Time {
	if leaseStartedAt != nil && leaseStartedAt.Before(createdAt) {
		return *leaseStartedAt
	}
	return createdAt
}

// movedSince reports whether the binding moved, or how it reaches its vault
// changed, after since, as row has it. Until its next write, a move leaves
// vault_verified_at unset, and asks for a rotation. A rotation that took its
// lease before one asked for since wrote where, and with the connection, the
// binding had when it started, even if it created its client secret after the
// move: a check of the binding's Key Vault secret now says nothing of it.
func movedSince(row dbq.LockBindingForRotationRow, since time.Time) bool {
	return row.VaultVerifiedAt == nil && row.RotationRequestedAt != nil && row.RotationRequestedAt.After(since)
}

// recordSeen records that an overwrite-tag check, or a read after a lost
// answer (findOwnWrite), found state in the binding's Key Vault secret, if its
// lookout-key-id tag names a client secret of the binding's: its value reached
// Key Vault, whatever later checks find (#272).
// One left pending is never marked as left with no sign it did, and one
// superseded and marked already, as a stalled worker's late write can put it
// there, has its mark cleared. A disabled version counts: its value reached
// Key Vault all the same.
func (r *Rotator) recordSeen(ctx context.Context, bindingID uuid.UUID, state azure.SecretState) error {
	key, ok := state.KeyID()
	if !ok {
		return nil
	}
	return r.recordSeenKey(ctx, bindingID, key)
}

// recordSeenKey records that key's value was sent to or seen in the binding's
// Key Vault secret, as recordSeen does, in a statement each, outside any
// transaction: the rotation that created it calls it before its write, and
// again after it (recordOwnWrite).
func (r *Rotator) recordSeenKey(ctx context.Context, bindingID, key uuid.UUID) error {
	if err := r.q.RecordPendingSeenInVault(ctx, dbq.RecordPendingSeenInVaultParams{BindingID: bindingID, KeyID: key}); err != nil {
		return fmt.Errorf("record that the Key Vault secret has a pending client secret: %w", err)
	}
	if err := r.q.ClearInterruptedSeenInVault(ctx, dbq.ClearInterruptedSeenInVaultParams{BindingID: bindingID, KeyID: key}); err != nil {
		return fmt.Errorf("record that the Key Vault secret has a superseded client secret: %w", err)
	}
	return nil
}

// recordOwnWrite records that Key Vault has the client secret key, which this
// rotation has just written there, as a check that found it would: its own
// write is a sighting too. It does whatever the lease says, and whether or not
// the job's context has ended, so that a stalled worker whose write lands
// after another rotation tracked its client secret as superseded clears that
// mark, and one whose write lands while another rotation runs keeps that
// rotation from marking it. It's before succeed's transaction, so a failed
// transaction doesn't lose it. A failure is logged: the write happened.
func (r *Rotator) recordOwnWrite(ctx context.Context, log *slog.Logger, bindingID, key uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	if err := r.recordSeenKey(ctx, bindingID, key); err != nil {
		log.WarnContext(ctx, "couldn't record that Key Vault has the client secret Lookout wrote", "key_id", key, "error", err)
	}
}

// sawIn adds the key ID that the lookout-key-id tag in state names, if any, to
// saw: what a rotation's own checks found, which it goes by whether or not the
// database recorded it.
func sawIn(saw []uuid.UUID, state azure.SecretState) []uuid.UUID {
	if key, ok := state.KeyID(); ok {
		return append(saw, key)
	}
	return saw
}

// describeGraphRead says why Graph wouldn't let an interrupted rotation's app
// registration be read, and what to do.
func describeGraphRead(err error) string {
	var ce *azure.ConnectionError
	switch {
	case errors.Is(err, azure.ErrNotFound):
		return "Microsoft Graph says it's gone from Entra."
	case errors.As(err, &ce):
		return ce.Problem.Advice()
	case azure.GraphErrorOf(err) != nil:
		// What Graph said follows (record).
		return "Lookout tries again."
	}
	return "Lookout tries again; if it keeps failing, check Lookout's logs."
}

// mayRemoveWritten reports whether a rotation that holds lease may remove the
// client secret keyID from Entra after it tried to write it and Key Vault
// failed, which doesn't say that the write didn't happen. It may while it
// holds the lease, with time left to remove it in, and then renews the lease,
// so that no other rotation takes it over unless this one stalls for a whole
// lease. Otherwise another rotation may have found the write, and recorded
// the client secret as current, or be about to (findWritten): it may only if
// nothing tracks it any more, as when the binding is gone. The lease is
// renewed once only, as this rotation then fails.
func (r *Rotator) mayRemoveWritten(ctx context.Context, log *slog.Logger, id, lease, keyID uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mayRemoveTimeout)
	defer cancel()
	may, err := r.q.MayRemoveWritten(ctx, dbq.MayRemoveWrittenParams{
		BindingID: id, Lease: &lease, KeyID: keyID, HeldSecs: (LeaseTimeout(r.propagationWait) - removeTime).Seconds(),
	})
	if err != nil {
		log.WarnContext(ctx, "couldn't check whether a client secret that Key Vault may have is in use, so it stays", "key_id", keyID, "error", err)
		return false
	}
	return may
}

// WrittenReads is how often a rotation whose write Key Vault may have made
// without saying so reads the Key Vault secret's tags looking for it, RemoveWait
// apart: a version just written may not be listed at once.
const WrittenReads = 5

// ownWrite is what a rotation found of its own write, which Key Vault didn't
// say whether it had made.
type ownWrite int

const (
	// writeUnknown means the last read failed: Key Vault may have it.
	writeUnknown ownWrite = iota
	// writeFound means a read found it in the latest version.
	writeFound
	// writeMissing means the last read worked and found another in the latest
	// version, or none.
	writeMissing
)

// findOwnWrite reads, up to WrittenReads times, the tags of the latest version
// of the binding's Key Vault secret, with the tag check (checkVaultSecret),
// looking for the client secret keyID, which the rotation tried to write
// there. It never reads a value. It reads until it finds it, then stops, and
// otherwise goes by the last read, which says the most: a version, once listed,
// stays so until another is written. A refusal is a read that found another
// application's version, or one that isn't Lookout's.
func (r *Rotator) findOwnWrite(ctx context.Context, log *slog.Logger, kv azure.TenantKeyVault, vault azure.VaultURI, row dbq.LockBindingForRotationRow, keyID uuid.UUID) (ownWrite, []uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownWriteTimeout)
	defer cancel()
	var found ownWrite
	// Each read is an overwrite-tag check too: what it finds is a sighting,
	// as a stalled worker's late write can be the latest version for a read
	// or two.
	var saw []uuid.UUID
	for read := 1; ; read++ {
		state, err := checkVaultSecret(ctx, kv, vault, row)
		switch {
		case err == nil:
			saw = sawIn(saw, state)
			if err := r.recordSeen(ctx, row.ID, state); err != nil {
				log.WarnContext(ctx, "couldn't record that the Key Vault secret has a client secret of the binding's", "error", err)
			}
			if id, ok := state.KeyID(); ok && id == keyID {
				return writeFound, saw
			}
			found = writeMissing
		case refusalOf(err) != nil:
			found = writeMissing
		default:
			log.WarnContext(ctx, "couldn't read the Key Vault secret's tags to find out whether a write Key Vault didn't answer happened", "key_id", keyID, "error", err)
			found = writeUnknown
		}
		if read == WrittenReads {
			return found, saw
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.RemoveWait):
		}
	}
}
