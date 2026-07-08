// Package sms holds assets shared by the smsapi binary, embedded so that a
// released binary is fully self-contained.
package sms

import _ "embed"

//go:embed openapi.yaml
var OpenAPISpec []byte
