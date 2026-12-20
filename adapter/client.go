package adapter

import (
	"context"
	"errors"
	"fmt"
	"iter"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/structuredcheck"
)

const captureErrorCanceled = "canceled"

// clientImpl implements prompty.Invoker via ProviderAdapter.
type clientImpl[Req any, Resp any] struct {
	adapter ProviderAdapter[Req, Resp]
}

// Execute performs profile preflight → Translate → Execute → ParseResponse.
func (c *clientImpl[Req, Resp]) Execute(
	ctx context.Context,
	exec *prompty.PromptExecution,
) (*prompty.Response, error) {
	result, err := c.execute(ctx, exec, nil)
	// Only an invoker that owns the model turn can return direct correction
	// evidence. Translation and transport failures have no parsed response.
	if result == nil {
		switch err.(type) { //nolint:errorlint // Wrapped failures already stop a structured attempt.
		case *prompty.ValidationError, *prompty.ToolCallError:
			return nil, errors.Join(err)
		}
	}
	return result, err
}

func (c *clientImpl[Req, Resp]) execute(
	ctx context.Context, exec *prompty.PromptExecution, active **PreparedRequest[Req],
) (*prompty.Response, error) {
	prepared, err := Prepare(c.adapter, exec, "")
	if err != nil {
		return nil, err
	}
	if active != nil {
		*active = prepared
	}
	if contextErr := ctx.Err(); contextErr != nil {
		terminalErr := captureSyncTerminal(ctx, prepared, nil, captureErrorCanceled, active != nil)
		return nil, errors.Join(contextErr, terminalErr)
	}
	if captureErr := captureBeforeDispatch(ctx, prepared); captureErr != nil {
		return nil, finishSyncFailure(ctx, prepared, nil, active != nil, errors.Join(captureErr), captureErrorRecording)
	}
	if kind, dispatchErr := c.beginDispatch(ctx, prepared); dispatchErr != nil {
		return nil, finishSyncFailure(ctx, prepared, nil, active != nil, errors.Join(dispatchErr), kind)
	}
	resp, err := c.adapter.Execute(ctx, prepared.request)
	if err != nil {
		return nil, finishSyncFailure(ctx, prepared, nil, active != nil, err, captureErrorOperation)
	}
	captureErr := captureProviderResponse(ctx, prepared.capture, c.adapter, resp, prepared.diagnostics.Schemas)
	var result *prompty.Response
	if parser, ok := any(c.adapter).(ProfileResponseParser[Resp]); ok {
		result, err = parser.ParseResponseForProfile(resp, prepared.Diagnostics().Profile)
	} else {
		result, err = c.adapter.ParseResponse(resp)
	}
	if result == nil && err == nil {
		err = ErrInvalidResponse
	}
	if err != nil {
		return finishParseFailure(ctx, prepared, result, active != nil, err, captureErr)
	}
	result.Diagnostics = prepared.Diagnostics()
	metadataErr := prompty.ValidateResponseMetadata(result)
	outputChecked, validationErr := false, metadataErr
	if metadataErr == nil {
		outputChecked, validationErr = prepared.schemas.checkResponse(ctx, result)
	}
	if active != nil {
		return result, errclass.BufferedFailure(validationErr, captureErr)
	}
	partsErr := captureCanonical(
		ctx,
		prepared.capture,
		prompty.CaptureCanonicalParts,
		result,
		"",
		prepared.diagnostics.Schemas,
	)
	kind := structuredcheck.Classify(
		validationErr,
		prompty.ErrSchemaJSONDecode,
		prompty.ErrProviderState, prompty.ErrStateDestination, prompty.ErrStateExpired, prompty.ErrStateUnavailable,
		prompty.ErrCapture,
		prompty.ErrCaptureUnsupported,
		prompty.ErrCaptureReport,
		prompty.ErrStreamProtocol,
	)
	var errorKind string
	var failed bool
	if prepared.capture.Enabled() {
		errorKind, failed = syncCaptureKind(kind, metadataErr, validationErr, captureErr, partsErr)
	}
	if failed {
		kind = structuredcheck.Unknown
	}
	terminalErr := captureCanonical(
		ctx,
		prepared.capture,
		prompty.CaptureTerminal,
		result,
		errorKind,
		prepared.diagnostics.Schemas,
	)
	result.Diagnostics = prepared.Diagnostics()
	cause := syncResultError(ctx, result, outputChecked, kind, validationErr, captureErr, partsErr, terminalErr)
	if failed && validationErr == nil {
		cause = errclass.PreserveFailure(cause)
	}
	return result, cause
}

// State validation can call back into the host. Check cancellation on both
// sides before attributing the attempt to the provider.
func (c *clientImpl[Req, Resp]) beginDispatch(ctx context.Context, prepared *PreparedRequest[Req]) (string, error) {
	if err := ctx.Err(); err != nil {
		return captureErrorCanceled, errclass.JoinIndependent(err, context.Cause(ctx))
	}
	validationErr := validatePreparedDispatch(c.adapter, prepared)
	if err := ctx.Err(); err != nil {
		return captureErrorCanceled, errclass.JoinIndependent(err, context.Cause(ctx), validationErr)
	}
	if validationErr != nil {
		return captureErrorValidation, validationErr
	}
	prepared.dispatched = true
	return "", nil
}

func syncCaptureKind(kind structuredcheck.Kind, metadataErr, validationErr, captureErr, partsErr error) (string, bool) {
	if kind == structuredcheck.Canceled {
		return captureErrorCanceled, false
	}
	if validationErr != nil && kind == structuredcheck.Unknown {
		return captureErrorOperation, true
	}
	if captureErr != nil || partsErr != nil {
		return captureStreamErrorKind(errors.Join(captureErr, partsErr))
	}
	if metadataErr != nil {
		return "metadata", false
	}
	if validationErr == nil {
		return "", false
	}
	category, failed := captureFailureKind(validationErr, errclass.NotCanceled)
	if failed {
		return category, true
	}
	if category == "schema_validation" || (category == captureErrorOperation && kind == structuredcheck.Invalid) {
		return captureErrorValidation, false
	}
	return category, false
}

func syncResultError(
	ctx context.Context,
	result *prompty.Response,
	outputChecked bool,
	kind structuredcheck.Kind,
	validationErr, captureErr, partsErr, terminalErr error,
) error {
	if parts := errclass.IndependentCauses(validationErr); parts != nil {
		validationErr = errclass.JoinIndependent(parts...)
	}
	err := errclass.JoinIndependent(validationErr, captureErr, partsErr, terminalErr)
	if validationErr != nil && kind == structuredcheck.Unknown {
		return errclass.PreserveFailure(err)
	}
	// A valid pause or tool call passes ordinary schema checks. If capture
	// failed, the structured helper cannot classify the response on its success path.
	if err != nil && validationErr == nil && result.Outcome != prompty.OutcomeCompleted && structuredcheck.Active(ctx) {
		return errors.Join(&prompty.OutcomeError{Outcome: result.Outcome, FinishReason: result.FinishReason}, err)
	}
	if outputChecked && validationErr != nil && captureErr == nil && partsErr == nil && terminalErr == nil {
		err = structuredcheck.Output(ctx, result, err, kind, prompty.CloneResponse)
	}
	return err
}

// Retain the parser's partial response and refresh its capture diagnostics
// after recording the terminal failure.
func finishParseFailure[Req any](
	ctx context.Context,
	prepared *PreparedRequest[Req],
	result *prompty.Response,
	buffered bool,
	parseErr, captureErr error,
) (*prompty.Response, error) {
	if result != nil {
		result.Diagnostics = prepared.Diagnostics()
	}
	if buffered {
		return result, errclass.BufferedFailure(parseErr, captureErr)
	}
	failure := finishSyncFailure(
		ctx,
		prepared,
		result,
		false,
		errclass.Collect(parseErr, captureErr),
		captureErrorParse,
	)
	if result != nil {
		result.Diagnostics = prepared.Diagnostics()
	}
	return result, failure
}

// Buffered streams close through their original handle. For a synchronous
// failure, keep the stage as fallback only when the cause is unclassified.
func finishSyncFailure[Req any](
	ctx context.Context,
	prepared *PreparedRequest[Req],
	result *prompty.Response,
	streaming bool,
	cause error,
	fallback string,
) error {
	if streaming || !prepared.capture.Enabled() {
		return cause
	}
	kind, failed := captureStreamErrorKind(cause)
	if !failed && kind == captureErrorOperation {
		kind = fallback
	}
	terminalErr := captureSyncTerminal(ctx, prepared, result, kind, false)
	// Classify the original tree above, then guard each phase separately
	// for callers inspecting the failure of a different phase.
	if parts := errclass.IndependentCauses(cause); parts != nil {
		cause = errclass.JoinIndependent(parts...)
	}
	failure := errclass.JoinIndependent(cause, terminalErr)
	if failed {
		return errclass.PreserveFailure(failure)
	}
	return failure
}

// ExecuteStream constructs a lazy, single-use stream with an explicit mode.
func (c *clientImpl[Req, Resp]) ExecuteStream(
	ctx context.Context,
	exec *prompty.PromptExecution,
	mode prompty.StreamMode,
) *prompty.Stream {
	// Snapshot at handle creation, while keeping all translation/dispatch lazy.
	exec = exec.Clone()
	var schemas preparedSchemas
	var activePrepared *PreparedRequest[Req]
	return prompty.NewStream(ctx, mode, func(streamCtx context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		if mode == prompty.StreamNative {
			return c.nativeEvents(streamCtx, exec, &schemas, &activePrepared)
		}
		return c.bufferedEvents(streamCtx, exec, &activePrepared)
	}, prompty.WithStreamFinalizer(func(ctx context.Context, response *prompty.Response) error {
		_, err := schemas.checkResponse(ctx, response)
		return err
	}), prompty.WithStreamFrameObserver(func(observerCtx context.Context, chunk *prompty.ResponseChunk) error {
		if activePrepared == nil || chunk.Kind == prompty.StreamStart {
			return nil
		}
		return captureCanonicalChunk(observerCtx, activePrepared.capture, chunk)
	}), prompty.WithStreamCaptureObserver(func(
		observerCtx context.Context, status prompty.StreamStatus, streamErr error,
	) (*prompty.CaptureReport, error) {
		if activePrepared == nil || !activePrepared.capture.Enabled() {
			return nil, nil
		}
		source := errclass.CaptureSource(observerCtx, streamErr)
		kind, failed := captureFailureKind(source, errclass.CaptureDecision(observerCtx))
		if failed {
			errclass.FailCaptureInspection(observerCtx)
		}
		captureErr := captureCanonicalAt(
			observerCtx,
			activePrepared.capture,
			prompty.CaptureTerminal,
			status.Result,
			kind,
			activePrepared.dispatched,
			prompty.StreamTerminal,
			&status.Identity,
			activePrepared.diagnostics.Schemas,
		)
		report := activePrepared.capture.Report()
		return &report, captureErr
	}))
}

func (c *clientImpl[Req, Resp]) nativeEvents(
	ctx context.Context, exec *prompty.PromptExecution, schemas *preparedSchemas, active **PreparedRequest[Req],
) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		prepared, err := Prepare(c.adapter, exec, prompty.StreamNative)
		if err != nil {
			yield(nil, err)
			return
		}
		streamer, ok := any(c.adapter).(StreamerAdapter[Req])
		if !ok {
			yield(nil, ErrStreamNotImplemented)
			return
		}
		*schemas = prepared.schemas
		*active = prepared
		if captureErr := captureBeforeDispatch(ctx, prepared); captureErr != nil {
			yield(nil, captureErr)
			return
		}
		if !yield(
			&prompty.ResponseChunk{
				Model:                   "",
				Identity:                prompty.StreamIdentity{MessageID: "", PartIDs: nil},
				Content:                 nil,
				ProviderState:           nil,
				StateUpdates:            nil,
				Finalizations:           nil,
				Annotations:             nil,
				MessageAnnotations:      nil,
				ContinuationUnavailable: false,
				Usage: prompty.Usage{
					PromptTokens:              0,
					CompletionTokens:          0,
					TotalTokens:               0,
					PromptTokensCached:        0,
					PromptTokensCacheCreation: 0,
					CompletionTokensReasoning: 0,
					Known:                     nil,
					Mode:                      "",
				},
				Outcome:      "",
				FinishReason: "",
				Result:       nil,
				Kind:         prompty.StreamStart,
				Diagnostics:  prepared.Diagnostics(),
			},
			nil,
		) {
			return
		}
		if _, dispatchErr := c.beginDispatch(ctx, prepared); dispatchErr != nil {
			yield(nil, dispatchErr)
			return
		}
		forwardNative(ctx, prepared, streamer, yield)
	}
}

func forwardNative[Req any](
	ctx context.Context, prepared *PreparedRequest[Req], streamer StreamerAdapter[Req],
	yield func(*prompty.ResponseChunk, error) bool,
) {
	streamCtx := captureContext(ctx, prepared.capture, prepared.diagnostics.Schemas)
	events := streamer.StreamEvents(streamCtx, prepared.request)
	if scoped, ok := streamer.(ProfileStreamerAdapter[Req]); ok {
		events = scoped.StreamEventsForProfile(streamCtx, prepared.request, prepared.Diagnostics().Profile)
	}
	for chunk, streamErr := range events {
		if chunk != nil {
			copyChunk := *chunk
			chunk = &copyChunk
			chunk.Diagnostics = prepared.Diagnostics()
		}
		if !yield(chunk, streamErr) {
			return
		}
	}
}

func (c *clientImpl[Req, Resp]) bufferedEvents(
	ctx context.Context, exec *prompty.PromptExecution, active **PreparedRequest[Req],
) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		resp, err := c.execute(ctx, exec, active)
		if err != nil && resp == nil {
			yield(nil, err)
			return
		}
		if resp == nil {
			yield(nil, ErrInvalidResponse)
			return
		}
		if err == nil && ctx.Err() != nil {
			err = errclass.BufferedFailure(ctx.Err(), nil)
		}
		kind := prompty.StreamFinish
		if err != nil && resp.Outcome == "" {
			kind = prompty.StreamDelta
		}
		frame := &prompty.ResponseChunk{StateUpdates: nil, Finalizations: nil, Result: nil,
			Identity: prompty.StreamIdentity{MessageID: "", PartIDs: bufferedPartIDs(len(resp.Content))},
			Model:    resp.Model, Content: resp.Content, Usage: resp.Usage, Kind: kind,
			ProviderState: resp.ProviderState, Annotations: resp.Annotations,
			MessageAnnotations:      resp.MessageAnnotations,
			ContinuationUnavailable: resp.ContinuationUnavailable,
			Outcome:                 resp.Outcome, FinishReason: resp.FinishReason,
			Diagnostics: resp.Diagnostics,
		}
		// A failed frame observer can prevent a second yield. Deliver both
		// pieces of evidence to the stream in one call.
		yield(frame, err)
	}
}

func bufferedPartIDs(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("buffered:%d", i)
	}
	return ids
}

// NewClient creates a prompty.Invoker from ProviderAdapter. Middlewares wrap the base Invoker.
func NewClient[Req any, Resp any](adp ProviderAdapter[Req, Resp], mws ...prompty.Middleware) prompty.Invoker {
	base := &clientImpl[Req, Resp]{adapter: adp}
	if len(mws) == 0 {
		return base
	}
	return prompty.Chain(base, mws...)
}
