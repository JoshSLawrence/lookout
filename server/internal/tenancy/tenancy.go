// Package tenancy manages Organizations, the tenancy boundary (ADR-0007):
// Organization membership and roles, Teams and Team ownership, Membership
// requests, Invitations, the Default Organization and the Platform operator
// role.
//
// Every method that touches an Organization's data takes the Organization's
// ID, usually inside the Membership that the HTTP API's authorization layer
// resolved for the request, and passes it to every query. Every change is
// written to the audit log in the same transaction.
package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Role is an Organization member's role.
type Role string

// Roles.
const (
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
)

// Valid reports whether r is a role.
func (r Role) Valid() bool { return r == RoleMember || r == RoleAdmin }

// Errors. The HTTP API turns each into a status and a message saying what
// to do.
var (
	// ErrNotFound means the thing doesn't exist or the Account can't see it.
	ErrNotFound = errors.New("not found")
	// ErrForbidden means the Account can see the thing but lacks the role
	// to change it.
	ErrForbidden         = errors.New("forbidden")
	ErrInvalidName       = errors.New("invalid Organization name")
	ErrInvalidSlug       = errors.New("invalid Organization slug")
	ErrSlugTaken         = errors.New("slug already used by another Organization")
	ErrLastAdmin         = errors.New("last Organization admin")
	ErrInvalidEmail      = errors.New("invalid email address")
	ErrInvitationExists  = errors.New("invitation already exists")
	ErrAlreadyMember     = errors.New("already a member")
	ErrInvitationExpired = errors.New("invitation expired")
	// ErrInvitationAnswered means the Invitation was accepted, declined or
	// revoked, so it can't be resent or revoked.
	ErrInvitationAnswered = errors.New("invitation already answered or revoked")
	ErrAlreadyOperator    = errors.New("already a Platform operator")
	ErrOperatorFromConfig = errors.New("listed in deployment config as a Platform operator")
	ErrRevokeSelf         = errors.New("can't revoke your own Platform operator role")
	ErrAmbiguousAddress   = errors.New("more than one Account has that address")
)

// Membership is an Account's membership of an Organization. The HTTP API's
// authorization layer resolves one for every request under
// /api/v1/orgs/{orgSlug}.
type Membership struct {
	AccountID uuid.UUID
	OrgID     uuid.UUID
	Slug      string
	Name      string
	Role      Role
}

// IsAdmin reports whether the member is an Organization admin.
func (m Membership) IsAdmin() bool { return m.Role == RoleAdmin }

func (m Membership) actor() audit.Actor {
	return audit.Account(m.AccountID, audit.RoleOrganizationAdmin)
}

// Service manages Organizations.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	mailer   InvitationMailer
	releaser TeamReleaser
	// requestMailer emails people about Membership requests.
	requestMailer MembershipRequestMailer
	log           *slog.Logger
}

// New returns a Service. mailer emails Invitations; nil means
// NoInvitationMail.
func New(pool *pgxpool.Pool, mailer InvitationMailer, log *slog.Logger, opts ...Option) *Service {
	if mailer == nil {
		mailer = NoInvitationMail{Log: log}
	}
	s := &Service{pool: pool, q: dbq.New(pool), mailer: mailer, requestMailer: NoMembershipRequestMail{Log: log}, log: log}
	for _, o := range opts {
		o(s)
	}
	return s
}

// inTx runs fn in a transaction, committing if it returns nil.
func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return s.inTxWith(ctx, func(_ pgx.Tx, q *dbq.Queries) error { return fn(q) })
}

// inTxWith is inTx for changes that also hand the transaction itself to
// something else, such as the InvitationMailer.
func (s *Service) inTxWith(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Membership returns the Account's membership of the Organization with
// slug, or ErrNotFound if there's no such Organization or the Account isn't
// a member. The two look the same, so an Organization's existence never
// leaks to non-members.
func (s *Service) Membership(ctx context.Context, accountID uuid.UUID, slug string) (Membership, error) {
	row, err := s.q.GetMembershipBySlug(ctx, dbq.GetMembershipBySlugParams{Slug: slug, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Membership{}, ErrNotFound
	}
	if err != nil {
		return Membership{}, fmt.Errorf("read membership: %w", err)
	}
	return Membership{AccountID: accountID, OrgID: row.ID, Slug: row.Slug, Name: row.Name, Role: Role(row.Role)}, nil
}

// Memberships returns the Account's Organizations, oldest membership first.
func (s *Service) Memberships(ctx context.Context, accountID uuid.UUID) ([]Membership, error) {
	rows, err := s.q.ListAccountMemberships(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("list the Account's Organizations: %w", err)
	}
	ms := make([]Membership, len(rows))
	for i, r := range rows {
		ms[i] = Membership{AccountID: accountID, OrgID: r.ID, Slug: r.Slug, Name: r.Name, Role: Role(r.Role)}
	}
	return ms, nil
}

// DefaultSlug returns the slug of the Account's Default Organization: the
// one it chose, if it's still a member, or else its first Organization. It
// returns "" if the Account has no Organizations.
func DefaultSlug(acct dbq.Account, memberships []Membership) string {
	if len(memberships) == 0 {
		return ""
	}
	if acct.DefaultOrganizationID != nil {
		for _, m := range memberships {
			if m.OrgID == *acct.DefaultOrganizationID {
				return m.Slug
			}
		}
	}
	return memberships[0].Slug
}

// SetDefault makes the Organization with slug the Account's Default
// Organization. It must be one of the Account's Organizations.
func (s *Service) SetDefault(ctx context.Context, accountID uuid.UUID, slug string) error {
	m, err := s.Membership(ctx, accountID, slug)
	if err != nil {
		return err
	}
	if err := s.q.SetDefaultOrganization(ctx, dbq.SetDefaultOrganizationParams{ID: accountID, OrganizationID: m.OrgID}); err != nil {
		return fmt.Errorf("set the Default Organization: %w", err)
	}
	return nil
}

// Limits on what people type.
const (
	MaxNameLength  = 100
	MaxSlugLength  = 40
	MaxEmailLength = 254
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidSlug reports whether slug can name an Organization in URLs.
func ValidSlug(slug string) bool {
	return len(slug) <= MaxSlugLength && slugPattern.MatchString(slug)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameLength {
		return "", ErrInvalidName
	}
	return name, nil
}

// cleanEmail trims an address and checks that it's a bare email address.
func cleanEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" || len(email) > MaxEmailLength || strings.ContainsAny(email, " \t\r\n") {
		return "", ErrInvalidEmail
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || addr.Name != "" {
		return "", ErrInvalidEmail
	}
	return email, nil
}

// upn is the Account's verified UPN, the only address Invitations are
// matched against, or "" if it has none. The email claim never counts: a
// tenant admin can set it to anyone's address.
func upn(acct dbq.Account) string {
	if acct.Upn == nil {
		return ""
	}
	return strings.TrimSpace(*acct.Upn)
}

// isUniqueViolation reports whether err is Postgres refusing a duplicate in
// constraint.
func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}
