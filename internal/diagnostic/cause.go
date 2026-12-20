// Package diagnostic classifies failures common to capture and tracing.
package diagnostic

import (
	"github.com/skosovsky/prompty/internal/errclass"

	"github.com/skosovsky/prompty"
)

// Cause is the shared failure category after checking for cancellation.
type Cause uint8

const (
	Other Cause = iota
	Recording
	Decode
	Schema
	Protocol
	Transport
)

// Classify checks the whole failure before falling back to port-specific
// categories. Call inside errclass.Inspect to guard caller-owned error hooks.
func Classify(err error) Cause {
	switch {
	case errclass.Matches(err, prompty.ErrCapture),
		errclass.Matches(err, prompty.ErrCaptureUnsupported),
		errclass.Matches(err, prompty.ErrCaptureReport):
		return Recording
	case errclass.Matches(err, prompty.ErrSchemaJSONDecode):
		return Decode
	case errclass.Matches(err, prompty.ErrSchemaMismatch):
		return Schema
	case errclass.Matches(err, prompty.ErrStreamProtocol):
		return Protocol
	case errclass.HasTransportCause(err):
		return Transport
	default:
		return Other
	}
}
