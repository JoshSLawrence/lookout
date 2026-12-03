package httpapi_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// connectionRefSchema is the schema of a connection that a request body
// names, which presenceRequiredIfSent must cover wherever a body has one.
const connectionRefSchema = "#/components/schemas/VaultConnectionRef"

// TestPresenceListsMatchTheSpec walks openapi.yaml's request bodies, so that
// decode.go's presenceRequiredOrNull and presenceRequiredIfSent, which
// mirror it by hand, can't drift from it: presenceRequiredOrNull must list
// exactly the required fields that may be null, other than booleans, which
// requirePresent checks anyway; presenceRequiredIfSent, exactly the fields
// that are a VaultConnectionRef, each with the fields that schema requires.
// requirePresent checks only a body's own fields, so a field like these
// further down fails too.
func TestPresenceListsMatchTheSpec(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	connectionRef := spec.Components.Schemas[strings.TrimPrefix(connectionRefSchema, "#/components/schemas/")]
	if connectionRef == nil {
		t.Fatalf("openapi.yaml has no %s: update this test and decode.go's presenceRequiredIfSent", connectionRefSchema)
	}

	orNull := map[string][]string{}
	ifSent := map[string]map[string][]string{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value.Content.Get("application/json") == nil {
				continue
			}
			body := op.RequestBody.Value.Content.Get("application/json").Schema
			name := strings.TrimPrefix(body.Ref, "#/components/schemas/")
			walkPresence(body, "", func(at, field string, prop *openapi3.SchemaRef, required bool) {
				nullable := required && prop.Value.PermitsNull() && !prop.Value.Type.Includes("boolean")
				connection := isSchema(prop, connectionRefSchema)
				if !nullable && !connection {
					return
				}
				where := method + " " + path + ": " + strings.TrimPrefix(at+"."+field, ".")
				switch {
				case at != "":
					t.Errorf("%s needs a check of its presence, but requirePresent checks only a body's own fields: teach decode.go about it", where)
					return
				case body.Ref == "":
					t.Errorf("%s needs a check of its presence, but its body has no schema in components to list it by: give it one", where)
					return
				}
				if nullable && !slices.Contains(orNull[name], field) {
					orNull[name] = append(orNull[name], field)
				}
				if connection {
					if ifSent[name] == nil {
						ifSent[name] = map[string][]string{}
					}
					ifSent[name][field] = connectionRef.Value.Required
				}
			})
		}
	}
	if len(orNull) == 0 || len(ifSent) == 0 {
		t.Fatalf("found %d bodies with a required field that may be null and %d with a connection, so the spec walk is probably broken", len(orNull), len(ifSent))
	}

	gotOrNull := map[string][]string{}
	for typ, fields := range httpapi.PresenceRequiredOrNull {
		gotOrNull[typ.Name()] = fields
	}
	gotIfSent := map[string]map[string][]string{}
	for typ, fields := range httpapi.PresenceRequiredIfSent {
		gotIfSent[typ.Name()] = fields
	}
	for _, name := range slices.Sorted(maps.Keys(orNull)) {
		if got, want := sorted(gotOrNull[name]), sorted(orNull[name]); !slices.Equal(got, want) {
			t.Errorf("decode.go's presenceRequiredOrNull lists %v for %s, want %v, its required fields that may be null: update the list", got, name, want)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(gotOrNull)) {
		if _, ok := orNull[name]; !ok {
			t.Errorf("decode.go's presenceRequiredOrNull lists %v for %s, but openapi.yaml has no request body of that name with a required field that may be null: remove it", gotOrNull[name], name)
		}
	}
	if !reflect.DeepEqual(gotIfSent, ifSent) {
		t.Errorf("decode.go's presenceRequiredIfSent is %v, want %v, each request body's VaultConnectionRef fields with the fields it requires: update the list", gotIfSent, ifSent)
	}
}

// walkPresence calls visit with each field of ref, and of the objects and
// arrays inside it, with the path to the object it's in and whether that
// object requires it.
func walkPresence(ref *openapi3.SchemaRef, at string, visit func(at, field string, prop *openapi3.SchemaRef, required bool)) {
	schema := ref.Value
	for _, part := range schema.AllOf {
		walkPresence(part, at, visit)
	}
	for _, field := range slices.Sorted(maps.Keys(schema.Properties)) {
		prop := schema.Properties[field]
		visit(at, field, prop, slices.Contains(schema.Required, field))
		walkPresence(prop, strings.TrimPrefix(at+"."+field, "."), visit)
	}
	if of := schema.AdditionalProperties.Schema; of != nil {
		walkPresence(of, at+".*", visit)
	}
	if schema.Items != nil {
		walkPresence(schema.Items, at+"[]", visit)
	}
}

// isSchema is whether ref is the component schema named by ref, directly or
// as the one part of an allOf, as a nullable reference to it is.
func isSchema(ref *openapi3.SchemaRef, name string) bool {
	if ref.Ref == name {
		return true
	}
	return len(ref.Value.AllOf) == 1 && ref.Value.AllOf[0].Ref == name
}
