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
	ReasonExpired             Reason = "expired"
	ReasonCancelled           Reason = "cancelled"
	ReasonUnavailable         Reason = "unavailable"
	ReasonFailed              Reason = "failed"
)

// Error is a failed sign-in.
type Error struct {
	Reason Reason
	Err    error
}

func (e *Error) Error() string { return fmt.Sprintf("sign-in failed (%s): %v", e.Reason, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

func fail(reason Reason, format string, args ...any) *Error {
	return &Error{Reason: reason, Err: fmt.Errorf(format, args...)}
}

// TenantPolicy reports whether an Entra tenant's users may sign in. Lookout
// admits a sign-in only from a Platform operator, or from someone whose home
// Entra tenant is registered to an Organization with "users may sign in"
// turned on.
type TenantPolicy interface {
	AllowsSignIn(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// NoRegisteredTenants is the TenantPolicy until Organizations and Entra
// tenants exist: no Entra tenant is registered, so only Platform operators
// can sign in.
type NoRegisteredTenants struct{}

// AllowsSignIn implements TenantPolicy.
func (NoRegisteredTenants) AllowsSignIn(context.Context, uuid.UUID) (bool, error) { return false, nil }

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
	// for the Platform operator role: they're admitted whatever TenantPolicy
	// says, get the role when they sign in, and lose it at their next sign-in
	// once they're no longer listed.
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

// RevokeDelistedOperators takes the Platform operator role away from every
// Account that holds it but isn't in LOOKOUT_PLATFORM_OPERATORS, and ends
// their sessions, all in one transaction. Config only changes on restart, so
// `lookout api` runs this at start-up; sign-in then keeps the role in step.
// (#7 adds in-app grants, as a separate stored grant this mustn't touch.)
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

	ids, err := s.q.WithTx(tx).RevokeDelistedPlatformOperators(ctx, listed)
	if err != nil {
		return fmt.Errorf("revoke delisted Platform operators: %w", err)
	}
	sessions := s.sessions.WithTx(tx)
	for _, id := range ids {
		ended, err := sessions.RevokeAccount(ctx, id)
		if err != nil {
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
func (s *Service) Begin(ctx context.Context) (Attempt, error) {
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
	err = s.q.CreateSignInAttempt(ctx, dbq.CreateSignInAttemptParams{
		TokenHash:       session.Hash(a.Token),
		State:           state,
		Nonce:           nonce,
		CodeVerifier:    verifier,
		LifetimeSeconds: int32(AttemptLifetime / time.Second),
	})
	if err != nil {
		return Attempt{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("record sign-in attempt: %w", err)}
	}
	return a, nil
}

// Completed is a successful sign-in.
type Completed struct {
	Account dbq.Account
	Session session.New
}

// Complete finishes the sign-in attempt that attemptToken refers to, with
// the state and authorization code the identity provider redirected back
// with. Every failure is an *Error.
func (s *Service) Complete(ctx context.Context, attemptToken, state, code string) (Completed, error) {
	if attemptToken == "" {
		return Completed{}, fail(ReasonExpired, "no sign-in attempt cookie")
	}
	attempt, err := s.q.TakeSignInAttempt(ctx, session.Hash(attemptToken))
	if errors.Is(err, pgx.ErrNoRows) {
		return Completed{}, fail(ReasonExpired, "the sign-in attempt doesn't exist, was used or has expired")
	}
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("read sign-in attempt: %w", err)}
	}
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
		EntraTenantID:      id.TenantID,
		EntraObjectID:      id.ObjectID,
		DisplayName:        id.DisplayName,
		Email:              optional(id.Email),
		Username:           optional(id.Username),
		IsPlatformOperator: isOperator,
	})
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: fmt.Errorf("save Account: %w", err)}
	}
	sess, err := s.sessions.Create(ctx, acct.ID)
	if err != nil {
		return Completed{}, &Error{Reason: ReasonFailed, Err: err}
	}
	return Completed{Account: acct, Session: sess}, nil
}

// revokeDelistedOperator takes the Platform operator role away from an
// Account that holds it but is no longer in LOOKOUT_PLATFORM_OPERATORS, and
// ends the Account's sessions, which were started with the role. It runs
// before the sign-in gate, so it happens even if the gate then rejects the
// Account.
//
// Today the role comes from config alone. #7 adds granting and revoking it
// in the app, as a separate stored grant that this mustn't touch.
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
	case !existing.IsPlatformOperator:
		return nil
	}
	if _, err := s.q.RevokePlatformOperator(ctx, existing.ID); err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("revoke the Platform operator role: %w", err)}
	}
	ended, err := s.sessions.RevokeAccount(ctx, existing.ID)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: err}
	}
	s.log.InfoContext(ctx, "revoked the Platform operator role of an Account no longer in "+config.EnvPlatformOperators,
		"account_id", existing.ID, "sessions_ended", ended)
	return nil
}

// admit is the sign-in gate. A Platform operator always gets in; anyone
// else needs a home Entra tenant that TenantPolicy allows.
func (s *Service) admit(ctx context.Context, id auth.Identity, isOperator bool) error {
	if isOperator {
		return nil
	}
	allowed, err := s.tenants.AllowsSignIn(ctx, id.TenantID)
	if err != nil {
		return &Error{Reason: ReasonFailed, Err: fmt.Errorf("check the Entra tenant's sign-in setting: %w", err)}
	}
	if !allowed {
		return fail(ReasonTenantNotRegistered, "Entra tenant %s isn't registered to an Organization that lets its users sign in", id.TenantID)
	}
	return nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
