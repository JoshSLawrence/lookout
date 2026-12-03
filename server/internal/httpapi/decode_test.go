package httpapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
	"github.com/oapi-codegen/runtime"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// Every request schema in openapi.yaml sets additionalProperties: false, so
// the API rejects a field it doesn't know instead of silently ignoring it.
func TestRequestBodiesRejectUnknownFields(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{([^}]+)\}`)
	var checked []string
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value.Content.Get("application/json") == nil {
				continue
			}
			// Path parameters only need to route: the body is decoded before
			// any handler looks them up. The signed-in Account is a
			// Platform operator and the Organization's admin, so it gets
			// past the authorization layer.
			target := param.ReplaceAllStringFunc(path, func(p string) string {
				if p == "{orgSlug}" {
					return "contoso"
				}
				return uuid.NewString()
			})
			name := method + " " + path
			checked = append(checked, name)
			t.Run(name, func(t *testing.T) {
				res := h.call(avery, method, target, map[string]any{"lookoutUnknownField": 1})
				wantError(t, res, http.StatusBadRequest, "bad_request")
				if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "unknown field") {
					t.Errorf("the error doesn't say the body has an unknown field: %s", msg)
				}
			})
		}
	}
	sort.Strings(checked)
	if len(checked) < 10 {
		t.Fatalf("checked only %d operations, so the spec walk is probably broken: %v", len(checked), checked)
	}
}

// An unknown field's name is never echoed, in the error or in the log: a
// client secret pasted as a JSON key by mistake would otherwise show up in
// both.
func TestUnknownFieldNamesAreNotEchoed(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	const pasted = "Xq98Q~notARealSecretButShapedLikeOne.ab12"
	d := builtinDefaults()
	nested := map[string]any{
		"lifetime":                      map[string]any{"days": d.Lifetime.Days, "allowedDays": d.Lifetime.AllowedDays, "locked": false, pasted: true},
		"rotationThreshold":             d.RotationThreshold,
		"headsUpOffset":                 d.HeadsUpOffset,
		"deletionWarningOffset":         d.DeletionWarningOffset,
		"unmanagedExpiryWarningOffsets": d.UnmanagedExpiryWarningOffsets,
		"syncIntervalSeconds":           d.SyncIntervalSeconds,
		"listSyncIntervalSeconds":       d.ListSyncIntervalSeconds,
	}
	for name, body := range map[string]any{
		"top level": map[string]any{pasted: 1},
		"nested":    nested,
	} {
		res := h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/defaults", body)
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if strings.Contains(string(res.Body), pasted) {
			t.Errorf("%s: the error echoes the unknown field's name: %s", name, res.Body)
		}
	}
	if logs := h.logs.String(); strings.Contains(logs, pasted) {
		t.Errorf("the log echoes an unknown field's name:\n%s", logs)
	}
}

// A body with anything but white space after its JSON value is rejected,
// rather than the extra data being silently ignored.
func TestRequestBodiesRejectTrailingData(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	raw, err := json.Marshal(builtinDefaults())
	if err != nil {
		t.Fatal(err)
	}
	put := func(body string) *response {
		t.Helper()
		header := http.Header{session.CSRFHeader: {avery.csrf}, "Content-Type": {"application/json"}}
		return h.send(avery.Client, http.MethodPut, "/api/v1/orgs/contoso/defaults", header, strings.NewReader(body))
	}

	for name, trailer := range map[string]string{
		"a second object": `{"syncIntervalSeconds":1}`,
		"a closing brace": `}`,
		"garbage":         `x`,
		"a number":        ` 1`,
		"null":            "\nnull",
	} {
		res := put(string(raw) + trailer)
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "after the JSON value") {
			t.Errorf("%s: the error doesn't say there's data after the JSON value: %s", name, msg)
		}
	}

	// Trailing white space is fine.
	wantStatus(t, put(string(raw)+" \r\n\t\n"), http.StatusOK)
}

// A body that can't be read to its end, such as one over a size limit,
// fails with the read error, not as trailing data, so the caller can tell
// which it was.
func TestDecodingPassesOnReadErrorsAfterTheValue(t *testing.T) {
	t.Parallel()
	tooLarge := &http.MaxBytesError{Limit: 16}
	body := io.MultiReader(strings.NewReader(`{"to":"avery@contoso.example"}`), iotest.ErrReader(tooLarge))
	var v api.SendTestEmailRequest
	err := runtime.JSONUnmarshalRead(body, &v)
	if got, ok := errors.AsType[*http.MaxBytesError](err); !ok || got != tooLarge {
		t.Errorf("decoding = %v, want the read error", err)
	}
}

// An unknown field nested inside a known one is rejected too.
func TestRequestBodiesRejectNestedUnknownFields(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/subscription-preview", map[string]any{"bogus": 1})
	wantError(t, res, http.StatusBadRequest, "bad_request")

	d := builtinDefaults()
	body := map[string]any{
		"lifetime":                      map[string]any{"days": d.Lifetime.Days, "allowedDays": d.Lifetime.AllowedDays, "locked": false, "bogus": true},
		"rotationThreshold":             d.RotationThreshold,
		"headsUpOffset":                 d.HeadsUpOffset,
		"deletionWarningOffset":         d.DeletionWarningOffset,
		"unmanagedExpiryWarningOffsets": d.UnmanagedExpiryWarningOffsets,
		"syncIntervalSeconds":           d.SyncIntervalSeconds,
		"listSyncIntervalSeconds":       d.ListSyncIntervalSeconds,
	}
	res = h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/defaults", body)
	wantError(t, res, http.StatusBadRequest, "bad_request")

	// The same body without the unknown field is accepted, so the 400 was
	// for that field alone.
	delete(body["lifetime"].(map[string]any), "bogus")
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/defaults", body), http.StatusOK)
}

// A connection, and the fields it must name, are matched whatever the case
// of their names, as encoding/json matches them: a name in another case is
// checked as the one in the usual case is, not let through unchecked. One
// sent more than once, in any case, is refused, since encoding/json would
// merge the objects field by field.
func TestDecodingNeedsPresentConnectionsInAnyCase(t *testing.T) {
	t.Parallel()
	const id = "6f2a4a4e-3c1b-4b8e-9d55-2f0e6c7a1b90"
	ref := `{"kind": "entra", "id": "` + id + `"}`
	const (
		leavesOutBoth = "connection: the body leaves out kind, id: send each of kind, id"
		leavesOutID   = "connection: the body leaves out id: send each of kind, id"
		twice         = "the body sends connection more than once, counting names in any case: send it once"
	)
	inAnyCase := []struct{ name, connection, refused string }{
		{"the usual case", `"connection": ` + ref, ""},
		{"another case", `"Connection": {"Kind": "entra", "ID": "` + id + `"}`, ""},
		// encoding/json folds names as bytes.EqualFold does, so the Kelvin
		// sign (U+212A), written escaped so that it's seen, is a k.
		{"a name that folds to it", `"CONNECTION": {"` + "\u212a" + `ind": "entra", "iD": "` + id + `"}`, ""},
		{"empty, in another case", `"Connection": {}`, leavesOutBoth},
		{"no ID, in another case", `"CONNECTION": {"kind": "entra"}`, leavesOutID},
		{"a null ID in another case", `"connection": {"kind": "entra", "Id": null}`, leavesOutID},
		{"twice, in another case", `"connection": ` + ref + `, "Connection": {}`, twice},
		{"twice, the last one null", `"connection": ` + ref + `, "Connection": null`, twice},
		{"twice, in the same case", `"connection": {"kind": "entra"}, "connection": ` + ref, twice},
		{"its ID twice", `"connection": {"kind": "entra", "id": "` + id + `", "ID": null}`, "connection: the body sends id more than once, counting names in any case: send it once"},
		{"its kind twice", `"connection": {"kind": "entra", "kind": "key_vault", "id": "` + id + `"}`, "connection: the body sends kind more than once, counting names in any case: send it once"},
	}
	type decoded = func(body string) error
	decode := func(v any) decoded {
		return func(body string) error { return runtime.JSONUnmarshalRead(strings.NewReader(body), v) }
	}
	check := func(t *testing.T, what string, body string, into decoded, refused string) {
		t.Helper()
		got := ""
		if err := into(body); err != nil {
			got = err.Error()
		}
		if got != refused {
			t.Errorf("%s: %s: got %q, want %q", what, body, got, refused)
		}
	}

	t.Run("registering a vault", func(t *testing.T) {
		for _, tc := range inAnyCase {
			body := `{"name": "Payments", "vaultUri": "https://contoso.vault.azure.net/", "sharing": {"allTeams": true}, ` + tc.connection + `}`
			check(t, tc.name, body, decode(new(api.RegisterKeyVaultRequest)), tc.refused)
		}
	})
	t.Run("changing a vault", func(t *testing.T) {
		for _, tc := range inAnyCase {
			check(t, tc.name, `{"version": 1, `+tc.connection+`}`, decode(new(api.UpdateRegisteredVaultRequest)), tc.refused)
		}
		// Left out, or null, it isn't changed.
		check(t, "no connection", `{"version": 1}`, decode(new(api.UpdateRegisteredVaultRequest)), "")
		check(t, "a null connection in another case", `{"version": 1, "Connection": null}`, decode(new(api.UpdateRegisteredVaultRequest)), "")
	})
	t.Run("the setting for unregistered vaults", func(t *testing.T) {
		const field = "unregisteredVaultConnection"
		for _, tc := range inAnyCase {
			// The connection is that field here, so the names of it in
			// another case are those of the field.
			connection := strings.NewReplacer(`"connection"`, `"`+field+`"`, `"Connection"`, `"UnregisteredVaultConnection"`, `"CONNECTION"`, `"UNREGISTEREDVAULTCONNECTION"`).Replace(tc.connection)
			refused := strings.ReplaceAll(strings.ReplaceAll(tc.refused, "connection:", field+":"), "sends connection", "sends "+field)
			check(t, tc.name, `{"unregisteredVaults": "allowed", "version": 1, `+connection+`}`, decode(new(api.UpdateKeyVaultSettingsRequest)), refused)
		}
		for _, tc := range []struct{ name, body, refused string }{
			{"null", `{"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": null}`, ""},
			{"null, in another case", `{"unregisteredVaults": "allowed", "version": 1, "UnregisteredVaultConnection": null}`, ""},
			{"left out", `{"unregisteredVaults": "allowed", "version": 1}`, "the body leaves out unregisteredVaultConnection: send it, or null"},
			// The long s (U+017F) is an s, to encoding/json too.
			{"null, in a name that folds to it", `{"unregisteredVaults": "allowed", "version": 1, "unregi` + "\u017f" + `teredVaultConnection": null}`, ""},
			{"empty, in a name that folds to it", `{"unregisteredVaults": "allowed", "version": 1, "unregi` + "\u017f" + `teredVaultConnection": {}}`,
				field + ": the body leaves out kind, id: send each of kind, id"},
			{"null twice", `{"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": null, "UnregisteredVaultConnection": null}`, "the body sends unregisteredVaultConnection more than once, counting names in any case: send it once"},
		} {
			check(t, tc.name, tc.body, decode(new(api.UpdateKeyVaultSettingsRequest)), tc.refused)
		}
	})
}

// A client secret in a Subscription's rule, two objects down in a saved
// Subscription and one down in a preview, must name both its IDs, whatever
// the case of the names: left out or null, they'd otherwise read as the nil
// UUID. One sent more than once on the way to it is refused, as encoding/json
// would merge them.
func TestDecodingNeedsPresentClientSecretsInAnyCase(t *testing.T) {
	t.Parallel()
	const id = "6f2a4a4e-3c1b-4b8e-9d55-2f0e6c7a1b90"
	both := `{"appRegistrationId": "` + id + `", "keyId": "` + id + `"}`
	const (
		leavesOutBoth = "clientSecret: the body leaves out appRegistrationId, keyId: send each of appRegistrationId, keyId"
		leavesOutKey  = "clientSecret: the body leaves out keyId: send each of appRegistrationId, keyId"
		twice         = "more than once, counting names in any case: send it once"
	)
	check := func(t *testing.T, body string, into any, refused string) {
		t.Helper()
		got := ""
		if err := runtime.JSONUnmarshalRead(strings.NewReader(body), into); err != nil {
			got = err.Error()
		}
		if got != refused {
			t.Errorf("%s: got %q, want %q", body, got, refused)
		}
	}
	// Each rule is a preview's body, and the rule of a saved Subscription,
	// whose refusal names the client secret as rule.clientSecret.
	for _, tc := range []struct{ name, rule, refused string }{
		{"both", `{"clientSecret": ` + both + `}`, ""},
		{"both, in another case", `{"CLIENTSECRET": {"AppRegistrationID": "` + id + `", "KeyID": "` + id + `"}}`, ""},
		{"no client secret", `{}`, ""},
		{"a null client secret", `{"clientSecret": null}`, ""},
		{"empty", `{"clientSecret": {}}`, leavesOutBoth},
		{"empty, in another case", `{"ClientSecret": {}}`, leavesOutBoth},
		{"no key ID", `{"clientSecret": {"appRegistrationId": "` + id + `"}}`, leavesOutKey},
		{"a null key ID", `{"clientSecret": {"appRegistrationId": "` + id + `", "keyId": null}}`, leavesOutKey},
		{"its key ID twice", `{"clientSecret": {"appRegistrationId": "` + id + `", "keyId": "` + id + `", "KeyId": null}}`, "clientSecret: the body sends keyId " + twice},
		{"the client secret twice", `{"clientSecret": ` + both + `, "ClientSecret": {}}`, "the body sends clientSecret " + twice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, tc.rule, new(api.SubscriptionRule), tc.refused)
			saved := ""
			if tc.refused != "" {
				saved = "rule." + tc.refused
				if strings.HasPrefix(tc.refused, "the body") {
					saved = "rule: " + tc.refused
				}
			}
			check(t, `{"eventKinds": ["expired"], "rule": `+tc.rule+`}`, new(api.SubscriptionRequest), saved)
		})
	}
	for _, tc := range []struct{ name, body, refused string }{
		{"the rule in another case", `{"eventKinds": ["expired"], "RULE": {"clientSecret": {}}}`, "rule." + leavesOutBoth},
		{"a null rule", `{"eventKinds": ["expired"], "rule": null}`, ""},
		{"the rule twice", `{"eventKinds": ["expired"], "rule": {"clientSecret": ` + both + `}, "Rule": {"clientSecret": {}}}`, "the body sends rule " + twice},
	} {
		check(t, tc.body, new(api.SubscriptionRequest), tc.refused)
	}
}

// TestConnectionNamesInAnyCase sends each body that names a connection with
// its names in another case, as encoding/json matches them: one that leaves
// out the connection's kind or ID is refused, naming what's missing, as it is
// in the usual case, and changes nothing. So is one that sends a connection
// twice.
func TestConnectionNamesInAnyCase(t *testing.T) {
	parallel(t)
	o := newBindingsOrgWith(t, harnessOptions{invalidRequests: true})
	h := o.h
	vault := o.paymentsVault(allTeams())
	send := func(method, target, body string) *response {
		t.Helper()
		header := http.Header{session.CSRFHeader: {o.avery.csrf}, "Content-Type": {"application/json"}}
		return h.send(o.avery.Client, method, target, header, strings.NewReader(body))
	}
	contoso := fmt.Sprintf(`{"kind": "entra", "id": %q}`, o.contoso)
	vaultVersion := func() int { return o.vaultDetail(vault.Id).Vault.Version }
	settingsVersion := func() int { return h.keyVaultSettings(o.avery, "contoso").Version }
	register := func(connection string) string {
		return fmt.Sprintf(`{"name": "Other", "vaultUri": %q, "sharing": {"allTeams": true}, %s}`, otherVault, connection)
	}
	change := func(connection string) string { return fmt.Sprintf(`{"version": %d, %s}`, vaultVersion(), connection) }
	setting := func(connection string) string {
		return fmt.Sprintf(`{"unregisteredVaults": "registered_only", "version": %d, %s}`, settingsVersion(), connection)
	}
	const (
		leavesOutBoth = "the body leaves out kind, id: send each of kind, id"
		leavesOutID   = "the body leaves out id: send each of kind, id"
		twice         = "more than once, counting names in any case: send it once"
	)
	beforeVault, beforeSettings := o.vaultDetail(vault.Id).Vault, h.keyVaultSettings(o.avery, "contoso")
	for _, tc := range []struct {
		what, method, target string
		body                 func(string) string
		connection, says     string
	}{
		{"registering with an empty connection", http.MethodPost, keyVaultsPath, register, `"Connection": {}`, "connection: " + leavesOutBoth},
		{"registering with no ID", http.MethodPost, keyVaultsPath, register, `"Connection": {"kind": "entra"}`, "connection: " + leavesOutID},
		{"registering with two connections", http.MethodPost, keyVaultsPath, register, `"connection": ` + contoso + `, "Connection": {}`, "sends connection " + twice},
		{"changing to an empty connection", http.MethodPatch, keyVaultPath(vault.Id), change, `"Connection": {}`, "connection: " + leavesOutBoth},
		{"changing to no Entra tenant", http.MethodPatch, keyVaultPath(vault.Id), change, `"CONNECTION": {"kind": "entra"}`, "connection: " + leavesOutID},
		{"changing to no Key Vault connection", http.MethodPatch, keyVaultPath(vault.Id), change, `"Connection": {"kind": "key_vault"}`, "connection: " + leavesOutID},
		{"changing to two connections", http.MethodPatch, keyVaultPath(vault.Id), change, `"connection": ` + contoso + `, "Connection": {"kind": "entra"}`, "sends connection " + twice},
		{"changing to a connection with two IDs", http.MethodPatch, keyVaultPath(vault.Id), change, fmt.Sprintf(`"connection": {"kind": "entra", "id": %q, "ID": null}`, o.contoso), "connection: the body sends id " + twice},
		{"setting an empty connection", http.MethodPatch, settingsPath, setting, `"UnregisteredVaultConnection": {}`, "unregisteredVaultConnection: " + leavesOutBoth},
		{"setting no ID", http.MethodPatch, settingsPath, setting, `"UnregisteredVaultConnection": {"kind": "key_vault"}`, "unregisteredVaultConnection: " + leavesOutID},
		{"setting two connections", http.MethodPatch, settingsPath, setting, `"unregisteredVaultConnection": null, "UnregisteredVaultConnection": ` + contoso, "sends unregisteredVaultConnection " + twice},
	} {
		res := send(tc.method, tc.target, tc.body(tc.connection))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400\n%s", tc.what, res.StatusCode, res.Body)
			continue
		}
		if e := decode[api.Error](t, res); e.Code != "bad_request" || !strings.Contains(e.Message, tc.says) {
			t.Errorf("%s: %s %q, want bad_request saying %q", tc.what, e.Code, e.Message, tc.says)
		}
	}
	if got := o.vaultDetail(vault.Id).Vault; got.Version != beforeVault.Version || !reflect.DeepEqual(got.Connection, beforeVault.Connection) {
		t.Errorf("a refusal changed the vault from %+v to %+v", beforeVault.Connection, got.Connection)
	}
	if n := h.count(`SELECT count(*) FROM registered_vaults WHERE name = 'Other'`); n != 0 {
		t.Errorf("a refusal registered %d vaults", n)
	}
	if got := h.keyVaultSettings(o.avery, "contoso"); !reflect.DeepEqual(got, beforeSettings) {
		t.Errorf("a refusal changed the setting from %+v to %+v", beforeSettings, got)
	}

	// Names in another case that say all they must are taken, as encoding/json
	// takes them.
	wantStatus(t, send(http.MethodPatch, keyVaultPath(vault.Id), change(fmt.Sprintf(`"Connection": {"KIND": "entra", "Id": %q}`, o.contoso))), http.StatusOK)
	wantStatus(t, send(http.MethodPatch, settingsPath, setting(`"UnregisteredVaultConnection": null`)), http.StatusOK)
	wantStatus(t, send(http.MethodPost, keyVaultsPath, register(fmt.Sprintf(`"Connection": {"Kind": "entra", "ID": %q}`, o.contoso))), http.StatusCreated)
}
