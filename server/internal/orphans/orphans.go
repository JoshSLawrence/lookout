// Package orphans handles orphaned client secrets: those Lookout created
// on an app registration, through Graph's addPassword, but never received
// the value of, so no Key Vault secret or Lookout store holds one. That
// happens when Graph's answer to addPassword is lost, or a rotation is
// interrupted before it records what it created. Nobody holds such a
// client secret, so it's a working credential with no use.
//
// Each Organization's Orphan handling decides what Lookout does with one it
// finds, wherever it finds it: a rotation of a Rotation binding that
// recovers from a lost answer (package bindings), a self-rotation that does
// (package selfrotation), or the sweep each cleanup run makes of the app
// registrations with a Rotation binding and the connections' own app
// registrations (bindings.Rotator.SweepOrphans).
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
// client secrets the sweep counts as orphaned (Orphaned), and how one found
// or deleted is recorded (Found, Deleted).
package orphans

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

// MinAge is how old a client secret must be before the sweep counts it as
// orphaned. A rotation in progress records what it creates within minutes,
// so one this old that Lookout doesn't track never will be.
const MinAge = time.Hour

// startSkew is how long before a Rotation binding was created a client
// secret may start and still be one of its rotations': clocks differ.
const startSkew = 5 * time.Minute

// namePattern is the display name Lookout gives every client secret it
// creates: "Lookout: <Key Vault secret name> <date>" for a Rotation
// binding's, and "Lookout: self-rotation <date>" for a connection's.
var namePattern = regexp.MustCompile(`^Lookout: [0-9A-Za-z-]{1,127} [0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// LookoutName reports whether a display name follows Lookout's naming
// pattern. A client secret someone made by hand with such a name counts as
// Lookout's: the pattern is Lookout's.
func LookoutName(name *string) bool { return name != nil && namePattern.MatchString(*name) }

// Orphaned reports whether the sweep counts s, one of an app registration's
// client secrets as Graph lists it now, as orphaned: its display name
// follows Lookout's naming pattern, Lookout doesn't track it (tracked), and
// it started more than MinAge before now. boundSince is when the app
// registration's first Rotation binding was created, or the zero time or
// epoch if it has none: a client secret that started before then isn't one
// of their rotations', such as one that a binding released long ago wrote
// to its Key Vault secret, which may still be in use.
func Orphaned(s azure.ClientSecret, tracked []uuid.UUID, boundSince, now time.Time) bool {
	switch {
	case !LookoutName(s.DisplayName), slices.Contains(tracked, s.KeyID), s.Start == nil:
		return false
	case s.Start.After(now.Add(-MinAge)):
		return false
	case s.Start.Before(boundSince.Add(-startSkew)):
		return false
	}
	return true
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
