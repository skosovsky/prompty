package localtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/toolcheck"
)

// CallError identifies the first failed local call. ID is empty for name correlation.
type CallError struct {
	ID   string
	Name string
	Err  error
}

func (e *CallError) Error() string {
	return fmt.Sprintf("local function %q failed (call %q)", e.Name, e.ID)
}
func (e *CallError) Unwrap() error { return e.Err }

// A batch belongs to one admission attempt. Discard every prepared DTO on failure.
type batch struct {
	registry *TypedToolRegistry
	calls    []boundCall
}

func (b *batch) ValidateToolCall(name, raw string) error {
	run, err := b.registry.prepare(name, raw)
	if err == nil {
		b.calls = append(b.calls, run)
	}
	return err
}

// ExecuteWithTypedTools calls the model once, admits all calls, then runs pure functions in order.
// Only complete success produces a new history. Errors retain host evidence.
func ExecuteWithTypedTools(
	ctx context.Context,
	invoker prompty.SyncInvoker,
	exec *prompty.PromptExecution,
	tools *TypedToolRegistry,
) (*prompty.PromptExecution, error) {
	if toolcheck.Missing(invoker) ||
		exec == nil ||
		tools == nil {
		return nil, errors.New("localtools: invoker, execution and registry are required")
	}
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	work := exec.Clone()
	plan, err := prompty.PrepareToolAdmission(ctx, work)
	if err != nil {
		return nil, err
	}
	resp, err := invoker.Execute(ctx, work.Clone())
	response := prompty.CloneResponse(resp)
	if cause := errclass.JoinIndependent(err, toolcheck.Err(ctx)); cause != nil {
		return nil, &prompty.ToolDispatchError{Response: response, Err: cause}
	}
	prepared := &batch{registry: tools, calls: nil}
	calls, err := plan.Admit(ctx, response, prepared)
	if err != nil {
		return nil, err
	}
	msg, err := response.AssistantMessage()
	if err != nil {
		return nil, &prompty.ToolDispatchError{Response: response, Err: err}
	}
	history := work.AddMessage(msg)
	for i, call := range calls {
		if err := prompty.ValidateExecutionToolScope(history); err != nil {
			return nil, err
		}
		raw, callErr := prepared.calls[i](ctx)
		if cause := errclass.JoinIndependent(callErr, toolcheck.Err(ctx)); cause != nil {
			return nil, &CallError{ID: call.ID, Name: call.Name, Err: cause}
		}
		var result prompty.ToolResultPart
		result.Name, result.ToolCallID, result.Content = call.Name, call.ID, []prompty.ContentPart{
			prompty.TextPart{Text: toolResultText(raw), CachePolicy: nil},
		}
		var message prompty.ChatMessage
		message.Role, message.Content = prompty.RoleTool, []prompty.ContentPart{result}
		history = history.AddMessage(message)
	}
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	return history, nil
}

func toolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err == nil && s != nil {
		return *s
	}
	return string(raw)
}
