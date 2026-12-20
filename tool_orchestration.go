package prompty

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/skosovsky/prompty/internal/toolcheck"
)

func validateToolBatch(
	ctx context.Context,
	calls []ToolCallPart,
	schemas map[string]ValueValidator,
	tools ToolValidator,
) []error {
	callErrs := make([]error, len(calls))
	for i, call := range calls {
		if ctx.Err() != nil {
			break
		}
		validator, exists := schemas[call.Name]
		if !exists || validator == nil {
			callErrs[i] = &ToolScopeError{Tool: call.Name, Reason: "missing execution schema"}
			continue
		}
		callErrs[i] = validator.ValidateJSON(JSONDocument(call.Args))
		if callErrs[i] == nil && ctx.Err() == nil {
			callErrs[i] = tools.ValidateToolCall(call.Name, call.Args)
		}
	}
	return callErrs
}

// A definition without parameter constraints still requires a JSON object.
// Every declared schema is compiled before invocation; registry schemas cannot
// substitute for the execution's original, caller-owned constraints.
func compileToolSchemas(ctx context.Context, exec *PromptExecution) (map[string]ValueValidator, error) {
	compiler := exec.Validator
	if compiler == nil {
		compiler = NewJSONSchemaValidator(nil)
	} else if toolcheck.Missing(compiler) {
		return nil, ErrSchemaValidatorRequired
	}
	compiled := make(map[string]ValueValidator, len(exec.Tools))
	for _, definition := range exec.Tools {
		if err := toolcheck.Err(ctx); err != nil {
			return nil, err
		}
		if definition.Name == "" {
			return nil, &ToolScopeError{Tool: "", Reason: "empty tool definition name"}
		}
		if _, exists := compiled[definition.Name]; exists {
			return nil, &ToolScopeError{Tool: definition.Name, Reason: "duplicate tool definition"}
		}
		source := definition.Parameters
		if len(source) == 0 {
			source = JSONDocument(`{"type":"object"}`)
		}
		validator, err := compileSchemaSnapshot(compiler, source, definition.Dialect)
		if err != nil {
			return nil, fmt.Errorf("tool %q schema: %w", definition.Name, err)
		}
		if toolcheck.Missing(validator) {
			return nil, ErrSchemaValidatorRequired
		}
		compiled[definition.Name] = validator
	}
	return compiled, nil
}

// ErrToolScope indicates that definitions or calls violate the execution boundary.
var ErrToolScope = errors.New("prompty: tool call violates execution scope")

// ToolScopeError describes an execution-scoped contract violation, not an authorization decision.
type ToolScopeError struct {
	Tool   string
	Reason string
}

func (e *ToolScopeError) Error() string {
	return fmt.Sprintf("%v: %q: %s", ErrToolScope, e.Tool, e.Reason)
}
func (*ToolScopeError) Unwrap() error { return ErrToolScope }

func validateResponseToolScope(exec *PromptExecution, response *Response) error {
	names, err := responseCallNames(response)
	if err != nil {
		return err
	}
	parts := response.Content
	allowed := toolDefinitionsByName(exec.Tools)
	for _, part := range parts {
		call, ok := toolCallPartValue(part)
		if !ok {
			continue
		}
		if _, exists := allowed[call.Name]; !exists {
			return &ToolScopeError{Tool: call.Name, Reason: "tool is outside execution scope"}
		}
		if exec.ForcedTool != "" && call.Name != exec.ForcedTool {
			return &ToolScopeError{Tool: call.Name, Reason: "tool conflicts with forced tool"}
		}
		if call.ID == "" && (!checkedToolNameCorrelation(exec, response.Diagnostics) || names[call.Name] != 1 ||
			call.Args == "" || call.ArgsChunk != "") {
			return &ToolScopeError{Tool: call.Name, Reason: "unconfirmed or ambiguous ID-less tool correlation"}
		}
		if call.ArgsChunk != "" || !jsontext.Value(call.Args).IsValid() {
			return ErrIncompleteToolCallArgs
		}
		if !validCallIdentity(call) {
			return &ToolScopeError{Tool: call.Name, Reason: "invalid call identity"}
		}
	}
	return nil
}

func checkedToolNameCorrelation(exec *PromptExecution, report ExecutionDiagnostics) bool {
	if !slices.Contains(exec.Requirements.Capabilities, CapabilityToolNameCorrelation) {
		return false
	}
	for _, value := range []string{report.Profile.Provider, report.Profile.Endpoint, report.Profile.Model,
		report.Provenance, report.Snapshot} {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	if exec.ModelOptions != nil && exec.ModelOptions.Model != "" && exec.ModelOptions.Model != report.Profile.Model {
		return false
	}
	profile := exec.Requirements.Override
	if profile != nil && (ValidateCapabilityProfile(*profile) != nil || profile.Identity != report.Profile) {
		return false
	}
	evidence := correlationChecks(report.Checks)
	if evidence == nil || !correlationMIME(exec, evidence.media) || !correlationOptions(profile, evidence.options) {
		return false
	}
	checked := evidence.capabilities
	for _, key := range correlationRequirements(exec) {
		if checked[key] != 1 || (profile != nil && profile.Capabilities[key] != CapabilitySupported) {
			return false
		}
	}
	return correlationCache(exec, report, checked) && (profile == nil || !forbiddenCorrelation(profile, checked))
}

// Always derive required evidence from the request. A partial report must not
// turn a forbidden combination into a supported one.
func correlationRequirements(exec *PromptExecution) []string {
	required := append(slices.Clone(exec.Requirements.Capabilities), CapabilityTools, CapabilityToolNameCorrelation)
	if exec.ForcedTool != "" {
		required = append(required, CapabilityForcedToolSelection)
	}
	if exec.CacheResource != nil {
		required = append(required, CapabilityCacheReuse)
	}
	if exec.ResponseFormat != nil {
		if exec.Requirements.OutputMode == OutputSyntheticTool {
			required = append(required, CapabilitySyntheticOutput, CapabilityForcedToolSelection)
		} else {
			required = append(required, CapabilityStructuredOutput)
		}
	}
	for _, message := range exec.Messages {
		if len(message.ProviderState) > 0 || message.ContinuationUnavailable ||
			slices.ContainsFunc(message.MessageAnnotations, func(a MessageAnnotation) bool { return a.Required }) {
			required = append(required, CapabilityProviderState)
			break
		}
	}
	return required
}

func forbiddenCorrelation(profile *CapabilityProfile, checked map[string]int) bool {
	for _, combination := range profile.ForbiddenCombinations {
		if len(combination) > 0 &&
			!slices.ContainsFunc(combination, func(name string) bool { return checked[name] == 0 }) {
			return true
		}
	}
	return false
}

func responseCallNames(response *Response) (map[string]int, error) {
	parts := response.Content
	seen := make(map[string]bool)
	names := make(map[string]int)
	for _, part := range parts {
		if part == nil || isNilStructuredValue(part) {
			return nil, &ToolScopeError{Tool: "", Reason: "nil response part"}
		}
		switch part.(type) {
		case ToolResultPart, *ToolResultPart:
			return nil, &ToolScopeError{Tool: "", Reason: "tool results are not assistant content"}
		}
		if call, ok := toolCallPartValue(part); ok {
			names[call.Name]++
			// Full responses contain complete calls, not stream fragments. Never merge
			// duplicate full calls, which could hide an unexpected second side effect.
			if call.ID != "" {
				if seen[call.ID] {
					return nil, &ToolScopeError{Tool: call.Name, Reason: "duplicate tool call ID"}
				}
				seen[call.ID] = true
			}
		}
	}
	if len(names) == 0 && response.Outcome == OutcomeToolCalls {
		return nil, &ToolScopeError{Tool: "", Reason: "missing tool calls"}
	}
	return names, nil
}

func validCallIdentity(call ToolCallPart) bool {
	return utf8.ValidString(call.Name) && utf8.ValidString(call.ID) &&
		(call.ID == "" || strings.TrimSpace(call.ID) != "")
}

func correlationMIME(exec *PromptExecution, checked map[string]int) bool {
	profile := exec.Requirements.Override
	for _, mime := range exec.Requirements.OutputMIME {
		if !validBindingText(mime) || !consumeCheck(checked, "output_mime:"+mime) ||
			(profile != nil && !slices.Contains(profile.OutputMIME, mime)) {
			return false
		}
	}
	for _, message := range exec.Messages {
		if !checkedMedia(message.Content, profile, checked) {
			return false
		}
	}
	return true
}

func checkedMedia(parts []ContentPart, profile *CapabilityProfile, checked map[string]int) bool {
	for _, part := range parts {
		var mime string
		switch x := part.(type) {
		case MediaPart:
			mime = x.MIMEType
		case *MediaPart:
			mime = x.MIMEType
		case ToolResultPart:
			if !checkedMedia(x.Content, profile, checked) {
				return false
			}
			continue
		case *ToolResultPart:
			if !checkedMedia(x.Content, profile, checked) {
				return false
			}
			continue
		default:
			continue
		}
		if !validBindingText(mime) || !consumeCheck(checked, "input_mime:"+mime) ||
			(profile != nil && !slices.Contains(profile.InputMIME, mime)) {
			return false
		}
	}
	return true
}
