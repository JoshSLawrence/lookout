package httpapi

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oapi-codegen/runtime"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apispec"
)

// strictJSON is the JSON codec the generated handlers decode request bodies
// with. It refuses, with a 400, a body that doesn't send what its schema in
// openapi.yaml says it must (checkPresence): one with a field the schema
// doesn't name, in any case, which would otherwise be ignored, or read as the
// field it matches; one that leaves out a field the schema requires, or sends
// null where the schema doesn't allow it, either of which would otherwise
// read as false, zero or the nil UUID; and one that sends a name twice in an
// object, which encoding/json would merge. So is a body with anything but
// white space after its JSON value. The values themselves, such as their
// lengths, patterns and ranges, are the handlers' to check, with error codes
// of their own.
//
// Only UnmarshalRead, which decodes whole request bodies, is strict.
// Unmarshal stays encoding/json's, because the generated union and
// additionalProperties types call back into it for values that may hold
// fields they don't model.
type strictJSON struct{ runtime.StdJSONCodec }

var _ runtime.StreamingJSONCodec = strictJSON{}

// Decode errors that the 400 and the log show in place of encoding/json's
// and kin-openapi's.
var (
	// errUnknownField doesn't name the field, as encoding/json's and
	// kin-openapi's errors do: a client secret sent as a field name by
	// mistake would otherwise be repeated in the response and the log.
	errUnknownField = errors.New("the body has an unknown field, whose name isn't repeated in case it holds a secret")
	errTrailingData = errors.New("the body has more data after the JSON value")
)

func (strictJSON) MarshalWrite(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

func (strictJSON) UnmarshalRead(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	// Decode stops after the first value, so read on to the end. A read
	// error, such as a body over a size limit, is passed on, wrapped, for
	// the caller to recognize.
	_, err := dec.Token()
	if !errors.Is(err, io.EOF) {
		if _, syntax := errors.AsType[*json.SyntaxError](err); err == nil || syntax {
			return errTrailingData
		}
		return fmt.Errorf("read the body after the JSON value: %w", err)
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(v); err != nil {
		// encoding/json reports an unknown field only with this text.
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return errUnknownField
		}
		return err
	}
	return checkPresence(raw, v)
}

// bodySchemas are openapi.yaml's component schemas, read once. Each request
// body's generated type is named after its schema.
var bodySchemas = sync.OnceValues(func() (openapi3.Schemas, error) {
	spec, err := apispec.Load()
	if err != nil {
		return nil, err
	}
	return spec.Components.Schemas, nil
})

// apiPackage is the package of the generated types.
var apiPackage = reflect.TypeFor[api.Error]().PkgPath()

// bodySchema is the schema in openapi.yaml of a request body that decodes
// into t, a pointer to one of the generated types. It fails for any other
// type, so a body that can't be checked is refused.
func bodySchema(t reflect.Type) (*openapi3.Schema, error) {
	schemas, err := bodySchemas()
	if err != nil {
		return nil, fmt.Errorf("check the body against openapi.yaml: %w", err)
	}
	if t != nil && t.Kind() == reflect.Pointer && t.Elem().PkgPath() == apiPackage {
		if ref := schemas[t.Elem().Name()]; ref != nil && ref.Value != nil {
			return ref.Value, nil
		}
	}
	return nil, fmt.Errorf("openapi.yaml has no schema for a request body decoded as %v, so it can't be checked: name the body's schema in openapi.yaml", t)
}

// checkPresence fails if raw, a request body decoded into v, sends a name
// twice in an object, or doesn't send what v's schema in openapi.yaml says it
// must: a field it names, in that case; each field it requires; and a value
// other than null, unless the schema allows null. A null body is checked as
// an empty one. kin-openapi checks it against the schema, with its errors'
// details left out, as they'd repeat the body's values, client secrets
// included. Any other mismatch is the handler's to find.
func checkPresence(raw json.RawMessage, v any) error {
	schema, err := bodySchema(reflect.TypeOf(v))
	if err != nil {
		return err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	if object, name, err := nameSentTwice(raw); err != nil {
		return err
	} else if object != nil {
		return sentTwiceError(schema, value, object, name)
	}
	if value == nil {
		value = map[string]any{}
	}
	err = schema.VisitJSON(value, openapi3.VisitAsRequest(), openapi3.MultiErrors(), openapi3.DisableSchemaErrorDetails())
	if err == nil {
		return nil
	}
	return presenceError(schema, value, err)
}

// presenceError is the error for a body, value, whose check against schema
// failed with err, or nil if none of err's mismatches is about what the body
// sends. A field the body doesn't name comes first. Otherwise it's the
// shallowest object that leaves out fields, or sends a null where it
// mayn't, first by path where there are several.
func presenceError(schema *openapi3.Schema, value any, err error) error {
	unknown := false
	// leftOut are the fields each object leaves out, by its path, and
	// nulls the values sent as null that may be left out.
	leftOut := map[string][]string{}
	var at [][]string
	nulls := map[string][]string{}
	for _, e := range schemaErrors(err) {
		p := e.JSONPointer()
		switch {
		case e.SchemaField == "properties" && strings.HasSuffix(e.Reason, " is unsupported"):
			unknown = true
		case e.SchemaField == "required" && len(p) > 0:
			object, field := p[:len(p)-1], p[len(p)-1]
			key := strings.Join(object, "/")
			if _, ok := leftOut[key]; !ok {
				at = append(at, object)
			}
			if !slices.Contains(leftOut[key], field) {
				leftOut[key] = append(leftOut[key], field)
			}
		case e.SchemaField == "nullable" && len(p) > 0:
			object, field := p[:len(p)-1], p[len(p)-1]
			if parent := schemaAt(schema, value, object); parent != nil && slices.Contains(requiredOf(parent), field) {
				// A required field sent as null is left out.
				key := strings.Join(object, "/")
				if _, ok := leftOut[key]; !ok {
					at = append(at, object)
				}
				if !slices.Contains(leftOut[key], field) {
					leftOut[key] = append(leftOut[key], field)
				}
				continue
			}
			nulls[strings.Join(p, "/")] = p
		}
	}
	if unknown {
		return errUnknownField
	}
	for _, p := range nulls {
		at = append(at, p)
	}
	if len(at) == 0 {
		return nil
	}
	first := slices.MinFunc(at, func(a, b []string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(strings.Join(a, "/"), strings.Join(b, "/")))
	})
	key := strings.Join(first, "/")
	if missing, ok := leftOut[key]; ok {
		return leavesOutError(schemaAt(schema, value, first), bodyPath(value, first), missing)
	}
	path := bodyPath(value, first)
	if _, isArray := valueAt(value, first[:len(first)-1]).([]any); isArray {
		return fmt.Errorf("the body sends %s as null, which openapi.yaml doesn't allow: send a value", path)
	}
	return fmt.Errorf("the body sends %s as null, which openapi.yaml doesn't allow: send a value, or leave it out", path)
}

// leavesOutError is the error for an object, at path in a body, whose schema
// is object, that leaves out missing. It names the fields the object must
// send: its required booleans, as true or false, when only those are
// missing; or a field that may be null, when that's the one missing; or
// otherwise every field it requires.
func leavesOutError(object *openapi3.Schema, path string, missing []string) error {
	if object == nil {
		return leavesOut(path, missing, missing, "")
	}
	must := requiredOf(object)
	slices.SortStableFunc(missing, func(a, b string) int {
		return cmp.Compare(slices.Index(must, a), slices.Index(must, b))
	})
	isBoolean := func(field string) bool {
		p := propertyOf(object, field)
		return p != nil && p.Type.Includes("boolean")
	}
	if !slices.ContainsFunc(missing, func(f string) bool { return !isBoolean(f) }) {
		return leavesOut(path, missing, slices.DeleteFunc(slices.Clone(must), func(f string) bool { return !isBoolean(f) }), ", as true or false")
	}
	if len(missing) == 1 {
		if p := propertyOf(object, missing[0]); p != nil && p.Nullable {
			err := fmt.Errorf("the body leaves out %s: send it, or null", missing[0])
			if path != "" {
				return fmt.Errorf("%s: %w", path, err)
			}
			return err
		}
	}
	return leavesOut(path, missing, must, "")
}

// leavesOut is the error for a body whose object at path leaves out some of
// the fields it must name. as says what to send each as, where their names
// don't.
func leavesOut(path string, missing, must []string, as string) error {
	each := strings.Join(must, ", ")
	if len(must) > 1 {
		each = "each of " + each
	}
	err := fmt.Errorf("the body leaves out %s: send %s%s", strings.Join(missing, ", "), each, as)
	if path != "" {
		return fmt.Errorf("%s: %w", path, err)
	}
	return err
}

// schemaErrors are the mismatches in err, a kin-openapi validation error,
// those of the schemas an allOf combines included.
func schemaErrors(err error) []*openapi3.SchemaError {
	var out []*openapi3.SchemaError
	var walk func(error)
	walk = func(err error) {
		// A MultiError comes first: its As finds only its first
		// SchemaError.
		if me, ok := errors.AsType[openapi3.MultiError](err); ok {
			for _, each := range me {
				walk(each)
			}
			return
		}
		if e, ok := errors.AsType[*openapi3.SchemaError](err); ok {
			out = append(out, e)
			// An allOf's mismatches are in its Origin, wrapped.
			if e.Origin != nil {
				walk(e.Origin)
			}
		}
	}
	walk(err)
	return out
}

// requiredOf are the fields schema requires of a request, its allOf's
// included, in the order the schema names them, leaving out those that are
// read-only, which a request doesn't send.
func requiredOf(schema *openapi3.Schema) []string {
	var out []string
	var add func(*openapi3.Schema)
	add = func(s *openapi3.Schema) {
		for _, f := range s.Required {
			if p := propertyOf(schema, f); (p == nil || !p.ReadOnly) && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
		for _, part := range s.AllOf {
			add(part.Value)
		}
	}
	add(schema)
	return out
}

// propertyOf is the schema of schema's field, its allOf's included, or nil
// if it has none.
func propertyOf(schema *openapi3.Schema, field string) *openapi3.Schema {
	if p := schema.Properties[field]; p != nil {
		return p.Value
	}
	for _, part := range schema.AllOf {
		if p := propertyOf(part.Value, field); p != nil {
			return p
		}
	}
	return nil
}

// schemaAt is the schema of what's at path in value, a body whose schema is
// schema, or nil if there's none.
func schemaAt(schema *openapi3.Schema, value any, path []string) *openapi3.Schema {
	for _, key := range path {
		if schema == nil {
			return nil
		}
		switch v := value.(type) {
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) || itemsOf(schema) == nil {
				return nil
			}
			schema, value = itemsOf(schema), v[i]
		case map[string]any:
			next := propertyOf(schema, key)
			if next == nil {
				next = additionalOf(schema)
			}
			schema, value = next, v[key]
		default:
			return nil
		}
	}
	return schema
}

// itemsOf and additionalOf are the schemas of schema's items, and of its
// additional properties, its allOf's included, or nil if it has none.
func itemsOf(schema *openapi3.Schema) *openapi3.Schema {
	if schema.Items != nil {
		return schema.Items.Value
	}
	for _, part := range schema.AllOf {
		if s := itemsOf(part.Value); s != nil {
			return s
		}
	}
	return nil
}

func additionalOf(schema *openapi3.Schema) *openapi3.Schema {
	if schema.AdditionalProperties.Schema != nil {
		return schema.AdditionalProperties.Schema.Value
	}
	for _, part := range schema.AllOf {
		if s := additionalOf(part.Value); s != nil {
			return s
		}
	}
	return nil
}

// valueAt is what's at path in value, or nil.
func valueAt(value any, path []string) any {
	for _, key := range path {
		switch v := value.(type) {
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil
			}
			value = v[i]
		case map[string]any:
			value = v[key]
		default:
			return nil
		}
	}
	return value
}

// bodyPath is path in value as the errors name it: fields joined by dots,
// with an array's items by index, as in rules[0].on.
func bodyPath(value any, path []string) string {
	var b strings.Builder
	for _, key := range path {
		if _, isArray := value.([]any); isArray {
			b.WriteString("[" + key + "]")
		} else {
			if b.Len() > 0 {
				b.WriteByte('.')
			}
			b.WriteString(key)
		}
		value = valueAt(value, []string{key})
	}
	return b.String()
}

// nameSentTwice is the first name that an object in raw, at any depth, sends
// more than once, and the path to that object, or a nil path if there's
// none: encoding/json would merge the values, field by field if they're
// objects, while kin-openapi checks only the last, so what's checked needn't
// be what's decoded.
func nameSentTwice(raw json.RawMessage) (object []string, name string, err error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func(path []string) error
	walk = func(path []string) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				tok, err := dec.Token()
				if err != nil {
					return err
				}
				// The decoder only reads a string where a name goes.
				n, _ := tok.(string)
				if seen[n] && object == nil {
					object, name = append([]string{}, path...), n
				}
				seen[n] = true
				if err := walk(append(path, n)); err != nil {
					return err
				}
			}
		case json.Delim('['):
			for i := 0; dec.More(); i++ {
				if err := walk(append(path, strconv.Itoa(i))); err != nil {
					return err
				}
			}
		default:
			return nil
		}
		_, err = dec.Token() // The closing } or ].
		return err
	}
	if err := walk(nil); err != nil {
		return nil, "", err
	}
	return object, name, nil
}

// sentTwiceError is the error for a body, value, whose schema is schema, that
// sends name twice in the object at path. It repeats the name only if it's
// one of the object's fields, as a map's key could hold anything.
func sentTwiceError(schema *openapi3.Schema, value any, path []string, name string) error {
	err := errors.New("the body sends a field more than once: send each field once")
	if object := schemaAt(schema, value, path); object != nil && propertyOf(object, name) != nil {
		err = fmt.Errorf("the body sends %s more than once: send it once", name)
	}
	if at := bodyPath(value, path); at != "" {
		return fmt.Errorf("%s: %w", at, err)
	}
	return err
}

// The codec is process-wide in the runtime package. Setting it here, during
// package initialisation, means every program and test that serves the API
// decodes request bodies the same way, and no handler can run before it's in
// place.
func init() {
	runtime.SetJSONCodec(strictJSON{})
}
