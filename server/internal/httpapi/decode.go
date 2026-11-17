package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/oapi-codegen/runtime"
)

// strictJSON is the JSON codec the generated handlers decode request bodies
// with. Every request schema in openapi.yaml sets additionalProperties:
// false, so a body with a field the schema doesn't name is rejected with a
// 400 rather than having that field silently ignored, which would let a
// misspelt field look like it had been applied. So is a body with anything
// but white space after its JSON value.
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
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		// encoding/json reports an unknown field only with this text.
		if strings.HasPrefix(err.Error(), "json: unknown field ") {
			return errUnknownField
		}
		return err
	}
	// Decode stops after the first value, so read on to the end. A read
	// error, such as a body over a size limit, is passed on, wrapped, for
	// the caller to recognize.
	_, err := dec.Token()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if _, syntax := errors.AsType[*json.SyntaxError](err); err == nil || syntax {
		return errTrailingData
	}
	return fmt.Errorf("read the body after the JSON value: %w", err)
}

// The codec is process-wide in the runtime package. Setting it here, during
// package initialisation, means every program and test that serves the API
// decodes request bodies the same way, and no handler can run before it's in
// place.
func init() {
	runtime.SetJSONCodec(strictJSON{})
}
