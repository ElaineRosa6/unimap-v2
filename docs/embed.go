// Package docs exposes versioned API artifacts embedded into the service binary.
package docs

import _ "embed"

// OpenAPI is the canonical OpenAPI 3 document.
//
//go:embed openapi.yaml
var OpenAPI []byte
