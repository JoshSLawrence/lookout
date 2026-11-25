package httpapi_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	}
	res = h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/defaults", body)
	wantError(t, res, http.StatusBadRequest, "bad_request")

	// The same body without the unknown field is accepted, so the 400 was
	// for that field alone.
	delete(body["lifetime"].(map[string]any), "bogus")
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/defaults", body), http.StatusOK)
}
