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

// TestPresenceListsMatchTheSpec walks openapi.yaml's request bodies, so that
// decode.go's presenceRequiredOrNull and presenceRequiredIfSent, which
// mirror it by hand, can't drift from it: presenceRequiredOrNull must list
// exactly the required fields that may be null, other than booleans, which
// requirePresent checks anyway, and only a body's own, as requirePresent
// checks no others; presenceRequiredIfSent, exactly the objects inside a
// body that require a UUID, which would otherwise read as the nil UUID when
// left out, by their paths, each with the fields other than booleans that it
// requires. requirePresent follows no array or map, so such an object in one
// fails too.
func TestPresenceListsMatchTheSpec(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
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
				must, uuids := requiredFields(prop)
				if !nullable && !uuids {
					return
				}
				at = strings.TrimPrefix(at+"."+field, ".")
				where := method + " " + path + ": " + at
				switch {
				case nullable && at != field:
					t.Errorf("%s may be null but is required, and requirePresent checks that only of a body's own fields: teach decode.go about it", where)
					return
				case uuids && strings.ContainsAny(at, "[*"):
					t.Errorf("%s requires a UUID, but requirePresent follows no array or map to check it's sent: teach decode.go about it", where)
					return
				case body.Ref == "":
					t.Errorf("%s needs a check of its presence, but its body has no schema in components to list it by: give it one", where)
					return
				}
				if nullable && !slices.Contains(orNull[name], field) {
					orNull[name] = append(orNull[name], field)
				}
				if uuids {
					if ifSent[name] == nil {
						ifSent[name] = map[string][]string{}
					}
					ifSent[name][at] = must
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
	for typ, objects := range httpapi.PresenceRequiredIfSent {
		gotIfSent[typ.Name()] = map[string][]string{}
		for at, fields := range objects {
			gotIfSent[typ.Name()][at] = sorted(fields)
		}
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
		t.Errorf("decode.go's presenceRequiredIfSent is %v, want %v, the objects in each request body that require a UUID, with the fields other than booleans they require: update the list", gotIfSent, ifSent)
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

// requiredFields are the fields other than booleans that ref, an object,
// requires, its allOf's included, sorted, and whether one of them is a UUID.
// They're none if ref isn't an object.
func requiredFields(ref *openapi3.SchemaRef) (fields []string, uuids bool) {
	schema := ref.Value
	for _, part := range schema.AllOf {
		more, u := requiredFields(part)
		fields, uuids = append(fields, more...), uuids || u
	}
	for _, field := range schema.Required {
		prop := schema.Properties[field]
		if prop == nil || prop.Value.Type.Includes("boolean") {
			continue
		}
		fields = append(fields, field)
		uuids = uuids || prop.Value.Format == "uuid"
	}
	return sorted(fields), uuids
}
