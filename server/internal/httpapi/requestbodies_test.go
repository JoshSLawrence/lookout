package httpapi_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/oapi-codegen/runtime"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
)

// TestEveryRequestBodyHasASchema: the decoder checks each request body
// against the schema in openapi.yaml that its generated type is named after,
// so each *JSONRequestBody type must be another name for a type of a
// schema's name. A body decoded as any other type is refused, rather than
// let through unchecked.
func TestEveryRequestBodyHasASchema(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "../api/api.gen.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	bodies := 0
	ast.Inspect(file, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || !strings.HasSuffix(ts.Name.Name, "JSONRequestBody") {
			return true
		}
		bodies++
		of, ok := ts.Type.(*ast.Ident)
		if !ts.Assign.IsValid() || !ok {
			t.Errorf("%s isn't another name for a schema's type, so its body can't be checked against openapi.yaml: give the request body a schema in components", ts.Name.Name)
			return false
		}
		if spec.Components.Schemas[of.Name] == nil {
			t.Errorf("%s is %s, which openapi.yaml has no schema of that name for, so its body can't be checked against openapi.yaml", ts.Name.Name, of.Name)
		}
		return false
	})
	if bodies < 50 {
		t.Fatalf("found only %d request body types, so the walk of api.gen.go is probably broken", bodies)
	}

	for what, into := range map[string]any{
		"a struct of no schema": new(struct {
			Name string `json:"name"`
		}),
		"a map": new(map[string]any),
	} {
		err := runtime.JSONUnmarshalRead(strings.NewReader(`{"name": "x"}`), into)
		if err == nil || !strings.Contains(err.Error(), "openapi.yaml has no schema for a request body") {
			t.Errorf("decoding into %s: %v, want it refused for having no schema", what, err)
		}
	}
}

// TestRequestBodiesNeedTheirRequiredIDs sends each body whose own fields
// include a required ID without it: each is refused, naming the field,
// rather than read as the nil UUID, which used to reach the handler and was
// refused for the wrong reason or, for the Mail connection, saved.
func TestRequestBodiesNeedTheirRequiredIDs(t *testing.T) {
	parallel(t)
	o := newClaimsOrgWith(t, harnessOptions{invalidRequests: true})
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	const org = "/api/v1/orgs/contoso"
	mailConnection := func() api.MailConnection {
		t.Helper()
		res := h.call(o.avery, http.MethodGet, org+"/mail-connection", nil)
		wantStatus(t, res, http.StatusOK)
		return decode[api.MailConnection](t, res)
	}
	beforeMail := mailConnection()
	id := uuid.NewString()
	for _, tc := range []struct {
		what, method, target string
		b                    *browser
		body                 map[string]any
		leavesOut            string
	}{
		{"claiming", http.MethodPost, appPath(o.payroll.Id) + "/claim", o.blake, map[string]any{}, "teamId"},
		{"asking to claim", http.MethodPost, appPath(o.build.Id) + "/claim-requests", o.dana, map[string]any{"justification": "We run it"}, "teamId"},
		{"transferring", http.MethodPost, appPath(o.hr.Id) + "/transfer", o.avery, map[string]any{"fingerprint": "f"}, "teamId"},
		{"registering an Entra tenant", http.MethodPost, org + "/entra-tenants", o.avery,
			map[string]any{"displayName": "Other", "clientId": id, "clientSecret": "s"}, "tenantId"},
		{"registering an Entra tenant", http.MethodPost, org + "/entra-tenants", o.avery,
			map[string]any{"displayName": "Other", "tenantId": id, "clientSecret": "s"}, "clientId"},
		{"creating a Key Vault connection", http.MethodPost, org + "/key-vault-connections", o.avery,
			map[string]any{"displayName": "Vaults", "clientId": id, "clientSecret": "s"}, "tenantId"},
		{"creating a Key Vault connection", http.MethodPost, org + "/key-vault-connections", o.avery,
			map[string]any{"displayName": "Vaults", "tenantId": id, "clientSecret": "s"}, "clientId"},
		{"setting the Mail connection", http.MethodPut, org + "/mail-connection", o.avery,
			map[string]any{"clientId": id, "senderMailbox": "lookout@contoso.example"}, "tenantId"},
		{"setting the Mail connection", http.MethodPut, org + "/mail-connection", o.avery,
			map[string]any{"tenantId": id, "senderMailbox": "lookout@contoso.example"}, "clientId"},
		{"transferring ownership", http.MethodPost, org + "/members/" + o.avery.accountID.String() + "/ownership-transfer", o.avery,
			map[string]any{"teamIds": []string{}}, "targetAccountId"},
		{"adding a Team member", http.MethodPost, org + "/teams/" + o.payments.Id.String() + "/members", o.blake,
			map[string]any{"role": "member"}, "accountId"},
		{"repairing a Rotation binding", http.MethodPost, appPath(o.hr.Id) + "/bindings/" + uuid.NewString() + "/repair", o.avery,
			map[string]any{}, "clientSecretId"},
	} {
		res := h.call(tc.b, tc.method, tc.target, tc.body)
		says := "the body leaves out " + tc.leavesOut + ": send "
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s without %s: status %d, want 400\n%s", tc.what, tc.leavesOut, res.StatusCode, res.Body)
			continue
		}
		if e := decode[api.Error](t, res); e.Code != "bad_request" || !strings.Contains(e.Message, says) {
			t.Errorf("%s without %s: %s %q, want bad_request saying %q", tc.what, tc.leavesOut, e.Code, e.Message, says)
		}
	}
	if after := mailConnection(); after.TenantId != beforeMail.TenantId || after.ClientId != beforeMail.ClientId {
		t.Errorf("a refusal changed the Mail connection from tenant %s, client %s to %s, %s", beforeMail.TenantId, beforeMail.ClientId, after.TenantId, after.ClientId)
	}
}

// A body refused for what it leaves out, sends as null or names in another
// case isn't repeated, in the error or in the log: kin-openapi's errors
// would otherwise show its values, a client secret among them.
func TestPresenceErrorsDontEchoTheBody(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	const pasted = "Xq98Q~notARealSecretButShapedLikeOne.ab12"
	id := uuid.NewString()
	for what, body := range map[string]map[string]any{
		"left out":        {"displayName": "Other", "clientId": id, "clientSecret": pasted},
		"null":            {"displayName": "Other", "tenantId": nil, "clientId": id, "clientSecret": pasted},
		"another case":    {"displayName": "Other", "TenantId": id, "clientId": id, "clientSecret": pasted},
		"a secret's case": {"displayName": "Other", "tenantId": id, "clientId": id, "ClientSecret": pasted},
	} {
		res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants", body)
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if strings.Contains(string(res.Body), pasted) {
			t.Errorf("%s: the error echoes the body: %s", what, res.Body)
		}
	}
	if logs := h.logs.String(); strings.Contains(logs, pasted) {
		t.Errorf("the log echoes the body:\n%s", logs)
	}
}
