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
// but white space after its JSON value, and one that leaves out a field
// presenceRequired or presenceRequiredOrNull lists.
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

// required are fields that an object must name. as says what to send each as,
// where their names don't, to end the message refusing an object without them.
type required struct {
	fields []string
	as     string
}

// booleans are required fields that are true or false.
func booleans(fields ...string) required {
	return required{fields: fields, as: ", as true or false"}
}

// connectionRef are the required fields of a VaultConnectionRef.
var connectionRef = required{fields: []string{"kind", "id"}}

// presenceRequired are the request bodies whose required fields encoding/json
// can't tell apart from their zero values, by the fields each must name.
// The generated types hold a plain bool for a required boolean, so a body
// that left one out would otherwise mean false: {"digest": true} would turn
// off Routine updates and Needs attention.
var presenceRequired = map[reflect.Type]required{
	reflect.TypeFor[api.TeamEmailReceives](): booleans("digest", "routine", "attention"),
}

// presenceRequiredOrNull are the request bodies with a required field that
// may be null, by the field. The generated types hold a pointer for it, which
// is nil if a body leaves it out too: {"unregisteredVaults": "allowed"} would
// otherwise clear the connection.
var presenceRequiredOrNull = map[reflect.Type][]string{
	reflect.TypeFor[api.UpdateKeyVaultSettingsRequest](): {"unregisteredVaultConnection"},
}

// presenceRequiredIfSent are the request bodies with an optional object
// that, once sent, must name each of its fields: by the object's field,
// and the fields it must name. {"receives": {"digest": true}} would
// otherwise turn off Routine updates and Needs attention.
var presenceRequiredIfSent = map[reflect.Type]map[string]required{
	reflect.TypeFor[api.AddTeamExtraAddressRequest](): {"receives": booleans("digest", "routine", "attention")},
	// Left out, a connection's ID would otherwise read as the nil UUID.
	reflect.TypeFor[api.RegisterKeyVaultRequest]():       {"connection": connectionRef},
	reflect.TypeFor[api.UpdateRegisteredVaultRequest]():  {"connection": connectionRef},
	reflect.TypeFor[api.UpdateKeyVaultSettingsRequest](): {"unregisteredVaultConnection": connectionRef},
}

// requirePresent fails if raw, the body decoded into v, leaves out a field
// presenceRequired, presenceRequiredOrNull or presenceRequiredIfSent says
// v's type must name, or sends it as null where that isn't allowed.
func requirePresent(raw json.RawMessage, v any) error {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Pointer {
		return nil
	}
	if nested := presenceRequiredIfSent[t.Elem()]; len(nested) > 0 {
		var present map[string]json.RawMessage
		if err := json.Unmarshal(raw, &present); err != nil {
			return err
		}
		for field, must := range nested {
			sent, ok := present[field]
			if !ok || bytes.Equal(bytes.TrimSpace(sent), []byte("null")) {
				continue
			}
			if err := requireFields(sent, must); err != nil {
				return fmt.Errorf("%s: %w", field, err)
			}
		}
	}
	if nullable := presenceRequiredOrNull[t.Elem()]; len(nullable) > 0 {
		var present map[string]json.RawMessage
		if err := json.Unmarshal(raw, &present); err != nil {
			return err
		}
		for _, f := range nullable {
			if _, ok := present[f]; !ok {
				return fmt.Errorf("the body leaves out %s: send it, or null", f)
			}
		}
	}
	must, ok := presenceRequired[t.Elem()]
	if !ok {
		return nil
	}
	return requireFields(raw, must)
}

// requireFields fails if the JSON object raw leaves out one of must's fields,
// or sends it as null.
func requireFields(raw json.RawMessage, must required) error {
	var present map[string]json.RawMessage
	if err := json.Unmarshal(raw, &present); err != nil {
		return err
	}
	var missing []string
	for _, f := range must.fields {
		// null decodes to false too, so it counts as left out.
		if v, ok := present[f]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the body leaves out %s: send each of %s%s", strings.Join(missing, ", "), strings.Join(must.fields, ", "), must.as)
	}
	return nil
}

// The codec is process-wide in the runtime package. Setting it here, during
// package initialisation, means every program and test that serves the API
// decodes request bodies the same way, and no handler can run before it's in
// place.
func init() {
	runtime.SetJSONCodec(strictJSON{})
}
