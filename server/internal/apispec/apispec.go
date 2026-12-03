// Package apispec holds openapi.yaml, for the API to check request bodies
// against and for the tests to validate traffic against.
package apispec

import (
	_ "embed"
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
)

// specYAML is a copy of the repository's openapi.yaml, which `mise run gen`
// makes because go:embed can't reach outside the module. CI's drift check
// fails if it differs from the original. It's plain YAML, so secret scanning
// reads it as text.
//
//go:embed openapi.yaml
var specYAML []byte

// Load parses openapi.yaml. Each call returns a fresh copy, which the caller
// may change.
func Load() (*openapi3.T, error) {
	spec, err := openapi3.NewLoader().LoadFromData(specYAML)
	if err != nil {
		return nil, fmt.Errorf("parse the embedded openapi.yaml: run `mise run gen` to refresh it: %w", err)
	}
	return spec, nil
}
