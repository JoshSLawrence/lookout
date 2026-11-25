package httpapi_test

import (
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/oapi-codegen/runtime"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
)

// TestRequestBodiesNeedEveryRequiredBoolean sends each request body in
// openapi.yaml with a required boolean without it, and with it null: each is
// refused, naming it, rather than read as false. It walks the spec, so it
// covers a schema added later too.
func TestRequestBodiesNeedEveryRequiredBoolean(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	param := regexp.MustCompile(`\{([^}]+)\}`)
	checked := 0
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value.Content.Get("application/json") == nil {
				continue
			}
			schema := op.RequestBody.Value.Content.Get("application/json").Schema
			body := sampleBody(t, schema, false)
			if len(requiredBooleans(schema, body, "")) == 0 {
				continue
			}
			// As in TestRequestBodiesRejectUnknownFields, the path's
			// parameters only need to route.
			target := param.ReplaceAllStringFunc(path, func(p string) string {
				if p == "{orgSlug}" {
					return "contoso"
				}
				return uuid.NewString()
			})
			t.Run(method+" "+path, func(t *testing.T) {
				send := func(body any) (status int, message string) {
					t.Helper()
					res := h.call(avery, method, target, body)
					if res.StatusCode < http.StatusBadRequest {
						return res.StatusCode, ""
					}
					return res.StatusCode, decode[api.Error](t, res).Message
				}
				for _, optionals := range []bool{true, false} {
					if status, msg := send(sampleBody(t, schema, !optionals)); strings.Contains(msg, "leaves out") {
						t.Errorf("a body with every required boolean, optional fields %v: status %d: %s", optionals, status, msg)
					}
				}
				for _, b := range requiredBooleans(schema, body, "") {
					checked++
					had := b.in[b.field]
					wrong := map[string]func(){"left out": func() { delete(b.in, b.field) }}
					if !b.nullable {
						wrong["null"] = func() { b.in[b.field] = nil }
					}
					for how, spoil := range wrong {
						spoil()
						status, msg := send(body)
						if status != http.StatusBadRequest || !strings.Contains(msg, b.refusal()) {
							t.Errorf("%s %s: status %d, want 400 saying %q: %s", b.path(), how, status, b.refusal(), msg)
						}
						b.in[b.field] = had
					}
				}
			})
		}
	}
	if checked < 15 {
		t.Fatalf("checked only %d required booleans, so the spec walk is probably broken", checked)
	}
}

// requiredBoolean is a boolean that a request body must have, or a required
// object that holds one.
type requiredBoolean struct {
	// in is the object the field is in, inside the sample body, and parent
	// the path to it.
	in     map[string]any
	parent string
	field  string
	// nullable is whether it may be null, and object whether it's an object.
	nullable, object bool
}

func (b requiredBoolean) path() string { return strings.TrimPrefix(b.parent+"."+b.field, ".") }

// refusal is what the 400 for a body without b says.
func (b requiredBoolean) refusal() string {
	if b.object {
		return b.path() + ": the body leaves out "
	}
	if b.parent == "" {
		return "the body leaves out " + b.field + ": send"
	}
	return b.parent + ": the body leaves out " + b.field + ": send"
}

// requiredBooleans lists those of schema in body, its sample, whose path is
// path.
func requiredBooleans(ref *openapi3.SchemaRef, body any, path string) []requiredBoolean {
	schema := ref.Value
	var found []requiredBoolean
	for _, part := range schema.AllOf {
		found = append(found, requiredBooleans(part, body, path)...)
	}
	switch body := body.(type) {
	case map[string]any:
		for _, field := range slices.Sorted(maps.Keys(schema.Properties)) {
			prop := schema.Properties[field]
			inside := requiredBooleans(prop, body[field], strings.TrimPrefix(path+"."+field, "."))
			found = append(found, inside...)
			b := requiredBoolean{in: body, parent: path, field: field, nullable: prop.Value.PermitsNull(), object: len(inside) > 0}
			// Leaving out an object leaves out what it must hold. An array
			// needn't hold anything.
			_, isObject := body[field].(map[string]any)
			holds := b.object && isObject && !b.nullable && slices.ContainsFunc(inside, func(i requiredBoolean) bool { return i.parent == b.path() })
			if slices.Contains(schema.Required, field) && (prop.Value.Type.Includes("boolean") || holds) {
				found = append(found, b)
			}
		}
		if of := schema.AdditionalProperties.Schema; of != nil {
			found = append(found, requiredBooleans(of, body[sampleKey], path)...)
		}
	case []any:
		found = append(found, requiredBooleans(schema.Items, body[0], path+"[0]")...)
	}
	return found
}

// sampleKey is the key of a sample object's additional property.
const sampleKey = "sample"

// sampleBody is a value that decodes as ref: an object has all its
// properties, or only the required ones, and an array one item.
func sampleBody(t *testing.T, ref *openapi3.SchemaRef, requiredOnly bool) any {
	t.Helper()
	schema := ref.Value
	if len(schema.OneOf) > 0 || len(schema.AnyOf) > 0 {
		t.Fatal("a request body has oneOf or anyOf: teach sampleBody, requiredBooleans and decode.go about it")
	}
	object := map[string]any{}
	for _, part := range schema.AllOf {
		switch v := sampleBody(t, part, requiredOnly).(type) {
		case map[string]any:
			maps.Copy(object, v)
		default:
			return v
		}
	}
	if len(schema.Enum) > 0 {
		return schema.Enum[0]
	}
	switch {
	case schema.Type.Includes("boolean"):
		return true
	case schema.Type.Includes("integer"), schema.Type.Includes("number"):
		if schema.Min != nil {
			return *schema.Min
		}
		return 1
	case schema.Type.Includes("string"):
		switch schema.Format {
		case "uuid":
			return uuid.NewString()
		case "email":
			return "avery@contoso.example"
		case "date-time":
			return "2026-01-02T03:04:05Z"
		case "date":
			return "2026-01-02"
		}
		return "sample"
	case schema.Type.Includes("array"):
		return []any{sampleBody(t, schema.Items, requiredOnly)}
	}
	for field, prop := range schema.Properties {
		if !requiredOnly || slices.Contains(schema.Required, field) {
			object[field] = sampleBody(t, prop, requiredOnly)
		}
	}
	if of := schema.AdditionalProperties.Schema; of != nil {
		object[sampleKey] = sampleBody(t, of, requiredOnly)
	}
	return object
}

// Shapes of body that no request in openapi.yaml has yet, or that its
// schemas forbid, are checked for their required booleans too.
func TestDecodingNeedsRequiredBooleans(t *testing.T) {
	t.Parallel()
	type rule struct {
		On   bool    `json:"on"`
		Name *string `json:"name,omitempty"`
	}
	type body struct {
		All      bool     `json:"all"`
		DryRun   *bool    `json:"dryRun,omitempty"`
		Quiet    bool     `json:"quiet,omitempty"`
		Rule     rule     `json:"rule"`
		Maybe    *rule    `json:"maybe,omitempty"`
		Rules    []rule   `json:"rules"`
		MaybeAll *[]*rule `json:"maybeAll,omitempty"`
		Names    []string `json:"names"`
	}
	// A body with what it must have, and more.
	with := func(more string) string { return `{"all": false, "rule": {"on": false}` + more + `}` }
	for _, tc := range []struct{ name, body, refused string }{
		{"everything, all false", with(`, "dryRun": false, "maybe": {"on": false}, "rules": [{"on": false}], "maybeAll": [{"on": false}]`), ""},
		{"only what's required", with(``), ""},
		{"null where optional", with(`, "dryRun": null, "maybe": null, "maybeAll": null`), ""},
		{"empty arrays", with(`, "rules": [], "maybeAll": [], "names": ["on"]`), ""},
		// encoding/json matches names whatever their case, so a field in
		// another case is present.
		{"other case", `{"ALL": false, "Rule": {"On": false}}`, ""},
		{"null", `null`, "the body leaves out all: send all, as true or false"},
		{"empty", `{}`, "the body leaves out all: send all, as true or false"},
		{"a null boolean", `{"all": null, "rule": {"on": true}}`, "the body leaves out all: send all, as true or false"},
		{"no object", `{"all": true}`, "rule: the body leaves out on: send on, as true or false"},
		{"a null object", `{"all": true, "rule": null}`, "rule: the body leaves out on: send on, as true or false"},
		{"an empty object", `{"all": true, "rule": {}}`, "rule: the body leaves out on: send on, as true or false"},
		{"an empty object in another case", `{"all": true, "RULE": {}}`, "rule: the body leaves out on: send on, as true or false"},
		{"an optional object", with(`, "maybe": {}`), "maybe: the body leaves out on: send on, as true or false"},
		{"an optional object in another case", with(`, "Maybe": {}`), "maybe: the body leaves out on: send on, as true or false"},
		{"an array's object", with(`, "rules": [{"on": true}, {"on": null}]`), "rules[1]: the body leaves out on: send on, as true or false"},
		{"an array's null", with(`, "rules": [null]`), "rules[0]: the body leaves out on: send on, as true or false"},
		{"an optional array's object", with(`, "maybeAll": [{}]`), "maybeAll[0]: the body leaves out on: send on, as true or false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v body
			got := ""
			if err := runtime.JSONUnmarshalRead(strings.NewReader(tc.body), &v); err != nil {
				got = err.Error()
			}
			if got != tc.refused {
				t.Errorf("%s: got %q, want %q", tc.body, got, tc.refused)
			}
		})
	}
}
