# The API is OpenAPI-first, and responses are checked against the spec at runtime

`openapi.yaml` is the source of truth. Go server interfaces are generated with `oapi-codegen`, and the TypeScript client with `openapi-typescript`. Generated types only catch mismatches at compile time, not wrong status codes, nulls in required fields, or error shapes the spec doesn't define. So every Go integration test validates its requests and responses with `kin-openapi`'s `openapi3filter`, CI runs Schemathesis against the spec, and CI fails if regenerating the Go, TypeScript or sqlc code produces a diff.
