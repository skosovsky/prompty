package prompty

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"sync"

	"github.com/skosovsky/prompty/internal/errclass"
)

// StreamMode is chosen explicitly; native never falls back to a buffered call.
type StreamMode string

const (
	StreamNative   StreamMode = "native"
	StreamBuffered StreamMode = "buffered"
)

// StreamEventKind distinguishes content/control markers from lifecycle completion.
type StreamEventKind string

const (
	StreamStart    StreamEventKind = "start"
	StreamDelta    StreamEventKind = "delta"
	StreamUsage    StreamEventKind = "usage"
	StreamFinish   StreamEventKind = "finish"
	StreamTerminal StreamEventKind = "terminal"
)

// StreamState is the observed lifecycle of a single consumption.
type StreamState string

const (
	StreamCreated   StreamState = "created"
	StreamRunning   StreamState = "streaming"
	StreamCompleted StreamState = "completed"
	StreamFailed    StreamState = "failed"
	StreamCanceled  StreamState = "canceled"
)

var (
	ErrStreamConsumed = errors.New("prompty: stream is single-use")
	ErrStreamProtocol = errors.New("prompty: invalid or incomplete stream protocol")
	ErrStreamMode     = errors.New("prompty: explicit native or buffered stream mode required")
)

// StreamStopReason records the observed cause of local stream interruption.
type StreamStopReason string

const (
	StreamStopConsumer StreamStopReason = "consumer_stop"
	StreamStopClosed   StreamStopReason = "closed"
	StreamStopCanceled StreamStopReason = "canceled"
)

// StreamStatus remains readable after early termination. Result is a cloned snapshot.
type StreamStatus struct {
	StopReason StreamStopReason
	Identity   StreamIdentity
	State      StreamState
	Mode       StreamMode
	Result     *Response
	Err        error
}

// StreamFinalizer validates a cloned assembled result after source EOF and trailing
// usage, before terminal success. It must honor cancellation and must not retry.
type StreamFinalizer func(context.Context, *Response) error

// StreamCaptureObserver records final/failed snapshots without changing content.
// It runs outside the status mutex and must honor invocation cancellation.
type StreamCaptureObserver func(context.Context, StreamStatus, error) (*CaptureReport, error)

// StreamFrameObserver observes an isolated accepted frame with canonical identity.
// An observation failure retains and yields the frame before failing the stream.
// It must honor cancellation; it runs without the status mutex.
type StreamFrameObserver func(context.Context, *ResponseChunk) error

// StreamLifecycleObserver starts lazy observation and returns a context with
// added values and a closeout callback. It must retain the same Done channel.
// Closeout sees an isolated final/canceled status without the status mutex held.
type StreamLifecycleObserver func(context.Context) (context.Context, func(StreamStatus))

// WithStreamFrameObserver binds optional canonical frame observation before consumption.
func WithStreamFrameObserver(observer StreamFrameObserver) StreamOption {
	return func(stream *Stream) { stream.frameObserver = observer }
}

// WithStreamCaptureObserver installs optional observation before terminal delivery.
func WithStreamCaptureObserver(observer StreamCaptureObserver) StreamOption {
	return func(stream *Stream) { stream.captureObserver = observer }
}

// StreamOption configures a handle before consumption.
type StreamOption func(*Stream)

// WithStreamFailurePrefix lets a source recover a previously accepted prefix
// if cancellation prevented its first data event. The callback runs after
// source shutdown, before capture. It must return only prior evidence, never
// content from the canceled request. A prefix cannot authorize continuation.
func WithStreamFailurePrefix(prefix func() *ResponseChunk) StreamOption {
	return func(s *Stream) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.status.State == StreamCreated && !s.used {
			s.failurePrefix = prefix
		}
	}
}

// WithStreamFinalizer installs a final validation port. It never runs after partial
// transport/protocol failure or consumer cancellation, and does not mutate the result.
func WithStreamFinalizer(finalizer StreamFinalizer) StreamOption {
	return func(stream *Stream) { stream.finalizer = finalizer }
}

// Stream owns a lazy, single-use source and its cancellation context. It creates
// no producer goroutine. Sources must honor context cancellation and release
// transport resources when yield returns false.
type Stream struct {
	mu                 sync.Mutex
	ctx                context.Context
	lifetime           *streamContext
	cancel             context.CancelFunc
	source             func(context.Context) iter.Seq2[*ResponseChunk, error]
	status             StreamStatus
	used               bool
	finalizer          StreamFinalizer
	receivedData       bool
	failurePrefix      func() *ResponseChunk
	validation         streamValidation
	captureObserver    StreamCaptureObserver
	frameObserver      StreamFrameObserver
	partBindings       map[string]streamPartBinding
	toolParts          map[string]string
	finalizedParts     map[string]bool
	lifecycleObservers []StreamLifecycleObserver
	sourceCtx          context.Context
	sourceCancel       context.CancelFunc
}

// streamContext also polls its parent at operation boundaries. A parent
// can close Done before its cancellation callback reaches a child. In that
// interval, forward the cause and close our own Done before returning Err.
type streamContext struct {
	context.Context

	invocation context.Context
	parent     context.Context
	cancel     context.CancelCauseFunc
	once       sync.Once
	err        error
}

func newStreamContext(parent context.Context) (*streamContext, context.CancelFunc) {
	child, cancel := context.WithCancelCause(parent)
	ctx := &streamContext{Context: child, invocation: nil, parent: parent, cancel: cancel, once: sync.Once{}, err: nil}
	return ctx, func() { cancel(nil) }
}

// An invoker can introduce another child (for example a request timeout).
// Keep both the original invocation and the invoker's narrower lifetime.
func (c *streamContext) parentFailure() (error, error) {
	for _, ctx := range [...]context.Context{c.invocation, c.parent} {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err, context.Cause(ctx)
			}
		}
	}
	return nil, nil //nolint:nilnil // Both contexts are still live.
}

func (c *streamContext) Err() error {
	var cause error
	err := c.Context.Err()
	forward := err == nil
	if forward {
		err, cause = c.parentFailure()
		if err == nil {
			return nil
		}
	}
	// CancelCauseFunc sets Canceled even for an expired deadline.
	// Preserve the first observed sentinel across subsequent calls.
	c.once.Do(func() { c.err = err })
	if forward {
		c.cancel(cause)
	}
	return c.err
}

// NewStream constructs a lazy lifecycle handle. Creating a handle does not dispatch.
// The source emits data/control events and a finish marker, not a terminal event.
func NewStream(
	ctx context.Context,
	mode StreamMode,
	source func(context.Context) iter.Seq2[*ResponseChunk, error],
	options ...StreamOption,
) *Stream {
	child, cancel := newStreamContext(ctx)
	sourceCtx, sourceCancel := newStreamContext(child)
	stream := &Stream{
		ctx:      child,
		lifetime: child,
		cancel:   cancel,
		source:   source,
		mu:       sync.Mutex{},
		used:     false,
		status: StreamStatus{
			StopReason: "",
			Identity:   StreamIdentity{MessageID: rand.Text(), PartIDs: nil},
			State:      StreamCreated,
			Mode:       mode,
			Result: &Response{
				Model:                   "",
				Content:                 nil,
				ProviderState:           nil,
				Annotations:             nil,
				MessageAnnotations:      nil,
				ContinuationUnavailable: false,
				Usage: Usage{
					PromptTokens:              0,
					CompletionTokens:          0,
					TotalTokens:               0,
					PromptTokensCached:        0,
					PromptTokensCacheCreation: 0,
					CompletionTokensReasoning: 0,
					Known:                     nil,
					Mode:                      "",
				},
				FinishReason: "",
				Outcome:      "",
				Diagnostics: ExecutionDiagnostics{
					Profile:    ProfileIdentity{Provider: "", Endpoint: "", Model: "", ModelFamily: ""},
					Snapshot:   "",
					Provenance: "",
					Override:   false,
					Checks:     nil,
					Schemas:    nil,
					Capture:    nil,
					Cache:      nil,
				},
			},
			Err: nil,
		},
		finalizer:          nil,
		failurePrefix:      nil,
		receivedData:       false,
		validation:         nil,
		captureObserver:    nil,
		sourceCtx:          sourceCtx,
		sourceCancel:       sourceCancel,
		frameObserver:      nil,
		partBindings:       make(map[string]streamPartBinding),
		finalizedParts:     make(map[string]bool),
		toolParts:          make(map[string]string),
		lifecycleObservers: nil,
	}
	for _, option := range options {
		option(stream)
	}
	return stream
}

// ObserveLifecycle attaches middleware to this handle without replaying or
// reassembling its events. Attachment is permitted only before consumption.
func (s *Stream) ObserveLifecycle(observer StreamLifecycleObserver) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used {
		return ErrStreamConsumed
	}
	if s.status.State != StreamCreated {
		return s.status.Err
	}
	if observer == nil {
		return fmt.Errorf("%w: nil lifecycle observer", ErrStreamProtocol)
	}
	s.lifecycleObservers = append(s.lifecycleObservers, observer)
	return nil
}

// ErrorStream reports a pre-dispatch failure when consumed.
func ErrorStream(ctx context.Context, mode StreamMode, err error) *Stream {
	return NewStream(ctx, mode, func(context.Context) iter.Seq2[*ResponseChunk, error] {
		return func(yield func(*ResponseChunk, error) bool) { yield(nil, err) }
	})
}

// Status returns an isolated partial/final result. Terminal state is immutable.
func (s *Stream) Status() StreamStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.status
	result.Result = cloneResponse(result.Result)
	result.Identity = cloneStreamIdentity(result.Identity)
	return result
}

// Close requests cancellation without waiting. A created handle becomes canceled
// immediately; a running iterator publishes final status after unwind/closeout.
// It is safe to call concurrently and repeatedly, including from a callback.
func (s *Stream) Close() error {
	s.mu.Lock()
	if s.status.State == StreamCreated || s.status.State == StreamRunning {
		s.status.StopReason = StreamStopClosed
	}
	if s.status.State == StreamCreated {
		s.status.State, s.status.Err = StreamCanceled, context.Canceled
		s.status.Result.ContinuationUnavailable = true
	}
	s.mu.Unlock()
	s.cancel()
	return nil
}

// Events starts dispatch on first consumption and yields exactly one terminal event
// unless the consumer stops. In that case Status retains the canceled outcome.
func (s *Stream) Events() iter.Seq2[*ResponseChunk, error] {
	return func(yield func(*ResponseChunk, error) bool) {
		if err := s.begin(); err != nil {
			yield(nil, err)
			return
		}
		defer s.cancel()
		closeout, observerErr := s.startLifecycleObservation()
		defer closeout()
		var frame frameFailures
		if observerErr != nil {
			state, failure := s.observeCapture(observerErr, frame)
			s.deliverTerminal(yield, state, failure)
			return
		}
		stopped, err := s.consume(yield, &frame)
		if stopped {
			s.markConsumerStopped()
			err = errclass.Collect(context.Canceled, err)
		}
		err = s.finishValidation(err, &frame)
		if stopped {
			_, err = s.observeCapture(err, frame)
			s.complete(StreamCanceled, err)
			return
		}
		state, err := s.observeCapture(err, frame)
		s.deliverTerminal(yield, state, err)
	}
}

func (s *Stream) markConsumerStopped() {
	canceled := s.lifetime.Err() != nil
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.StopReason == "" {
		s.status.StopReason = StreamStopConsumer
		if canceled {
			s.status.StopReason = StreamStopCanceled
		}
	}
}

func (s *Stream) startLifecycleObservation() (func(), error) {
	callbacks := make([]func(StreamStatus), 0, len(s.lifecycleObservers))
	closeout := func() {
		for _, callback := range slices.Backward(callbacks) {
			callback(s.Status())
		}
	}
	for _, observer := range slices.Backward(s.lifecycleObservers) {
		finish, err := s.startLifecycleObserver(observer)
		if finish != nil {
			callbacks = append(callbacks, finish)
		}
		if err != nil {
			return closeout, err
		}
	}
	if len(callbacks) != 0 {
		s.sourceCancel()
		s.sourceCtx, s.sourceCancel = newStreamContext(s.ctx)
	}
	return closeout, nil
}

func (s *Stream) startLifecycleObserver(observer StreamLifecycleObserver) (func(StreamStatus), error) {
	ctx, finish := observer(s.ctx)
	if ctx == nil || finish == nil || ctx.Done() != s.ctx.Done() {
		return finish, fmt.Errorf("%w: invalid lifecycle observer binding", ErrStreamProtocol)
	}
	s.ctx = ctx
	return finish, nil
}

// Keep independent failures apart until each cancellation check has run.
// A panic in one host's Is or Unwrap must not hide another host's deadline.
type frameFailures struct {
	document  error
	provider  error
	pending   error
	recording error
}

func (f *frameFailures) empty() bool {
	return f.document == nil && f.pending == nil && f.recording == nil && f.provider == nil
}

// Keep cancellation and failed inspection independent through the last
// write. A working cause must always precede one whose traversal panicked.
type streamFailures struct {
	protocol  error
	canceled  []error
	ordinary  []error
	recording []error
	broken    []error
}

func (f *streamFailures) add(cause error, group *[]error) {
	if cause == nil {
		return
	}
	if parts := errclass.IndependentCauses(cause); parts != nil {
		for _, part := range parts {
			f.add(part, group)
		}
		return
	}
	// The document comparison emits this exact sentinel. Preserve it
	// ahead of host hooks without walking any caller-owned error tree.
	if cause == ErrStreamProtocol { //nolint:errorlint // Only the direct marker has this precedence.
		f.protocol = cause
		return
	}
	decision, target := errclass.CheckCancellation(cause)
	if decision == errclass.InspectionFailed {
		f.broken = append(f.broken, cause)
		return
	}
	if target != nil && !slices.Contains(f.canceled, target) {
		f.canceled = append(f.canceled, target)
	}
	*group = append(*group, cause)
}

func (f *streamFailures) decision(ctx context.Context) errclass.Cancellation {
	if f.canceled != nil || ctx.Err() != nil {
		return errclass.Canceled
	}
	if f.broken != nil {
		return errclass.InspectionFailed
	}
	return errclass.NotCanceled
}

func (f *streamFailures) joined(ctx context.Context, join func(...error) error) error {
	// A validator may pass the cancellation check and panic only on a
	// diagnostic target. Expose independent recordings before that validator.
	causes := slices.Concat(f.recording, f.ordinary, f.broken)
	err := join(causes...)
	if f.protocol != nil {
		err = errors.Join(f.protocol, err)
	}
	if ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	}
	for _, target := range f.canceled {
		err = &streamCancellationError{error: err, cause: target}
	}
	return err
}

func (s *Stream) observeCapture(sourceErr error, frame frameFailures) (StreamState, error) {
	if sourceErr != nil || !frame.empty() {
		if s.failurePrefix != nil && s.ctx.Err() != nil {
			sourceErr = errclass.Collect(sourceErr, s.restoreFailurePrefix())
		}
		s.revokeFailedContinuation()
	}
	var failures streamFailures
	failures.add(frame.document, &failures.ordinary)
	failures.add(sourceErr, &failures.ordinary)
	failures.add(frame.pending, &failures.ordinary)
	failures.add(frame.provider, &failures.recording)
	failures.add(frame.recording, &failures.recording)
	if s.captureObserver != nil {
		raw := failures.joined(s.ctx, errors.Join)
		ctx := errclass.ForCapture(s.ctx, failures.decision(s.ctx), raw)
		captureErr := s.captureTerminal(ctx, failures.joined(s.ctx, errclass.JoinIndependent))
		if errclass.CaptureDecision(ctx) == errclass.InspectionFailed && failures.broken == nil {
			// A later diagnostic hook can fail after cancellation inspection.
			failures.broken = slices.Concat(failures.recording, failures.ordinary)
			failures.recording, failures.ordinary = nil, nil
		}
		failures.add(captureErr, &failures.recording)
	}
	err := failures.joined(s.ctx, errclass.JoinIndependent)
	switch {
	case s.ctx.Err() != nil || failures.canceled != nil:
		return StreamCanceled, err
	case failures.broken != nil:
		return StreamFailed, errclass.PreserveFailure(err)
	case err != nil:
		return StreamFailed, err
	default:
		return StreamCompleted, nil
	}
}

func (s *Stream) captureTerminal(ctx context.Context, sourceErr error) error {
	report, captureErr := s.captureObserver(ctx, s.Status(), sourceErr)
	if report != nil {
		copyReport := CloneCaptureReport(*report)
		if reportErr := copyReport.Validate(); reportErr != nil {
			return errclass.Collect(captureErr, reportErr)
		}
		s.mu.Lock()
		if s.status.State == StreamRunning {
			s.status.Result.Diagnostics.Capture = &copyReport
		}
		s.mu.Unlock()
	}
	return captureErr
}

// Only the adapter's private buffered frame can carry a pending error.
// A regular source error still stops consumption before accepting any data.
func (f *frameFailures) sourceError(mode StreamMode, chunk *ResponseChunk, err error) error {
	failure, ok := err.(*errclass.BufferedFrameError) //nolint:errorlint // Only the exact private envelope carries a paired frame.
	if !ok || mode != StreamBuffered {
		return err
	}
	f.provider = failure.Recording
	if chunk == nil {
		if failure.Cause == nil {
			return ErrStreamProtocol
		}
		return failure.Cause
	}
	f.pending = failure.Cause
	return nil
}

func (s *Stream) consume(yield func(*ResponseChunk, error) bool, frame *frameFailures) (bool, error) {
	if err := s.ctx.Err(); err != nil {
		return false, err
	}
	if s.status.Mode != StreamNative && s.status.Mode != StreamBuffered {
		return false, ErrStreamMode
	}
	if s.source == nil {
		return false, ErrStreamProtocol
	}
	finished := false
	var finishOutcome Outcome
	var finishReason string
	for chunk, sourceErr := range s.source(s.sourceCtx) {
		if fatal := frame.sourceError(s.status.Mode, chunk, sourceErr); fatal != nil {
			s.sourceCancel()
			return false, fatal
		}
		if contextErr := s.ctx.Err(); contextErr != nil {
			return false, errclass.Collect(contextErr, s.bufferedUsage(frame, chunk))
		}
		var protocolErr error
		finished, protocolErr = checkStreamEvent(chunk, finished, finishOutcome, finishReason)
		if protocolErr != nil {
			s.sourceCancel() // release producer while keeping final observation context live
			return false, protocolErr
		}
		if chunk.Kind == StreamFinish {
			finishOutcome, finishReason = chunk.Outcome, chunk.FinishReason
		}
		stopped, err := s.acceptFrame(chunk, yield, frame)
		if stopped {
			return true, err
		}
		if err != nil || !frame.empty() {
			s.sourceCancel()
			return false, err
		}
	}
	if err := s.ctx.Err(); err != nil {
		return false, err
	}
	if !finished {
		return false, fmt.Errorf("%w: missing finish marker", ErrStreamProtocol)
	}
	return false, s.materialize()
}

// A buffered response can be canceled inside its adapter's validator.
// Only the private envelope proves that the provider already returned it.
// Preserve validated accounting without accepting content or continuation.
func (s *Stream) bufferedUsage(frame *frameFailures, chunk *ResponseChunk) error {
	if frame.empty() || chunk == nil {
		return nil
	}
	if _, err := checkStreamEvent(chunk, false, "", ""); err != nil {
		return err
	}
	return s.accumulateFrame(cloneResponseChunk(chunk), usageOnly)
}

func (s *Stream) acceptFrame(
	chunk *ResponseChunk,
	yield func(*ResponseChunk, error) bool,
	frame *frameFailures,
) (bool, error) {
	chunk = cloneResponseChunk(chunk)
	if err := s.accumulateFrame(chunk, liveFrame); err != nil {
		return false, err
	}
	if s.frameObserver != nil {
		frame.recording = s.frameObserver(s.ctx, cloneResponseChunk(chunk))
	}
	if err := s.validateChunk(chunk); err != nil {
		return false, err
	}
	if err := s.ctx.Err(); err != nil {
		return false, err
	}
	if !yield(cloneResponseChunk(chunk), nil) {
		s.sourceCancel()
		return true, nil
	}
	return false, s.ctx.Err()
}

func (s *Stream) validateChunk(chunk *ResponseChunk) error {
	if s.validation == nil {
		return nil
	}
	return s.validation.observe(cloneResponseChunk(chunk), s)
}

type streamValidation interface {
	observe(*ResponseChunk, *Stream) error
	interrupted(*Stream) error
	finish(context.Context, *Response) error
}

func (s *Stream) finishValidation(err error, frame *frameFailures) error {
	if err != nil || !frame.empty() || s.ctx.Err() != nil {
		if s.validation != nil {
			frame.document = s.validation.interrupted(s)
		}
		return errclass.Collect(err, s.ctx.Err())
	}
	if s.finalizer == nil && s.validation == nil {
		return nil
	}
	result := s.Status().Result
	var documentErr error
	if s.validation != nil {
		documentErr = s.validation.finish(s.ctx, result)
		// A complete tool turn cannot supply the requested DTO. Its
		// arguments still need the prepared validator after a clean EOF.
		if documentErr != nil && !requiresArgumentCheck(result) {
			return errclass.Collect(documentErr, s.ctx.Err())
		}
	}
	if s.finalizer == nil || s.ctx.Err() != nil {
		return errclass.Collect(documentErr, s.ctx.Err())
	}
	return errclass.Collect(documentErr, s.finalizer(s.ctx, result), s.ctx.Err())
}

func requiresArgumentCheck(result *Response) bool {
	if result.Outcome == OutcomeToolCalls {
		return true
	}
	return slices.ContainsFunc(result.Content, func(part ContentPart) bool {
		_, ok := toolCallPartValue(part)
		return ok
	})
}

// Attach validation while the handle is still lazy. It is part of the same
// lifecycle, not a consumer break or a replacement for the prepared finalizer.
func (s *Stream) attachValidation(ctx context.Context, validation streamValidation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used {
		return ErrStreamConsumed
	}
	if s.status.State != StreamCreated {
		return s.status.Err
	}
	s.lifetime.invocation = ctx
	s.validation = validation
	return nil
}

func checkStreamEvent(chunk *ResponseChunk, finished bool, outcome Outcome, reason string) (bool, error) {
	if chunk == nil || chunk.Result != nil || chunk.Outcome != "" && !validOutcome(chunk.Outcome) {
		return finished, ErrStreamProtocol
	}
	metadataOnly := len(chunk.Content) == 0 && len(chunk.ProviderState) == 0 &&
		len(chunk.StateUpdates) == 0 && len(chunk.Finalizations) == 0 && len(chunk.Annotations) == 0
	switch chunk.Kind {
	case StreamStart:
		if finished || !metadataOnly {
			return finished, ErrStreamProtocol
		}
	case StreamDelta:
		if finished {
			return finished, ErrStreamProtocol
		}
	case StreamUsage:
		if !metadataOnly || finished && (chunk.Outcome != "" && chunk.Outcome != outcome ||
			chunk.FinishReason != "" && chunk.FinishReason != reason) {
			return finished, ErrStreamProtocol
		}
	case StreamFinish:
		if finished || chunk.Outcome == "" {
			return finished, ErrStreamProtocol
		}
		return true, nil
	case StreamTerminal:
		fallthrough
	default:
		return finished, ErrStreamProtocol
	}
	return finished, nil
}

func updateObservedResponseMetadata(result *Response, chunk *ResponseChunk) {
	if chunk.Model != "" {
		result.Model = chunk.Model
	}
	if chunk.Outcome != "" {
		result.Outcome = chunk.Outcome
	}
	if chunk.Kind == StreamFinish || chunk.FinishReason != "" {
		result.FinishReason = chunk.FinishReason
	}
}

// Token accounting needs the response profile even if validation was canceled.
// Do not infer it from the requested model or retain the rejected content.
func recordStreamUsage(result *Response, chunk *ResponseChunk, usage Usage) {
	result.Usage = usage
	if chunk.Diagnostics.Snapshot != "" ||
		(result.Diagnostics.Snapshot == "" && chunk.Diagnostics.Profile.Provider != "") {
		result.Diagnostics = CloneExecutionDiagnostics(chunk.Diagnostics)
	}
}

func validOutcome(outcome Outcome) bool {
	return slices.Contains(
		[]Outcome{OutcomeCompleted, OutcomeToolCalls, OutcomeRefusal, OutcomeIncomplete, OutcomePaused},
		outcome,
	)
}

func (s *Stream) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used {
		return ErrStreamConsumed
	}
	s.used = true
	if s.status.State != StreamCreated {
		return s.status.Err
	}
	s.status.State = StreamRunning
	return nil
}

type frameCommit uint8

const (
	liveFrame frameCommit = iota
	priorPrefix
	usageOnly
)

func (s *Stream) accumulateFrame(chunk *ResponseChunk, commit frameCommit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != StreamRunning {
		return s.status.Err
	}
	if err := s.lifetime.Context.Err(); commit == liveFrame && err != nil {
		return err
	}
	result, identity := s.accumulationCandidate(len(chunk.Finalizations) != 0)
	if err := s.rejectFinalizedContent(chunk.Identity.PartIDs); err != nil {
		return err
	}
	bindings, err := checkStreamIdentity(chunk, s.status.Identity.MessageID, s.partBindings, s.toolParts)
	if err != nil {
		return err
	}
	if err = ValidatePartAssociations(chunk.Content, chunk.ProviderState, chunk.Annotations); err != nil {
		return err
	}
	if err = ValidateMessageAnnotations(chunk.MessageAnnotations); err != nil {
		return err
	}
	states, err := s.updatedPartStates(chunk)
	if err != nil {
		return err
	}
	usage, err := mergeUsage(result.Usage, chunk.Usage)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStreamProtocol, err)
	}
	if commit == usageOnly {
		recordStreamUsage(s.status.Result, chunk, usage)
		return nil
	}
	offset := len(result.Content)
	annotations := clonePartAnnotations(chunk.Annotations)
	for i := range annotations {
		annotations[i].PartIndex += offset
	}
	result.ProviderState = states
	result.Annotations = append(result.Annotations, annotations...)
	result.MessageAnnotations = append(result.MessageAnnotations, cloneMessageAnnotations(chunk.MessageAnnotations)...)
	result.ContinuationUnavailable = result.ContinuationUnavailable || chunk.ContinuationUnavailable
	result.Content = append(result.Content, cloneContentParts(chunk.Content)...)
	chunk.Identity.MessageID = s.status.Identity.MessageID
	identity.PartIDs = append(identity.PartIDs, chunk.Identity.PartIDs...)
	recordStreamUsage(result, chunk, usage)
	updateObservedResponseMetadata(result, chunk)
	if err := finalizeStreamParts(result, &identity, chunk.Finalizations, s.finalizedParts); err != nil {
		return err
	}
	s.status.Result, s.status.Identity = result, identity
	if chunk.Kind != StreamStart || usageEvidence(chunk.Usage) || chunk.Outcome != "" ||
		chunk.FinishReason != "" || len(chunk.MessageAnnotations) != 0 {
		s.receivedData = true
	}
	for _, finalization := range chunk.Finalizations {
		s.finalizedParts[finalization.PartID] = true
	}
	for id, binding := range bindings {
		s.partBindings[id] = binding
		if binding.toolID != "" {
			s.toolParts[binding.toolID] = id
		}
	}
	return nil
}

// Called under mu. Only finalizations need a detached candidate for atomic
// validation; ordinary deltas retain the existing incremental allocation path.
func (s *Stream) accumulationCandidate(finalizing bool) (*Response, StreamIdentity) {
	if finalizing {
		return cloneResponse(s.status.Result), cloneStreamIdentity(s.status.Identity)
	}
	return s.status.Result, s.status.Identity
}

func (s *Stream) rejectFinalizedContent(ids []string) error {
	for _, id := range ids {
		if s.finalizedParts[id] {
			return fmt.Errorf("%w: content after logical part finalization", ErrStreamProtocol)
		}
	}
	return nil
}

func (s *Stream) materialize() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != StreamRunning {
		return s.status.Err
	}
	if err := s.lifetime.Context.Err(); err != nil {
		return err
	}
	result := s.status.Result
	parts, association, err := assembleToolCallPartsWithReferences(result.Content, s.status.Identity.PartIDs)
	if err != nil {
		return err
	}
	states := clonePartStates(result.ProviderState)
	for i := range states {
		oldIndex := states[i].PartIndex
		newIndex := association[oldIndex]
		if !sameStateBoundContent(result.Content[oldIndex], parts[newIndex]) {
			return fmt.Errorf("%w: assembly would alter state-bound content", ErrProviderState)
		}
		states[i].PartIndex = newIndex
	}
	annotations := clonePartAnnotations(result.Annotations)
	for i := range annotations {
		annotations[i].PartIndex = association[annotations[i].PartIndex]
	}
	if err = ValidatePartAssociations(parts, states, annotations); err != nil {
		return err
	}
	result.Content, result.ProviderState, result.Annotations = parts, states, annotations
	s.status.Identity.PartIDs = materializedPartIDs(s.status.Identity.PartIDs, association, len(parts))
	return nil
}

// Failed or canceled accumulated exchanges retain evidence, but are not admitted
// as continuation history. This also covers failures before a provider callback.
func (s *Stream) revokeFailedContinuation() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State == StreamRunning {
		s.status.Result.ContinuationUnavailable = true
	}
}

// Keep the context cause directly discoverable even when the operation
// error has a broken Is method. Unwrap visits protocol markers before
// traversing any caller-owned cancellation cause.
type streamCancellationError struct {
	error

	cause error
}

func (e *streamCancellationError) Is(target error) bool {
	return target != nil && reflect.ValueOf(target).Comparable() &&
		target == e.cause
}

func (e *streamCancellationError) Unwrap() error { return e.error }

// A middleware deadline can expire before the caller cancels. Retain both
// causes, even when one has a broken error method.
func withCancellation(ctx context.Context, state StreamState, err error) (StreamState, error) {
	if ctx == nil {
		return state, err
	}
	canceled := ctx.Err()
	if canceled == nil {
		return state, err
	}
	cause := context.Cause(ctx)
	return StreamCanceled, &streamCancellationError{
		error: errclass.JoinIndependent(canceled, err, cause),
		cause: cause,
	}
}

func (s *Stream) complete(state StreamState, err error) {
	// Poll host contexts outside the lock. Only the library-owned child
	// is safe to check under the lock for a racing cancellation or Close.
	state, err = withCancellation(s.lifetime.parent, state, err)
	state, err = withCancellation(s.lifetime.invocation, state, err)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != StreamCreated && s.status.State != StreamRunning {
		return
	}
	if state != StreamCanceled {
		state, err = withCancellation(s.lifetime.Context, state, err)
	}
	if state != StreamCanceled && s.status.StopReason == StreamStopClosed {
		state, err = StreamCanceled, errors.Join(context.Canceled, err)
	}
	if state != StreamCompleted {
		s.status.Result.ContinuationUnavailable = true
	}
	if state == StreamCanceled && s.status.StopReason == "" {
		s.status.StopReason = StreamStopCanceled
	}
	s.status.State, s.status.Err = state, err
}

func (s *Stream) deliverTerminal(yield func(*ResponseChunk, error) bool, state StreamState, err error) {
	s.complete(state, err)
	status := s.Status()
	yield(
		&ResponseChunk{
			Content:                 nil,
			ProviderState:           nil,
			StateUpdates:            nil,
			Finalizations:           nil,
			Annotations:             nil,
			MessageAnnotations:      nil,
			ContinuationUnavailable: false,
			Diagnostics: ExecutionDiagnostics{
				Profile:    ProfileIdentity{Provider: "", Endpoint: "", Model: "", ModelFamily: ""},
				Snapshot:   "",
				Provenance: "",
				Override:   false,
				Checks:     nil,
				Schemas:    nil,
				Capture:    nil,
				Cache:      nil,
			},
			Identity:     status.Identity,
			Model:        status.Result.Model,
			Kind:         StreamTerminal,
			Result:       status.Result,
			Outcome:      status.Result.Outcome,
			Usage:        status.Result.Usage,
			FinishReason: status.Result.FinishReason,
		},
		status.Err,
	)
}

// CloneResponse returns an isolated response including opaque state and diagnostics.
func CloneResponse(resp *Response) *Response { return cloneResponse(resp) }

func cloneResponse(resp *Response) *Response {
	if resp == nil {
		return nil
	}
	out := *resp
	out.Content = cloneContentParts(resp.Content)
	out.ProviderState = clonePartStates(resp.ProviderState)
	out.Annotations = clonePartAnnotations(resp.Annotations)
	out.MessageAnnotations = cloneMessageAnnotations(resp.MessageAnnotations)
	out.Usage.Known = slices.Clone(resp.Usage.Known)
	out.Diagnostics = CloneExecutionDiagnostics(resp.Diagnostics)
	return &out
}

func cloneResponseChunk(chunk *ResponseChunk) *ResponseChunk {
	out := *chunk
	out.Identity = cloneStreamIdentity(chunk.Identity)
	out.Content = cloneContentParts(chunk.Content)
	out.ProviderState = clonePartStates(chunk.ProviderState)
	out.StateUpdates = clonePartStates(chunk.StateUpdates)
	out.Finalizations = cloneStreamFinalizations(chunk.Finalizations)
	out.Annotations = clonePartAnnotations(chunk.Annotations)
	out.MessageAnnotations = cloneMessageAnnotations(chunk.MessageAnnotations)
	out.Usage.Known = slices.Clone(chunk.Usage.Known)
	out.Diagnostics = CloneExecutionDiagnostics(chunk.Diagnostics)
	out.Result = cloneResponse(chunk.Result)
	return &out
}

func mergeUsage(acc, update Usage) (Usage, error) {
	if err := update.Validate(); err != nil {
		return acc, err
	}
	acc.Known = slices.Clone(acc.Known)
	if update.Mode == UsageCumulative {
		mergeEstimates(&acc, update)
	}
	for _, field := range update.Known {
		target, value := usageCounter(&acc, field), usageCounter(&update, field)
		if target == nil || value == nil {
			continue
		}
		if update.Mode == UsageDelta {
			const maxInt = int(^uint(0) >> 1)
			if *value > maxInt-*target {
				return Usage{}, fmt.Errorf("%w: counter accumulation overflow", ErrUsage)
			}
			estimated := *target != 0 && !slices.Contains(acc.Known, field)
			*target += *value
			if estimated {
				continue
			}
		} else {
			*target = *value
		}
		if !slices.Contains(acc.Known, field) {
			acc.Known = append(acc.Known, field)
		}
	}
	acc.Mode = UsageCumulative
	return acc, nil
}

// Sparse cumulative snapshots may carry lower bounds without presence
// evidence. Preserve them until the provider supplies an exact snapshot.
func mergeEstimates(acc *Usage, update Usage) {
	for _, field := range []UsageCounter{UsagePrompt, UsageCompletion, UsageTotal, UsageCacheRead, UsageCacheWrite, UsageReasoning} {
		if slices.Contains(update.Known, field) || slices.Contains(acc.Known, field) {
			continue
		}
		if estimate := *usageCounter(&update, field); estimate > 0 {
			*usageCounter(acc, field) = estimate
		}
	}
}

func usageCounter(usage *Usage, field UsageCounter) *int {
	switch field {
	case UsagePrompt:
		return &usage.PromptTokens
	case UsageCompletion:
		return &usage.CompletionTokens
	case UsageTotal:
		return &usage.TotalTokens
	case UsageCacheRead:
		return &usage.PromptTokensCached
	case UsageCacheWrite:
		return &usage.PromptTokensCacheCreation
	case UsageReasoning:
		return &usage.CompletionTokensReasoning
	default:
		return nil
	}
}

func usageEvidence(u Usage) bool {
	return len(u.Known) > 0 || u.PromptTokens != 0 || u.CompletionTokens != 0 || u.TotalTokens != 0 ||
		u.PromptTokensCached != 0 || u.PromptTokensCacheCreation != 0 || u.CompletionTokensReasoning != 0
}

func (s *Stream) restoreFailurePrefix() error {
	s.mu.Lock()
	received := s.receivedData
	s.mu.Unlock()
	if received {
		return nil
	}
	prefix := s.failurePrefix()
	if prefix == nil {
		return nil
	}
	if _, err := checkStreamEvent(prefix, false, "", ""); err != nil {
		return err
	}
	prefix = cloneResponseChunk(prefix)
	if prefix.Kind != StreamDelta && prefix.Kind != StreamUsage || prefix.Result != nil ||
		prefix.Outcome != "" || prefix.FinishReason != "" || len(prefix.Finalizations) > 0 || len(prefix.StateUpdates) > 0 {
		return ErrStreamProtocol
	}
	if err := prefix.Usage.Validate(); err != nil {
		return errors.Join(ErrStreamProtocol, err)
	}
	prefix.Usage.Known = nil
	prefix.Usage.Mode = UsageCumulative
	prefix.ContinuationUnavailable = true
	return s.accumulateFrame(prefix, priorPrefix)
}
