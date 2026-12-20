package dispatch_test

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func TestScopeDerivedFromNilSubsetCanAdmitWrite(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	reg, err := toolsy.NewRegistryBuilder().
		Add(probe{name: "lookup", calls: &calls}, probe{name: "write", calls: &calls}).
		Build()
	require.NoError(t, err)
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}})
	require.NoError(t, err)
	empty, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{}})
	require.NoError(t, err)
	restored, restoreErr := reg.RestoreView(empty.Snapshot(), nil)
	if restoreErr != nil {
		require.Nil(t, restored)
	}
	grant := dispatch.Grant{ViewID: view.Snapshot().ID}
	cfg := dispatch.Config{
		Destination: destination("gemini"),
		Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
	}
	for _, tc := range []struct {
		v     *toolsy.RegistryView
		names []string
	}{
		{nil, nil}, {empty, []string{}}, {restored, nil}, {view, nil}, {view, []string{}}, {view, []string{"write"}}, {view, []string{"lookup", "lookup"}},
	} {
		// Act
		grant.Names = tc.names
		b, denied := dispatch.New(t.Context(), tc.v, cfg)
		// Assert
		require.ErrorIs(t, denied, dispatch.ErrAccess)
		require.Nil(t, b)
	}
	grant.Names = []string{"lookup"}
	grant.ViewID = "stale"
	_, err = dispatch.New(t.Context(), view, cfg)
	require.ErrorIs(t, err, dispatch.ErrAccess)
	grant.ViewID = view.Snapshot().ID
	bridge, err := dispatch.New(t.Context(), view, cfg)
	require.NoError(t, err)
	e, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	require.Len(t, e.Tools, 1)
	require.Equal(t, "lookup", e.Tools[0].Name)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act: revoke between admission and execution.
	grant.Names = nil
	err = batch.Run(t.Context())
	denied, deniedErr := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
	// Assert
	require.ErrorIs(t, err, dispatch.ErrAccess)
	require.Nil(t, denied)
	require.ErrorIs(t, deniedErr, dispatch.ErrAccess)
	require.Empty(t, calls)
}

func TestAdmissionRejectsUnusableResponseBeforeTools(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	b, e := setup(t, dispatch.Config{}, probe{name: "lookup", calls: &calls})
	r, ids := pair()
	lost := errors.New("lost stream")
	stream := prompty.NewStream(
		t.Context(),
		prompty.StreamNative,
		func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
			return func(yield func(*prompty.ResponseChunk, error) bool) {
				if yield(&prompty.ResponseChunk{Content: r.Content}, nil) {
					yield(nil, lost)
				}
			}
		},
	)
	// Act
	for range stream.Events() {
	}
	batch, err := b.AdmitStream(t.Context(), e, stream, ids)
	// Assert
	require.Error(t, err)
	require.Nil(t, batch)
	require.Empty(t, calls)
	// Act: completed text needs no tool call or subsequent model invocation.
	batch, err = b.Admit(
		t.Context(),
		e,
		prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "done"}}),
		nil,
		nil,
	)
	require.NoError(t, err)
	final, err := batch.Final()
	// Assert
	require.NoError(t, err)
	text, err := final.CompletedText()
	require.NoError(t, err)
	require.Equal(t, "done", text)
	require.Empty(t, calls)
}

func TestPauseDoesNotStopNextTool(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		signal toolsy.ControlSignal
		want   error
	}{
		{"pause", &toolsy.PauseSignal{Reason: "private"}, toolsy.ErrPause},
		{"halt", &toolsy.HaltSignal{Reason: "private"}, toolsy.ErrHalt},
		{"yield", &toolsy.YieldSignal{Result: "private"}, toolsy.ErrYield},
		{"event", &toolsy.HostEventSignal{Name: "fixture"}, toolsy.ErrHostEvent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			b, e := setup(
				t,
				dispatch.Config{},
				probe{name: "lookup", calls: &calls, before: func(_ context.Context, y func(toolsy.Chunk) error) error {
					return toolsy.YieldControl(y, tc.signal)
				}},
			)
			r, ids := pair()
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			history, pending := batch.Execution()
			// Assert
			require.ErrorIs(t, err, tc.want)
			require.ErrorIs(t, pending, tc.want)
			require.Nil(t, history)
			require.Len(t, calls, 1)
			require.Equal(t, "first", calls[0].CallID)
			require.Len(t, batch.Outcomes(), 1)
		})
	}
}

func TestOneShotHelperRetainsPauseErrorButDoesNotStopBatch(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	pending := &toolsy.PendingApprovalError{}
	b, e := setup(
		t,
		dispatch.Config{},
		probe{
			name:   "lookup",
			calls:  &calls,
			before: func(context.Context, func(toolsy.Chunk) error) error { return pending },
		},
	)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	duplicate := *batch
	// Act
	err = batch.Run(t.Context())
	again := duplicate.Run(t.Context())
	id, cause := batch.Pending()
	history, blocked := batch.Execution()
	// Assert
	var approval *toolsy.PendingApprovalError
	require.ErrorAs(t, err, &approval)
	require.Same(t, pending, approval)
	require.ErrorIs(t, again, toolsy.ErrPause)
	require.ErrorIs(t, cause, toolsy.ErrPause)
	require.Equal(t, ids[0], id)
	require.Error(t, blocked)
	require.Nil(t, history)
	require.Len(t, calls, 1)
}

func TestRevokedWhileRunning(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	started, release := make(chan struct{}), make(chan struct{})
	reg, err := toolsy.NewRegistryBuilder().
		Add(probe{name: "lookup", calls: &calls, before: func(context.Context, func(toolsy.Chunk) error) error {
			close(started)
			<-release
			return nil
		}}).
		Build()
	require.NoError(t, err)
	v, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}})
	require.NoError(t, err)
	grant := dispatch.Grant{Names: []string{"lookup"}, ViewID: v.Snapshot().ID}
	bridge, err := dispatch.New(
		t.Context(),
		v,
		dispatch.Config{
			Destination: destination("gemini"),
			Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
		},
	)
	require.NoError(t, err)
	e, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	other := *batch
	done := make(chan error, 1)
	// Act
	go func() { done <- batch.Run(t.Context()) }()
	select {
	case err = <-done:
		t.Fatalf("unexpected early return %v", err)
	case <-started:
	}
	concurrent := other.Run(t.Context())
	grant.Names = nil
	close(release)
	err = <-done
	// Assert
	require.ErrorIs(t, concurrent, dispatch.ErrIncomplete)
	require.ErrorIs(t, err, dispatch.ErrAccess)
	require.Len(t, calls, 1)
	require.Len(t, batch.Outcomes(), 1)
	pending, reason := other.Pending()
	require.ErrorIs(t, reason, dispatch.ErrAccess)
	require.Equal(t, ids[0], pending)
	_, err = other.Execution()
	require.ErrorIs(t, err, dispatch.ErrAccess)
}

func TestForcedToolOnBothPorts(t *testing.T) {
	t.Parallel()
	for _, port := range []string{"session", "activity"} {
		t.Run(port, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			cfg := dispatch.Config{ForcedTool: "lookup"}
			if port == "activity" {
				cfg.Activity = func(_ context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
					calls = append(calls, a.Call.Input)
					return success([]byte("1"), "application/json"), nil
				}
			}
			b, e := setup(t, cfg, probe{name: "lookup", calls: &calls}, probe{name: "other", calls: &calls})
			require.Equal(t, "lookup", e.ForcedTool)
			r, ids := pair()
			second := r.Content[1].(prompty.ToolCallPart)
			second.Name = "other"
			r.Content[1] = second
			// Act
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			// Assert
			require.Error(t, err)
			require.Nil(t, batch)
			e.ForcedTool = ""
			_, err = b.Admit(t.Context(), e, r, nil, ids)
			require.ErrorIs(t, err, dispatch.ErrAccess)
			require.Empty(t, calls)
		})
	}
}

func TestPolicyDenialIsNotValidation(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	reg, err := toolsy.NewRegistryBuilder().Add(probe{name: "lookup", calls: &calls}).Build()
	require.NoError(t, err)
	v, err := reg.View(
		toolsy.RegistryViewSpec{
			ToolNames: []string{"lookup"},
			PolicyID:  "fixture",
			Policy: toolsy.PolicyFunc(func(_ context.Context, req toolsy.PolicyRequest) toolsy.Decision {
				if req.Input.CallID == "first" {
					return toolsy.Decision{Allow: false, Code: toolsy.CodeValidationFailed, Err: toolsy.ErrValidation}
				}
				return toolsy.AllowDecision()
			}),
		},
	)
	require.NoError(t, err)
	b, err := dispatch.New(
		t.Context(),
		v,
		dispatch.Config{
			Destination: destination("gemini"),
			Projection:  dispatch.Projection{AllowBusinessError: true},
			Access: func(context.Context) (dispatch.Grant, error) {
				return dispatch.Grant{ViewID: v.Snapshot().ID, Names: []string{"lookup"}}, nil
			},
		},
	)
	require.NoError(t, err)
	e, err := b.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	// Assert
	require.Error(t, err)
	require.Len(t, batch.Outcomes(), 1)
	require.Empty(t, calls)
}

type completionTool struct {
	probe

	policy toolsy.CompletionPolicy
}

func (c completionTool) Manifest() toolsy.ToolManifest {
	m := c.probe.Manifest()
	m.CompletionPolicy = c.policy
	return m
}

func TestCompletionStopsContinuation(t *testing.T) {
	t.Parallel()
	for _, policy := range []toolsy.CompletionPolicy{toolsy.CompletionHalt, toolsy.CompletionSilentYield, "unknown"} {
		t.Run(string(policy), func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			b, e := setup(t, dispatch.Config{}, completionTool{probe{name: "lookup", calls: &calls}, policy})
			r, ids := pair()
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			history, blocked := batch.Execution()
			// Assert
			require.Error(t, err)
			require.Error(t, blocked)
			require.Nil(t, history)
			require.Len(t, calls, 1)
			require.Equal(t, toolsy.OutcomeSuccess, batch.Outcomes()[0].Status)
			require.Equal(t, policy, batch.Outcomes()[0].CompletionPolicy)
		})
	}
}

func TestTrustedContextAndReceipt(t *testing.T) {
	t.Parallel()
	type principal struct{ ID string }
	type args struct {
		ID int64 `json:"id"`
	}
	// Arrange
	var calls int
	tool, err := toolsy.NewTypedTool(toolsy.TypedToolSpec[principal, string, args, string, string]{
		Name:        "lookup",
		Description: "fixture",
		Handler: func(_ context.Context, c toolsy.TypedCallContext[principal, string], _ *toolsy.RunEnv, _ toolsy.ValidatedArgs[args]) (toolsy.ToolResult[string, string], error) {
			require.Equal(t, "actor", c.Subject.ID)
			require.Equal(t, "tenant", c.Scope)
			require.Equal(t, "first", c.Metadata.CallID)
			calls++
			return toolsy.ToolResult[string, string]{Value: "ok", Effects: []string{"receipt"}}, nil
		},
	})
	require.NoError(t, err)
	failure := errors.New("record unavailable")
	var receipts []any
	cfg := dispatch.Config{
		CallContext: func(context.Context, dispatch.Identity) (toolsy.CallContext, error) {
			return toolsy.NewCallContext(principal{ID: "actor"}, "tenant"), nil
		},
		Record: func(_ context.Context, id dispatch.Identity, o toolsy.ToolOutcome, runErr error) error {
			require.NoError(t, runErr)
			require.Equal(t, "first", id.CallID)
			receipts = append(receipts, o.Effects...)
			return failure
		},
	}
	b, e := setup(t, cfg, tool)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	// Assert
	require.ErrorIs(t, err, failure)
	require.Equal(t, 1, calls)
	require.Equal(t, []any{"receipt"}, receipts)
	require.ErrorIs(t, batch.Outcomes()[0].Cause, failure)
	_, err = batch.Execution()
	require.ErrorIs(t, err, failure)
}

func TestTerminalStreamAdmittedOnce(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	b, e := setup(t, dispatch.Config{}, probe{name: "lookup", calls: &calls})
	r, ids := pair()
	stream := prompty.NewStream(
		t.Context(),
		prompty.StreamNative,
		func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
			return func(yield func(*prompty.ResponseChunk, error) bool) {
				frame := &prompty.ResponseChunk{Kind: prompty.StreamDelta, Content: r.Content}
				frame.Identity.PartIDs = []string{"a", "b"}
				if yield(frame, nil) {
					yield(&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: prompty.OutcomeToolCalls}, nil)
				}
			}
		},
	)
	_, err := b.AdmitStream(t.Context(), e, stream, ids)
	require.ErrorIs(t, err, dispatch.ErrIncomplete)
	// Act
	for _, streamErr := range stream.Events() {
		require.NoError(t, streamErr)
	}
	batch, err := b.AdmitStream(t.Context(), e, stream, ids)
	require.NoError(t, err)
	require.NoError(t, batch.Run(t.Context()))
	require.NoError(t, batch.Run(t.Context()))
	// Assert
	require.Len(t, calls, 2)
	require.Equal(t, "first", calls[0].CallID)
	require.Equal(t, "second", calls[1].CallID)
}

type changeableTool struct {
	probe

	confirmation bool
}

func (c *changeableTool) Manifest() toolsy.ToolManifest {
	m := c.probe.Manifest()
	m.RequiresConfirmation = c.confirmation
	return m
}

func TestManifestChangeBlocksDispatch(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	tool := new(changeableTool)
	tool.probe = probe{name: "lookup", calls: &calls}
	b, e := setup(t, dispatch.Config{}, tool)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	tool.confirmation = true
	advertised, denied := b.Request(t.Context(), prompty.SimplePrompt("fixture"))
	err = batch.Run(t.Context())
	// Assert
	require.ErrorIs(t, denied, dispatch.ErrAccess)
	require.Nil(t, advertised)
	require.ErrorIs(t, err, dispatch.ErrAccess)
	require.Empty(t, calls)
}

func TestAfterHookRetainsUnknownOutcome(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	unknown := &toolsy.OperationOutcomeError{Cause: toolsy.NewValidationError("fixture"), DispatchInvoked: true}
	var got error
	b, e := setup(
		t,
		dispatch.Config{Record: func(_ context.Context, _ dispatch.Identity, _ toolsy.ToolOutcome, err error) error {
			got = err
			return nil
		}},
		probe{
			name:   "lookup",
			calls:  &calls,
			before: func(context.Context, func(toolsy.Chunk) error) error { return unknown },
		},
	)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	// Assert
	require.ErrorIs(t, err, unknown)
	require.ErrorIs(t, got, unknown)
	require.ErrorIs(t, batch.Outcomes()[0].Cause, unknown)
	require.Len(t, calls, 1)
}

type sessionTool struct{ probe }

func (s sessionTool) Manifest() toolsy.ToolManifest {
	m := s.probe.Manifest()
	m.Requirements.NeedsSession = true
	return m
}

func TestSessionEnvironment(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	tool := sessionTool{probe{name: "lookup", calls: &calls}}
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).Add(tool).Build()
	require.NoError(t, err)
	policy := toolsy.NewRequirementsPolicy(
		func(context.Context, toolsy.RequirementsPolicyRequest[toolsy.NoSubject, toolsy.NoScope]) toolsy.Decision {
			return toolsy.AllowDecision()
		},
	)
	view, err := registry.View(
		toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}, Policy: policy, PolicyID: "fixture"},
	)
	require.NoError(t, err)
	b, err := dispatch.New(
		t.Context(),
		view,
		dispatch.Config{Destination: destination("gemini"), Access: func(context.Context) (dispatch.Grant, error) {
			return dispatch.Grant{ViewID: view.Snapshot().ID, Names: []string{"lookup"}}, nil
		}},
	)
	require.NoError(t, err)
	e, err := b.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	// Assert
	require.NoError(t, err)
	require.Len(t, calls, 2)
}

func TestConcurrentRevocationRetainsCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	registry, err := toolsy.NewRegistryBuilder().Add(probe{name: "lookup", calls: &calls}).Build()
	require.NoError(t, err)
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}})
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	revoked := false
	cause := errors.New("host revoked access")
	b, err := dispatch.New(
		ctx,
		view,
		dispatch.Config{Destination: destination("gemini"), Access: func(context.Context) (dispatch.Grant, error) {
			if revoked {
				cancel(cause)
				return dispatch.Grant{}, nil
			}
			return dispatch.Grant{ViewID: view.Snapshot().ID, Names: []string{"lookup"}}, nil
		}},
	)
	require.NoError(t, err)
	e, err := b.Request(ctx, prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	r, ids := pair()
	batch, err := b.Admit(ctx, e, r, nil, ids)
	require.NoError(t, err)
	// Act
	revoked = true
	err = batch.Run(ctx)
	pending, stop := batch.Pending()
	// Assert
	require.Empty(t, calls)
	require.Equal(t, ids[0], pending)
	for _, reason := range []error{err, stop} {
		require.ErrorIs(t, reason, dispatch.ErrAccess)
		require.ErrorIs(t, reason, context.Canceled)
		require.ErrorIs(t, reason, cause)
	}
}

func TestStopRetainsConcurrentOperationError(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"unknown-control", "cancel", "record"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls []toolsy.ToolInput
			lost := &toolsy.OperationOutcomeError{Cause: errors.New("receipt unavailable"), DispatchInvoked: true}
			expected := context.Canceled
			var config dispatch.Config
			action := probe{
				name:  "lookup",
				calls: &calls,
				before: func(context.Context, func(toolsy.Chunk) error) error {
					if mode == "cancel" {
						cancel()
					}
					failure := toolsy.NewValidationError("fixture")
					failure.Err = lost
					return failure
				},
			}
			if mode == "unknown-control" {
				expected = dispatch.ErrUnknown
				config.Activity = func(_ context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
					calls = append(calls, a.Call.Input)
					return toolsy.ToolOutcome{
						Status:         toolsy.OutcomeInfrastructureError,
						ToolName:       a.Call.ToolName,
						ExecutionError: toolsy.NewInternalError(lost),
						Controls:       []toolsy.ControlSignal{nil, &toolsy.HaltSignal{}},
					}, nil
				}
			}
			if mode == "record" {
				expected = errors.New("record failed")
				config.Record = func(context.Context, dispatch.Identity, toolsy.ToolOutcome, error) error { return expected }
			}
			bridge, e := setup(t, config, action)
			r, ids := pair()
			batch, err := bridge.Admit(ctx, e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(ctx)
			_, pending := batch.Pending()
			history, historyErr := batch.Execution()
			// Assert
			require.Len(t, calls, 1)
			require.Nil(t, history)
			require.Len(t, batch.Outcomes(), 1)
			for _, cause := range []error{err, pending, batch.Outcomes()[0].Cause, historyErr} {
				require.ErrorIs(t, cause, lost)
				require.ErrorIs(t, cause, expected)
				if mode == "unknown-control" {
					require.ErrorIs(t, cause, toolsy.ErrHalt)
				}
			}
		})
	}
}

func TestMultipleProgressFailuresRetainReceipt(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	lost := &toolsy.OperationOutcomeError{DispatchInvoked: true, Cause: errors.New("receipt unavailable")}
	first := toolsy.NewErrorChunkFromErr(toolsy.NewValidationError("private"))
	first.Event = toolsy.EventProgress
	second := toolsy.NewErrorChunkFromErr(toolsy.NewInternalError(lost))
	second.Event = toolsy.EventProgress
	second.Envelope.Error.Err = lost
	out := success([]byte("1"), "application/json")
	out.Progress = []toolsy.Chunk{first, second}
	bridge, e := setup(
		t,
		dispatch.Config{Activity: func(_ context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
			calls = append(calls, a.Call.Input)
			return out, nil
		}},
		probe{name: "lookup", calls: &calls},
	)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	_, pending := batch.Pending()
	// Assert
	require.Len(t, calls, 1)
	require.Len(t, batch.Outcomes(), 1)
	for _, cause := range []error{err, pending, batch.Outcomes()[0].Cause} {
		var validation *toolsy.ToolError
		require.ErrorAs(t, cause, &validation)
		require.Equal(t, toolsy.CodeValidationFailed, validation.Code)
		require.ErrorIs(t, cause, lost)
	}
}
