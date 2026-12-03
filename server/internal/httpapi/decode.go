package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/oapi-codegen/runtime"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// strictJSON is the JSON codec the generated handlers decode request bodies
// with. Every request schema in openapi.yaml sets additionalProperties:
// false, so a body with a field the schema doesn't name is rejected with a
// 400 rather than having that field silently ignored, which would let a
// misspelt field look like it had been applied. So is a body with anything
// but white space after its JSON value, one that leaves out a required
// boolean or a field presenceRequiredOrNull or presenceRequiredIfSent lists,
// and one that sends one of those fields, or a field it must name, more than
// once, counting names in any case.
//
// Only UnmarshalRead, which decodes whole request bodies, is strict.
// Unmarshal stays encoding/json's, because the generated union and
// additionalProperties types call back into it for values that may hold
// fields they don't model.
type strictJSON struct{ runtime.StdJSONCodec }

var _ runtime.StreamingJSONCodec = strictJSON{}

// Decode errors that the 400 and the log show in place of encoding/json's.
var (
	// errUnknownField doesn't name the field, as encoding/json's error
	// does: a client secret sent as a field name by mistake would
	// otherwise be repeated in the response and the log.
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
	return requirePresent(raw, v)
}

// connectionRef are the required fields of a VaultConnectionRef, and
// clientSecretRef those of a SubscriptionClientSecret.
var (
	connectionRef   = []string{"kind", "id"}
	clientSecretRef = []string{"appRegistrationId", "keyId"}
)

// presenceRequiredOrNull are the request bodies with a required field that
// may be null, by the field. The generated types hold a pointer for it, which
// is nil if a body leaves it out too: {"unregisteredVaults": "allowed"} would
// otherwise clear the connection. TestPresenceListsMatchTheSpec checks it
// against openapi.yaml.
var presenceRequiredOrNull = map[reflect.Type][]string{
	reflect.TypeFor[api.UpdateKeyVaultSettingsRequest](): {"unregisteredVaultConnection"},
}

// presenceRequiredIfSent are the request bodies with an object that, once
// sent, must name each of its required fields: by the path to the object, its
// fields joined by dots, and the fields it must name. Left out, a
// connection's ID or a client secret's key ID would otherwise read as the nil
// UUID. TestPresenceListsMatchTheSpec checks it has each object in
// openapi.yaml's request bodies that requires a UUID.
var presenceRequiredIfSent = map[reflect.Type]map[string][]string{
	reflect.TypeFor[api.RegisterKeyVaultRequest]():       {"connection": connectionRef},
	reflect.TypeFor[api.UpdateRegisteredVaultRequest]():  {"connection": connectionRef},
	reflect.TypeFor[api.UpdateKeyVaultSettingsRequest](): {"unregisteredVaultConnection": connectionRef},
	reflect.TypeFor[api.SubscriptionRule]():              {"clientSecret": clientSecretRef},
	reflect.TypeFor[api.SubscriptionRequest]():           {"rule.clientSecret": clientSecretRef},
}

// requirePresent fails if raw, the body decoded into v, leaves out a field
// presenceRequiredOrNull or presenceRequiredIfSent says v's type must name, or
// a required boolean, or sends it as null where that isn't allowed. It
// matches names as encoding/json does, whatever their case, and fails if the
// body sends one of those fields, or one of the fields it must name, more than
// once.
func requirePresent(raw json.RawMessage, v any) error {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Pointer {
		return nil
	}
	nested, nullable := presenceRequiredIfSent[t.Elem()], presenceRequiredOrNull[t.Elem()]
	if len(nested) > 0 || len(nullable) > 0 {
		body, err := members(raw)
		if err != nil {
			return err
		}
		for path, must := range nested {
			in, ok, err := sentAt(body, path)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			var missing []string
			for _, f := range must {
				v, ok, err := sentOnce(in, f, path)
				if err != nil {
					return err
				}
				if !ok || isNull(v) {
					missing = append(missing, f)
				}
			}
			if len(missing) > 0 {
				return leavesOut(path, missing, must, "")
			}
		}
		for _, f := range nullable {
			_, ok, err := sentOnce(body, f, "")
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("the body leaves out %s: send it, or null", f)
			}
		}
	}
	return requireBooleans(raw, t.Elem(), "")
}

// member is one of a JSON object's fields, by the name it was sent as.
type member struct {
	name  string
	value json.RawMessage
}

// members are the fields of raw, a JSON object or null, in the order they
// were sent. Unlike a map, they keep each of a field sent more than once in
// the same case.
func members(raw json.RawMessage) ([]member, error) {
	if isNull(raw) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if tok != json.Delim('{') {
		return nil, errors.New("the body has a value that isn't a JSON object where openapi.yaml says it must be one")
	}
	var out []member
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		// The decoder only reads a string where a name goes.
		name, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		out = append(out, member{name, value})
	}
	return out, nil
}

// sentAt is the fields of the object at path in body, its fields joined by
// dots, and whether the body sends it: not if it, or an object it's in, is
// left out or null. It fails as sentOnce does for a field on the way that's
// sent more than once.
func sentAt(body []member, path string) ([]member, bool, error) {
	object, at := body, ""
	for name := range strings.SplitSeq(path, ".") {
		sent, ok, err := sentOnce(object, name, at)
		if err != nil || !ok || isNull(sent) {
			return nil, false, err
		}
		if object, err = members(sent); err != nil {
			return nil, false, err
		}
		at = strings.TrimPrefix(at+"."+name, ".")
	}
	return object, true, nil
}

// sentOnce is what object, at path in a body, has for the field name, and
// whether it has it. It matches names whatever their case, as encoding/json
// does, so {"Connection": {}} is checked as {"connection": {}} is. It fails if
// the object sends the field more than once, in any case: encoding/json would
// merge them, field by field if they're objects, or keep the last if it's
// null, so the one checked needn't be what it decoded.
func sentOnce(object []member, name, path string) (json.RawMessage, bool, error) {
	var sent json.RawMessage
	n := 0
	for _, m := range object {
		if strings.EqualFold(m.name, name) {
			sent = m.value
			n++
		}
	}
	if n > 1 {
		err := fmt.Errorf("the body sends %s more than once, counting names in any case: send it once", name)
		if path != "" {
			err = fmt.Errorf("%s: %w", path, err)
		}
		return nil, false, err
	}
	return sent, n == 1, nil
}

// requireBooleans fails if raw, the JSON at path in a body, which decoded as a
// t, leaves out a required boolean, or sends it as null: {"digest": true}
// would otherwise turn off Routine updates and Needs attention.
//
// It knows them by their generated types: oapi-codegen makes a required
// boolean a plain bool with no omitempty, which encoding/json leaves false if
// the body has none, and an optional one a pointer with it. So no schema has
// to be listed here, and TestRequestBodiesNeedEveryRequiredBoolean checks
// every one in openapi.yaml.
func requireBooleans(raw json.RawMessage, t reflect.Type, path string) error {
	if t.Kind() == reflect.Pointer {
		// A pointer is nil if it's null, so it holds nothing.
		if isNull(raw) {
			return nil
		}
		return requireBooleans(raw, t.Elem(), path)
	}
	if reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		return nil
	}
	switch t.Kind() {
	case reflect.Slice:
		// Most arrays are of strings or IDs, which needn't be read again.
		if k := t.Elem().Kind(); k != reflect.Struct && k != reflect.Pointer && k != reflect.Slice {
			return nil
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		for i, item := range items {
			if err := requireBooleans(item, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
	default:
		return nil
	}

	// A null object decodes as one with nothing in it, as one left out does.
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &present); err != nil {
		return err
	}
	type object struct {
		name   string
		t      reflect.Type
		values []json.RawMessage
	}
	var booleans, missing []string
	var inside []object
	for f := range t.Fields() {
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" {
			continue
		}
		sent := sentAs(present, name)
		switch {
		case f.Type.Kind() != reflect.Bool:
			if len(sent) == 0 {
				sent = []json.RawMessage{json.RawMessage("null")}
			}
			inside = append(inside, object{name, f.Type, sent})
		case !strings.Contains(options, "omitempty"):
			booleans = append(booleans, name)
			if len(sent) == 0 {
				missing = append(missing, name)
			}
		}
	}
	if len(missing) > 0 {
		return leavesOut(path, missing, booleans, ", as true or false")
	}
	for _, o := range inside {
		for _, value := range o.values {
			if err := requireBooleans(value, o.t, strings.TrimPrefix(path+"."+o.name, ".")); err != nil {
				return err
			}
		}
	}
	return nil
}

// sentAs is what an object has for a field, leaving out null: usually one
// value or none. It matches names whatever their case, as encoding/json does.
func sentAs(present map[string]json.RawMessage, name string) []json.RawMessage {
	var sent []json.RawMessage
	for key, value := range present {
		if strings.EqualFold(key, name) && !isNull(value) {
			sent = append(sent, value)
		}
	}
	return sent
}

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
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

// The codec is process-wide in the runtime package. Setting it here, during
// package initialisation, means every program and test that serves the API
// decodes request bodies the same way, and no handler can run before it's in
// place.
func init() {
	runtime.SetJSONCodec(strictJSON{})
}
