package prompty

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Sentinel errors for template and registry operations.
// All use prefix "prompty:" for identification. Callers should use [errors.Is] and [errors.As].
var (
	ErrMissingVariable = errors.New("prompty: required template variable not provided")
	ErrTemplateRender  = errors.New("prompty: template rendering failed")
	ErrTemplateParse   = errors.New("prompty: template parsing failed")
	ErrInvalidPayload  = errors.New(
		"prompty: render plan input must be a struct with prompt fields or history-only payload",
	)
	ErrTemplateNotFound      = errors.New("prompty: template not found in registry")
	ErrInvalidManifest       = errors.New("prompty: manifest file is malformed")
	ErrLegacyManifestVersion = errors.New("prompty: legacy manifest version is not supported")
	ErrNoFetcher             = errors.New("prompty: fetcher is required but not provided")
	ErrNilRenderPlan         = errors.New("prompty: render plan is nil")
	ErrReservedVariable      = errors.New(
		"prompty: reserved variable name in payload (use a different prompt tag than Tools)",
	)
	// ErrInvalidName indicates template name or env contains invalid characters (e.g. ':', path separators).
	ErrInvalidName = errors.New("prompty: invalid template name")
	// ErrNoParser indicates that a registry was created without a manifest parser (use WithParser when creating the registry).
	ErrNoParser = errors.New("prompty: parser is required but not provided")
	// ErrConflictingDirectives indicates conflicting execution directives (e.g. Tools and ResponseFormat together).
	ErrConflictingDirectives = errors.New(
		"prompty: conflicting directives (e.g. Tools and ResponseFormat cannot be used together)",
	)
	// ErrManifestBytesUnavailable indicates the registry cannot supply raw manifest bytes.
	ErrManifestBytesUnavailable = errors.New("prompty: manifest bytes unavailable from registry")
	// ErrRegistryCapabilityUnavailable indicates an optional registry operation is unsupported.
	ErrRegistryCapabilityUnavailable = errors.New("prompty: registry capability unavailable")
	// ErrManifestBytesRequired indicates compile requires raw manifest bytes (strict default).
	ErrManifestBytesRequired = errors.New("prompty: manifest bytes required for compiled prompt digest")
	// ErrManifestDigestMismatch indicates checkpoint digest does not match current manifest bytes.
	ErrManifestDigestMismatch = errors.New("prompty: manifest digest mismatch")
)

// VariableError wraps a sentinel error with variable and template context.
// Use [errors.Is](err, ErrMissingVariable) and [errors.As](err, &variableErr) to inspect.
type VariableError struct {
	Variable string
	Template string
	Err      error
}

// ValidationError wraps a structured output rejection. Synchronous helpers use
// it for output shape, schema constraints, typed decoding and domain validation.
// A malformed JSON document fails original schema validation with
// [ErrSchemaJSONDecode] and supplies no correction feedback.
// A streamed item's domain validation can return ValidationError without
// a RawAssistantMessage. Check [StructuredSteps.Ready] before another attempt.
type ValidationError struct {
	RawAssistantMessage *ChatMessage
	FeedbackPrompt      string
	Err                 error
}

// ToolCallError is returned when model-generated tool arguments fail validation.
type ToolCallError struct {
	// Response retains the known model result when batch validation fails.
	Response            *Response
	RawAssistantMessage *ChatMessage
	ToolResults         []ContentPart
	Err                 error
}

// Error implements error.
func (e *VariableError) Error() string {
	return fmt.Sprintf("prompty: variable %q in template %q: %v", e.Variable, e.Template, e.Err)
}

// Unwrap returns the wrapped error for [errors.Is] and [errors.As].
func (e *VariableError) Unwrap() error { return e.Err }

// Error implements error.
func (e *ValidationError) Error() string {
	if e == nil || e.Err == nil {
		return "prompty: validation error"
	}
	return fmt.Sprintf("prompty: validation error: %v", e.Err)
}

// Unwrap returns the wrapped error for [errors.Is] and [errors.As].
func (e *ValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Error implements error.
func (e *ToolCallError) Error() string {
	if e == nil || e.Err == nil {
		return "prompty: tool call error"
	}
	return fmt.Sprintf("prompty: tool call error: %v", e.Err)
}

// Unwrap returns the wrapped error for [errors.Is] and [errors.As].
func (e *ToolCallError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Compile-time check that VariableError implements error.
var _ error = (*VariableError)(nil)
var _ error = (*ValidationError)(nil)
var _ error = (*ToolCallError)(nil)

// ValidateName checks that name and env are safe for use in paths and cache keys.
// Rejects empty name and names containing '/', '\\', "..", or ':'. Call before registry Plan or path resolution.
func ValidateName(name, env string) error {
	if name == "" {
		return fmt.Errorf("%w: name must not be empty", ErrInvalidName)
	}
	invalid := []string{"/", "\\", "..", ":"}
	for _, s := range invalid {
		if strings.Contains(name, s) || strings.Contains(env, s) {
			return fmt.Errorf("%w: name and env must not contain %q", ErrInvalidName, s)
		}
	}
	return nil
}

// ValidateID checks that id is a valid io/fs-style path (slash-separated, no extensions).
// Canonical ID format: slash-only (e.g. "internal/router"). Rejects dotted IDs (Clean Break).
// Rejects ids containing ':', '\', ".", ".." for cross-platform safety.
// Use [fs.ValidPath] for path safety; rejects IDs with file extensions.
func ValidateID(id string) error {
	if id == "" {
		return fmt.Errorf("%w: id must not be empty", ErrInvalidName)
	}
	if strings.Contains(id, ":") || strings.Contains(id, "\\") {
		return fmt.Errorf("%w: id must not contain : or \\", ErrInvalidName)
	}
	if id == "." || id == ".." {
		return fmt.Errorf("%w: id %q is invalid", ErrInvalidName, id)
	}
	if !fs.ValidPath(id) {
		return fmt.Errorf("%w: id %q is not a valid path", ErrInvalidName, id)
	}
	if ext := filepath.Ext(id); ext != "" {
		return fmt.Errorf("%w: id must not contain file extension (got %q)", ErrInvalidName, ext)
	}
	return nil
}

// ToolDispatchError retains a known model response that was not accepted for
// tool execution. The host owns reconciliation and retry policy.
type ToolDispatchError struct {
	Response *Response
	Err      error
}

func (e *ToolDispatchError) Error() string {
	return fmt.Sprintf("typed tools: response not accepted: %v", e.Err)
}
func (e *ToolDispatchError) Unwrap() error { return e.Err }
