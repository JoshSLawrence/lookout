package apitest

import (
	"github.com/getkin/kin-openapi/openapi3"

	"github.com/JoshSLawrence/lookout/server/internal/apispec"
)

// Spec parses openapi.yaml. Each call returns a fresh copy.
func Spec() (*openapi3.T, error) { return apispec.Load() }
