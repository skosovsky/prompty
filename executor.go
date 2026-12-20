package prompty

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/structuredcheck"
	"github.com/skosovsky/prompty/internal/toolcheck"
)

// ErrStructuredStep means the operation is unavailable in this correction chain.
var ErrStructuredStep = errors.New("prompty: structured step unavailable")

// StructuredSteps owns one serial sequence of typed attempts. Copies share
// the same position. The host owns retries, limits and the decision to continue.
type StructuredSteps[T any] struct{ chain *structuredChain }

type structuredChain struct {
	mu         sync.Mutex
	invoker    SyncInvoker
	work       *PromptExecution
	answer     *Response
	contextErr func() error
	stopped    bool
}

// NewStructuredSteps snapshots the input. Preparation errors are reported by Step.
func NewStructuredSteps[T any](invoker SyncInvoker, exec *PromptExecution) *StructuredSteps[T] {
	var chain structuredChain
	chain.invoker, chain.work = invoker, exec.Clone()
	return &StructuredSteps[T]{chain: &chain}
}

// NewStructuredExecutor returns the short, serial form of Step. Each call
// performs at most one attempt. Use NewStructuredSteps for response access
// or for a host correction after successful decoding.
func NewStructuredExecutor[T any](invoker SyncInvoker, exec *PromptExecution) func(context.Context) (*T, error) {
	steps := NewStructuredSteps[T](invoker, exec)
	return func(ctx context.Context) (*T, error) {
		v, _, err := steps.Step(ctx)
		return v, err
	}
}

// Ready reports whether Step is currently allowed. It does not run preflight.
func (s *StructuredSteps[T]) Ready() bool {
	if s == nil || s.chain == nil || !s.chain.mu.TryLock() {
		return false
	}
	defer s.chain.mu.Unlock()
	return !s.chain.stopped && s.chain.answer == nil
}

// Step performs at most one Execute. On failure the DTO is nil. A checked
// response, if available, is diagnostic even when transport also failed.
// Repairable validation failures prepare the next request without sending it.
// After success, call Feedback once to permit another Step.
func (s *StructuredSteps[T]) Step(ctx context.Context) (*T, *Response, error) {
	if s == nil || s.chain == nil || !s.chain.mu.TryLock() {
		return nil, nil, ErrStructuredStep
	}
	c := s.chain
	defer c.mu.Unlock()
	if c.stopped || c.answer != nil {
		return nil, nil, ErrStructuredStep
	}
	c.stopped = true
	var attempt structuredAttempt
	value, err := runStructured[T](ctx, c.invoker, c.work, &attempt)
	if err == nil {
		c.answer = attempt.response
		c.contextErr = func() error { return toolcheck.Err(ctx) }
		c.work = attempt.work
		c.stopped = false
		return value, CloneResponse(c.answer), nil
	}
	if !attempt.correction && !attempt.retryDocument {
		return nil, attempt.response, err
	}
	next, err := attempt.nextRequest(err)
	if canceled := toolcheck.Err(ctx); canceled != nil {
		return nil, attempt.response, errclass.JoinIndependent(canceled, err)
	}
	if next != nil {
		c.work = next
		c.stopped = false
	}
	return nil, attempt.response, err
}

// StopsStructuredCorrection reports whether a host validation failure
// prevents feedback. It checks cancellation, state, recording, protocol
// and transport failures and stops when error inspection panics.
// A false result does not authorize a retry. For Step errors use Ready.
func StopsStructuredCorrection(err error) bool {
	return err != nil && classifyStructuredFailure(err, nil) != structuredcheck.Invalid
}

func classifyStructuredFailure(err, decode error) structuredcheck.Kind {
	return structuredcheck.Classify(err, decode,
		ErrProviderState, ErrStateDestination, ErrStateExpired, ErrStateUnavailable,
		ErrCapture, ErrCaptureUnsupported, ErrCaptureReport, ErrStreamProtocol)
}

// nextRequest preserves the attempt failure whether or not repair is allowed.
func (a *structuredAttempt) nextRequest(err error) (*PromptExecution, error) {
	if !a.outputClassified {
		kind := classifyStructuredFailure(err, nil)
		if kind == structuredcheck.Unknown {
			return nil, errclass.PreserveFailure(err)
		}
		if kind != structuredcheck.Invalid {
			return nil, err
		}
	}
	if a.correction {
		next, repairErr := a.correct(err)
		if repairErr != nil {
			return nil, errclass.JoinIndependent(err, repairErr)
		}
		return next, err
	}
	if a.retryDocument && !a.response.ContinuationUnavailable {
		return a.work, err
	}
	return nil, err
}

// Feedback adds the successful assistant message and one host-approved
// user message. It never invokes the provider. Keep the Step context alive
// until Feedback returns. Never pass private diagnostic text.
func (s *StructuredSteps[T]) Feedback(text string) error {
	if s == nil || s.chain == nil || !s.chain.mu.TryLock() {
		return ErrStructuredStep
	}
	c := s.chain
	defer c.mu.Unlock()
	if c.stopped || c.answer == nil || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return ErrStructuredStep
	}
	if err := c.checkContext(); err != nil {
		return err
	}
	msg, err := c.answer.AssistantMessage()
	if err != nil {
		return err
	}
	next, err := appendCorrection(c.work, msg, NewUserMessage(text), c.answer.Diagnostics.Profile)
	if err != nil {
		return err
	}
	if err := c.checkContext(); err != nil {
		return err
	}
	c.work, c.answer, c.contextErr = next, nil, nil
	return nil
}

func (c *structuredChain) checkContext() error {
	err := c.contextErr()
	if err != nil {
		c.stopped = true
		c.work, c.answer, c.contextErr = nil, nil, nil
	}
	return err
}

func (a *structuredAttempt) correct(cause error) (*PromptExecution, error) {
	var assistant *ChatMessage
	var follow ChatMessage
	var dest ProfileIdentity
	if a.response != nil {
		dest = a.response.Diagnostics.Profile
		if a.response.Outcome != OutcomeCompleted && a.response.Outcome != OutcomeToolCalls {
			return nil, ErrResponseOutcome
		}
	}
	switch failure := cause.(type) { //nolint:errorlint // Only the direct correction selected by receive or readStructured.
	case *ValidationError:
		assistant = failure.RawAssistantMessage
		text := validationFeedbackText
		if failure.FeedbackPrompt == semanticGuidance {
			text = semanticGuidance
		}
		follow = NewUserMessage(text)
	case *ToolCallError:
		assistant = failure.RawAssistantMessage
		if a.response != nil {
			msg, err := a.response.AssistantMessage()
			if err != nil {
				return nil, err
			}
			assistant = &msg
		}
		if assistant == nil {
			return nil, ErrToolScope
		}
		results, err := safeToolFeedback(assistant.Content, failure.ToolResults)
		if err != nil {
			return nil, err
		}
		follow = newToolMessageWithContent(results)
	default:
		return nil, ErrStructuredStep
	}
	if assistant == nil {
		return nil, ErrStructuredStep
	}
	return appendCorrection(a.work, *assistant, follow, dest)
}

func safeToolFeedback(parts, results []ContentPart) ([]ContentPart, error) {
	calls, err := toolCallsFromContent(parts)
	if err != nil {
		return nil, err
	}
	if len(calls) == 0 || len(calls) != len(results) {
		return nil, ErrToolScope
	}
	out := make([]ContentPart, len(calls))
	for i, call := range calls {
		part, ok := results[i].(ToolResultPart)
		if ptr, isPtr := results[i].(*ToolResultPart); isPtr && ptr != nil {
			part, ok = *ptr, true
		}
		if !ok || !part.IsError || part.ToolCallID != call.ID || part.Name != call.Name {
			return nil, ErrToolScope
		}
		// Preserve only the known skipped-sibling hint. Never forward arbitrary results.
		out[i] = newToolErrorPart(call.ID, call.Name, safeArgumentHint(part.Content))
	}
	return out, nil
}

func safeArgumentHint(parts []ContentPart) string {
	if len(parts) == 1 {
		switch text := parts[0].(type) {
		case TextPart:
			if text.Text == skippedSibling {
				return skippedSibling
			}
		case *TextPart:
			if text != nil && text.Text == skippedSibling {
				return skippedSibling
			}
		}
	}
	return invalidArguments
}

// Metadata shape is independent of the destination a SyncInvoker selects.
func validateStructuredMessage(msg ChatMessage) error {
	if msg.ContinuationUnavailable {
		return ErrStateUnavailable
	}
	if err := ValidateMessageAnnotations(msg.MessageAnnotations); err != nil {
		return err
	}
	return ValidatePartAssociations(msg.Content, msg.ProviderState, msg.Annotations)
}

func appendCorrection(
	work *PromptExecution,
	assistant, follow ChatMessage,
	dest ProfileIdentity,
) (*PromptExecution, error) {
	if assistant.Role != RoleAssistant {
		return nil, ErrStructuredStep
	}
	if err := validateHistoryMessage(assistant); err != nil {
		return nil, err
	}
	if err := validateStructuredMessage(assistant); err != nil {
		return nil, err
	}
	names, err := responseCallNames(NewResponse(assistant.Content))
	if err != nil {
		return nil, err
	}
	if (len(names) > 0) != (follow.Role == RoleTool) {
		return nil, ErrToolScope
	}
	if err = checkToolContinuation(work, &assistant, dest); err != nil {
		return nil, err
	}
	next := work.Clone()
	next.Messages = append(next.Messages, cloneChatMessage(assistant), follow)
	if follow.Role == RoleTool {
		if err := validateToolHistory(next); err != nil {
			return nil, err
		}
	}
	return next, nil
}
