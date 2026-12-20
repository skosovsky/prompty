package dispatch

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

// NewBusinessError explicitly identifies an application rejection that can
// safely be reported as a constant message. The reason stays with the host.
func NewBusinessError(privateReason string) error {
	return &requestedRejectionError{reason: privateReason}
}

type requestedRejectionError struct{ reason string }

func (*requestedRejectionError) Error() string { return "business rejection" }
func (*requestedRejectionError) Unwrap() error { return toolsy.ErrValidation }

type businessScopeKey struct{}
type businessScope struct {
	name, id string
	obs      *observation
}

type businessRejectionError struct {
	name, id string
	proof    atomic.Pointer[businessProof]
}

// MapBusinessErrors is the outer registry middleware for explicit application
// rejections. Leave the marker outside ToolError until the typed handler has
// returned, so toolsy cannot select it out of a chain with other failures.
func MapBusinessErrors(next toolsy.Tool) toolsy.Tool { return businessTool{next} }

type businessTool struct{ toolsy.Tool }

func (t businessTool) UnwrapNext() toolsy.Tool { return t.Tool }

// SupportsPreparedExecution preserves the wrapped tool's actual profile boundary.
func (t businessTool) SupportsPreparedExecution() bool {
	prepared, ok := t.Tool.(toolsy.PreparedExecutionTool)
	return ok && prepared.SupportsPreparedExecution()
}

// AdmitInput keeps the host's optional input check available on the registered
// tool. Bridge.Admit never calls it because binding belongs to toolsy.
func (t businessTool) AdmitInput(
	ctx context.Context,
	call toolsy.CallContext,
	input toolsy.ToolInput,
) (toolsy.ToolInput, error) {
	return toolsy.AdmitInput(ctx, t.Tool, call, input)
}

func (t businessTool) Execute(
	ctx context.Context,
	env *toolsy.RunEnv,
	input toolsy.ToolInput,
	yield func(toolsy.Chunk) error,
) error {
	scope := businessScope{name: t.Manifest().Name, id: input.CallID, obs: nil}
	if obs, ok := ctx.Value(observationKey{}).(*observation); ok && obs.id == scope.id && obs.name == scope.name {
		scope.obs = obs
	}
	// Nested sessions must report through their caller, never directly to this batch.
	ctx = context.WithValue(ctx, observationKey{}, struct{}{})
	err := t.Tool.Execute(context.WithValue(ctx, businessScopeKey{}, scope), env, input, yield)
	return classifyBusinessError(scope, err)
}

// BusinessHandler wraps the final handler passed to toolsy.NewTool. Only a
// zero result and a single application rejection can authorize continuation.
func BusinessHandler[A, R any](
	name string,
	fn func(context.Context, *toolsy.RunEnv, A) (R, error),
) func(context.Context, *toolsy.RunEnv, A) (R, error) {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, env *toolsy.RunEnv, args A) (R, error) {
		result, err := fn(context.WithValue(ctx, businessScopeKey{}, struct{}{}), env, args)
		return businessResult(ctx, name, result, err)
	}
}

// TypedBusinessHandler wraps TypedToolSpec.Handler before toolsy reduces errors.
// An effect, control or partial value prevents business-error projection.
func TypedBusinessHandler[S, C, A, R, E any](
	name string,
	fn func(context.Context, toolsy.TypedCallContext[S, C], *toolsy.RunEnv, toolsy.ValidatedArgs[A]) (toolsy.ToolResult[R, E], error),
) func(context.Context, toolsy.TypedCallContext[S, C], *toolsy.RunEnv, toolsy.ValidatedArgs[A]) (toolsy.ToolResult[R, E], error) {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, call toolsy.TypedCallContext[S, C], env *toolsy.RunEnv, args toolsy.ValidatedArgs[A]) (toolsy.ToolResult[R, E], error) {
		result, err := fn(context.WithValue(ctx, businessScopeKey{}, struct{}{}), call, env, args)
		return businessResult(ctx, name, result, err)
	}
}

func businessResult[R any](ctx context.Context, name string, result R, err error) (R, error) {
	if err == nil {
		return result, nil
	}
	_, exact := err.(*requestedRejectionError) //nolint:errorlint // Reject wrappers before toolsy selects a cause.
	scope, ok := ctx.Value(businessScopeKey{}).(businessScope)
	if !ok || scope.name != name {
		return result, err
	}
	if exact && reflect.ValueOf(&result).Elem().IsZero() {
		return result, classifyBusinessError(scope, err)
	}
	// Preserve all causes before toolsy may select a single ToolError.
	if scope.obs != nil {
		scope.obs.capture(err)
	}
	return result, err
}

func classifyBusinessError(scope businessScope, err error) error {
	request, exact := err.(*requestedRejectionError) //nolint:errorlint // Wrapped and joined failures must stop dispatch.
	if !exact || request == nil {
		return err
	}
	rejection := toolsy.NewValidationError(request.reason)
	var marker businessRejectionError
	marker.name, marker.id = scope.name, scope.id
	rejection.Err = &marker
	return rejection
}

type businessProof struct {
	callID, name string
	identity     Identity
	cause        error
}

type observationKey struct{}
type observation struct {
	id, name string
	failure  atomic.Pointer[error]
}

// The typed handler and middleware can each report causes that toolsy
// drops later. Neither observation supersedes the other.
func (o *observation) capture(err error) {
	for {
		previous := o.failure.Load()
		combined := err
		if previous != nil {
			combined = errors.Join(*previous, err)
		}
		if o.failure.CompareAndSwap(previous, &combined) {
			return
		}
	}
}

// ObserveExecution must be installed via toolsy.WithOnAfterExecute to opt in
// to business errors. Session.RunCall can otherwise discard joined causes.
func ObserveExecution(ctx context.Context, call toolsy.ToolCall, summary toolsy.ExecutionSummary, _ time.Duration) {
	e, exact := summary.Error.(*toolsy.ToolError) //nolint:errorlint // Session may discard wrappers around tool errors.
	if ctx != nil && summary.Error != nil && !exact {
		if obs, ok := ctx.Value(observationKey{}).(*observation); ok && obs.id == summary.CallID &&
			obs.name == summary.ToolName {
			obs.capture(summary.Error)
		}
	}
	marker, ok := errors.AsType[*businessRejectionError](summary.Error)
	if !ok || marker == nil {
		return
	}
	identity, _ := IdentityFromContext(ctx)
	proof := &businessProof{identity: identity, callID: call.Input.CallID, name: call.ToolName, cause: summary.Error}

	if exact && e != nil && e.Err == marker && //nolint:errorlint // Require pointer identity.
		marker.id == summary.CallID && marker.name == summary.ToolName && summary.ChunksDelivered == 0 && summary.ErrorChunks == 0 &&
		summary.CallID == proof.callID && summary.ToolName == proof.name {
		proof.cause = nil
	}
	if !marker.proof.CompareAndSwap(nil, proof) {
		var invalid businessProof
		invalid.cause = ErrUnknown
		marker.proof.Store(&invalid)
	}
}

func (*businessRejectionError) Error() string { return "business rejection" }
func (*businessRejectionError) Unwrap() error { return toolsy.ErrValidation }

// Projection is deny-by-default for empty results and business failures.
type Projection struct {
	AllowEmpty         bool
	AllowBusinessError bool
}

// Project converts only validated model payloads. Check the Go error first.
func (p Projection) Project(
	provider string,
	call prompty.ToolCallPart,
	out toolsy.ToolOutcome,
) (prompty.ToolResultPart, error) {
	var zero prompty.ToolResultPart
	if err := progressError(out.Progress); err != nil {
		return zero, errors.Join(ErrProjection, err, executionError(out))
	}
	if !validID(call.ID) || !validID(call.Name) || call.Name != out.ToolName || len(out.Controls) != 0 ||
		out.Envelope.Audience != toolsy.AudienceModel {
		if out.ExecutionError != nil {
			return zero, errors.Join(ErrProjection, out.ExecutionError)
		}
		return zero, ErrProjection
	}
	if err := completionReason(out.CompletionPolicy, out); err != nil {
		return zero, errors.Join(ErrProjection, err, executionError(out))
	}
	text, isError, err := p.payload(provider, call.ID, out)
	if err != nil {
		return zero, err
	}
	return prompty.ToolResultPart{
		CachePolicy: nil, ToolCallID: call.ID,
		Name:    call.Name,
		IsError: isError,
		Content: []prompty.ContentPart{prompty.TextPart{Text: text, CachePolicy: nil}},
	}, nil
}

func (p Projection) payload(provider, callID string, o toolsy.ToolOutcome) (string, bool, error) {
	env := o.Envelope
	if o.ExecutionError != nil {
		return p.businessPayload(provider, callID, o)
	}
	if env.Kind != toolsy.ToolEnvelopeKindResult || env.Error != nil || !bytes.Equal(env.Raw, o.Result) ||
		env.MimeType != o.ResultMimeType {
		return "", false, ErrProjection
	}
	if o.EmptyResult || o.Noop {
		if p.AllowEmpty && len(o.Result) == 0 && o.Noop != o.EmptyResult &&
			((o.Noop && len(o.Effects) == 0 && o.Status == toolsy.OutcomeNoopSuccess) || (!o.Noop && o.EmptyResult && o.Status == toolsy.OutcomeEmptySuccess)) &&
			(validDelivery(o) || env.MimeType == "" && env.DeliveryClass == toolsy.DeliveryClassStructured) {
			return "No result.", false, nil
		}
		return "", false, ErrProjection
	}
	if o.Status != toolsy.OutcomeSuccess || len(o.Result) == 0 || !utf8.Valid(o.Result) || !validDelivery(o) {
		return "", false, ErrProjection
	}
	if env.DeliveryClass == toolsy.DeliveryClassStructured && !jsontext.Value(o.Result).IsValid() {
		return "", false, ErrProjection
	}
	return string(o.Result), false, nil
}

func validDelivery(o toolsy.ToolOutcome) bool {
	for _, r := range o.ResultMimeType {
		if r >= utf8.RuneSelf {
			return false
		}
	}
	mt, charset, has := strings.Cut(strings.ToLower(o.ResultMimeType), ";")
	if has {
		switch strings.Trim(charset, " \t") {
		case "charset=utf-8", `charset="utf-8"`:
		default:
			return false
		}
	}
	return mt == "application/json" && o.Envelope.DeliveryClass == toolsy.DeliveryClassStructured ||
		mt == "text/plain" && o.Envelope.DeliveryClass == toolsy.DeliveryClassText
}

func (p Projection) allowsBusinessError(provider string, o toolsy.ToolOutcome) bool {
	env := o.Envelope
	return p.AllowBusinessError && (provider == "anthropic" || provider == "gemini") &&
		o.Status == toolsy.OutcomeBusinessError && env.Kind == toolsy.ToolEnvelopeKindError && env.Error != nil &&
		matchesFailure(env.Error, o.ExecutionError) && validErrorWire(env) &&
		o.ExecutionError.Code == toolsy.CodeValidationFailed &&
		env.DeliveryClass == toolsy.DeliveryClassStructured && env.MimeType == toolsy.MimeTypeToolErrorJSON &&
		o.ResultMimeType == "" && o.TypedResult == nil && env.Result == nil && len(o.Effects) == 0 && len(o.Result) == 0 && !o.EmptyResult && !o.Noop
}

// A validation label alone cannot downgrade an operation, denial, control
// or cancellation to a correctable error. Check the wire fields separately from the local marker.
func matchesFailure(a, b *toolsy.ToolError) bool {
	return a != nil && b != nil && !a.Retryable && !b.Retryable &&
		a.Code == b.Code && a.Reason == b.Reason && a.SafeMessage == b.SafeMessage && slices.Equal(a.FixableArgs, b.FixableArgs)
}

func validErrorWire(env toolsy.ToolEnvelope) bool {
	if env.Raw == nil {
		return true
	}
	if !jsontext.Value(env.Raw).IsValid() {
		return false
	}
	var chunk toolsy.Chunk
	chunk.Event = toolsy.EventResult
	chunk.IsError = true
	chunk.Data, chunk.MimeType = env.Raw, env.MimeType
	return matchesFailure(chunk.ToolEnvelope().Error, env.Error)
}

func confirmedError(o toolsy.ToolOutcome) *businessProof {
	if o.Envelope.Error == nil || o.ExecutionError == nil {
		return nil
	}
	m, ok := o.ExecutionError.Err.(*businessRejectionError) //nolint:errorlint // Only a direct marker can be confirmed.
	if !ok || m == nil ||
		o.Envelope.Error.Err != m { //nolint:errorlint // The envelope must carry the identical unwrapped marker.
		return nil
	}
	return m.proof.Load()
}

func (p Projection) businessPayload(provider, callID string, o toolsy.ToolOutcome) (string, bool, error) {
	proof := confirmedError(o)
	if proof == nil || proof.callID != callID || proof.name != o.ToolName {
		return "", false, errors.Join(ErrProjection, o.ExecutionError)
	}
	if proof.cause != nil || !p.allowsBusinessError(provider, o) {
		return "", false, errors.Join(ErrProjection, o.ExecutionError, proof.cause)
	}
	return "Tool rejected the request.", true, nil
}

func progressError(progress []toolsy.Chunk) error {
	var reasons []error
	for _, c := range progress {
		if failure := progressFailure(c); failure != nil {
			reasons = append(reasons, failure)
		}
	}
	return errors.Join(reasons...)
}

func progressFailure(c toolsy.Chunk) error {
	var reasons []error
	if c.IsError ||
		c.Envelope != nil && (c.Envelope.Error != nil || c.Envelope.Kind == toolsy.ToolEnvelopeKindError) {
		if failure := c.ToolEnvelope().Error; failure != nil {
			reasons = append(reasons, failure)
		} else {
			reasons = append(reasons, ErrUnknown)
		}
		// Wire reconstruction may omit the original in-process cause.
		if c.Envelope != nil && c.Envelope.Error != nil && c.Envelope.Error.Err != nil {
			reasons = append(reasons, c.Envelope.Error.Err)
		}
	}
	if c.Event != toolsy.EventProgress || c.Control != nil || len(c.Controls) > 0 {
		reasons = append(reasons, ErrUnknown)
		if c.Control != nil {
			reasons = append(reasons, toolsy.ControlErrorFromSignal(c.Control))
		}
		for _, signal := range c.Controls {
			reasons = append(reasons, toolsy.ControlErrorFromSignal(signal))
		}
	}
	return errors.Join(reasons...)
}
