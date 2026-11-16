package httpapi_test

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
)

// Every request schema in openapi.yaml sets additionalProperties: false, so
// the API rejects a field it doesn't know instead of silently ignoring it.
func TestRequestBodiesRejectUnknownFields(t *testing.T) {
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
				if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "lookoutUnknownField") {
					t.Errorf("the error doesn't name the unknown field: %s", msg)
				}
			})
		}
	}
	sort.Strings(checked)
	if len(checked) < 10 {
		t.Fatalf("checked only %d operations, so the spec walk is probably broken: %v", len(checked), checked)
	}
}

// An unknown field nested inside a known one is rejected too.
func TestRequestBodiesRejectNestedUnknownFields(t *testing.T) {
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
