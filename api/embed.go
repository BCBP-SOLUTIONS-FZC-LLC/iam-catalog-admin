// Package api embeds this service's machine-readable event contract so the
// running binary can serve it without depending on the source tree being
// present at runtime. Mirrors iam-group-mapping's and iam-tender-acl's
// api/embed.go pattern.
package api

import _ "embed"

// AsyncAPISpec is the verbatim contents of asyncapi.yaml, embedded at
// compile time.
//
//go:embed asyncapi.yaml
var AsyncAPISpec []byte
