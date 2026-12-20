package dispatch

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

// Fact keeps isolated evidence for a dispatched call. The host owns opaque
// typed results and effects. Only their presence is needed for reconciliation.
type Fact struct {
	CompletionPolicy toolsy.CompletionPolicy
	Identity         Identity
	ToolName         string
	Status           toolsy.OutcomeStatus
	Result           []byte
	MIME             string
	Effects          int
	Progress         int
	Controls         []toolsy.ControlSignal
	ExecutionError   *toolsy.ToolError
	Cause            error
}

// Batch copies share the same cursor. Use accessors after Run returns.
type Batch struct{ state *cursor }
type cursor struct {
	mu       sync.Mutex
	bridge   *Bridge
	request  *prompty.PromptExecution
	response *prompty.Response
	history  *prompty.PromptExecution
	calls    []prompty.ToolCallPart
	ids      []Identity
	next     int
	facts    []Fact
	stopped  error
}

func newBatch(
	bridge *Bridge,
	request *prompty.PromptExecution,
	response *prompty.Response,
	history *prompty.PromptExecution,
	calls []prompty.ToolCallPart,
	ids []Identity,
) *Batch {
	return &Batch{
		state: &cursor{
			mu:       sync.Mutex{},
			bridge:   bridge,
			request:  request,
			response: response,
			history:  history,
			calls:    calls,
			ids:      ids,
			next:     0,
			facts:    nil,
			stopped:  nil,
		},
	}
}

// Pending reports the current host binding and any sticky stop reason.
func (b *Batch) Pending() (Identity, error) {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return Identity{}, ErrIncomplete
	}
	s := b.state
	defer s.mu.Unlock()
	if s.next == len(s.ids) {
		return Identity{}, s.stopped
	}
	return s.ids[s.next], s.stopped
}

// Outcomes returns snapshots in dispatch order, including partial attempts.
// Error chains are shared as immutable values. Returns nil during execution.
func (b *Batch) Outcomes() []Fact {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return nil
	}
	defer b.state.mu.Unlock()
	facts := slices.Clone(b.state.facts)
	for i := range facts {
		facts[i] = cloneFact(facts[i])
	}
	return facts
}

// Execution returns only complete history. It never performs another turn.
func (b *Batch) Execution() (*prompty.PromptExecution, error) {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return nil, ErrIncomplete
	}
	s := b.state
	defer s.mu.Unlock()
	if s.stopped != nil || s.next != len(s.calls) {
		return nil, errors.Join(ErrIncomplete, s.stopped)
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return s.history.Clone(), nil
}

// Final returns a completed response with no local calls, including usage and state.
func (b *Batch) Final() (*prompty.Response, error) {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return nil, ErrIncomplete
	}
	s := b.state
	defer s.mu.Unlock()
	if len(s.calls) != 0 || s.stopped != nil {
		return nil, ErrIncomplete
	}
	return prompty.CloneResponse(s.response), nil
}

func (s *cursor) validate() error {
	return prompty.ValidateContinuation(s.history.Messages, s.bridge.config.Destination, time.Now())
}

// Run dispatches at most once for each admitted element. Stops are sticky.
// A concurrent or reentrant attempt cannot start another execution.
func (b *Batch) Run(ctx context.Context) error {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return ErrIncomplete
	}
	s := b.state
	defer s.mu.Unlock()
	if s.stopped != nil {
		return s.stopped
	}
	for s.next < len(s.calls) {
		// An interrupted callback must not leave a retryable cursor.
		s.stopped = ErrUnknown
		if err := s.step(ctx); err != nil {
			s.stopped = errors.Join(err, canceled(ctx))
			return s.stopped
		}
		s.next++
		s.stopped = nil
	}
	return canceled(ctx)
}

func (s *cursor) ready(ctx context.Context) error {
	if err := s.bridge.check(ctx); err != nil {
		return err
	}
	return s.validate()
}

func (s *cursor) step(ctx context.Context) error {
	if err := s.ready(ctx); err != nil {
		return err
	}
	call, id := s.calls[s.next], s.ids[s.next]
	var action Action
	action.Identity = id
	action.Call.ToolName = call.Name
	action.Call.Input.CallID = call.ID
	action.Call.Input.ArgsJSON = []byte(call.Args)
	if err := canceled(ctx); err != nil {
		return err
	}
	ctx = context.WithValue(ctx, identityKey{}, id)
	if bind := s.bridge.config.CallContext; bind != nil {
		bound, err := bind(ctx, id)
		if err = errors.Join(err, canceled(ctx)); err != nil {
			return err
		}
		action.Call.CallContext = bound
		if err = s.ready(ctx); err != nil {
			return err
		}
	}
	m, ok := s.bridge.manifests[call.Name]
	if !ok {
		return ErrAccess
	}
	if err := canceled(ctx); err != nil {
		return err
	}
	out, runErr := s.bridge.execute(ctx, action)
	if proof := confirmedError(out); proof != nil {
		runErr = errors.Join(runErr, proof.cause)
		if proof.identity != id {
			runErr = errors.Join(runErr, ErrIdentity)
		}
	}
	reason := errors.Join(stopReason(out, runErr), progressError(out.Progress), canceled(ctx))
	if reason == nil {
		reason = completionReason(m.completion, out)
	}
	if reason == nil {
		reason = s.ready(ctx)
	}
	var result prompty.ToolResultPart
	if reason == nil {
		result, reason = s.bridge.config.Projection.Project(s.bridge.config.Destination.Provider, call, out)
	}
	reason = errors.Join(reason, canceled(ctx))
	if err := s.record(ctx, out, runErr, reason); err != nil {
		return err
	}
	var msg prompty.ChatMessage
	msg.Role = prompty.RoleTool
	msg.Content = []prompty.ContentPart{result}
	s.history = s.history.AddMessage(msg)
	if err := canceled(ctx); err != nil {
		reason = withOutcome(err, out)
		s.facts[len(s.facts)-1].Cause = reason
		return reason
	}
	return nil
}

func (b *Bridge) execute(ctx context.Context, a Action) (toolsy.ToolOutcome, error) {
	var obs observation
	obs.id, obs.name = a.Identity.CallID, a.Call.ToolName
	ctx = context.WithValue(ctx, observationKey{}, &obs)
	var out toolsy.ToolOutcome
	var err error
	if b.config.Activity != nil {
		out, err = b.config.Activity(ctx, a)
	} else {
		a.Call.Env = toolsy.NewRunEnv(b.session)
		out, err = b.session.RunCall(ctx, a.Call)
	}
	if failure := obs.failure.Load(); failure != nil {
		err = errors.Join(err, *failure)
	}
	return out, err
}

func stopReason(out toolsy.ToolOutcome, err error) error {
	causes := []error{err}
	for _, signal := range out.Controls {
		cause := toolsy.ControlErrorFromSignal(signal)
		if cause == nil {
			cause = ErrUnknown
		}
		causes = append(causes, cause)
	}
	if err != nil || len(out.Controls) > 0 {
		return errors.Join(causes...)
	}
	switch out.Status {
	case toolsy.OutcomeSuccess, toolsy.OutcomeNoopSuccess, toolsy.OutcomeEmptySuccess:
		return executionError(out)
	case toolsy.OutcomeBusinessError:
		if out.ExecutionError == nil {
			return ErrUnknown
		}
		// Projection decides whether this explicit rejection can continue.
		return nil
	case toolsy.OutcomeInfrastructureError:
		return ErrUnknown
	}
	return ErrUnknown
}

// Preserve the operation result even when a different failure prevents
// projection. This also covers cancellation or loss of access during Record.
func withOutcome(reason error, out toolsy.ToolOutcome) error {
	if reason == nil {
		return nil
	}
	if out.ExecutionError != nil && !errors.Is(reason, out.ExecutionError) {
		reason = errors.Join(reason, out.ExecutionError)
	}
	if failure := out.Envelope.Error; failure != nil && !errors.Is(reason, failure) {
		reason = errors.Join(reason, failure)
	}
	return reason
}

func executionError(out toolsy.ToolOutcome) error {
	if out.ExecutionError != nil {
		return out.ExecutionError
	}
	return nil
}

func cloneFact(f Fact) Fact {
	f.Result = slices.Clone(f.Result)
	if f.ExecutionError != nil {
		e := *f.ExecutionError
		e.FixableArgs = slices.Clone(e.FixableArgs)
		f.ExecutionError = &e
	}
	f.Controls = slices.Clone(f.Controls)
	for i, c := range f.Controls {
		f.Controls[i] = cloneSignal(c)
	}
	return f
}

func cloneSignal(c toolsy.ControlSignal) toolsy.ControlSignal {
	switch v := c.(type) {
	case *toolsy.PauseSignal:
		if v != nil {
			x := *v
			return &x
		}
	case *toolsy.YieldSignal:
		if v != nil {
			x := *v
			return &x
		}
	case *toolsy.HaltSignal:
		if v != nil {
			x := *v
			return &x
		}
	case *toolsy.HostEventSignal:
		if v != nil {
			x := *v
			x.PayloadJSON = slices.Clone(v.PayloadJSON)
			return &x
		}
	}
	return nil
}

func completionReason(want toolsy.CompletionPolicy, out toolsy.ToolOutcome) error {
	got := out.CompletionPolicy
	if want == "" {
		want = toolsy.CompletionContinue
	}
	if got == "" {
		got = toolsy.CompletionContinue
	}
	if got != want {
		return ErrUnknown
	}
	if out.Status == toolsy.OutcomeBusinessError &&
		(got == toolsy.CompletionHalt || got == toolsy.CompletionSilentYield) {
		return nil
	}
	switch got {
	case toolsy.CompletionContinue:
		return nil
	case toolsy.CompletionHalt:
		return toolsy.ErrHalt
	case toolsy.CompletionSilentYield:
		return toolsy.ErrYield
	default:
		return ErrUnknown
	}
}

func (s *cursor) record(ctx context.Context, out toolsy.ToolOutcome, runErr, reason error) error {
	call, id := s.calls[s.next], s.ids[s.next]
	fact := cloneFact(Fact{
		CompletionPolicy: out.CompletionPolicy,
		Identity:         id,
		ToolName:         call.Name,
		Status:           out.Status,
		Result:           out.Result,
		MIME:             out.ResultMimeType,
		Effects:          len(out.Effects),
		Progress:         len(out.Progress),
		Controls:         out.Controls,
		ExecutionError:   out.ExecutionError,
		Cause:            withOutcome(reason, out),
	})
	s.facts = append(s.facts, fact)
	if record := s.bridge.config.Record; record != nil {
		reason = errors.Join(reason, record(ctx, id, out, runErr), canceled(ctx))
		if reason == nil {
			reason = s.ready(ctx)
		}
		s.facts[len(s.facts)-1].Cause = withOutcome(reason, out)
	}
	return s.facts[len(s.facts)-1].Cause
}
