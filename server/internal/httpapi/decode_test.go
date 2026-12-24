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
		"lifetime":                      map[string]any{"days": d.Lifetime.Days, "maxDays": d.Lifetime.MaxDays, "locked": false, pasted: true},
		"rotationThreshold":             d.RotationThreshold,
		"headsUpOffset":                 d.HeadsUpOffset,
		"deletionWarningOffset":         d.DeletionWarningOffset,
		"gracePeriod":                   d.GracePeriod,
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
		"lifetime":                      map[string]any{"days": d.Lifetime.Days, "maxDays": d.Lifetime.MaxDays, "locked": false, "bogus": true},
		"rotationThreshold":             d.RotationThreshold,
		"headsUpOffset":                 d.HeadsUpOffset,
		"deletionWarningOffset":         d.DeletionWarningOffset,
		"gracePeriod":                   d.GracePeriod,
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

// A connection must name its kind and ID, in the case openapi.yaml gives
// them. A name in another case, which encoding/json would read as the field,
// is an unknown field, so it can't stand in for one that's left out. A name
// sent twice is refused, as encoding/json would merge the objects field by
// field.
func TestDecodingNeedsPresentConnections(t *testing.T) {
	t.Parallel()
	const id = "6f2a4a4e-3c1b-4b8e-9d55-2f0e6c7a1b90"
	ref := `{"kind": "entra", "id": "` + id + `"}`
	const (
		leavesOutBoth = "connection: the body leaves out kind, id: send each of kind, id"
		leavesOutID   = "connection: the body leaves out id: send each of kind, id"
		unknown       = "the body has an unknown field, whose name isn't repeated in case it holds a secret"
		twice         = "the body sends connection more than once: send it once"
	)
	cases := []struct{ name, connection, refused string }{
		{"both", `"connection": ` + ref, ""},
		{"empty", `"connection": {}`, leavesOutBoth},
		{"no ID", `"connection": {"kind": "entra"}`, leavesOutID},
		{"a null ID", `"connection": {"kind": "entra", "id": null}`, leavesOutID},
		{"another case", `"Connection": {"Kind": "entra", "ID": "` + id + `"}`, unknown},
		// encoding/json folds names as bytes.EqualFold does, so the Kelvin
		// sign (U+212A), written escaped so that it's seen, is a k to it.
		{"a name that folds to it", `"connection": {"` + "\u212a" + `ind": "entra", "id": "` + id + `"}`, unknown},
		{"its ID in another case", `"connection": {"kind": "entra", "ID": "` + id + `"}`, unknown},
		{"beside one in another case", `"connection": ` + ref + `, "Connection": {}`, unknown},
		{"twice", `"connection": {"kind": "entra"}, "connection": ` + ref, twice},
		{"its ID twice", `"connection": {"kind": "entra", "id": "` + id + `", "id": null}`, "connection: the body sends id more than once: send it once"},
		{"its kind twice", `"connection": {"kind": "entra", "kind": "key_vault", "id": "` + id + `"}`, "connection: the body sends kind more than once: send it once"},
	}
	check := func(t *testing.T, what, body string, into any, refused string) {
		t.Helper()
		got := ""
		if err := runtime.JSONUnmarshalRead(strings.NewReader(body), into); err != nil {
			got = err.Error()
		}
		if got != refused {
			t.Errorf("%s: %s: got %q, want %q", what, body, got, refused)
		}
	}

	t.Run("registering a vault", func(t *testing.T) {
		for _, tc := range cases {
			body := `{"name": "Payments", "vaultUri": "https://contoso.vault.azure.net/", "sharing": {"allTeams": true}, ` + tc.connection + `}`
			check(t, tc.name, body, new(api.RegisterKeyVaultRequest), tc.refused)
		}
		check(t, "no connection", `{"name": "Payments", "vaultUri": "https://contoso.vault.azure.net/", "sharing": {"allTeams": true}}`,
			new(api.RegisterKeyVaultRequest), "the body leaves out connection: send each of name, vaultUri, connection, sharing")
	})
	t.Run("changing a vault", func(t *testing.T) {
		for _, tc := range cases {
			check(t, tc.name, `{"version": 1, `+tc.connection+`}`, new(api.UpdateRegisteredVaultRequest), tc.refused)
		}
		// Left out, it isn't changed. It mayn't be null.
		check(t, "no connection", `{"version": 1}`, new(api.UpdateRegisteredVaultRequest), "")
		check(t, "a null connection", `{"version": 1, "connection": null}`, new(api.UpdateRegisteredVaultRequest),
			"the body sends connection as null, which openapi.yaml doesn't allow: send a value, or leave it out")
	})
	t.Run("the setting for unregistered vaults", func(t *testing.T) {
		const field = "unregisteredVaultConnection"
		for _, tc := range cases {
			// The connection is that field here.
			connection := strings.NewReplacer(`"connection"`, `"`+field+`"`, `"Connection"`, `"UnregisteredVaultConnection"`).Replace(tc.connection)
			refused := strings.NewReplacer("connection:", field+":", "sends connection", "sends "+field).Replace(tc.refused)
			check(t, tc.name, `{"unregisteredVaults": "allowed", "version": 1, `+connection+`}`, new(api.UpdateKeyVaultSettingsRequest), refused)
		}
		for _, tc := range []struct{ name, body, refused string }{
			{"null", `{"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": null}`, ""},
			{"left out", `{"unregisteredVaults": "allowed", "version": 1}`, "the body leaves out unregisteredVaultConnection: send it, or null"},
			{"null, in another case", `{"unregisteredVaults": "allowed", "version": 1, "UnregisteredVaultConnection": null}`, unknown},
			// The long s (U+017F) is an s, to encoding/json too.
			{"null, in a name that folds to it", `{"unregisteredVaults": "allowed", "version": 1, "unregi` + "\u017f" + `teredVaultConnection": null}`, unknown},
			{"null twice", `{"unregisteredVaults": "allowed", "version": 1, "unregisteredVaultConnection": null, "unregisteredVaultConnection": null}`, "the body sends unregisteredVaultConnection more than once: send it once"},
		} {
			check(t, tc.name, tc.body, new(api.UpdateKeyVaultSettingsRequest), tc.refused)
		}
	})
}

// A client secret in a Subscription's rule, two objects down in a saved
// Subscription and one down in a preview, must name both its IDs, in the
// case openapi.yaml gives them: left out or null, they'd otherwise read as
// the nil UUID. A name in another case is an unknown field, and one sent
// twice is refused, as encoding/json would merge them.
func TestDecodingNeedsPresentClientSecrets(t *testing.T) {
	t.Parallel()
	const id = "6f2a4a4e-3c1b-4b8e-9d55-2f0e6c7a1b90"
	both := `{"appRegistrationId": "` + id + `", "keyId": "` + id + `"}`
	const (
		leavesOutBoth = "clientSecret: the body leaves out appRegistrationId, keyId: send each of appRegistrationId, keyId"
		leavesOutKey  = "clientSecret: the body leaves out keyId: send each of appRegistrationId, keyId"
		unknown       = "the body has an unknown field, whose name isn't repeated in case it holds a secret"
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
		{"no client secret", `{}`, ""},
		{"a null client secret", `{"clientSecret": null}`, "the body sends clientSecret as null, which openapi.yaml doesn't allow: send a value, or leave it out"},
		{"empty", `{"clientSecret": {}}`, leavesOutBoth},
		{"no key ID", `{"clientSecret": {"appRegistrationId": "` + id + `"}}`, leavesOutKey},
		{"a null key ID", `{"clientSecret": {"appRegistrationId": "` + id + `", "keyId": null}}`, leavesOutKey},
		{"in another case", `{"CLIENTSECRET": {"AppRegistrationID": "` + id + `", "KeyID": "` + id + `"}}`, unknown},
		{"empty, in another case", `{"ClientSecret": {}}`, unknown},
		{"its key ID in another case", `{"clientSecret": {"appRegistrationId": "` + id + `", "KeyId": "` + id + `"}}`, unknown},
		{"its key ID twice", `{"clientSecret": {"appRegistrationId": "` + id + `", "keyId": "` + id + `", "keyId": null}}`, "clientSecret: the body sends keyId more than once: send it once"},
		{"the client secret twice", `{"clientSecret": ` + both + `, "clientSecret": {}}`, "the body sends clientSecret more than once: send it once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, tc.rule, new(api.SubscriptionRule), tc.refused)
			saved := tc.refused
			switch {
			case strings.HasPrefix(tc.refused, "clientSecret:"):
				saved = "rule." + tc.refused
			case strings.HasPrefix(tc.refused, "the body sends clientSecret more"):
				saved = "rule: " + tc.refused
			case strings.HasPrefix(tc.refused, "the body sends clientSecret as null"):
				saved = strings.Replace(tc.refused, "clientSecret", "rule.clientSecret", 1)
			}
			check(t, `{"eventKinds": ["expired"], "rule": `+tc.rule+`}`, new(api.SubscriptionRequest), saved)
		})
	}
	for _, tc := range []struct{ name, body, refused string }{
		{"the rule in another case", `{"eventKinds": ["expired"], "RULE": {"clientSecret": {}}}`, unknown},
		{"a null rule", `{"eventKinds": ["expired"], "rule": null}`, "the body leaves out rule: send each of eventKinds, rule"},
		{"no rule", `{"eventKinds": ["expired"]}`, "the body leaves out rule: send each of eventKinds, rule"},
		{"the rule twice", `{"eventKinds": ["expired"], "rule": {"clientSecret": ` + both + `}, "rule": {"clientSecret": {}}}`, "the body sends rule more than once: send it once"},
	} {
		check(t, tc.body, new(api.SubscriptionRequest), tc.refused)
	}
}

// TestConnectionNames sends each body that names a connection with its
// names in another case, which encoding/json would read as the fields: each
// is refused as having an unknown field, as openapi.yaml names them in one
// case only, and changes nothing, even one that says all it must. So is one
// that leaves out the connection's kind or ID, naming what's missing, and one
// that sends a connection twice.
func TestConnectionNames(t *testing.T) {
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
		unknown       = "the body has an unknown field"
		twice         = "more than once: send it once"
	)
	beforeVault, beforeSettings := o.vaultDetail(vault.Id).Vault, h.keyVaultSettings(o.avery, "contoso")
	for _, tc := range []struct {
		what, method, target string
		body                 func(string) string
		connection, says     string
	}{
		{"registering with an empty connection", http.MethodPost, keyVaultsPath, register, `"connection": {}`, "connection: " + leavesOutBoth},
		{"registering with no ID", http.MethodPost, keyVaultsPath, register, `"connection": {"kind": "entra"}`, "connection: " + leavesOutID},
		{"registering with a connection in another case", http.MethodPost, keyVaultsPath, register, fmt.Sprintf(`"Connection": {"Kind": "entra", "ID": %q}`, o.contoso), unknown},
		{"registering with two connections", http.MethodPost, keyVaultsPath, register, `"connection": ` + contoso + `, "connection": {}`, "sends connection " + twice},
		{"changing to an empty connection", http.MethodPatch, keyVaultPath(vault.Id), change, `"connection": {}`, "connection: " + leavesOutBoth},
		{"changing to no Entra tenant", http.MethodPatch, keyVaultPath(vault.Id), change, `"connection": {"kind": "entra"}`, "connection: " + leavesOutID},
		{"changing to no Key Vault connection", http.MethodPatch, keyVaultPath(vault.Id), change, `"connection": {"kind": "key_vault"}`, "connection: " + leavesOutID},
		{"changing to a connection in another case", http.MethodPatch, keyVaultPath(vault.Id), change, fmt.Sprintf(`"Connection": {"KIND": "entra", "Id": %q}`, o.contoso), unknown},
		{"changing to an ID in another case", http.MethodPatch, keyVaultPath(vault.Id), change, fmt.Sprintf(`"connection": {"kind": "entra", "ID": %q}`, o.contoso), unknown},
		{"changing to two connections", http.MethodPatch, keyVaultPath(vault.Id), change, `"connection": ` + contoso + `, "connection": {"kind": "entra"}`, "sends connection " + twice},
		{"changing to a connection with two IDs", http.MethodPatch, keyVaultPath(vault.Id), change, fmt.Sprintf(`"connection": {"kind": "entra", "id": %q, "id": null}`, o.contoso), "connection: the body sends id " + twice},
		{"setting an empty connection", http.MethodPatch, settingsPath, setting, `"unregisteredVaultConnection": {}`, "unregisteredVaultConnection: " + leavesOutBoth},
		{"setting no ID", http.MethodPatch, settingsPath, setting, `"unregisteredVaultConnection": {"kind": "key_vault"}`, "unregisteredVaultConnection: " + leavesOutID},
		{"setting no connection in another case", http.MethodPatch, settingsPath, setting, `"UnregisteredVaultConnection": null`, unknown},
		{"setting two connections", http.MethodPatch, settingsPath, setting, `"unregisteredVaultConnection": null, "unregisteredVaultConnection": ` + contoso, "sends unregisteredVaultConnection " + twice},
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

	// In openapi.yaml's case, they're taken.
	wantStatus(t, send(http.MethodPatch, keyVaultPath(vault.Id), change(`"connection": `+contoso)), http.StatusOK)
	wantStatus(t, send(http.MethodPatch, settingsPath, setting(`"unregisteredVaultConnection": null`)), http.StatusOK)
	wantStatus(t, send(http.MethodPost, keyVaultsPath, register(`"connection": `+contoso)), http.StatusCreated)
}
