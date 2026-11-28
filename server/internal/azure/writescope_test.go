package azure

// Write scope: what Lookout's Azure clients can change. Key Vault: only
// new versions of a secret, never a delete, purge or recover. Graph: only
// addPassword and removePassword. Adding a method to either interface, or
// an HTTP call of another kind, fails these tests on purpose, so the change
// gets a security review.

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

func methodNames(t reflect.Type) []string {
	var out []string
	for m := range t.Methods() {
		out = append(out, m.Name)
	}
	slices.Sort(out)
	return out
}

// TestKeyVaultCanOnlyCheckAndSet pins what Lookout can do to a Key Vault:
// read a secret's version listing (Check) and add a version (SetSecret).
// CheckToken does nothing to one: it only asks Entra for a token
// (TestCheckTokenCallsNoVault). Lookout never deletes, purges or recovers Key Vault data (Key Vault
// setup docs: soft-delete and purge protection can stay on).
func TestKeyVaultCanOnlyCheckAndSet(t *testing.T) {
	if got := methodNames(reflect.TypeFor[KeyVault]()); !slices.Equal(got, []string{"Tenant"}) {
		t.Errorf("KeyVault methods = %v", got)
	}
	if got := methodNames(reflect.TypeFor[TenantKeyVault]()); !slices.Equal(got, []string{"Check", "CheckToken", "SetSecret"}) {
		t.Errorf("TenantKeyVault methods = %v, want only Check, SetSecret and CheckToken: a new one needs a security review, and this test updated", got)
	}
}

// TestGraphWritesOnlyPasswords pins what Lookout can do through Graph:
// every TenantGraph method reads, except addPassword and removePassword.
func TestGraphWritesOnlyPasswords(t *testing.T) {
	want := []string{
		"AddPassword", "AllOwners", "Application", "ApplicationByAppID", "Applications", "ApplicationsDelta",
		"CheckToken", "HasServicePrincipal", "Owners", "PasswordLifetime", "Permissions", "ProbeDelta", "RemovePassword",
	}
	if got := methodNames(reflect.TypeFor[TenantGraph]()); !slices.Equal(got, want) {
		t.Errorf("TenantGraph methods = %v, want %v: a new one needs a security review, and this test updated", got, want)
	}
}

// recordedRequest is one request a test server saw.
type recordedRequest struct{ method, path string }

func (r recordedRequest) String() string { return r.method + " " + r.path }

// TestKeyVaultClientNeverDeletes runs every KeyVaultClient method against a
// vault that answers each way a vault can, and checks the only requests
// are GET /secrets/{name}/versions and PUT /secrets/{name}.
func TestKeyVaultClientNeverDeletes(t *testing.T) {
	answers := map[string]func(http.ResponseWriter, *http.Request){
		"ok": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet && r.URL.Query().Get("$skiptoken") == "" {
				_, _ = w.Write([]byte(`{"value":[{"attributes":{"created":1},"tags":{}}],
					"nextLink":"https://contoso-prod.vault.azure.net/secrets/contoso-secret/versions?$skiptoken=2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[]}`))
		},
		"not found": kvError(404, "SecretNotFound", ""),
		"deleted":   kvDeletedSecret,
		"forbidden": kvError(403, "Forbidden", "ForbiddenByRbac"),
		"firewall":  kvError(403, "Forbidden", "ForbiddenByFirewall"),
		"token":     kvError(401, "Unauthorized", "AKV10022"),
		"server":    kvError(500, "InternalServerError", ""),
		"throttled": kvError(429, "Throttled", ""),
		"conflict":  kvError(409, "Conflict", ""),
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/deletedsecrets/contoso-secret", http.StatusTemporaryRedirect)
		},
		"bad listing": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`not json`)) },
	}
	var seen []recordedRequest
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			f := newFakeVaultServer(t)
			f.handle = answer
			kv := f.client(KeyVaultOptions{})
			_ = kv.CheckToken(t.Context())
			_, _ = kv.Check(t.Context(), testVaultURI, "contoso-secret")
			_ = kv.SetSecret(t.Context(), testVaultURI, "contoso-secret", logging.Secret("v"), time.Now().Add(time.Hour), map[string]string{TagAppID: "a"})
			for _, r := range f.requests {
				seen = append(seen, recordedRequest{r.Method, r.URL.Path})
			}
		})
	}
	if len(seen) == 0 {
		t.Fatal("no vault requests")
	}
	for _, r := range seen {
		switch r {
		case recordedRequest{http.MethodGet, "/secrets/contoso-secret/versions"}, recordedRequest{http.MethodPut, "/secrets/contoso-secret"}:
		default:
			t.Errorf("the Key Vault client made %s", r)
		}
	}
}

// TestCheckTokenCallsNoVault covers CheckToken, whether or not Entra gives a
// token: its one request is the token request, a POST to the connection's own
// Entra tenant's token endpoint for the fixed Key Vault scope, and nothing
// else, at Entra or anywhere.
func TestCheckTokenCallsNoVault(t *testing.T) {
	for name, status := range map[string]int{"a token": http.StatusOK, "no token": http.StatusUnauthorized, "a redirect": http.StatusTemporaryRedirect} {
		t.Run(name, func(t *testing.T) {
			var seen []recordedRequest
			var form url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				seen, form = append(seen, recordedRequest{r.Method, r.URL.Path}), r.PostForm
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
				if status == http.StatusOK {
					_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
					return
				}
				_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"AADSTS7000215"}`))
			}))
			t.Cleanup(srv.Close)
			vault := &recordingTransport{}
			k := NewKeyVaultClient(KeyVaultOptions{
				AuthorityURL: srv.URL, HTTPClient: &http.Client{Transport: vault}, TokenHTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
			})
			err := k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret"}).CheckToken(t.Context())
			if (err == nil) != (status == http.StatusOK) {
				t.Errorf("CheckToken = %v", err)
			}
			want := []recordedRequest{{http.MethodPost, "/" + testTenant.String() + "/oauth2/v2.0/token"}}
			if !slices.Equal(seen, want) {
				t.Errorf("CheckToken made %v, want only %v", seen, want)
			}
			if form.Get("grant_type") != "client_credentials" || form.Get("scope") != "https://vault.azure.net/.default" || form.Get("client_id") != testClient.String() {
				t.Errorf("the token request asked for %v", form)
			}
			if vault.requests != 0 {
				t.Errorf("CheckToken made %d requests with the client that calls vaults", vault.requests)
			}
		})
	}
}

// recordingTransport counts the requests it's given, and makes none.
type recordingTransport struct{ requests int }

func (r *recordingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.requests++
	return nil, http.ErrServerClosed
}

// TestCheckTokenIsNeverCached covers CheckToken after a token for the same
// connection was cached, as a vault call does: it asks Entra again, so it
// proves the client secret works now.
func TestCheckTokenIsNeverCached(t *testing.T) {
	f := newFakeVaultServer(t)
	f.handle = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"value":[]}`)) }
	kv := f.client(KeyVaultOptions{})
	if _, err := kv.Check(t.Context(), testVaultURI, "contoso-secret"); err != nil {
		t.Fatal(err)
	}
	if err := kv.CheckToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.tokenError = `{"error":"invalid_client","error_description":"AADSTS7000222: expired"}`
	if err := kv.CheckToken(t.Context()); ProblemOf(err) != ProblemSecretExpired {
		t.Errorf("CheckToken with an expired client secret = %v", err)
	}
	// The vault call still uses the token it has.
	if _, err := kv.Check(t.Context(), testVaultURI, "contoso-secret"); err != nil {
		t.Errorf("Check = %v", err)
	}
}

// TestGraphClientWritesOnlyPasswords runs every TenantGraph method against
// a Graph that answers each way Graph can, and checks every request is a
// GET, except POSTs to addPassword and removePassword: never a PATCH,
// PUT, DELETE or any other POST.
func TestGraphClientWritesOnlyPasswords(t *testing.T) {
	app := uuid.MustParse("66666666-ffff-4fff-8fff-666666666666")
	for _, status := range []int{200, 204, 400, 403, 404, 409, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var mu sync.Mutex
			var seen []recordedRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
					_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
					return
				}
				mu.Lock()
				seen = append(seen, recordedRequest{r.Method, strings.TrimPrefix(r.URL.Path, "/v1.0")})
				mu.Unlock()
				w.WriteHeader(status)
				if status >= 300 {
					_, _ = w.Write([]byte(`{"error":{"code":"Some_Error","message":"no"}}`))
					return
				}
				// One answer that decodes, more or less, as every read and
				// as addPassword's result.
				_, _ = fmt.Fprintf(w, `{"value":[],"@odata.deltaLink":"https://graph.invalid/delta","id":%q,"appId":%q,
					"appOwnerOrganizationId":%q,"appRoles":[],"isEnabled":false,"keyId":%q,"secretText":"generated","displayName":"x"}`,
					app, app, testTenant, uuid.New())
			}))
			t.Cleanup(srv.Close)
			g := NewGraphClient(GraphOptions{
				AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0", MaxRetries: 1,
				sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
			})
			tg := g.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s3cret")})
			ctx := t.Context()
			_ = tg.CheckToken(ctx)
			_, _ = tg.Permissions(ctx)
			_, _ = tg.ApplicationsDelta(ctx, "")
			_, _ = tg.ApplicationsDelta(ctx, srv.URL+"/v1.0/applications/delta?$deltatoken=1")
			_, _ = tg.Application(ctx, app)
			_, _ = tg.ApplicationByAppID(ctx, app)
			_, _ = tg.Applications(ctx)
			_ = tg.ProbeDelta(ctx)
			_, _ = tg.Owners(ctx, app)
			_, _ = tg.AllOwners(ctx)
			_, _ = tg.PasswordLifetime(ctx)
			_, _ = tg.HasServicePrincipal(ctx, app)
			_, _ = tg.AddPassword(ctx, app, "Lookout: x", time.Now().Add(time.Hour))
			_ = tg.RemovePassword(ctx, app, uuid.New())
			if len(seen) == 0 {
				t.Fatal("no Graph requests")
			}
			for _, r := range seen {
				switch {
				case r.method == http.MethodGet:
				case r.method == http.MethodPost && (r.path == "/applications/"+app.String()+"/addPassword" || r.path == "/applications/"+app.String()+"/removePassword"):
				default:
					t.Errorf("the Graph client made %s", r)
				}
			}
		})
	}
}

// serverRoot is the Go module's root, from this package's directory.
const serverRoot = "../.."

// azureDir is this package's directory, as goFiles names its files.
var azureDir = filepath.Join(serverRoot, "internal", "azure")

// goFiles parses every non-test Go file under dir.
func goFiles(t *testing.T, dir string) (*token.FileSet, map[string]*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		files[path] = f
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files under %s", dir)
	}
	return fset, files
}

// outboundDirs are the only packages that may build outbound HTTP
// requests or clients: the Azure clients and their fakes (Graph and Key
// Vault), the Mail connection's Graph sendMail client, and Entra sign-in's
// OpenID Connect client (discovery, signing keys and the code exchange).
// Code anywhere else that calls out over HTTP could reach Key Vault or
// Graph past the clients these tests pin.
var outboundDirs = []string{
	azureDir,
	filepath.Join(serverRoot, "internal", "mail"),
	filepath.Join(serverRoot, "internal", "auth"),
}

// inboundDirs handle Lookout's own API's requests: the generated router,
// whose routes name every method the API serves, and the handlers, which
// tell safe methods (GET, HEAD, OPTIONS) from unsafe ones for CSRF. They
// name methods of requests they receive, never of ones they send: the
// outbound rule already stops them sending any.
var inboundDirs = []string{
	filepath.Join(serverRoot, "internal", "api"),
	filepath.Join(serverRoot, "internal", "httpapi"),
}

// outboundHTTP are the net/http names that build an outbound request or
// client.
var outboundHTTP = []string{
	"NewRequest", "NewRequestWithContext", "Client", "DefaultClient", "Get", "Head", "Post", "PostForm",
	"Transport", "DefaultTransport", "RoundTripper",
}

// importNames are the names file f imports path under: none if it doesn't,
// several if it imports it more than once.
func importNames(f *ast.File, path string) []string {
	var out []string
	for _, imp := range f.Imports {
		if imp.Path.Value != `"`+path+`"` {
			continue
		}
		if imp.Name != nil {
			out = append(out, imp.Name.Name)
		} else {
			out = append(out, path[strings.LastIndex(path, "/")+1:])
		}
	}
	return out
}

// TestNoCodeReachesAKeyVaultDelete scans every non-test Go file of the
// server for anything that could delete Key Vault data
// (scanKeyVaultDeletes).
func TestNoCodeReachesAKeyVaultDelete(t *testing.T) {
	fset, files := goFiles(t, serverRoot)
	violations, outboundSeen := scanKeyVaultDeletes(fset, files)
	for _, v := range violations {
		t.Error(v)
	}
	// The scan sees the clients it allows, so it's looking in the right
	// places.
	for _, d := range outboundDirs {
		if !outboundSeen[d] {
			t.Errorf("no outbound HTTP found in %s: the scan or outboundDirs is out of date", d)
		}
	}
}

// TestScanKeyVaultDeletesSelfTest runs the scan over planted code: it
// catches a DELETE request built in a package that may call out, whether
// by http.MethodDelete, an uppercase method string, or any string passed
// as http.NewRequest's method; and it ignores a word like "delete" that
// isn't an HTTP method, such as a setting's value.
func TestScanKeyVaultDeletesSelfTest(t *testing.T) {
	mailDir := filepath.Join(serverRoot, "internal", "mail")
	for _, c := range []struct {
		what, src string
		flagged   bool
	}{
		{"http.MethodDelete passed to NewRequestWithContext", `package mail
import "net/http"
func f(ctx context.Context, vault, name string) { http.NewRequestWithContext(ctx, http.MethodDelete, vault+"secrets/"+name, nil) }`, true},
		{"an uppercase method string", `package mail
const m = "DELETE"`, true},
		{"a lowercase string as NewRequest's method", `package mail
import "net/http"
func f(u string) { http.NewRequest("delete", u, nil) }`, true},
		{"a lowercase string as NewRequestWithContext's method", `package mail
import h "net/http"
func f(ctx context.Context, u string) { h.NewRequestWithContext(ctx, "Delete", u, nil) }`, true},
		{"a setting's value", `package mail
type Handling string
const Delete Handling = "delete"`, false},
		{"a GET", `package mail
import "net/http"
func f(ctx context.Context, u string) { http.NewRequestWithContext(ctx, http.MethodGet, u, nil) }`, false},
	} {
		fset := token.NewFileSet()
		path := filepath.Join(mailDir, "planted.go")
		f, err := parser.ParseFile(fset, path, c.src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		violations, _ := scanKeyVaultDeletes(fset, map[string]*ast.File{path: f})
		if got := len(violations) > 0; got != c.flagged {
			t.Errorf("%s: flagged %v (%v), want %v", c.what, got, violations, c.flagged)
		}
	}
}

// scanKeyVaultDeletes reports, in files, anything that could delete Key
// Vault data, and which outboundDirs it saw outbound HTTP in:
//
//   - a URL path of Key Vault's delete, purge or recover operations;
//   - an outbound HTTP request or client, or a client credentials token
//     source, outside outboundDirs;
//   - an HTTP method other than GET, POST, PUT and PATCH anywhere but the
//     inbound API packages (inboundDirs), and in this package other than
//     GET, POST and PUT: an http.Method constant, an uppercase method
//     string such as "DELETE", or any string passed as the method of
//     http.NewRequest or http.NewRequestWithContext. A lowercase word such
//     as a setting's "delete" isn't one;
//   - in this package, a vault request (do) that isn't a GET, or a PUT of
//     /secrets/{name}, or a Graph POST (post) to anything but addPassword
//     or removePassword.
func scanKeyVaultDeletes(fset *token.FileSet, files map[string]*ast.File) ([]string, map[string]bool) {
	var violations []string
	errorf := func(format string, args ...any) { violations = append(violations, fmt.Sprintf(format, args...)) }
	forbidden := []string{"deletedsecrets", "/purge", "/recover", "/backup", "/restore"}
	unsafeMethods := []string{`"DELETE"`, `"PATCH"`, `"PURGE"`, `"HEAD"`, `"OPTIONS"`, `"TRACE"`, `"CONNECT"`}
	outboundSeen := map[string]bool{}
	for path, f := range files {
		dir := filepath.Dir(path)
		inAzure := dir == azureDir
		inRouter := slices.Contains(inboundDirs, dir)
		mayCallOut := slices.Contains(outboundDirs, dir)
		httpNames := importNames(f, "net/http")
		if len(importNames(f, "golang.org/x/oauth2/clientcredentials")) > 0 && !mayCallOut {
			errorf("%s: imports clientcredentials, which fetches tokens over HTTP, outside the packages that may call out", path)
		}
		methods := []string{"MethodGet", "MethodPost", "MethodPut", "MethodPatch"}
		literals := []string{`"GET"`, `"POST"`, `"PUT"`, `"PATCH"`}
		if inAzure {
			methods, literals = methods[:3], literals[:3]
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Kind != token.STRING {
					return true
				}
				s := strings.ToLower(n.Value)
				for _, bad := range forbidden {
					if strings.Contains(s, bad) {
						errorf("%s: string %s names a Key Vault operation Lookout must never call", fset.Position(n.Pos()), n.Value)
					}
				}
				// Only an uppercase method name: HTTP methods are case
				// sensitive, and Go's own are uppercase.
				if !inRouter && slices.Contains(unsafeMethods, n.Value) && !slices.Contains(literals, n.Value) {
					errorf("%s: HTTP method %s", fset.Position(n.Pos()), n.Value)
				}
			case *ast.SelectorExpr:
				x, ok := n.X.(*ast.Ident)
				if !ok || !slices.Contains(httpNames, x.Name) {
					return true
				}
				if strings.HasPrefix(n.Sel.Name, "Method") && !inRouter && !slices.Contains(methods, n.Sel.Name) {
					errorf("%s: http.%s: Lookout only makes GET, POST, PUT and PATCH requests, and its Azure clients only GET, POST and PUT",
						fset.Position(n.Pos()), n.Sel.Name)
				}
				if slices.Contains(outboundHTTP, n.Sel.Name) {
					if !mayCallOut {
						errorf("%s: http.%s outside the packages that may call out over HTTP (outboundDirs): add the package there only after a security review",
							fset.Position(n.Pos()), n.Sel.Name)
					}
					outboundSeen[dir] = true
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				// A string passed as http.NewRequest's method, whatever its
				// case.
				if x, ok := sel.X.(*ast.Ident); ok && slices.Contains(httpNames, x.Name) && !inRouter {
					arg := -1
					switch sel.Sel.Name {
					case "NewRequest":
						arg = 0
					case "NewRequestWithContext":
						arg = 1
					}
					if arg >= 0 && len(n.Args) > arg {
						if lit, ok := n.Args[arg].(*ast.BasicLit); ok && lit.Kind == token.STRING && !slices.Contains(literals, strings.ToUpper(lit.Value)) {
							errorf("%s: HTTP method %s passed to http.%s", fset.Position(lit.Pos()), lit.Value, sel.Sel.Name)
						}
					}
				}
				if !inAzure {
					return true
				}
				switch sel.Sel.Name {
				case "do":
					// do(ctx, vault, method, path, ...)
					if len(n.Args) < 4 {
						return true
					}
					m, ok := n.Args[2].(*ast.SelectorExpr)
					if !ok || (m.Sel.Name != "MethodGet" && m.Sel.Name != "MethodPut") {
						errorf("%s: a vault request that isn't a GET or a PUT", fset.Position(n.Pos()))
					}
					if ok && m.Sel.Name == "MethodPut" && !startsWithLiteral(n.Args[3], `"/secrets/"`) {
						errorf("%s: a PUT to something other than /secrets/{name}", fset.Position(n.Pos()))
					}
				case "post":
					// post(ctx, path, body, out)
					if len(n.Args) < 2 {
						return true
					}
					if !endsWithLiteral(n.Args[1], `"/addPassword"`) && !endsWithLiteral(n.Args[1], `"/removePassword"`) {
						errorf("%s: a Graph POST to something other than addPassword or removePassword", fset.Position(n.Pos()))
					}
				}
			}
			return true
		})
	}
	return violations, outboundSeen
}

// startsWithLiteral reports whether e is, or is a concatenation that
// starts with, the string literal lit.
func startsWithLiteral(e ast.Expr, lit string) bool {
	for {
		switch x := e.(type) {
		case *ast.BasicLit:
			return x.Value == lit
		case *ast.BinaryExpr:
			e = x.X
		default:
			return false
		}
	}
}

// endsWithLiteral reports whether e is, or is a concatenation that ends
// with, the string literal lit.
func endsWithLiteral(e ast.Expr, lit string) bool {
	for {
		switch x := e.(type) {
		case *ast.BasicLit:
			return x.Value == lit
		case *ast.BinaryExpr:
			e = x.Y
		default:
			return false
		}
	}
}

// TestVaultURIOnlyFromParse checks that no non-test code builds a VaultURI
// itself, outside ParseVaultURI: every one Lookout calls has passed the
// allow-list. It catches composite literals, not a zero value whose
// fields are set one by one; review those by hand.
func TestVaultURIOnlyFromParse(t *testing.T) {
	fset, files := goFiles(t, serverRoot)
	for path, f := range files {
		inAzure := filepath.Dir(path) == azureDir
		for _, decl := range f.Decls {
			fn, isFunc := decl.(*ast.FuncDecl)
			if isFunc && inAzure && fn.Name.Name == "ParseVaultURI" && fn.Recv == nil {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				lit, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				switch typ := lit.Type.(type) {
				case *ast.Ident:
					if inAzure && typ.Name == "VaultURI" {
						t.Errorf("%s: a VaultURI built outside ParseVaultURI", fset.Position(lit.Pos()))
					}
				case *ast.SelectorExpr:
					if x, ok := typ.X.(*ast.Ident); ok && x.Name == "azure" && typ.Sel.Name == "VaultURI" {
						t.Errorf("%s: an azure.VaultURI built outside ParseVaultURI", fset.Position(lit.Pos()))
					}
				}
				return true
			})
		}
	}
}

// FuzzParseVaultURI checks that whatever ParseVaultURI accepts is exactly
// https://<vault name>.<allowed suffix>/, that net/url reads the same host
// from it, and that it parses to itself again.
func FuzzParseVaultURI(f *testing.F) {
	extra := []string{"vault.azure.cn"}
	for _, seed := range []string{
		"https://contoso-prod.vault.azure.net/", "https://contoso-prod.vault.azure.net", "HTTPS://Contoso.VAULT.AZURE.NET",
		"https://contoso.vault.azure.net./", "https://contoso.vault.azure.net%2e/", "https://contoso%2evault.azure.net/",
		"https://xn--cntoso-hya.vault.azure.net/", "https://cöntoso.vault.azure.net/", "https://contoso.vault.azure.net\\@attacker.example/",
		"https://contoso.vault.azure.net@attacker.example/", "https://attacker.example#.vault.azure.net/", "https://contoso .vault.azure.net/",
		"https://contoso.vault.azure.net.attacker.example/", "https://contoso.vault.azure.cn/", "https://contoso.VAULT.azure.cn/",
		"https://contoso.vault.azure.net/%2e%2e/", "https://contoso.vault.azure.net:443/", " https://contoso.vault.azure.net/\n",
		"https://contoso.vault.azure.net?x", "https://[::1].vault.azure.net/", "https://contoso.vault.azure.net/.",
	} {
		f.Add(seed)
	}
	name := regexp.MustCompile(`^[a-z][a-z0-9-]{1,22}[a-z0-9]$`)
	f.Fuzz(func(t *testing.T, raw string) {
		v, err := ParseVaultURI(raw, extra)
		if err != nil {
			return
		}
		if !slices.Contains(append([]string{KeyVaultSuffix}, extra...), v.Suffix) {
			t.Fatalf("ParseVaultURI(%q) accepted suffix %q", raw, v.Suffix)
		}
		if !name.MatchString(v.Name) || strings.Contains(v.Name, "--") {
			t.Fatalf("ParseVaultURI(%q) accepted name %q", raw, v.Name)
		}
		s := v.String()
		if s != "https://"+v.Name+"."+v.Suffix+"/" {
			t.Fatalf("ParseVaultURI(%q).String() = %q", raw, s)
		}
		u, err := url.Parse(s)
		if err != nil || u.Hostname() != v.Host() || u.Port() != "" || u.User != nil || u.Path != "/" || u.RawQuery != "" {
			t.Fatalf("ParseVaultURI(%q) = %q, which net/url reads as host %q (%v)", raw, s, u.Hostname(), err)
		}
		again, err := ParseVaultURI(s, extra)
		if err != nil || again != v {
			t.Fatalf("ParseVaultURI(%q) = %q, which parses again as %q, %v", raw, s, again, err)
		}
	})
}

// The module root really is where serverRoot says.
func TestServerRoot(t *testing.T) {
	if _, err := os.Stat(filepath.Join(serverRoot, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s: %v", serverRoot, err)
	}
}
