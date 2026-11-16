// Package session keeps signed-in sessions in Postgres behind an HttpOnly,
// Secure, SameSite=Lax cookie, and gives each session a CSRF token that
// state-changing requests must send in the X-Lookout-CSRF header.
//
// The session cookie holds a random token. Postgres stores only its SHA-256,
// so deleting the row revokes the session everywhere at once. The CSRF token
// reaches the web app only in the body of GET /api/v1/me, which a cross-site
// page can't read; no cookie is ever readable by scripts.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Cookie and header names. The __Host- prefix makes browsers refuse the
// cookie unless it's Secure, has Path=/ and no Domain, so a sibling
// subdomain can't plant or overwrite it.
const (
	CookieName = "__Host-lookout_session"
	CSRFHeader = "X-Lookout-CSRF"
)

const (
	// Lifetime is how long a session lasts, however active it is.
	Lifetime = 12 * time.Hour
	// IdleTimeout ends a session that hasn't been used for this long.
	IdleTimeout = 2 * time.Hour
)

// ErrNotFound means the session doesn't exist, has expired or was revoked.
var ErrNotFound = errors.New("no active session")

// Session is an active session and the Account it signs in.
type Session struct {
	Account dbq.Account
	// IsPlatformOperator says whether the Account holds the Platform
	// operator role, from deployment config or a grant made in the app. It's
	// read afresh for every request.
	IsPlatformOperator bool
	CSRFToken          string
	tokenHash          []byte
}

// Store reads and writes sessions.
type Store struct {
	q *dbq.Queries
}

// NewStore returns a Store backed by pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{q: dbq.New(pool)}
}

// New is a session that Create just started. Send its token to the browser
// with SetCookie.
type New struct {
	Token     string
	CSRFToken string
}

// Create starts a session for accountID.
func (s *Store) Create(ctx context.Context, accountID uuid.UUID) (New, error) {
	n := New{Token: RandomToken(), CSRFToken: RandomToken()}
	if err := s.q.DeleteExpiredSessions(ctx); err != nil {
		return New{}, fmt.Errorf("delete expired sessions: %w", err)
	}
	err := s.q.CreateSession(ctx, dbq.CreateSessionParams{
		TokenHash:       Hash(n.Token),
		AccountID:       accountID,
		CsrfToken:       n.CSRFToken,
		LifetimeSeconds: int32(Lifetime / time.Second),
	})
	if err != nil {
		return New{}, fmt.Errorf("create session: %w", err)
	}
	return n, nil
}

// Lookup returns the active session for token and records that it was used.
func (s *Store) Lookup(ctx context.Context, token string) (Session, error) {
	h := Hash(token)
	row, err := s.q.GetActiveSession(ctx, dbq.GetActiveSessionParams{
		TokenHash:          h,
		IdleTimeoutSeconds: int32(IdleTimeout / time.Second),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("look up session: %w", err)
	}
	if err := s.q.TouchSession(ctx, h); err != nil {
		return Session{}, fmt.Errorf("record session use: %w", err)
	}
	return Session{Account: row.Account, IsPlatformOperator: row.IsPlatformOperator, CSRFToken: row.CsrfToken, tokenHash: h}, nil
}

// Delete ends sess.
func (s *Store) Delete(ctx context.Context, sess Session) error {
	if err := s.q.DeleteSession(ctx, sess.tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// WithTx returns a Store that works inside tx.
func (s *Store) WithTx(tx pgx.Tx) *Store {
	return &Store{q: s.q.WithTx(tx)}
}

// RevokeAccount ends every session of an Account, wherever it's signed in,
// and returns how many it ended.
func (s *Store) RevokeAccount(ctx context.Context, accountID uuid.UUID) (int64, error) {
	n, err := s.q.DeleteAccountSessions(ctx, accountID)
	if err != nil {
		return 0, fmt.Errorf("revoke sessions: %w", err)
	}
	return n, nil
}

// RandomToken returns 256 random bits, base64url-encoded.
func RandomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error.
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash is how tokens are stored: their SHA-256.
func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// SetCookie sends a new session to the browser.
func SetCookie(w http.ResponseWriter, n New) {
	http.SetCookie(w, Cookie(CookieName, n.Token, Lifetime))
}

// ClearCookie removes the session cookie from the browser.
func ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, Cookie(CookieName, "", -1))
}

// Cookie returns an HttpOnly, Secure, SameSite=Lax cookie on Path=/ that
// expires after maxAge, or is deleted if maxAge is negative. SameSite=Lax
// still sends it on the top-level redirect back from Entra.
func Cookie(name, value string, maxAge time.Duration) *http.Cookie {
	c := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge / time.Second),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if maxAge < 0 {
		c.MaxAge = -1
	}
	return c
}

type contextKey struct{}

// WithSession returns ctx carrying sess.
func WithSession(ctx context.Context, sess Session) context.Context {
	return context.WithValue(ctx, contextKey{}, sess)
}

// FromContext returns the session that ctx carries, if any.
func FromContext(ctx context.Context) (Session, bool) {
	sess, ok := ctx.Value(contextKey{}).(Session)
	return sess, ok
}
