package httpapi

import (
	"encoding/json"
	"io"

	"github.com/oapi-codegen/runtime"
)

// strictJSON is the JSON codec the generated handlers decode request bodies
// with. Every request schema in openapi.yaml sets additionalProperties:
// false, so a body with a field the schema doesn't name is rejected with a
// 400 rather than having that field silently ignored, which would let a
// misspelt field look like it had been applied.
//
// Only UnmarshalRead, which decodes whole request bodies, is strict.
// Unmarshal stays encoding/json's, because the generated union and
// additionalProperties types call back into it for values that may hold
// fields they don't model.
type strictJSON struct{ runtime.StdJSONCodec }

var _ runtime.StreamingJSONCodec = strictJSON{}

func (strictJSON) MarshalWrite(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

func (strictJSON) UnmarshalRead(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// The codec is process-wide in the runtime package. Setting it here, during
// package initialisation, means every program and test that serves the API
// decodes request bodies the same way, and no handler can run before it's in
// place.
func init() {
	runtime.SetJSONCodec(strictJSON{})
}
