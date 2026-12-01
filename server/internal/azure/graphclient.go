package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// The Microsoft Graph application, whose service principal holds the app
// roles (application permissions) granted to an Entra connection.
const microsoftGraphAppID = "00000003-0000-0000-c000-000000000000"

// applicationSelect are the app registration properties Lookout mirrors.
const applicationSelect = "id,appId,displayName,createdDateTime,passwordCredentials,keyCredentials"

// deltaStart is the first request of a delta query of app registrations from
// the start: what ApplicationsDelta sends without a delta link, and what
// ProbeDelta sends, so a probe Graph answers means a sync's is answered too.
const deltaStart = "/applications/delta?$select=" + applicationSelect

// GraphOptions configure a GraphClient. The zero value talks to the global
// Microsoft cloud.
type GraphOptions struct {
	// AuthorityURL is the Entra authority. Default
	// https://login.microsoftonline.com.
	AuthorityURL string
	// GraphURL is the Microsoft Graph endpoint, with its version. Default
	// https://graph.microsoft.com/v1.0.
	GraphURL string
	// HTTPClient makes every request. Default: one with a 60-second
	// timeout.
	HTTPClient *http.Client
	// Metrics, if set, counts throttling, and tokens got with a connection's
	// previous client secret, which Log, if set, records too.
	Metrics *Metrics
	Log     *slog.Logger
	// MaxRetries is how often a throttled or unavailable request is
	// retried. Default 5.
	MaxRetries int
	// MaxRetryWait caps how long one retry waits, whatever Retry-After
	// says. Default 2 minutes.
	MaxRetryWait time.Duration
	// Now is the clock that tells how old a token is. Default time.Now;
	// tests replace it.
	Now func() time.Time
	// sleep waits between retries; tests replace it.
	sleep func(ctx context.Context, d time.Duration) error
}

// GraphClient is the real Graph: Microsoft Graph's REST API, with an
// OAuth 2.0 client credentials token for each Entra connection.
type GraphClient struct {
	opts  GraphOptions
	graph *url.URL

	mu      sync.Mutex
	tenants map[[32]byte]*graphConnection
}

var _ Graph = (*GraphClient)(nil)

// NewGraphClient returns a GraphClient.
func NewGraphClient(opts GraphOptions) *GraphClient {
	if opts.AuthorityURL == "" {
		opts.AuthorityURL = "https://login.microsoftonline.com"
	}
	if opts.GraphURL == "" {
		opts.GraphURL = "https://graph.microsoft.com/v1.0"
	}
	opts.AuthorityURL = strings.TrimSuffix(opts.AuthorityURL, "/")
	opts.GraphURL = strings.TrimSuffix(opts.GraphURL, "/")
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: time.Minute}
	}
	// Graph never redirects these calls, and Go sends the token on to another
	// port, scheme or subdomain of the host that does.
	opts.HTTPClient = RefuseRedirects(opts.HTTPClient)
	if opts.MaxRetries == 0 {
		opts.MaxRetries = 5
	}
	if opts.MaxRetryWait == 0 {
		opts.MaxRetryWait = 2 * time.Minute
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.sleep == nil {
		opts.sleep = sleepContext
	}
	graph, err := url.Parse(opts.GraphURL)
	if err != nil {
		panic(fmt.Sprintf("azure: invalid GraphURL %q: %v", opts.GraphURL, err))
	}
	return &GraphClient{opts: opts, graph: graph, tenants: map[[32]byte]*graphConnection{}}
}

// Tenant implements Graph. What it learns is cached per connection, so each
// keeps its token (tokenCache) until it expires, Graph refuses it or CheckToken
// replaces it. The client secret is in the client it returns, never the cache.
func (g *GraphClient) Tenant(c Credentials) TenantGraph {
	key := c.cacheKey("")
	g.mu.Lock()
	defer g.mu.Unlock()
	if conn, ok := g.tenants[key]; ok {
		return &graphTenant{g: g, creds: c, graphConnection: conn}
	}
	conn := &graphConnection{tokens: &tokenCache{now: g.opts.Now, margin: graphTokenMargin}}
	// Replaced connections leave stale entries behind; start afresh now and
	// then rather than let them pile up.
	if len(g.tenants) >= maxCachedConnections {
		clear(g.tenants)
	}
	g.tenants[key] = conn
	return &graphTenant{g: g, creds: c, graphConnection: conn}
}

// graphTokenMargin is how long before it expires a Graph token is renewed.
const graphTokenMargin = 10 * time.Second

// maxCachedConnections bounds GraphClient's cache of connections, and
// KeyVaultClient's of their tokens.
const maxCachedConnections = 1000

// graphConnection is what GraphClient caches of a connection.
type graphConnection struct {
	tokens *tokenCache

	mu      sync.Mutex
	graphSP *graphServicePrincipal
}

type graphTenant struct {
	g     *GraphClient
	creds Credentials
	*graphConnection
}

// token is the connection's token request for Microsoft Graph.
func (t *graphTenant) token() TokenRequest {
	r := t.creds.tokenRequest()
	r.Authority, r.Scope = t.g.opts.AuthorityURL, t.g.graph.Scheme+"://"+t.g.graph.Host+"/.default"
	r.Client, r.Now, r.Metrics, r.Log = t.g.opts.HTTPClient, t.g.opts.Now, t.g.opts.Metrics, t.g.opts.Log
	return r
}

// CheckToken implements TenantGraph. It always asks Entra for a new token,
// within ctx: it never uses the cached one, nor one another call is already
// asking for. The token it gets replaces the cached one, so the calls after it
// have the permissions granted now, and what Test connection then reports is
// what they can do. A failure leaves the cached one as it is. It asks with the
// connection's client secret only, never the previous one.
func (t *graphTenant) CheckToken(ctx context.Context) error {
	_, err := t.tokens.request(ctx, t.token().Check)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// retryableTokenCodes are the AADSTS codes of token request failures that
// Microsoft documents as transient, so a retry later may succeed, although
// Entra often answers them with a 400. With the OAuth error
// temporarily_unavailable, they're the token failures Temporary counts as
// temporary whatever the status. See
// https://learn.microsoft.com/entra/identity-platform/reference-error-codes.
var retryableTokenCodes = map[string]string{
	"50033": "RetryableError",
	"50196": "LoopDetected",
	"90006": "ExternalServerRetryableError",
	"90024": "RequestBudgetExceededError",
	"90033": "MsodsServiceUnavailable",
	"90055": "TenantThrottlingError",
	"90090": "GraphRetryableError",
}

// tokenError turns a failed token request into a *ConnectionError that holds
// nothing of the answer but codes Lookout knows, and the cause of one that never
// came (package tokenerr).
func tokenError(err error) *ConnectionError {
	var ce *ConnectionError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		// The fakes'.
	default:
		ce = classifyTokenError(err)
	}
	ce.TokenRequest = true
	return ce
}

func classifyTokenError(err error) *ConnectionError {
	err = tokenerr.Sanitize(err)
	var refusal *tokenerr.Refusal
	if !errors.As(err, &refusal) {
		return &ConnectionError{Problem: ProblemUnreachable, Err: err}
	}
	ce := &ConnectionError{Problem: ProblemFailed, Err: refusal, Status: refusal.Status}
	if _, ok := retryableTokenCodes[refusal.AADSTS]; ok || refusal.OAuth == "temporarily_unavailable" {
		// Entra says to try again later, often with a 400.
		ce.Retryable = true
		return ce
	}
	switch refusal.AADSTS {
	case "7000215":
		ce.Problem = ProblemInvalidSecret
	case "7000222":
		ce.Problem = ProblemSecretExpired
	case "90002", "900023", "90072":
		ce.Problem = ProblemTenantNotFound
	case "700016":
		ce.Problem = ProblemAppNotFound
	case "65001", "500011", "7000112":
		ce.Problem = ProblemConsentMissing
	default:
		// A refusal Lookout doesn't know, such as Conditional Access blocking
		// the connection: Status tells whether it may pass.
		if refusal.Status >= 500 {
			ce.Problem = ProblemUnreachable
		}
	}
	return ce
}

// GraphError is an error response from Microsoft Graph: its status, and the
// code and message of its body, as graphError keeps them. The rest is what
// its innerError, or else its headers, say of the request, for a support case
// with Microsoft, kept only if they're shaped like a request ID and a date.
type GraphError struct {
	Status  int
	Code    string
	Message string
	// Withheld means the answer had a message that Lookout didn't keep, as it
	// may echo the request's token or hold a client secret's value.
	Withheld bool
	// RequestID and ClientRequestID are Graph's request IDs, as UUIDs.
	RequestID, ClientRequestID string
	// Date is when Graph says it answered.
	Date *time.Time
}

func (e *GraphError) Error() string {
	out := fmt.Sprintf("Microsoft Graph answered %d %s", e.Status, e.Code)
	if e.Message != "" {
		out += ": " + e.Message
	}
	return out
}

// Said is what Graph said, for a person to read and quote: "Graph said: ",
// then its status, code and message, as `400 Code: Message.`. Its message is
// plain text, of at most tokenerr.MaxCause bytes, that echoes no token
// (graphError); whatever shows it shows it as text, never as markup. An
// answer with no code, no message, or one Lookout withheld, says so.
func (e *GraphError) Said() string {
	out := fmt.Sprintf("Graph said: %d", e.Status)
	if e.Code != "" {
		out += " " + e.Code
	}
	switch {
	case e.Message != "":
		return out + ": " + e.Message
	case e.Withheld && e.Code == "":
		return out + ", with no error code, and a message that Lookout withheld as it may hold a token or a client secret."
	case e.Withheld:
		return out + ", with a message that Lookout withheld as it may hold a token or a client secret."
	case e.Code == "":
		return out + ", with no error code or message."
	}
	return out + ", with no message."
}

// EndWithSaid is message, Lookout's words for a failure, then what Graph said
// (Said), if ge isn't nil, in at most limit characters: Lookout's words are
// cut, if they must be, never Graph's.
func EndWithSaid(message string, ge *GraphError, limit int) string {
	if ge == nil {
		return cutRunes(message, limit)
	}
	said := ge.Said()
	room := limit - utf8.RuneCountInString(said) - 1
	if room <= 0 {
		return cutRunes(said, limit)
	}
	return strings.TrimSpace(cutRunes(message, room)) + " " + said
}

// cutRunes is s, cut to limit characters.
func cutRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) > limit {
		return string([]rune(s)[:limit])
	}
	return s
}

// GraphErrorOf is the *GraphError err is or wraps, or nil.
func GraphErrorOf(err error) *GraphError {
	var ge *GraphError
	if errors.As(err, &ge) {
		return ge
	}
	return nil
}

// get fetches a Graph URL into out, retrying when Graph throttles or is
// briefly unavailable, and once, with a new token, when it refuses an old
// one (tokenCache.refuse). rawURL is relative to GraphURL, or absolute, as in a
// nextLink, in which case it must point at GraphURL's host.
func (t *graphTenant) get(ctx context.Context, rawURL string, out any) error {
	target := rawURL
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		target = t.g.opts.GraphURL + rawURL
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != t.g.graph.Scheme || u.Host != t.g.graph.Host {
		// Never send a token anywhere but Graph.
		return fmt.Errorf("refusing to follow a link away from %s", t.g.graph.Host)
	}

	renewed := false
	for attempt := 0; ; {
		tok, err := t.tokens.get(ctx, t.token().Token)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok.accessToken)
		req.Header.Set("Accept", "application/json")
		res, err := t.g.opts.HTTPClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &ConnectionError{Problem: ProblemUnreachable, Err: fmt.Errorf("GET %s: %w", u.Path, tokenerr.Cause(err))}
		}
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		_ = res.Body.Close()
		if readErr != nil {
			return &ConnectionError{Problem: ProblemUnreachable, Err: fmt.Errorf("GET %s: read response: %w", u.Path, tokenerr.Cause(readErr))}
		}

		if refused(res.StatusCode) && !renewed && t.tokens.refuse(tok) {
			renewed = true
			continue
		}
		if retryable(res.StatusCode) && attempt < t.g.opts.MaxRetries {
			wait := retryAfter(res.Header.Get("Retry-After"), attempt, t.g.opts.MaxRetryWait)
			if res.StatusCode == http.StatusTooManyRequests || res.Header.Get("Retry-After") != "" {
				t.g.opts.Metrics.throttled(t.creds.TenantID, wait)
				throttledIn(ctx, wait)
			}
			if err := t.g.opts.sleep(ctx, wait); err != nil {
				return err
			}
			attempt++
			continue
		}
		if res.StatusCode >= 300 {
			return answerError(res.StatusCode, res.Header, body, tok.accessToken, false)
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("GET %s: decode response: %w", u.Path, err)
		}
		return nil
	}
}

// didntAct reports whether Graph's answer to a POST means it changed
// nothing and asks to retry: throttling (429), or a directory concurrency
// violation (409 Directory_ConcurrencyViolation).
func didntAct(status int, body []byte) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if status != http.StatusConflict {
		return false
	}
	var ge *GraphError
	return errors.As(graphError(status, body, ""), &ge) && ge.Code == "Directory_ConcurrencyViolation"
}

// post sends body to a Graph path, relative to GraphURL, and decodes the
// answer into out, if out isn't nil. A POST may change something, so it's
// retried only when Graph says it didn't act (didntAct), or refused it for
// want of permission (refused), so it didn't act either: once, with a new
// token, if the refused one is old (tokenCache.refuse). Any other failure is
// returned, and the caller decides. With out set, the answer may hold a client
// secret: an error's message is kept only if it's shaped like Graph's own
// error, whose innerError has a request ID, and can't hold one (mayHoldValue,
// answerError), and nothing of a success but out is left to reach the
// standard logger (SecretClient).
func (t *graphTenant) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("POST %s: encode request: %w", path, err)
	}
	renewed := false
	for attempt := 0; ; {
		tok, err := t.tokens.get(ctx, t.token().Token)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.g.opts.GraphURL+path, strings.NewReader(string(raw)))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok.accessToken)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Close = out != nil
		res, err := t.g.opts.HTTPClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &ConnectionError{Problem: ProblemUnreachable, Err: fmt.Errorf("POST %s: %w", path, tokenerr.Cause(err))}
		}
		resBody, readErr := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		_ = res.Body.Close()
		if refused(res.StatusCode) && !renewed && t.tokens.refuse(tok) {
			renewed = true
			continue
		}
		if didntAct(res.StatusCode, resBody) && attempt < t.g.opts.MaxRetries {
			wait := retryAfter(res.Header.Get("Retry-After"), attempt, t.g.opts.MaxRetryWait)
			if res.StatusCode == http.StatusTooManyRequests {
				t.g.opts.Metrics.throttled(t.creds.TenantID, wait)
				throttledIn(ctx, wait)
			}
			if err := t.g.opts.sleep(ctx, wait); err != nil {
				return err
			}
			attempt++
			continue
		}
		if res.StatusCode >= 300 {
			err := answerError(res.StatusCode, res.Header, resBody, tok.accessToken, out != nil)
			clear(resBody)
			return err
		}
		if readErr != nil {
			return &ConnectionError{Problem: ProblemUnreachable, Err: fmt.Errorf("POST %s: read response: %w", path, tokenerr.Cause(readErr))}
		}
		if out == nil {
			return nil
		}
		err = json.Unmarshal(resBody, out)
		clear(resBody)
		if err != nil {
			return fmt.Errorf("POST %s: decode response: %T", path, err)
		}
		return nil
	}
}

// refused reports whether Graph refused a request because of its token: a
// token it doesn't accept, or one without the permission.
func refused(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout || status == http.StatusBadGateway
}

// retryAfter is how long to wait before retrying: what Retry-After says, in
// seconds or as an HTTP date, or else exponential backoff from one second.
func retryAfter(header string, attempt int, maxWait time.Duration) time.Duration {
	wait := time.Duration(math.Pow(2, float64(attempt))) * time.Second
	if header != "" {
		if s, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && s >= 0 {
			wait = time.Duration(s) * time.Second
		} else if at, err := http.ParseTime(header); err == nil {
			wait = max(time.Until(at), 0)
		}
	}
	return min(wait, maxWait)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// graphError is Graph's error answer to a request that carried token, a bearer
// token, which the answer may echo: it keeps the code if it's like one
// (tokenerr.SafeCodeFrom), and the message (tokenerr.SafeMessage), as plain
// text (plainText), unless either may hold part of the token. What the error
// means is read from the code as it's kept: a few characters of a token in a
// code by chance never drop it.
func graphError(status int, body []byte, token string) error {
	return answerError(status, nil, body, token, false)
}

// answerError is graphError, for an answer with header, which says the request
// IDs if its body doesn't. With valueAnswer, the request was one whose answer
// holds a client secret's value, as addPassword's does, which Lookout never
// sent and so can't look for: the message is kept only if the body is shaped
// like Graph's own error, whose innerError has a request ID, and nothing in it
// may hold a value (mayHoldValue). A proxy that inspects TLS, or one that
// prevents data loss, may quote an answer it got as an error of its own, and
// without Graph's request ID it's taken for one.
func answerError(status int, header http.Header, body []byte, token string, valueAnswer bool) error {
	var e struct {
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			InnerError struct {
				RequestID       string `json:"request-id"`
				ClientRequestID string `json:"client-request-id"`
				Date            string `json:"date"`
			} `json:"innerError"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	ge := &GraphError{
		Status: status, Code: tokenerr.SafeCodeFrom(e.Error.Code, token),
		RequestID:       requestID(e.Error.InnerError.RequestID, header.Get("request-id")),
		ClientRequestID: requestID(e.Error.InnerError.ClientRequestID, header.Get("client-request-id")),
		Date:            graphDate(e.Error.InnerError.Date),
	}
	if msg := plainText(e.Error.Message); msg != "" {
		fromGraph := requestID(e.Error.InnerError.RequestID) != ""
		if !valueAnswer || fromGraph && !mayHoldValue(body, msg) {
			ge.Message = tokenerr.SafeMessage(msg, tokenerr.MaxCause, token)
		}
		ge.Withheld = ge.Message == ""
	}
	switch {
	case refused(status):
		return &ConnectionError{Problem: ProblemConsentMissing, Err: ge}
	case status >= 500:
		return &ConnectionError{Problem: ProblemUnreachable, Err: ge}
	}
	return ge
}

// plainText is msg, an error message from an answer, on one line: each run of
// control characters, Unicode's bidirectional controls, which could make text
// read in another order than it's stored, and spaces is one space.
func plainText(msg string) string {
	return strings.Join(strings.FieldsFunc(msg, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}), " ")
}

// mayHoldValue reports whether msg, the message of an error answer to a
// request whose answer would hold a client secret's value, may hold one: the
// answer, body, names secretText, the property that holds the value, anywhere,
// or a word of msg is shaped like a value, rather than prose. Graph doesn't put
// a value in an error, and the request holds none, but a proxy before Graph
// may quote the answer it got. A word is what's between spaces, without the
// punctuation prose puts around words; one is shaped like a value if it has:
//
//   - 8 characters or more, and one that values have but prose words don't,
//     such as the ~ every value Entra makes has;
//   - 20 or more, of which capitals, small letters and digits;
//   - or 32 or more, all letters and digits, in any case, as hex or base64
//     values may be.
//
// A UUID as Graph writes one, with hyphens, is none of these, so it's kept;
// one without hyphens can't be told from a hex value, and is withheld. A
// message withheld by chance only says less.
func mayHoldValue(body []byte, msg string) bool {
	if strings.Contains(strings.ToLower(string(body)), "secrettext") {
		return true
	}
	for _, field := range strings.Fields(msg) {
		w := strings.Trim(field, "\"'`‘’“”()[],.;:!?")
		if len(w) >= 8 && strings.ContainsAny(w, valueOnly) {
			return true
		}
		if len(w) >= 20 && mixed(w) || len(w) >= 32 && alphanumeric(w) {
			return true
		}
	}
	return false
}

// alphanumeric reports whether w has only letters and digits.
func alphanumeric(w string) bool {
	return !strings.ContainsFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// valueOnly are characters that values, Entra's or base64's, may have, and
// prose words don't.
const valueOnly = "~+=%&<>\\|^$#*{}"

// mixed reports whether w has capitals, small letters and digits.
func mixed(w string) bool {
	return strings.ContainsFunc(w, unicode.IsUpper) && strings.ContainsFunc(w, unicode.IsLower) && strings.ContainsFunc(w, unicode.IsDigit)
}

// requestID is the first of ids that's a UUID, as one, or "".
func requestID(ids ...string) string {
	for _, id := range ids {
		if u, err := uuid.Parse(id); err == nil {
			return u.String()
		}
	}
	return ""
}

// graphDate is the date of a Graph error's innerError, in UTC, or nil if it
// isn't one. Graph writes it without a time zone, in UTC.
func graphDate(s string) *time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

func isStatus(err error, status int) bool {
	var ge *GraphError
	if errors.As(err, &ge) {
		return ge.Status == status
	}
	return false
}

// Graph's JSON shapes.

type graphPage[T any] struct {
	Value     []T    `json:"value"`
	NextLink  string `json:"@odata.nextLink"`
	DeltaLink string `json:"@odata.deltaLink"`
}

type graphApplication struct {
	ID                  uuid.UUID  `json:"id"`
	AppID               uuid.UUID  `json:"appId"`
	DisplayName         *string    `json:"displayName"`
	CreatedDateTime     *time.Time `json:"createdDateTime"`
	PasswordCredentials []struct {
		KeyID         uuid.UUID  `json:"keyId"`
		DisplayName   *string    `json:"displayName"`
		Hint          *string    `json:"hint"`
		StartDateTime *time.Time `json:"startDateTime"`
		EndDateTime   *time.Time `json:"endDateTime"`
	} `json:"passwordCredentials"`
	KeyCredentials []struct {
		KeyID       uuid.UUID  `json:"keyId"`
		DisplayName *string    `json:"displayName"`
		EndDateTime *time.Time `json:"endDateTime"`
	} `json:"keyCredentials"`
	Removed *struct {
		Reason string `json:"reason"`
	} `json:"@removed"`
}

func (a graphApplication) toApplication() Application {
	out := Application{ObjectID: a.ID, AppID: a.AppID, CreatedAt: a.CreatedDateTime}
	if a.DisplayName != nil {
		out.DisplayName = *a.DisplayName
	}
	for _, p := range a.PasswordCredentials {
		out.ClientSecrets = append(out.ClientSecrets, ClientSecret{
			KeyID: p.KeyID, DisplayName: p.DisplayName, Hint: p.Hint, Start: p.StartDateTime, End: p.EndDateTime,
		})
	}
	for _, k := range a.KeyCredentials {
		out.Certificates = append(out.Certificates, Certificate{KeyID: k.KeyID, DisplayName: k.DisplayName, End: k.EndDateTime})
	}
	return out
}

type graphServicePrincipal struct {
	ID                     uuid.UUID `json:"id"`
	AppOwnerOrganizationID uuid.UUID `json:"appOwnerOrganizationId"`
	AppRoles               []struct {
		ID    uuid.UUID `json:"id"`
		Value string    `json:"value"`
	} `json:"appRoles"`
}

// ApplicationsDelta implements TenantGraph.
func (t *graphTenant) ApplicationsDelta(ctx context.Context, deltaLink string) (Delta, error) {
	next := deltaStart
	if deltaLink != "" {
		next = deltaLink
	}
	var d Delta
	// Only the first request of a delta query from the start can say the
	// tenant has no delta queries (ErrDeltaUnsupported): a refusal of a delta
	// link, or of a later page, is an ordinary failure. Whether the refusal
	// switches the tenant to a list sync is the sync's to decide: only one that
	// has never had a delta link does.
	first := deltaLink == ""
	for next != "" {
		var page graphPage[graphApplication]
		if err := t.get(ctx, next, &page); err != nil {
			if first && deltaUnsupported(err) {
				return Delta{}, fmt.Errorf("%w: %w", ErrDeltaUnsupported, err)
			}
			if deltaLink != "" && deltaExpired(err) {
				return Delta{}, fmt.Errorf("%w: %w", ErrDeltaExpired, err)
			}
			return Delta{}, err
		}
		for _, a := range page.Value {
			if a.Removed != nil {
				d.Removed = append(d.Removed, a.ID)
				continue
			}
			d.Changed = append(d.Changed, a.toApplication())
		}
		first = false
		next = page.NextLink
		if next == "" {
			d.DeltaLink = page.DeltaLink
		}
	}
	if d.DeltaLink == "" {
		return Delta{}, errors.New("microsoft Graph ended the delta query without a delta link")
	}
	return d, nil
}

// ProbeDelta implements TenantGraph.
func (t *graphTenant) ProbeDelta(ctx context.Context) error {
	var page graphPage[graphApplication]
	err := t.get(ctx, deltaStart, &page)
	if deltaUnsupported(err) {
		return fmt.Errorf("%w: %w", ErrDeltaUnsupported, err)
	}
	return err
}

// deltaUnsupported reports whether Graph refused a delta query because the
// tenant has none: a 400 with the code Request_UnsupportedQuery, as Graph
// answers an Azure AD B2C tenant ("Change enumeration is not supported for
// requested tenant."). It matches the code, never the message, and only on the
// first request of a delta query, which sends nothing else Graph could find
// unsupported.
func deltaUnsupported(err error) bool {
	var ge *GraphError
	return errors.As(err, &ge) && ge.Status == http.StatusBadRequest && ge.Code == "Request_UnsupportedQuery"
}

// Applications implements TenantGraph.
func (t *graphTenant) Applications(ctx context.Context) ([]Application, error) {
	var out []Application
	next := "/applications?$select=" + applicationSelect + "&$top=999"
	for next != "" {
		var page graphPage[graphApplication]
		if err := t.get(ctx, next, &page); err != nil {
			return nil, err
		}
		for _, a := range page.Value {
			out = append(out, a.toApplication())
		}
		next = page.NextLink
	}
	return out, nil
}

// deltaExpired reports whether Graph refused a delta link because it's too
// old or no longer valid.
func deltaExpired(err error) bool {
	var ge *GraphError
	if !errors.As(err, &ge) {
		return false
	}
	switch ge.Code {
	case "syncStateNotFound", "syncStateInvalid", "resyncRequired", "Directory_ExpiredPageToken", "ExpiredPageToken":
		return true
	}
	return ge.Status == http.StatusGone
}

// Application implements TenantGraph.
func (t *graphTenant) Application(ctx context.Context, objectID uuid.UUID) (Application, error) {
	var a graphApplication
	err := t.get(ctx, "/applications/"+objectID.String()+"?$select="+applicationSelect, &a)
	if isStatus(err, http.StatusNotFound) {
		return Application{}, ErrNotFound
	}
	if err != nil {
		return Application{}, err
	}
	return a.toApplication(), nil
}

// ApplicationByAppID implements TenantGraph.
func (t *graphTenant) ApplicationByAppID(ctx context.Context, appID uuid.UUID) (Application, error) {
	var a graphApplication
	err := t.get(ctx, "/applications(appId='"+appID.String()+"')?$select="+applicationSelect, &a)
	if isStatus(err, http.StatusNotFound) {
		return Application{}, ErrNotFound
	}
	if err != nil {
		return Application{}, err
	}
	return a.toApplication(), nil
}

// Owners implements TenantGraph.
func (t *graphTenant) Owners(ctx context.Context, objectID uuid.UUID) ([]uuid.UUID, error) {
	var owners []uuid.UUID
	next := "/applications/" + objectID.String() + "/owners?$select=id&$top=999"
	for next != "" {
		var page graphPage[struct {
			ID uuid.UUID `json:"id"`
		}]
		err := t.get(ctx, next, &page)
		if isStatus(err, http.StatusNotFound) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		for _, o := range page.Value {
			owners = append(owners, o.ID)
		}
		next = page.NextLink
	}
	return owners, nil
}

// expandedOwnersLimit is the most owners Graph returns for one app
// registration through $expand. One with that many may have more, so its
// owners are read in full.
const expandedOwnersLimit = 20

// AllOwners implements TenantGraph.
func (t *graphTenant) AllOwners(ctx context.Context) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	var truncated []uuid.UUID
	next := "/applications?$select=id&$expand=owners($select=id)&$top=999"
	for next != "" {
		var page graphPage[struct {
			ID     uuid.UUID `json:"id"`
			Owners []struct {
				ID uuid.UUID `json:"id"`
			} `json:"owners"`
		}]
		if err := t.get(ctx, next, &page); err != nil {
			return nil, err
		}
		for _, a := range page.Value {
			ids := make([]uuid.UUID, len(a.Owners))
			for i, o := range a.Owners {
				ids[i] = o.ID
			}
			out[a.ID] = ids
			if len(ids) >= expandedOwnersLimit {
				truncated = append(truncated, a.ID)
			}
		}
		next = page.NextLink
	}
	for _, id := range truncated {
		owners, err := t.Owners(ctx, id)
		if errors.Is(err, ErrNotFound) {
			delete(out, id)
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = owners
	}
	return out, nil
}

// Permissions implements TenantGraph.
func (t *graphTenant) Permissions(ctx context.Context) (Permissions, error) {
	graphSP, err := t.microsoftGraphSP(ctx)
	if err != nil {
		return Permissions{}, err
	}
	var own graphServicePrincipal
	err = t.get(ctx, "/servicePrincipals(appId='"+t.creds.ClientID.String()+"')?$select=id,appOwnerOrganizationId", &own)
	if isStatus(err, http.StatusNotFound) {
		return Permissions{}, &ConnectionError{Problem: ProblemAppNotFound, Err: errors.New("the connection's app registration has no service principal in this tenant")}
	}
	if err != nil {
		return Permissions{}, err
	}

	roles := map[uuid.UUID]string{}
	for _, r := range graphSP.AppRoles {
		roles[r.ID] = r.Value
	}
	var granted []string
	next := "/servicePrincipals/" + own.ID.String() + "/appRoleAssignments?$top=999"
	for next != "" {
		var page graphPage[struct {
			AppRoleID  uuid.UUID `json:"appRoleId"`
			ResourceID uuid.UUID `json:"resourceId"`
		}]
		if err := t.get(ctx, next, &page); err != nil {
			return Permissions{}, err
		}
		for _, a := range page.Value {
			if name, ok := roles[a.AppRoleID]; ok && a.ResourceID == graphSP.ID && !slices.Contains(granted, name) {
				granted = append(granted, name)
			}
		}
		next = page.NextLink
	}
	slices.Sort(granted)
	return Permissions{
		ServicePrincipalID: own.ID, AppOwnerTenantID: own.AppOwnerOrganizationID, Granted: granted, WriteMode: DetectWriteMode(granted),
	}, nil
}

// HasServicePrincipal implements TenantGraph.
func (t *graphTenant) HasServicePrincipal(ctx context.Context, appID uuid.UUID) (bool, error) {
	var sp struct {
		ID uuid.UUID `json:"id"`
	}
	err := t.get(ctx, "/servicePrincipals(appId='"+appID.String()+"')?$select=id", &sp)
	if isStatus(err, http.StatusNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return sp.ID != uuid.Nil, nil
}

// microsoftGraphSP reads, once, the tenant's Microsoft Graph service
// principal and the app roles it defines.
func (t *graphTenant) microsoftGraphSP(ctx context.Context) (*graphServicePrincipal, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.graphSP != nil {
		return t.graphSP, nil
	}
	var sp graphServicePrincipal
	if err := t.get(ctx, "/servicePrincipals(appId='"+microsoftGraphAppID+"')?$select=id,appRoles", &sp); err != nil {
		return nil, err
	}
	t.graphSP = &sp
	return &sp, nil
}

// PasswordLifetime implements TenantGraph.
func (t *graphTenant) PasswordLifetime(ctx context.Context) (PasswordLifetime, error) {
	var policy struct {
		IsEnabled               bool `json:"isEnabled"`
		ApplicationRestrictions *struct {
			PasswordCredentials []struct {
				RestrictionType string `json:"restrictionType"`
				State           string `json:"state"`
				MaxLifetime     string `json:"maxLifetime"`
			} `json:"passwordCredentials"`
		} `json:"applicationRestrictions"`
	}
	err := t.get(ctx, "/policies/defaultAppManagementPolicy", &policy)
	switch {
	case ProblemOf(err) == ProblemConsentMissing:
		return PasswordLifetime{Status: PasswordLifetimeUnreadable}, nil
	case isStatus(err, http.StatusNotFound):
		return PasswordLifetime{Status: PasswordLifetimeNotSet}, nil
	case policyRefused(err):
		// A tenant may not offer the policy at all, as an Azure AD B2C one
		// may not. It only gives the Client secret lifetime limit, so the
		// sync goes on without it.
		return PasswordLifetime{Status: PasswordLifetimeUnsupported}, nil
	case err != nil:
		return PasswordLifetime{}, err
	}
	if !policy.IsEnabled || policy.ApplicationRestrictions == nil {
		return PasswordLifetime{Status: PasswordLifetimeNotSet}, nil
	}
	for _, r := range policy.ApplicationRestrictions.PasswordCredentials {
		if r.RestrictionType != "passwordLifetime" || strings.EqualFold(r.State, "disabled") || r.MaxLifetime == "" {
			continue
		}
		days, err := DurationDays(r.MaxLifetime)
		if err != nil {
			return PasswordLifetime{}, fmt.Errorf("read passwordLifetime: %w", err)
		}
		return PasswordLifetime{Status: PasswordLifetimeSet, MaxLifetime: r.MaxLifetime, Days: days}, nil
	}
	return PasswordLifetime{Status: PasswordLifetimeNotSet}, nil
}

// policyRefused reports whether Graph gave a definite refusal of the app
// management policy other than for the connection's permissions (401 and 403,
// which are ProblemConsentMissing) or a 404, such as a 400: any other 4xx but
// those that may pass (408 and 429). A failure of the connection itself still
// fails the sync.
func policyRefused(err error) bool {
	var ce *ConnectionError
	if errors.As(err, &ce) {
		return false
	}
	var ge *GraphError
	return errors.As(err, &ge) && ge.Status >= 400 && ge.Status < 500 && !temporaryStatus(ge.Status)
}

// graphPasswordCredential is a passwordCredential, as addPassword takes and
// returns it.
type graphPasswordCredential struct {
	DisplayName   string     `json:"displayName"`
	EndDateTime   time.Time  `json:"endDateTime"`
	KeyID         *uuid.UUID `json:"keyId,omitempty"`
	Hint          *string    `json:"hint,omitempty"`
	StartDateTime *time.Time `json:"startDateTime,omitempty"`
	// SecretText is the value, read straight into a logging.Secret.
	SecretText logging.Secret `json:"secretText,omitempty"`
}

// AddPassword implements TenantGraph.
func (t *graphTenant) AddPassword(ctx context.Context, objectID uuid.UUID, displayName string, end time.Time) (NewClientSecret, error) {
	var out graphPasswordCredential
	err := t.post(ctx, "/applications/"+objectID.String()+"/addPassword", struct {
		PasswordCredential graphPasswordCredential `json:"passwordCredential"`
	}{graphPasswordCredential{DisplayName: displayName, EndDateTime: end.UTC()}}, &out)
	if isStatus(err, http.StatusNotFound) {
		return NewClientSecret{}, ErrNotFound
	}
	if err != nil {
		return NewClientSecret{}, err
	}
	if out.KeyID == nil || *out.KeyID == uuid.Nil || out.SecretText.Reveal() == "" {
		return NewClientSecret{}, errors.New("microsoft Graph's addPassword answer had no keyId or value")
	}
	name, ends := out.DisplayName, out.EndDateTime
	return NewClientSecret{
		ClientSecret: ClientSecret{KeyID: *out.KeyID, DisplayName: &name, Hint: out.Hint, Start: out.StartDateTime, End: &ends},
		Value:        out.SecretText,
	}, nil
}

// RemovePassword implements TenantGraph.
func (t *graphTenant) RemovePassword(ctx context.Context, objectID, keyID uuid.UUID) error {
	err := t.post(ctx, "/applications/"+objectID.String()+"/removePassword", struct {
		KeyID uuid.UUID `json:"keyId"`
	}{keyID}, nil)
	// The app registration being gone is fine. A key ID Graph doesn't know
	// isn't: just after addPassword, it may only not have seen it yet, so
	// the caller should try again.
	if isStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}
