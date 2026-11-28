// Package orphans handles orphaned client secrets: those Lookout created
// on an app registration, through Graph's addPassword, but never received
// the value of, so no Key Vault secret or Lookout store holds one. That
// happens when Graph's answer to addPassword is lost, or a rotation is
// interrupted before it records what it created. Nobody holds such a
// client secret, so it's a working credential with no use.
//
// Lookout tells one by provenance: just before each addPassword, a rotation
// or self-rotation records an attempt in this deployment's database (the
// app registration, display name and expiry it asks for, and when), whose
// display name ends with part of the attempt's own ID (DisplayName), and
// resolves it in the transaction that tracks the client secret it created.
// A client secret is orphaned only if it's the one client secret with an
// unresolved attempt's exact display name (Match), and Lookout doesn't
// track it. So a client secret another deployment, or a person, made is
// never one, nor is one that a released Rotation binding tracked, whose
// attempt resolved. When several share an attempt's display name, Lookout
// acts on none of them (Ambiguous).
//
// Each Organization's Orphan handling decides what Lookout does with one it
// finds, wherever it finds it: a rotation of a Rotation binding that
// recovers from a lost answer (package bindings), a self-rotation that does
// (package selfrotation), or the sweep each cleanup run makes of the app
// registrations with attempts more than MinAge old that never resolved
// (bindings.Rotator.SweepOrphans).
//
//   - Delete, the default: Lookout deletes it from Entra, audits that, and
//     lists it in the next digests. No one is emailed at the time.
//   - Report only: Lookout leaves it in Entra, records it, so the app
//     registration's page shows it Orphaned and the master list can filter
//     for it, audits that, emails the app registration's Recipients about
//     it once, and lists it in the next digests.
//
// Only Organization admins change it, and Teams can't override it (Service).
// This package holds what's common to every finder: the setting, which
// client secret an attempt created (Attempt, Match), the check made with
// the attempt locked before acting (Still), and how one found or deleted is
// recorded (RecordFound, Found, Deleted).
package orphans

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Handling is an Organization's Orphan handling.
type Handling string

// Handlings.
const (
	// Delete deletes an orphaned client secret from Entra. It's the default.
	Delete Handling = "delete"
	// ReportOnly leaves it in Entra and tells its Recipients, once.
	ReportOnly Handling = "report_only"
)

// Valid reports whether h is a Handling.
func (h Handling) Valid() bool { return h == Delete || h == ReportOnly }

// ErrInvalidHandling means a Handling that isn't delete or report_only.
var ErrInvalidHandling = errors.New("invalid Orphan handling")

// HandlingOf returns the Organization's Orphan handling.
func HandlingOf(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (Handling, error) {
	h, err := q.GetOrphanHandling(ctx, orgID)
	if err != nil {
		return "", fmt.Errorf("read the Organization's Orphan handling: %w", err)
	}
	return Handling(h), nil
}

// MinAge is how long after its attempt the sweep counts a client secret as
// orphaned. A rotation in progress tracks what it creates within minutes,
// so an attempt this old that never resolved never will.
const MinAge = time.Hour

// AttemptRetention is how long attempts are kept after the last of their
// app registration and display name (PurgeAttempts).
const AttemptRetention = 7 * 24 * time.Hour

// PurgeAttempts deletes the attempts made more than AttemptRetention
// before now, once every other attempt of the same app registration and
// display name is that old too, and none is an orphan still recorded, and
// returns how many it deleted.
func PurgeAttempts(ctx context.Context, q *dbq.Queries, now time.Time) (int64, error) {
	n, err := q.PurgeAttempts(ctx, now.Add(-AttemptRetention))
	if err != nil {
		return 0, fmt.Errorf("delete old addPassword attempts: %w", err)
	}
	return n, nil
}

// endWindow is how far a client secret's expiry may be from the one asked
// for: Graph may round it.
const endWindow = time.Hour

// DisplayName is the display name an attempt with ID id asks Graph for:
// base, such as "Lookout: payroll-client-secret 2026-11-16", and the first
// 8 hex digits of id, which no other attempt of the app registration is
// likely to share. Even with a 127-character Key Vault secret name it's
// well within Entra's limit for a display name.
func DisplayName(base string, id uuid.UUID) string {
	return base + " · " + id.String()[:8]
}

// Attempt is an addPassword this deployment made: the display name and
// expiry it asked for, and when it asked.
type Attempt struct {
	ID          uuid.UUID
	DisplayName string
	End         time.Time
	CreatedAt   time.Time
	// KeyID is the client secret it created, once Lookout knows it.
	KeyID *uuid.UUID
}

// AttemptOf is a recorded attempt.
func AttemptOf(a dbq.ClientSecretAttempt) Attempt {
	return Attempt{ID: a.ID, DisplayName: a.DisplayName, End: a.EndAt, CreatedAt: a.CreatedAt, KeyID: a.KeyID}
}

// Created reports whether s may be the client secret a created: the one it
// knows it created, or, until it knows, one with exactly the display name
// it asked for and about the expiry.
func (a Attempt) Created(s azure.ClientSecret) bool {
	if a.KeyID != nil {
		return s.KeyID == *a.KeyID
	}
	return s.DisplayName != nil && *s.DisplayName == a.DisplayName && s.End != nil && s.End.Sub(a.End).Abs() <= endWindow
}

// Match returns the client secrets among secrets that a may have created
// and that aren't excluded: tracked by Lookout, or known to be another
// attempt's. Only when there's exactly one is it a's: with several, Lookout
// can't tell which, and acts on none (Ambiguous).
func Match(a Attempt, secrets []azure.ClientSecret, excluded []uuid.UUID) []azure.ClientSecret {
	var found []azure.ClientSecret
	for _, c := range secrets {
		if a.Created(c) && !slices.Contains(excluded, c.KeyID) {
			found = append(found, c)
		}
	}
	return found
}

// Excluded is what the client secret of attempt id can't be on an app
// registration: the key IDs Lookout tracks there (tracked), and those its
// other attempts created (attemptKeys).
func Excluded(id uuid.UUID, tracked []uuid.UUID, attemptKeys []dbq.ListAttemptKeysRow) []uuid.UUID {
	out := slices.Clone(tracked)
	for _, k := range attemptKeys {
		if k.ID != id {
			out = append(out, k.KeyID)
		}
	}
	return out
}

// Tracked returns the key IDs Lookout tracks on the app registration, as a
// Rotation binding's or a connection's, and those the app registration's
// attempts other than id created: what attempt id's client secret can't be.
func Tracked(ctx context.Context, q *dbq.Queries, appID, id uuid.UUID) ([]uuid.UUID, error) {
	targets, err := q.ListOrphanSweepTargets(ctx, []uuid.UUID{appID})
	if err != nil {
		return nil, fmt.Errorf("list the tracked client secrets: %w", err)
	}
	var tracked []uuid.UUID
	if len(targets) > 0 {
		tracked = targets[0].Tracked
	}
	keys, err := q.ListAttemptKeys(ctx, appID)
	if err != nil {
		return nil, fmt.Errorf("list the client secrets attempts created: %w", err)
	}
	return Excluded(id, tracked, keys), nil
}

// Still locks attempt id, in q's transaction, and reports whether it still
// hasn't resolved, and key, on app registration appID, is still neither
// tracked by Lookout nor another attempt's: so no finder acts on a client
// secret a rotation, a self-rotation or a release has since changed the
// standing of. Act in the same transaction: resolve the attempt with key
// to claim it for deletion, or RecordFound.
func Still(ctx context.Context, q *dbq.Queries, appID, id, key uuid.UUID) (bool, error) {
	a, err := q.LockAttempt(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock the attempt: %w", err)
	}
	if a.ResolvedAt != nil || (a.KeyID != nil && *a.KeyID != key) {
		return false, nil
	}
	excluded, err := Tracked(ctx, q, appID, id)
	if err != nil {
		return false, err
	}
	return !slices.Contains(excluded, key), nil
}

// RecordFound records o, the orphan attempt id left, as found and left in
// Entra (Found), with its attempt pointing at it.
func RecordFound(ctx context.Context, tx pgx.Tx, q *dbq.Queries, rec Recorder, id uuid.UUID, o Orphan, h Handling) error {
	if err := q.MarkAttemptOrphan(ctx, dbq.MarkAttemptOrphanParams{ID: id, KeyID: &o.Secret.KeyID}); err != nil {
		return fmt.Errorf("record the attempt's orphan: %w", err)
	}
	return Found(ctx, tx, q, rec, o, h)
}

// Ambiguous records, once, that several client secrets on o's app
// registration have attempt id's display name, so Lookout can't tell which
// it created and deletes or reports none: it's audited, for Organization
// admins to look into. o.Secret is the first of them; found are them all.
// q must be a transaction's, so that the attempt is marked only with its
// audit entry: marked without it, the next run finds it marked, and never
// records it.
func Ambiguous(ctx context.Context, q *dbq.Queries, id uuid.UUID, o Orphan, found []azure.ClientSecret) error {
	n, err := q.MarkAttemptAmbiguous(ctx, id)
	if err != nil || n == 0 {
		return err
	}
	e := o.entry(audit.OrphanAmbiguous)
	ids := make([]string, len(found))
	for i, f := range found {
		ids[i] = f.KeyID.String()
	}
	e.Details["keyIds"] = ids
	delete(e.Details, "keyId")
	return audit.Record(ctx, q, e)
}

// FoundBy is what found an orphaned client secret.
type FoundBy string

// Finders.
const (
	// FoundByRotation is a rotation of a Rotation binding whose addPassword
	// answer was lost.
	FoundByRotation FoundBy = "rotation"
	// FoundBySelfRotation is a self-rotation of a connection's client
	// secret whose addPassword answer was lost, or that was interrupted.
	FoundBySelfRotation FoundBy = "self_rotation"
	// FoundBySweep is a cleanup run's sweep.
	FoundBySweep FoundBy = "sweep"
)

// Orphan is an orphaned client secret Lookout found, on an app registration
// it mirrors, and who hears about it.
type Orphan struct {
	OrganizationID   uuid.UUID
	OrganizationName string
	// AppRegistrationID is Lookout's ID for the app registration; AppID its
	// application (client) ID; EntraTenantID its Entra tenant's tenant ID.
	AppRegistrationID   uuid.UUID
	AppID               uuid.UUID
	EntraTenantID       uuid.UUID
	AppRegistrationName string
	// TeamID and TeamName are the claiming Team's, if a Team claims it.
	TeamID   *uuid.UUID
	TeamName string
	// Connection is whether it's a connection's own app registration, whose
	// Recipients are every Organization admin.
	Connection bool
	// ExtraRecipients are its Rotation bindings' extra recipients.
	ExtraRecipients []string
	// Secret is the client secret, as Graph listed it. Never a value.
	Secret azure.ClientSecret
	// AppRegistrationURL is the app registration's page, or "".
	AppRegistrationURL string
	FoundBy            FoundBy
}

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

func (o Orphan) data() notify.OrphanData {
	d := notify.OrphanData{
		OrganizationName: o.OrganizationName, AppRegistrationName: o.AppRegistrationName, AppID: o.AppID.String(),
		TeamName: o.TeamName, KeyID: o.Secret.KeyID.String(), CreatedAt: o.Secret.Start, ExpiresAt: o.Secret.End,
		Connection: o.Connection, AppRegistrationURL: o.AppRegistrationURL,
	}
	if o.Secret.DisplayName != nil {
		d.DisplayName = *o.Secret.DisplayName
	}
	if o.Secret.Hint != nil {
		d.Hint = *o.Secret.Hint
	}
	return d
}

func (o Orphan) entry(action audit.Action) audit.Entry {
	d := map[string]any{
		"appRegistrationId": o.AppRegistrationID.String(), "appRegistration": o.AppRegistrationName,
		"keyId": o.Secret.KeyID.String(), "createdAt": o.Secret.Start, "expiresAt": o.Secret.End,
		"foundBy": string(o.FoundBy), "connection": o.Connection,
	}
	if o.Secret.DisplayName != nil {
		d["clientSecret"] = *o.Secret.DisplayName
	}
	if o.TeamName != "" {
		d["team"] = o.TeamName
	}
	return audit.Entry{
		Organization: &o.OrganizationID, Actor: audit.System(), Action: action,
		TargetType: audit.TargetAppRegistration, TargetID: o.AppRegistrationID.String(), Details: d,
		Related: audit.ForAppRegistration(o.AppRegistrationID, o.EntraTenantID, o.TeamID),
	}
}

// event is the notification event about o of kind k.
func (o Orphan) event(k notify.Kind) notify.Event {
	e := notify.Event{
		Kind: k, AppRegistrationID: &o.AppRegistrationID, KeyIDs: []uuid.UUID{o.Secret.KeyID}, Data: o.data(),
		DigestOnly: k == notify.KindOrphanDeleted,
	}
	switch {
	case e.DigestOnly:
	case o.Connection || o.TeamID == nil:
		// A connection's app registration is Organization admins' to look
		// after; so is one no Team claims any more.
		e.OrganizationAdmins = true
	default:
		e.TeamMembersOf, e.Addresses = o.TeamID, o.ExtraRecipients
	}
	return e
}

// Found records an orphaned client secret Lookout found and leaves in
// Entra, in tx, through q: under Report only, or under Delete when Entra
// won't delete it. It's then shown Orphaned, and the master list finds it.
// Under Report only, the first time it's found, it's audited, its
// Recipients are emailed, and the next digests list it; finding it again
// does nothing more. Under Delete nobody is emailed, and it's emailed about
// only once the Organization switches to Report only.
func Found(ctx context.Context, tx pgx.Tx, q *dbq.Queries, rec Recorder, o Orphan, h Handling) error {
	if err := q.RecordOrphan(ctx, dbq.RecordOrphanParams{
		AppRegistrationID: o.AppRegistrationID, OrganizationID: o.OrganizationID, KeyID: o.Secret.KeyID,
		DisplayName: o.Secret.DisplayName, EndAt: o.Secret.End,
	}); err != nil {
		return fmt.Errorf("record the orphaned client secret: %w", err)
	}
	if h != ReportOnly {
		return nil
	}
	n, err := q.MarkOrphanReported(ctx, dbq.MarkOrphanReportedParams{AppRegistrationID: o.AppRegistrationID, KeyID: o.Secret.KeyID})
	if err != nil {
		return fmt.Errorf("record that the orphaned client secret was reported: %w", err)
	}
	if n == 0 {
		return nil
	}
	if err := audit.Record(ctx, q, o.entry(audit.OrphanReported)); err != nil {
		return err
	}
	_, err = rec.Record(ctx, tx, o.OrganizationID, o.event(notify.KindOrphanReported))
	return err
}

// Deleted records an orphaned client secret Lookout deleted from Entra, in
// tx, through q: it's forgotten and dropped from the mirror, audited, and
// the next digests list it. Nobody is emailed now.
func Deleted(ctx context.Context, tx pgx.Tx, q *dbq.Queries, rec Recorder, o Orphan) error {
	if err := q.ForgetOrphan(ctx, dbq.ForgetOrphanParams{AppRegistrationID: o.AppRegistrationID, KeyID: o.Secret.KeyID}); err != nil {
		return fmt.Errorf("forget the deleted orphaned client secret: %w", err)
	}
	// Anything Lookout writes to Entra goes into the mirror at once.
	if err := q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{
		AppRegistrationID: o.AppRegistrationID, KeyID: o.Secret.KeyID,
	}); err != nil {
		return fmt.Errorf("drop the deleted orphaned client secret from the mirror: %w", err)
	}
	if err := audit.Record(ctx, q, o.entry(audit.OrphanDeleted)); err != nil {
		return err
	}
	_, err := rec.Record(ctx, tx, o.OrganizationID, o.event(notify.KindOrphanDeleted))
	return err
}

// Service reads and changes the Organization's Orphan handling, for the
// HTTP API.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: dbq.New(pool)}
}

// Handling returns the Organization's Orphan handling. Any Organization
// member can read it.
func (s *Service) Handling(ctx context.Context, m tenancy.Membership) (Handling, error) {
	h, err := s.q.GetOrphanHandling(ctx, m.OrgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", tenancy.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read the Organization's Orphan handling: %w", err)
	}
	return Handling(h), nil
}

// SetHandling changes the Organization's Orphan handling, failing with
// ErrInvalidHandling if h isn't one. Only Organization admins can. A change
// is audited; saving the same one again records nothing. It applies from
// the next orphaned client secret Lookout finds, and the next cleanup run's
// sweep.
func (s *Service) SetHandling(ctx context.Context, m tenancy.Membership, h Handling) (Handling, error) {
	if !m.IsAdmin() {
		return "", tenancy.ErrForbidden
	}
	if !h.Valid() {
		return "", ErrInvalidHandling
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		old, err := q.GetOrphanHandling(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("read the Organization's Orphan handling: %w", err)
		}
		if Handling(old) == h {
			return nil
		}
		if err := q.SetOrphanHandling(ctx, dbq.SetOrphanHandlingParams{OrganizationID: m.OrgID, OrphanHandling: string(h)}); err != nil {
			return fmt.Errorf("save the Organization's Orphan handling: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: m.Actor(), Action: audit.OrphanHandlingChanged,
			TargetType: audit.TargetOrganization, TargetID: m.OrgID.String(),
			Details: map[string]any{"from": old, "to": string(h)},
		})
	})
	if err != nil {
		return "", err
	}
	return h, nil
}
