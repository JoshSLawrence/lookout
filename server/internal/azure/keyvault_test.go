package azure

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

func TestParseVaultURI(t *testing.T) {
	for raw, want := range map[string]string{
		"https://contoso-prod.vault.azure.net/":             "https://contoso-prod.vault.azure.net/",
		"https://contoso-prod.vault.azure.net":              "https://contoso-prod.vault.azure.net/",
		"HTTPS://Contoso-Prod.VAULT.azure.net/":             "https://contoso-prod.vault.azure.net/",
		" https://kv1.vault.azure.net/ ":                    "https://kv1.vault.azure.net/",
		"https://abc.vault.azure.cn/":                       "https://abc.vault.azure.cn/",
		"https://abc.vault.usgovcloudapi.net":               "https://abc.vault.usgovcloudapi.net/",
		"https://a23456789012345678901234.vault.azure.net/": "https://a23456789012345678901234.vault.azure.net/",
	} {
		v, err := ParseVaultURI(raw, []string{"vault.azure.cn", "vault.usgovcloudapi.net"})
		if err != nil || v.String() != want {
			t.Errorf("ParseVaultURI(%q) = %q, %v; want %q", raw, v, err, want)
		}
	}
	for _, raw := range []string{
		"",
		"contoso.vault.azure.net",
		"http://contoso.vault.azure.net/",
		"ftp://contoso.vault.azure.net/",
		"https://contoso.vault.azure.net:443/",
		"https://user:pass@contoso.vault.azure.net/",
		"https://contoso.vault.azure.net/secrets/name",
		"https://contoso.vault.azure.net/?api-version=1",
		"https://contoso.vault.azure.net/#x",
		"https://contoso.vault.azure.net.attacker.example/",
		"https://attacker.example/contoso.vault.azure.net",
		"https://vault.azure.net/",
		"https://a.b.vault.azure.net/",
		"https://contoso.vault.azure.cn/",
		"https://ab.vault.azure.net/",
		"https://a234567890123456789012345.vault.azure.net/",
		"https://1contoso.vault.azure.net/",
		"https://contoso-.vault.azure.net/",
		"https://con--toso.vault.azure.net/",
		"https://127.0.0.1/",
		"https://[::1]/",
		"https://169.254.169.254.vault.azure.net/",
	} {
		if v, err := ParseVaultURI(raw, nil); !errors.Is(err, ErrInvalidVaultURI) {
			t.Errorf("ParseVaultURI(%q) = %q, %v; want ErrInvalidVaultURI", raw, v, err)
		}
	}
}

func TestValidKeyVaultSecretName(t *testing.T) {
	for name, want := range map[string]bool{
		"contoso-payroll-client-secret": true,
		"A":                             true,
		strings.Repeat("a", 127):        true,
		strings.Repeat("a", 128):        false,
		"":                              false,
		"has_underscore":                false,
		"has.dot":                       false,
		"has space":                     false,
		"../escape":                     false,
	} {
		if got := ValidKeyVaultSecretName(name); got != want {
			t.Errorf("ValidKeyVaultSecretName(%q) = %v", name, got)
		}
	}
}

// fakeVaultServer serves Entra's token endpoint and a vault's data plane.
type fakeVaultServer struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	// handle answers vault requests.
	handle func(w http.ResponseWriter, r *http.Request)
	// tokenError, if set, is the token endpoint's error response.
	tokenError string
	requests   []*http.Request
	bodies     []string
}

func newFakeVaultServer(t *testing.T) *fakeVaultServer {
	f := &fakeVaultServer{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			if got := r.PostForm.Get("scope"); got != "https://vault.azure.net/.default" {
				t.Errorf("token scope = %q, want Key Vault's", got)
			}
			w.Header().Set("Content-Type", "application/json")
			if f.tokenError != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(f.tokenError))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"kv-token","token_type":"Bearer","expires_in":3600}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer kv-token" {
			t.Errorf("vault request without the token: %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		f.requests = append(f.requests, r)
		f.bodies = append(f.bodies, string(body))
		f.handle(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeVaultServer) client(opts KeyVaultOptions) TenantKeyVault {
	opts.AuthorityURL = f.srv.URL
	if opts.HTTPClient == nil {
		opts.rewrite = f.srv.URL
	}
	opts.TokenHTTPClient = f.srv.Client()
	return NewKeyVaultClient(opts).Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s3cret")})
}

var testVaultURI = VaultURI{Name: "contoso-prod", Suffix: KeyVaultSuffix}

func kvError(status int, code, inner string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":"refused","innererror":{"code":%q}}}`, code, inner)
	}
}

// kvDeletedSecret answers as Key Vault does a write to a secret that was
// deleted and not purged: the reason is the inner code.
func kvDeletedSecret(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_, _ = w.Write([]byte(`{"error":{"code":"Conflict","message":"Secret contoso-secret is currently in a deleted but recoverable state, ` +
		`and its name cannot be reused; in this state, the secret can only be recovered or purged.",` +
		`"innererror":{"code":"ObjectIsDeletedButRecoverable"}}}`))
}

// kvDeletedVault answers as a vault that was deleted and not purged does, for
// minutes, until its name no longer resolves, and for as long as a connection to
// it is kept alive.
func kvDeletedVault(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":{"code":"VaultNotFound","message":"Azure Key Vault 'contoso-prod' has been soft deleted. ` +
		`Operations on this vault can be performed only after recovering it."}}`))
}

// TestKeyVaultCheckClassifiesFailures covers each way the pre-check's
// data-plane call fails over HTTP, and its advice.
func TestKeyVaultCheckClassifiesFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		handle func(http.ResponseWriter, *http.Request)
		want   KeyVaultProblem
		says   string
	}{
		"exists":            {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"value":[]}`)) }, "", ""},
		"not found yet":     {kvError(404, "SecretNotFound", ""), "", ""},
		"not found, unsaid": {kvError(404, "", ""), "", ""},
		"a deleted vault":   {kvDeletedVault, KeyVaultUnreachable, "whether the vault still exists"},
		"deleted":           {kvDeletedSecret, KeyVaultDeletedSecret, "recover it or purge it in the vault, or choose another Key Vault secret name"},
		"another conflict":  {kvError(409, "Conflict", ""), KeyVaultFailed, "unexpected error"},
		"firewall":          {kvError(403, "Forbidden", "ForbiddenByFirewall"), KeyVaultFirewall, "vault firewall/public access blocks Lookout"},
		"public access off": {kvError(403, "Forbidden", "ForbiddenByConnection"), KeyVaultFirewall, "vault firewall/public access blocks Lookout"},
		"RBAC":              {kvError(403, "Forbidden", "ForbiddenByRbac"), KeyVaultForbidden, "Key Vault Secrets Officer on this vault"},
		"access policy":     {kvError(403, "Forbidden", "ForbiddenByPolicy"), KeyVaultForbidden, "Get, List and Set secret permissions"},
		"another tenant's vault": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/99999999-9999-4999-8999-999999999999", resource="https://vault.azure.net"`)
			kvError(401, "Unauthorized", "")(w, nil)
		}, KeyVaultWrongTenant, "not in the app registration's Entra tenant"},
		"token rejected": {kvError(401, "Unauthorized", "AKV10022"), KeyVaultConnection, "Entra connection"},
		"server error":   {kvError(500, "InternalServerError", ""), KeyVaultFailed, "unexpected error"},
		"redirect isn't followed": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://attacker.example/", http.StatusFound)
		}, KeyVaultFailed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeVaultServer(t)
			f.handle = tc.handle
			_, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
			if tc.want == "" {
				if err != nil {
					t.Fatalf("Check: %v", err)
				}
			} else {
				var kv *KeyVaultError
				if !errors.As(err, &kv) || kv.Problem != tc.want || !strings.Contains(kv.Advice(), tc.says) {
					t.Fatalf("Check = %v, want %s saying %q", err, tc.want, tc.says)
				}
			}
			r := f.requests[0]
			if r.Method != http.MethodGet || r.URL.Path != "/secrets/contoso-secret/versions" || r.URL.Query().Get("api-version") == "" ||
				r.Host != "contoso-prod.vault.azure.net" {
				t.Errorf("request = %s %s (Host %s)", r.Method, r.URL, r.Host)
			}
			if len(f.requests) != 1 {
				t.Errorf("%d vault requests", len(f.requests))
			}
		})
	}
}

// kvForbiddenByRbac is the message of Key Vault's 403 for a missing role, as a
// real vault words it: what it says of the role comes after 300 bytes.
const kvForbiddenByRbac = "Caller is not authorized to perform action on resource.\r\n" +
	"If role assignments, deny assignments or role definitions were changed recently, please observe propagation time.\r\n" +
	"Caller: appid=11111111-1111-4111-8111-111111111111;oid=22222222-2222-4222-8222-222222222222;" +
	"iss=https://sts.windows.net/11111111-aaaa-4aaa-8aaa-111111111111/\r\n" +
	"Action: 'Microsoft.KeyVault/vaults/secrets/readMetadata/action'\r\n" +
	"Resource: '/subscriptions/33333333-3333-4333-8333-333333333333/resourcegroups/contoso/providers/microsoft.keyvault/vaults/contoso-prod/secrets/contoso-secret'\r\n" +
	"Assignment: (not found)\r\nDenyAssignmentId: null\r\nDecisionReason: null \r\nVault: contoso-prod;location=westus2\r\n"

// TestKeyVaultKeepsAReadErrorsMessage covers what a read's error keeps of the
// vault's message: enough of a 403's to say which role is missing, and nothing,
// past MaxCause bytes too, of one that may echo the request's bearer token.
func TestKeyVaultKeepsAReadErrorsMessage(t *testing.T) {
	checkErr := func(t *testing.T, msg string) string {
		t.Helper()
		f := newFakeVaultServer(t)
		f.handle = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			body, _ := json.Marshal(map[string]any{"error": map[string]any{"code": "Forbidden", "message": msg,
				"innererror": map[string]any{"code": "ForbiddenByRbac"}}})
			_, _ = w.Write(body)
		}
		_, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
		var kv *KeyVaultError
		if !errors.As(err, &kv) || kv.Problem != KeyVaultForbidden {
			t.Fatalf("Check = %v, want %s", err, KeyVaultForbidden)
		}
		return err.Error()
	}
	if len(kvForbiddenByRbac) > maxVaultMessage || strings.Index(kvForbiddenByRbac, "Action:") < tokenerr.MaxCause {
		t.Fatalf("the message is %d bytes, its Action at %d: it doesn't test the bound", len(kvForbiddenByRbac), strings.Index(kvForbiddenByRbac, "Action:"))
	}
	got := checkErr(t, kvForbiddenByRbac)
	for _, line := range []string{"Action: 'Microsoft.KeyVault/vaults/secrets/readMetadata/action'", "Resource: '/subscriptions/", "DecisionReason: null"} {
		if !strings.Contains(got, line) {
			t.Errorf("the error leaves out %q: %q", line, got)
		}
	}
	// The fake's bearer token is kv-token. An echo of it, in any case, after
	// MaxCause bytes and within what's kept, drops the whole message.
	for name, echo := range map[string]string{
		"as sent":       "Authorization: Bearer kv-token",
		"recased":       "Authorization: Bearer KV-TOKEN",
		"inside a word": "token xkv-tokenx was refused",
	} {
		msg := kvForbiddenByRbac + echo
		if len(msg) > maxVaultMessage {
			t.Fatalf("%s: the message is %d bytes: the echo would be cut off", name, len(msg))
		}
		got := checkErr(t, msg)
		if strings.Contains(strings.ToLower(got), "kv-token") || strings.Contains(got, "Caller is not authorized") {
			t.Errorf("%s: an echo of the token is kept: %q", name, got)
		}
	}
}

// TestKeyVaultTransportFailures covers failures with no HTTP answer: DNS,
// TCP and TLS all mean Lookout can't reach the vault.
func TestKeyVaultTransportFailures(t *testing.T) {
	failing := func(err error) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, err })}
	}
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(tlsServer.Close)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	for name, tc := range map[string]struct {
		client  *http.Client
		rewrite string
		kind    string
	}{
		"DNS":                {failing(&net.DNSError{Err: "no such host", Name: "contoso-prod.vault.azure.net", IsNotFound: true}), "", "DNS"},
		"TCP":                {&http.Client{Timeout: 5 * time.Second}, closedURL, "TCP"},
		"TLS, untrusted":     {&http.Client{Timeout: 5 * time.Second}, tlsServer.URL, "TLS"},
		"TLS, wrong address": {failing(errors.New("tls: first record does not look like a TLS handshake")), "", "TLS"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeVaultServer(t)
			f.handle = func(http.ResponseWriter, *http.Request) { t.Error("the vault was reached") }
			opts := KeyVaultOptions{HTTPClient: tc.client, rewrite: tc.rewrite}
			opts.AuthorityURL = f.srv.URL
			opts.TokenHTTPClient = f.srv.Client()
			kv := NewKeyVaultClient(opts).Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s3cret")})
			_, err := kv.Check(t.Context(), testVaultURI, "contoso-secret")
			var ke *KeyVaultError
			if !errors.As(err, &ke) || ke.Problem != KeyVaultUnreachable || !strings.Contains(err.Error(), tc.kind) ||
				!strings.Contains(ke.Advice(), "DNS and private endpoint line-of-sight") || !strings.Contains(ke.Advice(), "a deleted vault's name no longer resolves") {
				t.Errorf("Check = %v, want unreachable (%s)", err, tc.kind)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestKeyVaultTokenFailure covers the Entra connection failing to get a
// token for Key Vault.
func TestKeyVaultTokenFailure(t *testing.T) {
	f := newFakeVaultServer(t)
	f.handle = func(http.ResponseWriter, *http.Request) { t.Error("the vault was reached without a token") }
	f.tokenError = `{"error":"invalid_client","error_description":"AADSTS7000222: expired."}`
	_, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
	var ke *KeyVaultError
	if !errors.As(err, &ke) || ke.Problem != KeyVaultConnection || ke.Connection != ProblemSecretExpired ||
		!strings.Contains(ke.Advice(), "client secret has expired") {
		t.Errorf("Check = %v, want a connection problem", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("the error leaks the connection's client secret: %v", err)
	}
}

// TestKeyVaultSetSecret covers the write: value, content type, expiry and
// tags, and that the answer, which echoes the value, is never kept.
func TestKeyVaultSetSecret(t *testing.T) {
	f := newFakeVaultServer(t)
	f.handle = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":"generated-value-123","id":"https://contoso-prod.vault.azure.net/secrets/x/1"}`))
	}
	exp := time.Date(2027, 5, 1, 12, 0, 0, 0, time.UTC)
	tags := map[string]string{"lookout-app-id": "a", "lookout-tenant-id": "t", "lookout-key-id": "k"}
	if err := f.client(KeyVaultOptions{}).SetSecret(t.Context(), testVaultURI, "contoso-secret", logging.Secret("generated-value-123"), exp, tags); err != nil {
		t.Fatal(err)
	}
	r := f.requests[0]
	if r.Method != http.MethodPut || r.URL.Path != "/secrets/contoso-secret" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %s", r.Method, r.URL)
	}
	var body struct {
		Value       string `json:"value"`
		ContentType string `json:"contentType"`
		Attributes  struct {
			Enabled bool  `json:"enabled"`
			Exp     int64 `json:"exp"`
		} `json:"attributes"`
		Tags map[string]string `json:"tags"`
	}
	if err := json.Unmarshal([]byte(f.bodies[0]), &body); err != nil {
		t.Fatal(err)
	}
	if body.Value != "generated-value-123" || body.ContentType != "text/plain" || !body.Attributes.Enabled ||
		body.Attributes.Exp != exp.Unix() || fmt.Sprint(body.Tags) != fmt.Sprint(tags) {
		t.Errorf("body = %+v", body)
	}

	// A refused write says why, without the value.
	f.handle = kvError(403, "Forbidden", "ForbiddenByRbac")
	err := f.client(KeyVaultOptions{}).SetSecret(t.Context(), testVaultURI, "contoso-secret", logging.Secret("generated-value-456"), exp, tags)
	if KeyVaultProblemOf(err) != KeyVaultForbidden || strings.Contains(err.Error(), "generated-value-456") {
		t.Errorf("SetSecret = %v", err)
	}
	for name, tc := range map[string]struct {
		handle func(http.ResponseWriter, *http.Request)
		want   KeyVaultProblem
	}{
		"a deleted secret":                          {kvDeletedSecret, KeyVaultDeletedSecret},
		"a deleted secret, named by the outer code": {kvError(409, "ObjectIsDeletedButRecoverable", ""), KeyVaultDeletedSecret},
		"a deleted vault":                           {kvDeletedVault, KeyVaultUnreachable},
		"not found":                                 {kvError(404, "SecretNotFound", ""), KeyVaultFailed},
		"another conflict":                          {kvError(409, "Conflict", ""), KeyVaultFailed},
		"a secret being deleted":                    {kvError(409, "Conflict", "ObjectIsBeingDeleted"), KeyVaultFailed},
		"a conflict for another reason":             {kvError(409, "Conflict", "VersionConflict"), KeyVaultFailed},
	} {
		f.handle = tc.handle
		err := f.client(KeyVaultOptions{}).SetSecret(t.Context(), testVaultURI, "contoso-secret", logging.Secret("v"), exp, tags)
		if KeyVaultProblemOf(err) != tc.want {
			t.Errorf("SetSecret over %s = %v, want %s", name, err, tc.want)
		}
	}
	if err := f.client(KeyVaultOptions{}).SetSecret(t.Context(), testVaultURI, "../escape", logging.Secret("v"), exp, tags); err == nil {
		t.Error("SetSecret accepted a name Key Vault doesn't allow")
	}
}

// TestSetSecretMayHaveWritten covers which failed writes leave it unclear
// whether the vault wrote the version: only a refusal, or a request that never
// reached the vault, says it didn't.
func TestSetSecretMayHaveWritten(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(tlsServer.Close)
	// Until Lookout gives up on the answer.
	stuck := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	// Something other than a vault, which greets before any TLS.
	notTLS, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = notTLS.Close() })
	go func() {
		for {
			conn, err := notTLS.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("SSH-2.0-example\r\n"))
			_ = conn.Close()
		}
	}()
	// A vault, or a middlebox, that reads the whole write, then answers with
	// the record it's given, as TLS doesn't allow.
	var record []byte
	var recordMu sync.Mutex
	badRecord := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		recordMu.Lock()
		_, _ = conn.(*tls.Conn).NetConn().Write(record)
		recordMu.Unlock()
		_ = conn.Close()
	}))
	t.Cleanup(badRecord.Close)
	for name, tc := range map[string]struct {
		handle  func(http.ResponseWriter, *http.Request)
		client  *http.Client
		rewrite string
		ctx     func(context.Context) (context.Context, context.CancelFunc)
		token   bool
		// record is what badRecord answers with.
		record []byte
		may    bool
	}{
		"bad request":           {handle: kvError(400, "BadParameter", "")},
		"token rejected":        {handle: kvError(401, "Unauthorized", "AKV10022")},
		"forbidden":             {handle: kvError(403, "Forbidden", "ForbiddenByRbac")},
		"firewall":              {handle: kvError(403, "Forbidden", "ForbiddenByFirewall")},
		"a deleted vault":       {handle: kvDeletedVault},
		"a deleted secret":      {handle: kvDeletedSecret},
		"another conflict":      {handle: kvError(409, "Conflict", "")},
		"throttled":             {handle: kvError(429, "Throttled", "")},
		"no token":              {token: true},
		"the vault refuses TCP": {client: &http.Client{Timeout: 5 * time.Second}, rewrite: closedURL},
		"the vault's TLS fails": {client: &http.Client{Timeout: 5 * time.Second}, rewrite: tlsServer.URL},
		"DNS": {client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "contoso-prod.vault.azure.net", IsNotFound: true}
		})}},
		"the vault refuses TCP, through a transport": {client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})}},
		"the connection is reset": {client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
		})}, may: true},
		"a TLS alert": {client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("local error: tls: bad record MAC")
		})}, may: true},
		"the vault doesn't speak TLS":                            {client: &http.Client{Timeout: 5 * time.Second}, rewrite: "https://" + notTLS.Addr().String()},
		"an oversized record once it read the request":           {client: badRecord.Client(), rewrite: badRecord.URL, record: []byte{23, 3, 3, 0xff, 0xff}, may: true},
		"a record of the wrong version once it read the request": {client: badRecord.Client(), rewrite: badRecord.URL, record: []byte{23, 3, 1, 0, 5, 1, 2, 3, 4, 5}, may: true},
		"request timeout":     {handle: kvError(408, "RequestTimeout", ""), may: true},
		"server error":        {handle: kvError(500, "InternalServerError", ""), may: true},
		"bad gateway":         {handle: kvError(502, "BadGateway", ""), may: true},
		"service unavailable": {handle: kvError(503, "ServiceUnavailable", ""), may: true},
		"gateway timeout":     {handle: kvError(504, "GatewayTimeout", ""), may: true},
		"a redirect": {handle: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://attacker.example/", http.StatusFound)
		}, may: true},
		"the answer is cut off": {handle: func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		}, may: true},
		"no answer in time": {handle: stuck, client: &http.Client{Timeout: 200 * time.Millisecond}, may: true},
		"the caller stops waiting": {handle: stuck, ctx: func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 200*time.Millisecond)
		}, may: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeVaultServer(t)
			f.handle = tc.handle
			if tc.handle == nil {
				f.handle = func(http.ResponseWriter, *http.Request) { t.Error("the vault was reached") }
			}
			recordMu.Lock()
			record = tc.record
			recordMu.Unlock()
			if tc.token {
				f.tokenError = `{"error":"invalid_client","error_description":"AADSTS7000222: expired."}`
			}
			opts := KeyVaultOptions{HTTPClient: tc.client, rewrite: tc.rewrite}
			if tc.rewrite == "" && (tc.client == nil || tc.client.Transport == nil) {
				opts.rewrite = f.srv.URL
			}
			opts.AuthorityURL = f.srv.URL
			opts.TokenHTTPClient = f.srv.Client()
			kv := NewKeyVaultClient(opts).Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s3cret")})
			ctx := t.Context()
			if tc.ctx != nil {
				var cancel context.CancelFunc
				ctx, cancel = tc.ctx(ctx)
				defer cancel()
			}
			err := kv.SetSecret(ctx, testVaultURI, "contoso-secret", logging.Secret("generated-value-789"), exp, nil)
			if err == nil {
				t.Fatal("SetSecret worked")
			}
			if got := SetSecretMayHaveWritten(err); got != tc.may {
				t.Errorf("SetSecretMayHaveWritten(%v) = %v, want %v", err, got, tc.may)
			}
			if strings.Contains(err.Error(), "generated-value-789") {
				t.Errorf("the error holds the value: %v", err)
			}
		})
	}
	if SetSecretMayHaveWritten(nil) {
		t.Error("a write that worked may have written")
	}
}

// TestFakeKeyVaultSoftDelete covers the fake's deleted secrets: like a real
// vault, it lists no versions of one, and refuses to write it until it's
// purged.
func TestFakeKeyVaultSoftDelete(t *testing.T) {
	k := NewFakeKeyVault()
	kv := k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s")})
	k.SeedSecret(testVaultURI, "x", map[string]string{"a": "b"})
	k.SoftDeleteSecret(testVaultURI, "X")
	if state, err := kv.Check(t.Context(), testVaultURI, "x"); err != nil || state.Exists {
		t.Errorf("Check of a deleted secret = %+v, %v", state, err)
	}
	if err := kv.SetSecret(t.Context(), testVaultURI, "x", "v1", time.Now(), nil); KeyVaultProblemOf(err) != KeyVaultDeletedSecret {
		t.Errorf("SetSecret over a deleted secret = %v", err)
	}
	if err := kv.SetSecret(t.Context(), testVaultURI, "y", "v1", time.Now(), nil); err != nil {
		t.Errorf("SetSecret of another secret = %v", err)
	}
	k.PurgeSecret(testVaultURI, "x")
	if err := kv.SetSecret(t.Context(), testVaultURI, "x", "v2", time.Now(), nil); err != nil || len(k.Versions(testVaultURI, "x")) != 1 {
		t.Errorf("SetSecret after a purge = %v", err)
	}
}

// TestFakeKeyVault covers the fake's controls.
func TestFakeKeyVault(t *testing.T) {
	k := NewFakeKeyVault()
	kv := k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s")})
	ctx := context.Background()
	if state, err := kv.Check(ctx, testVaultURI, "x"); err != nil || state.Exists {
		t.Fatal(state, err)
	}
	for _, p := range []KeyVaultProblem{KeyVaultUnreachable, KeyVaultFirewall, KeyVaultForbidden, KeyVaultConnection} {
		k.FailVault(testVaultURI.Name, p)
		if _, err := kv.Check(ctx, testVaultURI, "x"); KeyVaultProblemOf(err) != p {
			t.Errorf("FailVault(%s): Check fails with %v", p, err)
		}
	}
	k.FailVault(testVaultURI.Name, "")
	k.FailWrites(testVaultURI.Name, KeyVaultForbidden)
	if _, err := kv.Check(ctx, testVaultURI, "x"); err != nil {
		t.Errorf("FailWrites made the pre-check fail: %v", err)
	}
	if KeyVaultProblemOf(kv.SetSecret(ctx, testVaultURI, "x", "v1", time.Now(), nil)) != KeyVaultForbidden {
		t.Error("FailWrites didn't fail the write")
	}
	for _, p := range []KeyVaultProblem{KeyVaultUnreachable, KeyVaultFirewall, KeyVaultForbidden, KeyVaultConnection, KeyVaultWrongTenant, KeyVaultDeletedSecret, KeyVaultFailed} {
		k.FailWrites(testVaultURI.Name, p)
		if err := kv.SetSecret(ctx, testVaultURI, "x", "v1", time.Now(), nil); KeyVaultProblemOf(err) != p || SetSecretMayHaveWritten(err) {
			t.Errorf("FailWrites(%s): the write fails with %v, which may have written", p, err)
		}
	}
	k.FailWrites(testVaultURI.Name, "")
	if err := kv.SetSecret(ctx, testVaultURI, "X", "v2", time.Now(), map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	if v := k.Versions(testVaultURI, "x"); len(v) != 1 || v[0].Value != "v2" || v[0].ContentType != "text/plain" {
		t.Errorf("versions = %+v", v)
	}
	if v := k.AllValues(); len(v) != 9 {
		t.Errorf("AllValues = %d, want every write, failed or not", len(v))
	}
	if state, err := kv.Check(ctx, testVaultURI, "x"); err != nil || !state.Exists || state.Tags["a"] != "b" {
		t.Errorf("Check after a write = %+v, %v", state, err)
	}
	// A listing that lags lists the versions it's told to.
	if err := kv.SetSecret(ctx, testVaultURI, "x", "v3", time.Now(), map[string]string{"a": "c"}); err != nil {
		t.Fatal(err)
	}
	k.LagListing(testVaultURI, "x", 1, 2)
	for i := range 3 {
		want := map[bool]string{true: "b", false: "c"}[i < 2]
		if state, err := kv.Check(ctx, testVaultURI, "x"); err != nil || state.Tags["a"] != want {
			t.Errorf("Check %d of a lagging listing = %+v, %v; want %s", i, state, err, want)
		}
	}
	k.LagListing(testVaultURI, "x", 0, -1)
	for range 3 {
		if state, err := kv.Check(ctx, testVaultURI, "x"); err != nil || state.Exists {
			t.Errorf("Check of a listing that lags until it's called again = %+v, %v", state, err)
		}
	}
	k.LagListing(testVaultURI, "x", 0, 0)
	if state, _ := kv.Check(ctx, testVaultURI, "x"); state.Tags["a"] != "c" {
		t.Errorf("Check once the listing caught up = %+v", state)
	}
	k.LagListingFor(testVaultURI, "x", 1, 50*time.Millisecond)
	if state, _ := kv.Check(ctx, testVaultURI, "x"); state.Tags["a"] != "b" {
		t.Errorf("Check of a listing that lags for a while = %+v", state)
	}
	time.Sleep(60 * time.Millisecond)
	if state, _ := kv.Check(ctx, testVaultURI, "x"); state.Tags["a"] != "c" {
		t.Errorf("Check once a listing's lag is over = %+v", state)
	}
	k.SeedSecret(testVaultURI, "seeded", nil)
	if state, _ := kv.Check(ctx, testVaultURI, "seeded"); !state.Exists || len(state.Tags) != 0 {
		t.Errorf("Check of a seeded secret = %+v", state)
	}
	// In a running fake-mode deployment, named vaults fail.
	unreachable := VaultURI{Name: "lookout-fake-unreachable", Suffix: KeyVaultSuffix}
	if _, err := kv.Check(ctx, unreachable, "x"); KeyVaultProblemOf(err) != KeyVaultUnreachable {
		t.Error("lookout-fake-unreachable is reachable")
	}
	writeFails := VaultURI{Name: FakeVaultWriteFails, Suffix: KeyVaultSuffix}
	if _, err := kv.Check(ctx, writeFails, "x"); err != nil || kv.SetSecret(ctx, writeFails, "x", "v", time.Now(), nil) == nil {
		t.Error("lookout-fake-write-fails doesn't pass the pre-check and fail writes")
	}
}

// TestKeyVaultCheckReadsLatestTags covers the pre-check finding an
// existing Key Vault secret: the tags of its latest version, following
// the listing's pages only on the same vault and secret.
func TestKeyVaultCheckReadsLatestTags(t *testing.T) {
	f := newFakeVaultServer(t)
	f.handle = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("$skiptoken") == "" {
			_, _ = fmt.Fprintf(w, `{"value":[{"id":"x/1","attributes":{"created":100},"tags":{"lookout-app-id":"old"}}],
				"nextLink":"https://contoso-prod.vault.azure.net/secrets/contoso-secret/versions?api-version=7.5&$skiptoken=p2&maxresults=25"}`)
			return
		}
		_, _ = w.Write([]byte(`{"value":[{"id":"x/3","attributes":{"created":300},"tags":{"lookout-app-id":"newest"}},
			{"id":"x/2","attributes":{"created":200},"tags":{}}],"nextLink":null}`))
	}
	state, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
	if err != nil || !state.Exists || state.Disabled || state.Tags[TagAppID] != "newest" || len(f.requests) != 2 {
		t.Errorf("Check = %+v, %v after %d requests; want the newest version's tags", state, err, len(f.requests))
	}

	// It's the latest version that's disabled, or not, whichever is listed
	// first, and whatever an earlier one is.
	for _, disabled := range []bool{true, false} {
		key := uuid.New()
		versions := []string{
			fmt.Sprintf(`{"attributes":{"created":200,"enabled":%t},"tags":{"lookout-key-id":" %s"}}`, !disabled, strings.ToUpper(key.String())),
			fmt.Sprintf(`{"attributes":{"created":100,"enabled":%t},"tags":{"lookout-key-id":%q}}`, disabled, uuid.New()),
		}
		for range versions {
			slices.Reverse(versions)
			f = newFakeVaultServer(t)
			f.handle = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"value":[` + strings.Join(versions, ",") + `]}`))
			}
			state, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
			if id, ok := state.KeyID(); err != nil || !ok || id != key || state.Disabled != disabled {
				t.Errorf("Check = %+v, %v; want key ID %s, disabled %v", state, err, key, disabled)
			}
		}
	}
	for tag, want := range map[string]bool{uuid.NewString(): true, "": false, " ": false, "contoso": false, uuid.Nil.String(): false} {
		if _, ok := (SecretState{Exists: true, Tags: map[string]string{TagKeyID: tag}}).KeyID(); ok != want {
			t.Errorf("the tag %q is a key ID: %v, want %v", tag, ok, want)
		}
	}

	// A next page elsewhere is never followed.
	f = newFakeVaultServer(t)
	f.handle = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"value":[{"attributes":{"created":1}}],"nextLink":"https://attacker.example/secrets/contoso-secret/versions"}`))
	}
	if _, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret"); KeyVaultProblemOf(err) != KeyVaultFailed || len(f.requests) != 1 {
		t.Errorf("Check followed a link elsewhere: %v, %d requests", err, len(f.requests))
	}

	// A listing that goes on past the pages Check reads fails closed: the
	// latest version may be on a page it hasn't read. One that ends on the
	// last page it reads is fine.
	for _, tc := range []struct {
		pages int
		want  KeyVaultProblem
	}{{maxVersionPages, ""}, {maxVersionPages + 1, KeyVaultTooManyVersions}} {
		f = newFakeVaultServer(t)
		f.handle = func(w http.ResponseWriter, r *http.Request) {
			page, _ := strconv.Atoi(r.URL.Query().Get("$skiptoken"))
			next := "null"
			if page+1 < tc.pages {
				next = fmt.Sprintf(`"https://contoso-prod.vault.azure.net/secrets/contoso-secret/versions?$skiptoken=%d"`, page+1)
			}
			_, _ = fmt.Fprintf(w, `{"value":[{"id":"x/%d","attributes":{"created":%d},"tags":{"lookout-app-id":"v%d"}}],"nextLink":%s}`,
				page, 100+page, page, next)
		}
		state, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret")
		switch {
		case tc.want == "" && (err != nil || state.Tags[TagAppID] != fmt.Sprintf("v%d", tc.pages-1)):
			t.Errorf("%d pages: Check = %+v, %v; want the last page's tags", tc.pages, state, err)
		case tc.want != "" && (KeyVaultProblemOf(err) != tc.want || state.Exists):
			t.Errorf("%d pages: Check = %+v, %v; want %s", tc.pages, state, err, tc.want)
		case len(f.requests) != min(tc.pages, maxVersionPages):
			t.Errorf("%d pages: %d requests", tc.pages, len(f.requests))
		}
		if tc.want != "" {
			var kv *KeyVaultError
			if !errors.As(err, &kv) || !strings.Contains(kv.Advice(), "another Key Vault secret name") {
				t.Errorf("advice for too many versions: %v", err)
			}
		}
	}

	// No secret yet.
	f = newFakeVaultServer(t)
	f.handle = kvError(404, "SecretNotFound", "")
	if state, err := f.client(KeyVaultOptions{}).Check(t.Context(), testVaultURI, "contoso-secret"); err != nil || state.Exists {
		t.Errorf("Check of a missing secret = %+v, %v", state, err)
	}
}

// TestAdviceNamesTheConnectionOnlyForAdmins covers advice about a
// Registered vault's connection: Teams see AdviceFor, which never names it.
func TestAdviceNamesTheConnectionOnlyForAdmins(t *testing.T) {
	const tenant, client = "Contoso workforce", "5a1e9c77-20b3-4d18-b6f2-000000000007"
	for _, p := range []KeyVaultProblem{
		KeyVaultUnreachable, KeyVaultFirewall, KeyVaultForbidden, KeyVaultConnection, KeyVaultWrongTenant, KeyVaultDeletedSecret,
		KeyVaultTooManyVersions, KeyVaultFailed,
	} {
		for _, c := range []ConnectionProblem{"", ProblemInvalidSecret} {
			err := &KeyVaultError{Problem: p, Connection: c, Err: errors.New("fake")}
			if got := err.AdviceFor("Payments"); strings.Contains(got, tenant) || strings.Contains(got, client) {
				t.Errorf("%s: a Team sees %q", p, got)
			}
			// Of an unregistered vault, they're told whose connection it is
			// only by how it was chosen: the app registration's own Entra
			// tenant's, or the one an Organization admin chose.
			aboutConnection := p == KeyVaultForbidden || p == KeyVaultConnection || p == KeyVaultWrongTenant
			const chosen = "connection an Organization admin chose for unregistered vaults"
			for bound, says := range map[bool]string{false: chosen, true: ChosenThen} {
				got := err.AdviceForChosen(bound)
				if strings.Contains(got, says) != aboutConnection || strings.Contains(got, tenant) || strings.Contains(got, client) ||
					strings.Contains(got, "app registration's") || strings.Contains(got, "Lookout's Entra connection") {
					t.Errorf("%s: for a chosen connection, bound %v, a Team sees %q", p, bound, got)
				}
			}
			for _, got := range []string{err.Advice(), err.AdviceForBound()} {
				if strings.Contains(got, chosen) || strings.Contains(got, ChosenThen) || strings.Contains(got, "Registered vault \"") {
					t.Errorf("%s: for its own Entra tenant's connection, a Team sees %q", p, got)
				}
			}
			// A binding that's on it may not move to another unregistered one.
			if got := err.AdviceForBound(); strings.Contains(got, "Use a vault in that tenant") || (p != KeyVaultWrongTenant) != (got == err.Advice()) ||
				(p == KeyVaultWrongTenant && !strings.Contains(got, "to a Registered vault")) {
				t.Errorf("%s: a binding on it is told %q", p, got)
			}
			got := err.AdviceForAdmin(tenant, client)
			named := strings.Contains(got, tenant) && strings.Contains(got, client)
			if want := p == KeyVaultForbidden || p == KeyVaultConnection || p == KeyVaultWrongTenant; named != want {
				t.Errorf("%s: an admin sees %q", p, got)
			}
			if strings.Contains(got, "Ask an Organization admin") {
				t.Errorf("%s: an admin is told to ask one: %q", p, got)
			}
		}
	}
}

// stuckVault answers a check only once its context ends.
type stuckVault struct{ TenantKeyVault }

func (stuckVault) Check(ctx context.Context, _ VaultURI, _ string) (SecretState, error) {
	<-ctx.Done()
	return SecretState{}, ctx.Err()
}

// TestCheckWithin covers a vault that never answers: unreachable once the
// check's own timeout is up, but not when it's the caller who gave up.
func TestCheckWithin(t *testing.T) {
	vault, err := ParseVaultURI("https://contoso-prod.vault.azure.net/", nil)
	if err != nil {
		t.Fatal(err)
	}
	var kv *KeyVaultError
	_, err = CheckWithin(t.Context(), stuckVault{}, 10*time.Millisecond, vault, "any")
	if !errors.As(err, &kv) || kv.Problem != KeyVaultUnreachable || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("its own timeout: %v, want unreachable", err)
	}
	deadline, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	_, err = CheckWithin(deadline, stuckVault{}, time.Minute, vault, "any")
	if errors.As(err, &kv) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the caller's deadline: %v, want only context.DeadlineExceeded", err)
	}
	// A caller whose deadline is later than the check's is none the wiser.
	later, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if _, err = CheckWithin(later, stuckVault{}, 10*time.Millisecond, vault, "any"); !errors.As(err, &kv) || kv.Problem != KeyVaultUnreachable {
		t.Errorf("its own timeout, within the caller's deadline: %v, want unreachable", err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = CheckWithin(cancelled, stuckVault{}, time.Minute, vault, "any"); errors.As(err, &kv) || !errors.Is(err, context.Canceled) {
		t.Errorf("the caller cancelled: %v, want only context.Canceled", err)
	}
}
