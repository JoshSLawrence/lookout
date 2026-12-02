// Package notes stores Notes: one shared piece of Markdown per app
// registration, per client secret and per Rotation binding, which Lookout
// never writes back to Entra. Any Organization member can read them;
// Organization admins, and the Team members of the Team that claims the
// app registration, can edit them, as decided in one place, authorizeEdit.
//
// Edits use optimistic concurrency: each names the version it started
// from, and fails with ErrConflict if someone saved another meanwhile.
// Every edit is audited with the lengths of the old and new text, never
// the text itself, nor a hash that could confirm a guess at it.
package notes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// MaxLength is the longest a Note may be, in characters.
const MaxLength = 10000

// Errors. tenancy.ErrNotFound and tenancy.ErrForbidden mean what they mean
// there.
var (
	// ErrConflict means someone saved the Note since the editor read it.
	ErrConflict = errors.New("the Note changed since it was read")
	// ErrInvalid means the text is too long, or isn't valid text.
	ErrInvalid = errors.New("invalid Note")
)

// Target is what a Note is on: an app registration, or one of its client
// secrets or Rotation bindings.
type Target struct {
	AppRegistrationID uuid.UUID
	// ClientSecretID and BindingID are both nil for the app registration's
	// own Note. At most one is set.
	ClientSecretID *uuid.UUID
	BindingID      *uuid.UUID
}

// Note is a Note as people see it. Version is 0, and Body empty, for one
// nobody has written yet.
type Note struct {
	ClientSecretID *uuid.UUID
	BindingID      *uuid.UUID
	Body           string
	Version        int
	// UpdatedAt, UpdatedBy and UpdatedByName are nil until someone writes
	// it; UpdatedBy and UpdatedByName also once that Account is deleted.
	UpdatedAt     *time.Time
	UpdatedBy     *uuid.UUID
	UpdatedByName *string
}

// Service reads and edits Notes.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	log  *slog.Logger
}

// New returns a Service.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, q: dbq.New(pool), log: log}
}

// authorizeEdit decides whether the member may edit the Notes on an app
// registration and its client secrets, and returns the audit actor they
// edit as. It's the one place that decides; q may be a transaction, and
// the member's role is read again there, so a role taken away meanwhile
// counts.
//
// Organization admins may edit every Note; Team members and Team owners
// those on the app registrations their Team claims, and on their client
// secrets. The Team's claim and the Account's Team membership are locked
// for share, so neither a release nor removal from the Team can land
// while the edit is saved on the strength of them.
func authorizeEdit(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID uuid.UUID) (audit.Actor, error) {
	role, err := q.GetActorRoleForShare(ctx, dbq.GetActorRoleForShareParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return audit.Actor{}, tenancy.ErrForbidden
	}
	if err != nil {
		return audit.Actor{}, fmt.Errorf("read your role: %w", err)
	}
	if tenancy.Role(role) == tenancy.RoleAdmin {
		return audit.Account(m.AccountID, audit.RoleOrganizationAdmin), nil
	}
	teamRole, err := q.GetClaimingTeamRole(ctx, dbq.GetClaimingTeamRoleParams{
		OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID, AccountID: m.AccountID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return audit.Actor{}, tenancy.ErrForbidden
	}
	if err != nil {
		return audit.Actor{}, fmt.Errorf("read your role in the Team that claims the app registration: %w", err)
	}
	if tenancy.TeamRole(teamRole) == tenancy.TeamRoleOwner {
		return audit.Account(m.AccountID, audit.RoleTeamOwner), nil
	}
	return audit.Account(m.AccountID, audit.RoleTeamMember), nil
}

// CanEdit reports whether the member may edit the Notes on the app
// registration and its client secrets, so the UI can offer to.
func (s *Service) CanEdit(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) (bool, error) {
	_, err := authorizeEdit(ctx, s.q, m, appRegistrationID)
	if errors.Is(err, tenancy.ErrForbidden) {
		return false, nil
	}
	return err == nil, err
}

// List returns the Notes on one of the Organization's app registrations
// and its client secrets that someone has written: the app registration's
// own first, if it has one. Any Organization member may read them.
func (s *Service) List(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) ([]Note, error) {
	rows, err := s.q.ListNotesOf(ctx, dbq.ListNotesOfParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID})
	if err != nil {
		return nil, fmt.Errorf("list Notes: %w", err)
	}
	out := make([]Note, len(rows))
	for i, r := range rows {
		out[i] = Note{
			ClientSecretID: r.ClientSecretID, BindingID: r.BindingID, Body: r.Body, Version: int(r.Version),
			UpdatedAt: &r.UpdatedAt, UpdatedBy: r.UpdatedBy, UpdatedByName: r.UpdatedByName,
		}
	}
	return out, nil
}

func validate(body string) error {
	switch {
	case !utf8.ValidString(body), strings.ContainsRune(body, 0):
		return fmt.Errorf("%w: it isn't valid UTF-8 text", ErrInvalid)
	case utf8.RuneCountInString(body) > MaxLength:
		return fmt.Errorf("%w: it's longer than %d characters", ErrInvalid, MaxLength)
	}
	return nil
}

// fingerprint is how the audit log records a Note's text: only its
// length, so an edit can be traced without revealing what it said.
func fingerprint(body string) map[string]any {
	return map[string]any{"length": utf8.RuneCountInString(body)}
}

// Save replaces the Note on t with body. version is the version the editor
// started from: 0 for a Note nobody has written yet. It fails with
// ErrConflict if that's no longer the current version, and with
// tenancy.ErrNotFound if the Organization has no such app registration or
// client secret. Saving the text the Note already has changes nothing.
func (s *Service) Save(ctx context.Context, m tenancy.Membership, t Target, body string, version int) (Note, error) {
	if err := validate(body); err != nil {
		return Note{}, err
	}
	if version < 0 {
		return Note{}, ErrConflict
	}
	if t.ClientSecretID != nil && t.BindingID != nil {
		return Note{}, errors.New("a Note is on a client secret or a Rotation binding, not both")
	}
	var saved dbq.Note
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		actor, err := authorizeEdit(ctx, q, m, t.AppRegistrationID)
		if err != nil {
			return err
		}
		target, err := q.GetNoteTarget(ctx, dbq.GetNoteTargetParams{
			OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, ClientSecretID: t.ClientSecretID, BindingID: t.BindingID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read what the Note is on: %w", err)
		}

		old, err := q.GetNoteForUpdate(ctx, dbq.GetNoteForUpdateParams{
			OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, ClientSecretID: t.ClientSecretID, BindingID: t.BindingID,
		})
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the Note: %w", err)
		}
		switch {
		case exists && int(old.Version) != version, !exists && version != 0:
			return ErrConflict
		case exists && old.Body == body, !exists && body == "":
			saved = old
			return nil
		}

		if exists {
			saved, err = q.UpdateNote(ctx, dbq.UpdateNoteParams{Body: body, UpdatedBy: &m.AccountID, ID: old.ID, Version: old.Version})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConflict
			}
		} else {
			saved, err = q.InsertNote(ctx, dbq.InsertNoteParams{
				OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, ClientSecretID: t.ClientSecretID, BindingID: t.BindingID,
				Body: body, UpdatedBy: &m.AccountID,
			})
			if isUniqueViolation(err) {
				// Someone wrote the first version meanwhile.
				return ErrConflict
			}
		}
		if err != nil {
			return fmt.Errorf("save the Note: %w", err)
		}

		entry := audit.Entry{
			Organization: &m.OrgID,
			Actor:        actor,
			Action:       audit.NoteEdited,
			TargetType:   audit.TargetAppRegistration,
			TargetID:     t.AppRegistrationID.String(),
			Related:      audit.ForAppRegistration(t.AppRegistrationID, target.EntraTenantID, target.TeamID),
			Details: map[string]any{
				"appRegistrationId": t.AppRegistrationID.String(),
				"appRegistration":   target.AppRegistrationName,
				"version":           saved.Version,
				"from":              fingerprint(old.Body),
				"to":                fingerprint(body),
			},
		}
		if t.ClientSecretID != nil {
			entry.TargetType, entry.TargetID = audit.TargetClientSecret, t.ClientSecretID.String()
			entry.Details["clientSecretId"] = t.ClientSecretID.String()
			if target.ClientSecretKeyID != nil {
				entry.Details["clientSecretKeyId"] = target.ClientSecretKeyID.String()
			}
			if target.ClientSecretName != nil {
				entry.Details["clientSecret"] = *target.ClientSecretName
			}
		}
		if t.BindingID != nil {
			entry.TargetType, entry.TargetID = audit.TargetRotationBinding, t.BindingID.String()
			entry.Details["bindingId"] = t.BindingID.String()
			if target.BindingVaultUri != nil && target.BindingKeyVaultSecretName != nil {
				entry.Details["vaultUri"], entry.Details["keyVaultSecretName"] = *target.BindingVaultUri, *target.BindingKeyVaultSecretName
			}
			// Its Registered vault names it first, for its Team and
			// Organization admins (audit.TeamDetails); null on an
			// unregistered vault.
			entry.Details["registeredVaultId"], entry.Details["registeredVault"] = nil, nil
			if v := target.BindingRegisteredVaultID; v != nil && target.BindingRegisteredVaultName != nil {
				entry.Details["registeredVaultId"], entry.Details["registeredVault"] = v.String(), *target.BindingRegisteredVaultName
			}
		}
		return audit.Record(ctx, q, entry)
	})
	if err != nil {
		return Note{}, err
	}
	if saved.Version == 0 {
		// Nothing to save: nobody has written the Note, and this didn't.
		return Note{ClientSecretID: t.ClientSecretID, BindingID: t.BindingID}, nil
	}
	note := Note{
		ClientSecretID: saved.ClientSecretID, BindingID: saved.BindingID, Body: saved.Body, Version: int(saved.Version),
		UpdatedAt: &saved.UpdatedAt, UpdatedBy: saved.UpdatedBy,
	}
	if saved.UpdatedBy != nil {
		name, err := s.q.GetEditorName(ctx, *saved.UpdatedBy)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Note{}, fmt.Errorf("read the editor's name: %w", err)
		}
		if err == nil {
			note.UpdatedByName = &name
		}
	}
	return note, nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
