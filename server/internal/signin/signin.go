// Package signin runs everything between the identity provider and a
// session: it records each sign-in attempt, applies the sign-in gate,
// bootstraps Platform operators from deployment config, creates or updates
// the Account and starts its session.
package signin

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// AttemptCookieName is the cookie that ties a browser to its sign-in attempt
// between GET /auth/login and GET /auth/callback.
const AttemptCookieName = "__Host-lookout_signin"

// AttemptLifetime is how long someone has to finish signing in at the
// identity provider.
const AttemptLifetime = 10 * time.Minute

// Reason says why sign-in failed. The web app's sign-in page explains each
// one; openapi.yaml lists them under GET /api/v1/auth/callback.
type Reason string

// Reasons sign-in fails.
const (
	ReasonTenantNotRegistered Reason = "tenant_not_registered"
	ReasonPersonalAccount     Reason = "personal_account"
	ReasonGuestAccount        Reason = "guest_account"
	ReasonExpired             Reason = "expired"
	// ReasonAttemptCookieMissing means the callback came without the
	// sign-in attempt cookie: usually sign-in started at an address other
	// than the public base URL, so the cookie is on another host.
	ReasonAttemptCookieMissing Reason = "attempt_cookie_missing"
	ReasonCancelled            Reason = "cancelled"
	ReasonUnavailable          Reason = "unavailable"
	ReasonFailed               Reason = "failed"
	// ReasonTooManyAttempts is the one reason GET /api/v1/auth/login
	// gives: the client IP started signing in too often.
	ReasonTooManyAttempts Reason = "too_many_attempts"
)

// Error is a failed sign-in.
type Error struct {
	Reason Reason
	Err    error
	// ReturnTo is the page the failed attempt would have returned to,
	// checked with ReturnTo, or "".
	ReturnTo string
}

func (e *Error) Error() string { return fmt.Sprintf("sign-in failed (%s): %v", e.Reason, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

func fail(reason Reason, format string, args ...any) *Error {
	return &Error{Reason: reason, Err: fmt.Errorf(format, args...)}
}

// TenantPolicy reports whether an Entra tenant's users may sign in: whether
// it's registered to an Organization with "users may sign in" turned on.
// It's the last rule of the sign-in gate (see Service.admit).
// *entra.Service implements it from the registered Entra tenants.
type TenantPolicy interface {
	AllowsSignIn(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// Service signs people in.
type Service struct {
	pool      *pgxpool.Pool
	q         *dbq.Queries
	idp       auth.IdentityProvider
	tenants   TenantPolicy
	sessions  *session.Store
	operators map[config.EntraIdentity]bool
	log       *slog.Logger
}

// Options configure a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Identity auth.IdentityProvider
	Tenants  TenantPolicy
	Sessions *session.Store
	// PlatformOperators come from deployment config, and are authoritative
	// for the config-derived part of the Platform operator role: they're
	// always admitted, get it when they sign in, and lose it at their next
	// sign-in, or when the API next starts, once they're no longer listed.
	// Grants made in the app are separate, and this never touches them.
	PlatformOperators []config.EntraIdentity
	Log               *slog.Logger
}

// New returns a Service.
func New(o Options) *Service {
	ops := make(map[config.EntraIdentity]bool, len(o.PlatformOperators))
	for _, op := range o.PlatformOperators {
		ops[op] = true
	}
	return &Service{
		pool:      o.Pool,
		q:         dbq.New(o.Pool),
		idp:       o.Identity,
		tenants:   o.Tenants,
		sessions:  o.Sessions,
		operators: ops,
		log:       o.Log,
	}
}

// RevokeDelistedOperators takes the config-derived Platform operator role
// away from every Account that holds it but isn't in
// LOOKOUT_PLATFORM_OPERATORS, ends their sessions and audits it, all in one
// transaction. Config only changes on restart, so `lookout api` runs this at
// start-up; sign-in then keeps the role in step. Grants made in the app are
// left alone, so an Account with one stays a Platform operator.
func (s *Service) RevokeDelistedOperators(ctx context.Context) error {
	listed := make([]string, 0, len(s.operators))
	for op := range s.operators {
		listed = append(listed, op.TenantID.String()+":"+op.ObjectID.String())
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("revoke delisted Platform operators: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	q := s.q.WithTx(tx)
	ids, err := q.RevokeDelistedPlatformOperators(ctx, listed)
	if err != nil {
		return fmt.Errorf("revoke delisted Platform operators: %w", err)
	}
	sessions := s.sessions.WithTx(tx)
	for _, id := range ids {
		ended, err := sessions.RevokeAccount(ctx, id)
		if err != nil {
			return fmt.Errorf("revoke delisted Platform operators: %w", err)
		}
		if err := auditConfigRevoked(ctx, q, id, "start-up"); err != nil {
			return fmt.Errorf("revoke delisted Platform operators: %w", err)
		}
		s.log.InfoContext(ctx, "revoked the Platform operator role of an Account no longer in "+config.EnvPlatformOperators,
			"account_id", id, "sessions_ended", ended)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("revoke delisted Platform operators: commit: %w", err)
	}
	s.log.InfoContext(ctx, "reconciled Platform operators with "+config.EnvPlatformOperators, "revoked", len(ids))
	return nil
}

// Attempt is a sign-in that Begin started.
type Attempt struct {
	// Token goes in the AttemptCookieName cookie.
	Token string
	// RedirectURL is where to send the browser to sign in.
	RedirectURL string
}

// Begin starts a sign-in attempt. It stores the attempt's state, nonce and
// PKCE verifier server-side, under the hash of a token for the browser's
// cookie, so none of them is ever exposed to the browser except as the
// identity provider needs.
//
// returnTo is the page of the web app to return to once signed in. It's
// stored with the attempt only if ReturnTo accepts it; otherwise sign-in
// lands in the Default Organization, as it does without one.
func (s *Service) Begin(ctx context.Context, returnTo string) (Attempt, error) {
	a := Attempt{Token: session.RandomToken()}
	state, nonce, verifier := session.RandomToken(), session.RandomToken(), oauth2.GenerateVerifier()

	url, err := s.idp.AuthCodeURL(ctx, auth.AuthRequest{
		State:         state,
		Nonce:         nonce,
		CodeChallenge: oauth2.S256ChallengeFromVerifier(verifier),
	})
	if err != nil {
		return Attempt{}, &Error{Reason: ReasonUnavailable, Err: err}
	}
	a.RedirectURL = url

	if _, err := s.q.DeleteExpiredSignInAttempts(ctx); err != nil {
		return Attempt{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("delete expired sign-in attempts: %w", err)}
	}
	if returnTo != "" && returnTo != "/" && ReturnTo(returnTo) == "" {
		// Its length only: the rest is whatever the request said.
		s.log.InfoContext(ctx, "ignored a return-to path that isn't a page of the web app: sign-in will land in the Default Organization", "return_to_length", len(returnTo))
	}
	err = s.q.CreateSignInAttempt(ctx, dbq.CreateSignInAttemptParams{
		TokenHash:       session.Hash(a.Token),
		State:           state,
		Nonce:           nonce,
		CodeVerifier:    verifier,
		ReturnTo:        optional(ReturnTo(returnTo)),
		LifetimeSeconds: int32(AttemptLifetime / time.Second),
	})
	if err != nil {
		return Attempt{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("record sign-in attempt: %w", err)}
	}
	return a, nil
}

// Abandon ends the sign-in attempt that attemptToken refers to, as when the
// identity provider returns an error instead of a code, and returns the
// page it would have returned to, checked with ReturnTo, or "".
func (s *Service) Abandon(ctx context.Context, attemptToken string) string {
	if attemptToken == "" {
		return ""
	}
	attempt, err := s.q.TakeSignInAttempt(ctx, session.Hash(attemptToken))
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.WarnContext(ctx, "end the abandoned sign-in attempt", "error", err)
		}
		return ""
	}
	return ReturnTo(deref(attempt.ReturnTo))
}

// Completed is a successful sign-in.
type Completed struct {
	Account dbq.Account
	Session session.New
	// ReturnTo is the page of the web app to return to, checked again with
	// ReturnTo, or "" to land in the Default Organization.
	ReturnTo string
}

// Complete finishes the sign-in attempt that attemptToken refers to, with
// the state and authorization code the identity provider redirected back
// with. Every failure is an *Error.
func (s *Service) Complete(ctx context.Context, attemptToken, state, code string) (Completed, error) {
	if attemptToken == "" {
		return Completed{}, fail(ReasonAttemptCookieMissing, "no sign-in attempt cookie: sign-in probably started at an address other than the public base URL, or the browser blocked the cookie")
	}
	attempt, err := s.q.TakeSignInAttempt(ctx, session.Hash(attemptToken))
	if errors.Is(err, pgx.ErrNoRows) {
		return Completed{}, fail(ReasonExpired, "the sign-in attempt doesn't exist, was used or has expired")
	}
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("read sign-in attempt: %w", err)}
	}
	done, err := s.finish(ctx, attempt, state, code)
	// A failure keeps the page to return to, so signing in again from the
	// sign-in page still returns there.
	var se *Error
	if errors.As(err, &se) {
		se.ReturnTo = ReturnTo(deref(attempt.ReturnTo))
	}
	return done, err
}

// finish is Complete once it has taken the sign-in attempt.
func (s *Service) finish(ctx context.Context, attempt dbq.TakeSignInAttemptRow, state, code string) (Completed, error) {
	// The state must come back to the browser that started the attempt.
	// Without this check an attacker could sign a victim in as the attacker.
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(attempt.State)) != 1 {
		return Completed{}, fail(ReasonExpired, "the state doesn't match the sign-in attempt")
	}
	if code == "" {
		return Completed{}, fail(ReasonFailed, "the identity provider returned no authorization code")
	}

	id, err := s.idp.Exchange(ctx, code, attempt.CodeVerifier, attempt.Nonce)
	switch {
	case errors.Is(err, auth.ErrGuestAccount):
		return Completed{}, &Error{Reason: ReasonGuestAccount, Err: err}
	case errors.Is(err, auth.ErrPersonalAccount):
		return Completed{}, &Error{Reason: ReasonPersonalAccount, Err: err}
	case errors.Is(err, auth.ErrUnavailable):
		return Completed{}, &Error{Reason: ReasonUnavailable, Err: err}
	case err != nil:
		return Completed{}, &Error{Reason: ReasonFailed, Err: err}
	}

	isOperator := s.operators[config.EntraIdentity{TenantID: id.TenantID, ObjectID: id.ObjectID}]
	if err := s.revokeDelistedOperator(ctx, id, isOperator); err != nil {
		return Completed{}, err
	}
	if err := s.admit(ctx, id, isOperator); err != nil {
		return Completed{}, err
	}

	acct, err := s.q.UpsertAccountOnSignIn(ctx, dbq.UpsertAccountOnSignInParams{
		EntraTenantID:            id.TenantID,
		EntraObjectID:            id.ObjectID,
		DisplayName:              id.DisplayName,
		Email:                    optional(id.Email),
		Username:                 optional(id.Username),
		Upn:                      optional(id.UPN),
		IsConfigPlatformOperator: isOperator,
	})
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("save Account: %w", err)}
	}
	sess, err := s.sessions.Create(ctx, acct.ID)
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: err}
	}
	return Completed{Account: acct, Session: sess, ReturnTo: ReturnTo(deref(attempt.ReturnTo))}, nil
}

// revokeDelistedOperator takes the config-derived Platform operator role
// away from an Account that holds it but is no longer in
// LOOKOUT_PLATFORM_OPERATORS, ends the Account's sessions, which were
// started with the role, and audits it. It runs before the sign-in gate, so
// it happens even if the gate then rejects the Account. A grant made in the
// app is separate, and stays.
func (s *Service) revokeDelistedOperator(ctx context.Context, id auth.Identity, isOperator bool) error {
	if isOperator {
		return nil
	}
	existing, err := s.q.GetAccountByEntraIdentity(ctx, dbq.GetAccountByEntraIdentityParams{
		EntraTenantID: id.TenantID,
		EntraObjectID: id.ObjectID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("read Account: %w", err)}
	case !existing.IsConfigPlatformOperator:
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("revoke the Platform operator role: begin transaction: %w", err)}
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	n, err := q.RevokePlatformOperator(ctx, existing.ID)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("revoke the Platform operator role: %w", err)}
	}
	ended, err := s.sessions.WithTx(tx).RevokeAccount(ctx, existing.ID)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: err}
	}
	if n > 0 {
		if err := auditConfigRevoked(ctx, q, existing.ID, "sign-in"); err != nil {
			return &Error{Reason: ReasonFailed, Err: err}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("revoke the Platform operator role: commit: %w", err)}
	}
	s.log.InfoContext(ctx, "revoked the Platform operator role of an Account no longer in "+config.EnvPlatformOperators,
		"account_id", existing.ID, "sessions_ended", ended)
	return nil
}

// auditConfigRevoked records the system taking away an Account's
// config-derived Platform operator role. noticedAt says when: at start-up
// or at sign-in.
func auditConfigRevoked(ctx context.Context, q *dbq.Queries, accountID uuid.UUID, noticedAt string) error {
	return audit.Record(ctx, q, audit.Entry{
		Actor:      audit.System(),
		Action:     audit.PlatformOperatorConfigRevoked,
		TargetType: audit.TargetAccount,
		TargetID:   accountID.String(),
		Details: map[string]any{
			"reason":    "no longer listed in " + config.EnvPlatformOperators,
			"noticedAt": noticedAt,
		},
	})
}

// admit is the sign-in gate. It admits, in order:
//
//  1. a Platform operator listed in deployment config;
//  2. an Account holding a Platform operator grant made in the app, or a
//     member of any Organization;
//  3. someone with a pending, unexpired Invitation addressed to their
//     verified UPN (auth.VerifiedUPN), ignoring case. Never their email
//     claim, which their tenant admin can set to anyone's address;
//  4. someone whose home Entra tenant TenantPolicy allows: one registered
//     to an Organization with "users may sign in" turned on.
func (s *Service) admit(ctx context.Context, id auth.Identity, isOperator bool) error {
	if isOperator {
		return nil
	}
	admitted, err := s.q.SignInGateAdmits(ctx, dbq.SignInGateAdmitsParams{
		EntraTenantID: id.TenantID,
		EntraObjectID: id.ObjectID,
		Upn:           optional(id.UPN),
	})
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("check memberships and Invitations: %w", err)}
	}
	if admitted {
		return nil
	}
	allowed, err := s.tenants.AllowsSignIn(ctx, id.TenantID)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("check the Entra tenant's sign-in setting: %w", err)}
	}
	if !allowed {
		return fail(ReasonTenantNotRegistered, "not a Platform operator or Organization member, no pending Invitation, and Entra tenant %s isn't registered to an Organization that lets its users sign in", id.TenantID)
	}
	return nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
