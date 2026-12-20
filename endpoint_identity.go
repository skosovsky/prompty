package prompty

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// ValidateEndpointIdentity rejects authentication-bearing URL components without
// echoing values. Empty optional identity is allowed; required fields are checked
// by their owner. Opaque references and URI paths remain the host's responsibility.
func ValidateEndpointIdentity(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if !utf8.ValidString(endpoint) || err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery ||
		strings.Contains(endpoint, "#") {
		return fmt.Errorf("%w: /identity/endpoint must be a credential-free reference", ErrCapabilityProfile)
	}
	return nil
}

func validateDiagnosticIdentity(id ProfileIdentity) error {
	if !utf8.ValidString(id.Provider) || !validModelID(id.Model) || !validModelID(id.ModelFamily) {
		return ErrCapabilityProfile
	}
	return ValidateEndpointIdentity(id.Endpoint)
}

func validateDiagnosticsIdentities(model string, diagnostics ExecutionDiagnostics) error {
	if !utf8.ValidString(model) {
		return ErrWireFormat
	}
	if err := validateDiagnosticIdentity(diagnostics.Profile); err != nil {
		return err
	}
	for _, report := range diagnostics.Schemas {
		if err := validateDiagnosticIdentity(report.Profile); err != nil {
			return err
		}
	}
	return nil
}

func validBindingText(value string) bool {
	return utf8.ValidString(value) && strings.TrimSpace(value) != ""
}
