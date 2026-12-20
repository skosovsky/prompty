package dispatch_test

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"testing"
	"time"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func TestMissingReceiptBlocksRedispatch(t *testing.T) {
	t.Parallel()
	// Arrange
	calls := 0
	lost := errors.New("lost delivery")
	var inputs []toolsy.ToolInput
	bridge, e := setup(t, dispatch.Config{Activity: func(context.Context, dispatch.Action) (toolsy.ToolOutcome, error) {
		calls++
		return toolsy.ToolOutcome{}, lost
	}}, probe{name: "lookup", calls: &inputs})
	response, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, response, nil, ids)
	require.NoError(t, err)
	stored := initialRun(e, response)
	host := memoryHost(&stored)
	host.Lookup = func(context.Context, dispatch.Checkpoint) (dispatch.Receipt, error) { return dispatch.Receipt{}, nil }
	// Act
	err = batch.RunDurable(t.Context(), "run", host)
	retry, reconcileErr := bridge.Resume(t.Context(), host, stored.Checkpoint.Reply(""))
	// Assert
	require.ErrorIs(t, err, lost)
	require.ErrorIs(t, reconcileErr, dispatch.ErrUnknown)
	require.Nil(t, retry)
	require.Equal(t, 1, calls)
	require.Equal(t, dispatch.WaitReceipt, stored.Checkpoint.Wait.Kind)
	require.ErrorIs(t, batch.Run(t.Context()), lost)
}

func initialRun(e *prompty.PromptExecution, r *prompty.Response) dispatch.StoredRun {
	return dispatch.StoredRun{
		Scope: dispatch.RunScope{
			RunID:    "run",
			Subject:  "principal",
			Account:  "account",
			Contract: "v1",
			Expires:  time.Now().Add(time.Hour).Unix(),
		},
		Request:  e,
		Response: r,
	}
}

func memoryHost(stored *dispatch.StoredRun) dispatch.Recovery {
	return dispatch.Recovery{
		Load: func(context.Context, string) (dispatch.StoredRun, error) { return *stored, nil },
		Commit: func(_ context.Context, previous string, next dispatch.Checkpoint, result *dispatch.AcceptedResult) error {
			if stored.Head != previous {
				return dispatch.ErrConflict
			}
			stored.Head = next.Stamp()
			stored.Checkpoint = next
			if result != nil {
				stored.Results = append(stored.Results, *result)
			}
			return nil
		},
	}
}

type optionalProbe struct{ probe }

func (p optionalProbe) Manifest() toolsy.ToolManifest {
	m := p.probe.Manifest()
	m.Parameters["properties"] = map[string]any{
		"id":   map[string]any{"type": "integer"},
		"tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}
	return m
}

type approvalCase struct {
	stored   dispatch.StoredRun
	host     dispatch.Recovery
	bridge   *dispatch.Bridge
	batch    *dispatch.Batch
	reply    dispatch.Reply
	decision dispatch.Approval
	calls    []dispatch.Identity
}

func approvalFixture(t *testing.T, outcome toolsy.ToolOutcome) *approvalCase {
	t.Helper()
	return fixtureWithPolicy(t, outcome, "")
}

type policyProbe struct {
	optionalProbe

	completion toolsy.CompletionPolicy
}

func (p policyProbe) Manifest() toolsy.ToolManifest {
	m := p.optionalProbe.Manifest()
	m.CompletionPolicy = p.completion
	return m
}

func fixtureWithPolicy(t *testing.T, outcome toolsy.ToolOutcome, policy toolsy.CompletionPolicy) *approvalCase {
	t.Helper()
	f := new(approvalCase)
	var inputs []toolsy.ToolInput
	cfg := dispatch.Config{Activity: func(_ context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
		f.calls = append(f.calls, a.Identity)
		if len(f.calls) == 1 {
			var pending toolsy.PendingApprovalError
			pending.Challenge.Binding = toolsy.OperationBinding{
				OperationID: a.Identity.OperationID,
				Tool:        a.Call.ToolName,
				Scope:       "account",
				Subject:     "principal",
			}
			return outcome, &pending
		}
		return success([]byte("1"), toolsy.MimeTypeJSON), nil
	}}
	b, e := setup(
		t,
		cfg,
		policyProbe{optionalProbe: optionalProbe{probe{name: "lookup", calls: &inputs}}, completion: policy},
	)
	f.bridge = b
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	f.batch = batch
	f.stored = initialRun(e, r)
	f.host = memoryHost(&f.stored)
	f.host.Authorize = func(context.Context, dispatch.Checkpoint, dispatch.Reply) (dispatch.Approval, error) {
		return f.decision, nil
	}
	return f
}

func (f *approvalCase) pause(t *testing.T) {
	t.Helper()
	err := f.batch.RunDurable(t.Context(), "run", f.host)
	var pending *toolsy.PendingApprovalError
	require.ErrorAs(t, err, &pending)
	require.True(t, f.stored.Checkpoint.MatchesApproval(pending.Challenge.Binding))
	f.reply = f.stored.Checkpoint.Reply("allow")
	f.decision = dispatch.Approval{Head: f.stored.Head, DecisionID: "allow", AttemptID: "fresh", Approved: true}
}

func TestAmbiguousApproval(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]toolsy.ToolOutcome{
		"effect":   {Effects: []any{1}},
		"typed":    {TypedResult: 1},
		"status":   {Status: toolsy.OutcomeSuccess},
		"envelope": {Envelope: toolsy.ToolEnvelope{Raw: []byte("1")}},
		"policy":   {CompletionPolicy: toolsy.CompletionHalt},
		"pause":    {Controls: []toolsy.ControlSignal{&toolsy.PauseSignal{Reason: "reconcile"}}},
		"noop":     {Noop: true},
		"foreign":  {ToolName: "other"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := approvalFixture(t, out)
			// Act
			err := f.batch.RunDurable(t.Context(), "run", f.host)
			// Assert
			require.Error(t, err)
			require.Equal(t, dispatch.WaitReceipt, f.stored.Checkpoint.Wait.Kind)
			require.Len(t, f.calls, 1)
		})
	}
}

func TestApprovalCommitFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	f := approvalFixture(t, toolsy.ToolOutcome{})
	lost := errors.New("lost checkpoint")
	commit := f.host.Commit
	f.host.Commit = func(ctx context.Context, prev string, p dispatch.Checkpoint, r *dispatch.AcceptedResult) error {
		if p.Wait.Kind == dispatch.WaitApproval {
			return lost
		}
		return commit(ctx, prev, p, r)
	}
	// Act
	err := f.batch.RunDurable(t.Context(), "run", f.host)
	next, stop := f.batch.Pending()
	// Assert
	var pending *toolsy.PendingApprovalError
	require.ErrorAs(t, err, &pending)
	require.ErrorIs(t, err, lost)
	require.ErrorIs(t, stop, lost)
	_, ids := pair()
	require.Equal(t, ids[0], next)
	require.Equal(t, ids, f.stored.Checkpoint.IDs[len(f.stored.Checkpoint.Accepted):])
	require.Equal(t, dispatch.WaitReceipt, f.stored.Checkpoint.Wait.Kind)
	require.ErrorIs(t, f.batch.Run(t.Context()), lost)
	require.Len(t, f.calls, 1)
}

func TestApprovalFreshAttempt(t *testing.T) {
	t.Parallel()
	// Arrange
	f := approvalFixture(t, toolsy.ToolOutcome{})
	f.pause(t)
	_, ids := pair()
	// Act
	batch, err := f.bridge.Resume(t.Context(), f.host, f.reply)
	// Assert
	require.NoError(t, err)
	require.Equal(t, dispatch.WaitDone, f.stored.Checkpoint.Wait.Kind)
	require.Len(t, f.stored.Results, 2)
	require.Equal(t, ids[0], f.calls[0])
	ids[0].AttemptID = "fresh"
	require.Equal(t, ids, f.calls[1:])
	_, err = batch.Execution()
	require.NoError(t, err)
	require.Error(t, f.batch.Run(t.Context()))
	require.Len(t, f.calls, 3)
}

func TestRejectChangedApproval(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*approvalCase){
		"subject":      func(f *approvalCase) { f.stored.Scope.Subject = "other" },
		"account":      func(f *approvalCase) { f.stored.Scope.Account = "other" },
		"contract":     func(f *approvalCase) { f.stored.Scope.Contract = "other" },
		"expired":      func(f *approvalCase) { f.stored.Scope.Expires = time.Now().Unix() },
		"missing":      func(f *approvalCase) { f.stored.Checkpoint = dispatch.Checkpoint{} },
		"missing-head": func(f *approvalCase) { f.stored.Head = "" },
		"source":       func(f *approvalCase) { f.stored.Request.Messages = nil },
		"schema":       func(f *approvalCase) { f.stored.Request.Tools[0].Parameters = []byte("{}") },
		"args": func(f *approvalCase) {
			f.stored.Response.Content[1] = prompty.ToolCallPart{ID: "second", Name: "lookup", Args: `{"id":9007199254740993,"tags":[]}`}
		},
		"operation": func(f *approvalCase) { f.stored.Checkpoint.IDs[1].OperationID = "other" },
		"call":      func(f *approvalCase) { f.stored.Checkpoint.IDs[0].CallID = "other" },
		"activity":  func(f *approvalCase) { f.stored.Checkpoint.IDs[1].ActivityID = "other" },
		"version": func(f *approvalCase) {
			f.stored.Checkpoint.Format = "old"
			f.stored.Head = f.stored.Checkpoint.Stamp()
			f.decision.Head = f.stored.Head
		},
		"wait":      func(f *approvalCase) { f.reply.WaitID = "other" },
		"kind":      func(f *approvalCase) { f.reply.Kind = dispatch.WaitReceipt },
		"token":     func(f *approvalCase) { f.reply.DecisionID = f.reply.WaitID; f.decision.DecisionID = f.reply.WaitID },
		"decision":  func(f *approvalCase) { f.reply.DecisionID = "other" },
		"denied":    func(f *approvalCase) { f.decision.Approved = false },
		"stale":     func(f *approvalCase) { f.decision.Head = "other" },
		"attempt":   func(f *approvalCase) { f.decision.AttemptID = "attempt-a" },
		"duplicate": func(f *approvalCase) { f.decision.AttemptID = "attempt-b" },
		"zero":      func(f *approvalCase) { f.bridge = new(dispatch.Bridge) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := approvalFixture(t, toolsy.ToolOutcome{})
			f.pause(t)
			change(f)
			// Act
			resumed, err := f.bridge.Resume(t.Context(), f.host, f.reply)
			// Assert
			require.Error(t, err)
			require.Nil(t, resumed)
			require.Error(t, f.batch.Run(t.Context()))
			require.Len(t, f.calls, 1)
		})
	}
}

func TestRecoveryRechecksAuthority(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"cancel", "revoked", "takeover", "destination", "schema", "after-claim"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := approvalFixture(t, toolsy.ToolOutcome{})
			f.pause(t)
			var inputs []toolsy.ToolInput
			base := probe{name: "lookup", calls: &inputs}
			switch mode {
			case "destination":
				f.bridge, _ = setup(t, dispatch.Config{Destination: destination("gemini")}, optionalProbe{base})
			case "schema":
				f.bridge, _ = setup(t, dispatch.Config{}, base)
			case "after-claim":
				commit := f.host.Commit
				f.host.Commit = func(ctx context.Context, prev string, p dispatch.Checkpoint, r *dispatch.AcceptedResult) error {
					err := commit(ctx, prev, p, r)

					f.stored.Head = "new-owner"
					return err
				}
			default:
				revoked := false
				f.host.Load = func(context.Context, string) (dispatch.StoredRun, error) {
					if revoked {
						return dispatch.StoredRun{}, dispatch.ErrAccess
					}
					return f.stored, nil
				}
				f.host.Authorize = func(context.Context, dispatch.Checkpoint, dispatch.Reply) (dispatch.Approval, error) {
					switch mode {
					case "cancel":
						cancel()
					case "revoked":
						revoked = true
					case "takeover":
						f.stored.Head = "new-owner"
					}
					return f.decision, nil
				}
			}
			// Act
			batch, err := f.bridge.Resume(ctx, f.host, f.reply)
			// Assert
			require.Error(t, err)
			require.Nil(t, batch)
			require.Empty(t, inputs)
			require.Len(t, f.calls, 1)
		})
	}
}

func TestReceiptRequiresCommittedOutcome(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"stale", "foreign", "incomplete", "interrupted", "access", "valid"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := approvalFixture(t, toolsy.ToolOutcome{Effects: []any{"partial"}})
			require.Error(t, f.batch.RunDurable(t.Context(), "run", f.host))
			p := f.stored.Checkpoint
			require.Equal(t, dispatch.WaitReceipt, p.Wait.Kind)
			receipt := dispatch.Receipt{
				Head:     p.Stamp(),
				Identity: p.IDs[0],
				Outcome:  success([]byte("1"), toolsy.MimeTypeJSON),
			}
			var lookupErr error
			switch mode {
			case "stale":
				receipt.Head = "wrong"
			case "foreign":
				receipt.Identity = p.IDs[1]
			case "incomplete":
				receipt.Outcome.Status = ""
			case "interrupted":
				receipt.Outcome.ExecutionError = &toolsy.ToolError{}
			case "access":
				lookupErr = dispatch.ErrAccess
			case "valid":
			}
			f.host.Lookup = func(context.Context, dispatch.Checkpoint) (dispatch.Receipt, error) { return receipt, lookupErr }
			// Act
			resumed, err := f.bridge.Resume(t.Context(), f.host, p.Reply(""))
			// Assert
			if mode == "valid" {
				require.NoError(t, err)
				require.Equal(t, p.IDs, f.calls)
				require.Len(t, f.stored.Results, 2)
				_, err = resumed.Execution()
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, dispatch.ErrUnknown)
			require.Nil(t, resumed)
			require.Len(t, f.calls, 1)
			require.Equal(t, p.Stamp(), f.stored.Head)
		})
	}
}

func TestRestoredPrefixIntegrity(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing", "extra", "tamper", "id"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := approvalFixture(t, toolsy.ToolOutcome{})
			f.pause(t)
			commit := f.host.Commit
			f.host.Commit = func(ctx context.Context, previous string, p dispatch.Checkpoint, result *dispatch.AcceptedResult) error {
				err := commit(ctx, previous, p, result)
				if result != nil {
					switch mode {
					case "missing":
						f.stored.Results = nil
					case "extra":
						f.stored.Results = append(f.stored.Results, *result)
					case "tamper":
						f.stored.Results[0].Text = "other"
					case "id":
						f.stored.Results[0].CallID = "second"
					}
				}
				return err
			}
			// Act
			stopped, err := f.bridge.Resume(t.Context(), f.host, f.reply)
			replay, again := f.bridge.Resume(t.Context(), f.host, f.stored.Checkpoint.Reply(""))
			// Assert
			require.ErrorIs(t, err, dispatch.ErrCheckpoint)
			require.ErrorIs(t, again, dispatch.ErrCheckpoint)
			require.Nil(t, replay)
			_, err = stopped.Execution()
			require.Error(t, err)
			require.Len(t, f.calls, 2)
		})
	}
}

func TestUnconfirmedCommit(t *testing.T) {
	t.Parallel()
	for _, kind := range []dispatch.WaitKind{dispatch.WaitDone, dispatch.WaitApproval} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := approvalFixture(t, toolsy.ToolOutcome{})
			lost := errors.New("ack lost")
			commit := f.host.Commit
			f.host.Commit = func(ctx context.Context, previous string, p dispatch.Checkpoint, r *dispatch.AcceptedResult) error {
				if err := commit(ctx, previous, p, r); err != nil {
					return err
				}
				if p.Wait.Kind == kind {
					return lost
				}
				return nil
			}
			// Act
			var stopped *dispatch.Batch
			var err error
			if kind == dispatch.WaitApproval {
				stopped = f.batch
				err = stopped.RunDurable(t.Context(), "run", f.host)
			} else {
				f.pause(t)
				stopped, err = f.bridge.Resume(t.Context(), f.host, f.reply)
			}
			// Assert
			require.ErrorIs(t, err, lost)
			_, err = stopped.Execution()
			require.Error(t, err)
			p := f.stored.Checkpoint
			require.Equal(t, kind, p.Wait.Kind)
			f.host.Commit = commit
			restored, err := f.bridge.Resume(t.Context(), f.host, p.Reply(""))
			if kind == dispatch.WaitApproval {
				require.ErrorIs(t, err, dispatch.ErrDecision)
				require.Nil(t, restored)
				require.Len(t, f.calls, 1)
				return
			}
			require.NoError(t, err)
			e, err := restored.Execution()
			require.NoError(t, err)
			require.Len(t, e.Messages, 4)
			_, err = f.bridge.Resume(t.Context(), f.host, p.Reply("allow"))
			require.ErrorIs(t, err, dispatch.ErrDecision)
			require.Len(t, f.calls, 3)
		})
	}
}

func TestApprovalBeforeCompletion(t *testing.T) {
	t.Parallel()
	for _, policy := range []toolsy.CompletionPolicy{toolsy.CompletionContinue, toolsy.CompletionHalt, toolsy.CompletionSilentYield} {
		t.Run(string(policy), func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := fixtureWithPolicy(t, toolsy.ToolOutcome{CompletionPolicy: policy}, policy)
			// Act
			err := f.batch.RunDurable(t.Context(), "run", f.host)
			// Assert
			var pending *toolsy.PendingApprovalError
			require.ErrorAs(t, err, &pending)
			require.Equal(t, dispatch.WaitApproval, f.stored.Checkpoint.Wait.Kind)
			require.Len(t, f.calls, 1)
		})
	}
}

func TestCheckpointStorage(t *testing.T) {
	t.Parallel()
	// Arrange
	f := approvalFixture(t, toolsy.ToolOutcome{})
	roundTrip := func(p dispatch.Checkpoint) dispatch.Checkpoint {
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		var clone dispatch.Checkpoint
		require.NoError(t, json.Unmarshal(raw, &clone))
		require.Equal(t, p.Stamp(), clone.Stamp())
		return clone
	}
	f.stored.Checkpoint = roundTrip(f.stored.Checkpoint)
	f.pause(t)
	// Act
	f.stored.Checkpoint = roundTrip(f.stored.Checkpoint)
	restored, err := f.bridge.Resume(t.Context(), f.host, f.reply)
	// Assert
	require.NoError(t, err)
	_, err = restored.Execution()
	require.NoError(t, err)
	require.Equal(t, dispatch.WaitDone, roundTrip(f.stored.Checkpoint).Wait.Kind)
}
