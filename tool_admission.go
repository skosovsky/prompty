package prompty

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"time"

	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/toolcheck"
)

// AdmitToolCalls validates an entire response batch without provider dispatch or
// handler invocation. It returns owned complete calls, or no calls on error.
// The execution's original schemas and scope remain the admission boundary.
// The validator must be pure; authorization and lifecycle policy belong to caller.
// Inputs may not be mutated concurrently. See docs/host-tool-dispatch.md.
func AdmitToolCalls(
	ctx context.Context,
	exec *PromptExecution,
	response *Response,
	validator ToolValidator,
) ([]ToolCallPart, error) {
	if exec == nil || toolcheck.Missing(validator) {
		return nil, errors.New("tool admission: execution and validator are required")
	}
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	snapshot := CloneResponse(response)
	plan, err := PrepareToolAdmission(ctx, exec)
	if err != nil {
		return nil, err
	}
	return plan.admit(ctx, snapshot, validator)
}

// ToolAdmission holds an isolated execution and its compiled input schemas.
// Prepare before dispatch and admit the complete response for that execution.
type ToolAdmission struct {
	execution *PromptExecution
	schemas   map[string]ValueValidator
}

// PrepareToolAdmission checks scope and compiles the original tool schemas.
// It invokes neither a model nor a handler.
func PrepareToolAdmission(ctx context.Context, exec *PromptExecution) (*ToolAdmission, error) {
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	if exec == nil {
		return nil, errors.New("tool admission: execution is required")
	}
	work := exec.Clone()
	if err := validateToolHistory(work); err != nil {
		return nil, err
	}
	schemas, err := compileToolSchemas(ctx, work)
	if err != nil {
		return nil, errclass.JoinIndependent(err, toolcheck.Err(ctx))
	}
	var unknown ProfileIdentity
	if err := errclass.JoinIndependent(
		toolcheck.Err(ctx),
		ValidateExecutionToolScope(work),
		checkToolContinuation(work, nil, unknown),
	); err != nil {
		return nil, err
	}
	return &ToolAdmission{execution: work, schemas: schemas}, nil
}

// Admit validates a response without executing any calls. The validator must be pure.
func (p *ToolAdmission) Admit(
	ctx context.Context,
	response *Response,
	validator ToolValidator,
) ([]ToolCallPart, error) {
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	return p.admit(ctx, CloneResponse(response), validator)
}

func (p *ToolAdmission) admit(
	ctx context.Context,
	response *Response,
	validator ToolValidator,
) ([]ToolCallPart, error) {
	if p == nil || p.execution == nil || toolcheck.Missing(validator) {
		return nil, errors.New("tool admission: prepared execution and validator are required")
	}
	return admitToolCalls(ctx, p.execution, response, validator, p.schemas)
}

func admitToolCalls(
	ctx context.Context,
	exec *PromptExecution,
	response *Response,
	validator ToolValidator,
	schemas map[string]ValueValidator,
) ([]ToolCallPart, error) {
	if err := errclass.JoinIndependent(toolcheck.Err(ctx), ValidateExecutionToolScope(exec)); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	if response == nil {
		return nil, &ToolDispatchError{Response: nil, Err: ErrResponseOutcome}
	}
	if err := validateToolResponseWire(response); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	if response.ContinuationUnavailable {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: ErrStateUnavailable}
	}
	if response.Outcome != OutcomeCompleted && response.Outcome != OutcomeToolCalls {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: &OutcomeError{
			Outcome: response.Outcome, FinishReason: response.FinishReason,
		}}
	}
	if err := validateResponseToolScope(exec, response); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	message, err := response.AssistantMessage()
	if err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	if err = ValidateCachePolicies([]ChatMessage{message}); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	if err = checkToolContinuation(exec, &message, response.Diagnostics.Profile); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	calls, err := toolCallsFromContent(response.Content)
	if err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	callErrors := validateToolBatch(ctx, calls, schemas, validator)
	causes := callErrors
	if canceled := toolcheck.Err(ctx); canceled != nil {
		causes = append(causes, canceled)
	}
	if batchErr := errclass.JoinIndependent(causes...); batchErr != nil {
		return nil, &ToolCallError{
			RawAssistantMessage: &message, ToolResults: toolValidationResults(calls, callErrors),
			Err: batchErr, Response: cloneResponse(response),
		}
	}
	if err = checkToolContinuation(exec, &message, response.Diagnostics.Profile); err != nil {
		return nil, &ToolDispatchError{Response: cloneResponse(response), Err: err}
	}
	return calls, nil
}

// Use the same lossless representation as continuation, before any callbacks.
func validateToolHistory(exec *PromptExecution) error {
	for _, def := range exec.Tools {
		if len(def.Parameters) > 0 && !def.Parameters.IsValid() {
			return ErrSchemaUnsupported
		}
	}
	wire, err := MarshalExecution(exec, WirePolicy{State: StatePreserve})
	if err != nil {
		if errors.Is(err, ErrCapabilityProfile) {
			return errclass.JoinIndependent(ErrToolScope, err)
		}
		return err
	}
	restored, err := UnmarshalExecution(wire)
	if err != nil {
		return err
	}
	for _, msg := range restored.Messages {
		if err = validateHistoryMessage(msg); err != nil {
			return err
		}
	}
	return nil
}

// UnmarshalExecution normalizes pointer and value parts to values.
func validateHistoryMessage(msg ChatMessage) error {
	if msg.ContinuationUnavailable {
		return ErrStateUnavailable
	}
	if msg.Role == RoleAssistant {
		if err := validateHistoryCalls(msg.Content); err != nil {
			return err
		}
	}
	for _, part := range msg.Content {
		switch x := part.(type) {
		case ToolCallPart:
			if err := validateHistoryCall(msg.Role, x); err != nil {
				return err
			}
		case ToolResultPart:
			if msg.Role != RoleTool || !validHistoryResult(x) {
				return ErrToolScope
			}
		}
	}
	return nil
}

func validHistoryResult(part ToolResultPart) bool {
	if (part.ToolCallID != "" && !validBindingText(part.ToolCallID)) ||
		(part.Name != "" && !validBindingText(part.Name)) ||
		(part.Name == "" && part.ToolCallID == "") {
		return false
	}
	for _, child := range part.Content {
		switch child.(type) {
		case ToolCallPart, ToolResultPart:
			return false
		}
	}
	return true
}

func validateToolResponseWire(response *Response) error {
	wire, err := MarshalResponse(response, WirePolicy{State: StatePreserve})
	if err != nil {
		return err
	}
	_, err = UnmarshalResponse(wire)
	return err
}

func validateHistoryCalls(parts []ContentPart) error {
	names, err := responseCallNames(NewResponse(parts))
	if err != nil {
		return err
	}
	for _, part := range parts {
		if call, ok := toolCallPartValue(part); ok && call.ID == "" && names[call.Name] != 1 {
			return ErrToolScope
		}
	}
	return nil
}

func validateHistoryCall(role Role, x ToolCallPart) error {
	if role != RoleAssistant || !validBindingText(x.Name) || !validCallIdentity(x) {
		return ErrToolScope
	}
	if x.ArgsChunk != "" || !jsontext.Value(x.Args).IsValid() {
		return ErrIncompleteToolCallArgs
	}
	return validateToolCallSource(x)
}

// An invoker need not expose its destination before dispatch. Check expiry
// regardless, and verify all available bindings before handing out calls.
func checkToolContinuation(exec *PromptExecution, assistant *ChatMessage, dest ProfileIdentity) error {
	messages := exec.Messages
	if assistant != nil {
		messages = append(slices.Clip(messages), *assistant)
	}
	now := time.Now()
	if override := exec.Requirements.Override; override != nil {
		if err := ValidateContinuation(messages, override.Identity, now); err != nil {
			return err
		}
	}
	if dest.Provider != "" && dest.Endpoint != "" && validModelScope(dest) {
		return ValidateContinuation(messages, dest, now)
	}
	for _, msg := range messages {
		for _, state := range msg.ProviderState {
			if expiry := state.Envelope.ExpiresAt; expiry != nil && !now.Before(*expiry) {
				return ErrStateExpired
			}
		}
	}
	return nil
}
