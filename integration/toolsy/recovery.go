package dispatch

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

// durable serializes one batch. The host, not this object, fences other workers.
type durable struct {
	*cursor

	host    Recovery
	point   Checkpoint
	head    string
	pending *toolsy.PendingApprovalError
}

// RunDurable atomically claims a pre-registered run before its first dispatch.
// A failed or stopped attempt is never retried through this Batch.
func (b *Batch) RunDurable(ctx context.Context, key string, host Recovery) error {
	if b == nil || b.state == nil || !b.state.mu.TryLock() {
		return ErrIncomplete
	}
	s := b.state
	defer s.mu.Unlock()
	if s.stopped != nil {
		return s.stopped
	}
	if s.next != 0 || len(s.calls) == 0 {
		return ErrIncomplete
	}
	s.stopped = ErrUnknown
	var d durable
	d.cursor, d.host = s, host
	s.stopped = d.start(ctx, key)
	return s.stopped
}

func (d *durable) start(ctx context.Context, key string) error {
	run, err := d.host.read(ctx, key)
	if err != nil {
		return err
	}
	if run.Head != "" {
		return ErrConflict
	}
	source, err := d.bridge.source(d.request, d.response)
	if err != nil {
		return err
	}
	d.point.Format = CheckpointFormat
	d.point.Scope = run.Scope
	d.point.Source = source
	d.point.IDs = slices.Clone(d.ids)
	if err = d.point.verify(d.bridge, run); err != nil {
		return err
	}
	if err = d.ready(ctx); err != nil {
		return err
	}
	d.point.Wait = d.point.barrier(WaitReceipt, "")
	if err = d.save(ctx, nil); err != nil {
		return err
	}
	return d.drive(ctx)
}

// Resume accepts a verified pre-effect approval or a completed receipt.
// A WaitDone reply reads committed history. The host owns delivery deduplication.
// On a new stop the returned batch carries Pending and Outcomes. Invalid or
// stale replies do not expose a batch. Only a nil error allows continuation.
func (b *Bridge) Resume(ctx context.Context, host Recovery, reply Reply) (*Batch, error) {
	run, err := host.read(ctx, reply.RunID)
	if err != nil {
		return nil, err
	}
	p := run.Checkpoint
	if b == nil || b.view == nil || run.Head == "" || (len(p.Accepted) == len(p.IDs)) != (p.Wait.Kind == WaitDone) ||
		!validID(reply.WaitID) ||
		p.Reply(reply.DecisionID) != reply {
		return nil, ErrDecision
	}
	if err = p.verify(b, run); err != nil {
		return nil, err
	}
	batch, err := b.Admit(ctx, run.Request, run.Response, nil, p.IDs)
	if err != nil {
		return nil, err
	}
	d := durable{cursor: batch.state, point: p, head: run.Head, host: host, pending: nil}
	d.stopped = ErrUnknown
	for _, result := range run.Results {
		if result.Name != d.calls[d.next].Name {
			return nil, ErrCheckpoint
		}
		d.appendResult(result)
		d.next++
	}
	if err = d.current(ctx); err != nil {
		return nil, err
	}
	switch p.Wait.Kind {
	case WaitApproval:
		if err = d.approve(ctx, reply); err != nil {
			return nil, err
		}
	case WaitReceipt:
		if err = d.reconcile(ctx, reply); err != nil {
			return nil, err
		}
	case WaitDone:
		if reply.DecisionID != "" || p.Wait != p.barrier(WaitDone, "") {
			return nil, ErrDecision
		}
		// Read the already committed history. Delivery to the model is host-owned.
		d.stopped = nil
		return batch, nil
	default:
		return nil, ErrDecision
	}
	d.stopped = d.drive(ctx)
	return batch, d.stopped
}

func (d *durable) appendResult(result AcceptedResult) {
	var text prompty.TextPart
	text.Text = result.Text
	var part prompty.ToolResultPart
	part.Name, part.ToolCallID, part.IsError = result.Name, result.CallID, result.IsError
	part.Content = []prompty.ContentPart{text}
	var msg prompty.ChatMessage
	msg.Role = prompty.RoleTool
	msg.Content = []prompty.ContentPart{part}
	d.history = d.history.AddMessage(msg)
}

func (d *durable) live(ctx context.Context) error {
	current, err := d.host.read(ctx, d.point.Scope.RunID)
	if err != nil {
		return err
	}
	if d.head != current.Head || d.point.Stamp() != current.Head {
		return ErrConflict
	}
	return d.point.verify(d.bridge, current)
}

func (d *durable) current(ctx context.Context) error {
	if err := d.ready(ctx); err != nil {
		return err
	}
	return d.live(ctx)
}

func (d *durable) save(ctx context.Context, result *AcceptedResult) error {
	if err := d.ready(ctx); err != nil {
		return err
	}
	if !d.point.Scope.valid(d.point.Scope.RunID) || d.point.Stamp() == "" {
		return ErrCheckpoint
	}
	if err := d.host.Commit(ctx, d.head, d.point.clone(), result); err != nil {
		return errors.Join(err, canceled(ctx))
	}
	d.head = d.point.Stamp()
	return d.current(ctx)
}

func (d *durable) approve(ctx context.Context, reply Reply) error {
	w := d.point.Wait
	if d.host.Authorize == nil || !validID(reply.DecisionID) || reply.DecisionID == w.ID || !validID(w.Binding) ||
		w != d.point.barrier(WaitApproval, w.Binding) {
		return ErrDecision
	}
	decision, err := d.host.Authorize(ctx, d.point.clone(), reply)
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return errors.Join(ErrDecision, err)
	}
	if !decision.Approved || decision.Head != d.head || decision.DecisionID != reply.DecisionID ||
		!validID(decision.AttemptID) ||
		slices.Contains(d.point.Spent, decision.AttemptID) {
		return ErrDecision
	}
	if err = d.current(ctx); err != nil {
		return err
	}
	old := d.ids[d.next].AttemptID
	if old == decision.AttemptID {
		return ErrIdentity
	}
	d.point.Spent = append(d.point.Spent, old)
	d.ids[d.next].AttemptID = decision.AttemptID
	d.point.IDs = slices.Clone(d.ids)
	if err = verifyIDs(d.request.Messages, d.calls, d.ids); err != nil {
		return err
	}
	d.point.Wait = d.point.barrier(WaitReceipt, "")
	return d.save(ctx, nil)
}

func (d *durable) reconcile(ctx context.Context, reply Reply) error {
	if reply.DecisionID != "" || d.point.Wait != d.point.barrier(WaitReceipt, "") {
		return ErrDecision
	}
	if d.host.Lookup == nil {
		return ErrUnknown
	}
	receipt, err := d.host.Lookup(ctx, d.point.clone())
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return errors.Join(ErrUnknown, err)
	}
	if receipt.Head != d.head || receipt.Identity != d.ids[d.next] {
		return ErrUnknown
	}
	if err = d.current(ctx); err != nil {
		return err
	}
	call := d.calls[d.next]
	out := receipt.Outcome
	if err = errors.Join(
		stopReason(out, nil),
		completionReason(d.bridge.manifests[call.Name].completion, out),
		progressError(out.Progress),
		executionError(out),
	); err != nil {
		return errors.Join(ErrUnknown, withOutcome(err, out))
	}
	cfg := d.bridge.config
	part, err := cfg.Projection.Project(cfg.Destination.Provider, call, out)
	if err != nil {
		return errors.Join(ErrUnknown, err)
	}
	result, err := accepted(part)
	if err != nil {
		return err
	}
	d.appendResult(result)
	return d.advance(ctx, result)
}

func accepted(part prompty.ToolResultPart) (AcceptedResult, error) {
	var result AcceptedResult
	if len(part.Content) != 1 {
		return result, ErrProjection
	}
	text, ok := part.Content[0].(prompty.TextPart)
	if !ok {
		return result, ErrProjection
	}
	result.CallID, result.Name, result.Text, result.IsError = part.ToolCallID, part.Name, text.Text, part.IsError
	return result, nil
}

func (d *durable) advance(ctx context.Context, result AcceptedResult) error {
	digest := fingerprint(result)
	if digest == "" {
		return ErrCheckpoint
	}
	d.point.Accepted = append(d.point.Accepted, digest)
	kind := WaitReceipt
	if len(d.point.Accepted) == len(d.calls) {
		kind = WaitDone
	}
	d.point.Wait = d.point.barrier(kind, "")
	if err := d.save(ctx, &result); err != nil {
		return errors.Join(ErrUnknown, err)
	}
	d.next++
	return nil
}

// Fence the host owner at the same access boundaries as ordinary dispatch.
func (d *durable) stepClaimed(ctx context.Context) error {
	original := d.bridge
	scoped := *original
	d.pending = nil
	scoped.config.Record = func(ctx context.Context, id Identity, out toolsy.ToolOutcome, err error) error {
		if pending, ok := errors.AsType[*toolsy.PendingApprovalError](
			err,
		); ok && pending != nil && onlyApproval(err, pending) &&
			preEffect(
				out,
				pending.Challenge.Binding.Tool,
			) && approvalPolicy(original.manifests[d.calls[d.next].Name].completion, out) {
			d.pending = pending
		}
		if record := original.config.Record; record != nil {
			return record(ctx, id, out, err)
		}
		return nil
	}
	scoped.config.Access = func(ctx context.Context) (Grant, error) {
		grant, err := original.config.Access(ctx)
		if err != nil {
			return grant, err
		}
		return grant, d.live(ctx)
	}
	d.bridge = &scoped
	defer func() { d.bridge = original }()
	return d.step(ctx)
}

func (d *durable) drive(ctx context.Context) error {
	for d.next < len(d.calls) {
		if err := d.stepClaimed(ctx); err != nil {
			return d.stop(ctx, err)
		}
		msg := d.history.Messages[len(d.history.Messages)-1]
		part, ok := msg.Content[0].(prompty.ToolResultPart)
		if !ok {
			return ErrProjection
		}
		result, err := accepted(part)
		if err != nil {
			return err
		}
		if err = d.advance(ctx, result); err != nil {
			return err
		}
	}
	return d.current(ctx)
}

func (d *durable) stop(ctx context.Context, err error) error {
	cause := errors.Join(err, canceled(ctx))
	approval, ok := errors.AsType[*toolsy.PendingApprovalError](cause)
	if !ok || approval == nil || !onlyApproval(cause, approval) || len(d.facts) == 0 {
		return cause
	}
	fact := d.facts[len(d.facts)-1]
	binding := approval.Challenge.Binding
	if approval != d.pending || fact.Identity != d.ids[d.next] || fact.Effects != 0 || fact.Progress != 0 ||
		len(fact.Result) != 0 ||
		fact.ExecutionError != nil ||
		binding.OperationID != fact.Identity.OperationID ||
		binding.Tool != fact.ToolName {
		return errors.Join(ErrUnknown, cause)
	}
	digest := fingerprint(binding)
	if digest == "" {
		return errors.Join(ErrCheckpoint, cause)
	}
	d.point.Wait = d.point.barrier(WaitApproval, digest)
	return errors.Join(cause, d.save(ctx, nil))
}

// A second cause (including an uncertain claim) prevents approval recovery.
func onlyApproval(err error, pending *toolsy.PendingApprovalError) bool {
	if children, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range children.Unwrap() {
			if !onlyApproval(cause, pending) {
				return false
			}
		}
		return true
	}
	// Only direct occurrences of this challenge and its pause.
	return err == pending || err == toolsy.ErrPause //nolint:errorlint // Only this exact challenge or pause.
}

// A pause accompanied by a result or conflicting evidence requires reconciliation.
func preEffect(out toolsy.ToolOutcome, name string) bool {
	if len(out.Controls) == 1 {
		pause, ok := out.Controls[0].(*toolsy.PauseSignal)
		if !ok || pause == nil || pause.Reason != "approval_required" {
			return false
		}
	}
	return (out.ToolName == "" || out.ToolName == name) && out.Status == "" && !out.Noop && !out.EmptyResult &&
		out.ResultMimeType == "" && out.TypedResult == nil && len(out.Controls) <= 1 && reflect.ValueOf(out.Envelope).IsZero()
}

// A matching halt or silent yield applies only after successful execution.
func approvalPolicy(want toolsy.CompletionPolicy, out toolsy.ToolOutcome) bool {
	err := completionReason(want, out)
	return err == nil || errors.Is(err, toolsy.ErrHalt) || errors.Is(err, toolsy.ErrYield)
}
