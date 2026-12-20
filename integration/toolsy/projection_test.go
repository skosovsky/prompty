package dispatch_test

import (
	"context"
	"errors"
	"testing"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func success(raw []byte, mime string) toolsy.ToolOutcome {
	return toolsy.ToolOutcome{
		ToolName:       "lookup",
		Status:         toolsy.OutcomeSuccess,
		Result:         raw,
		ResultMimeType: mime,
		Envelope:       *toolsy.NewResultEnvelope(nil, raw, mime, "", "", nil),
	}
}

func TestBusinessFailureExplicitMapping(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"anthropic", "gemini", "openai", "openai.responses", "ollama", "denied"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			config := dispatch.Config{
				Destination: destination(provider),
				Projection:  dispatch.Projection{AllowBusinessError: true},
			}
			if provider == "denied" {
				config.Destination = destination("gemini")
				config.Projection.AllowBusinessError = false
			}
			b, e := setup(
				t,
				config,
				probe{name: "lookup", calls: &calls, before: func(context.Context, func(toolsy.Chunk) error) error {
					return dispatch.NewBusinessError("private-marker")
				}},
			)
			r, ids := pair()
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			h, historyErr := batch.Execution()
			// Assert
			fact := batch.Outcomes()[0]
			require.Equal(t, toolsy.OutcomeBusinessError, fact.Status)
			require.NotNil(t, fact.ExecutionError)
			if provider != "anthropic" && provider != "gemini" {
				require.ErrorIs(t, err, dispatch.ErrProjection)
				require.Error(t, historyErr)
				require.Nil(t, h)
				require.Len(t, calls, 1)
				return
			}
			require.NoError(t, err)
			require.NoError(t, historyErr)
			require.Len(t, calls, 2)
			for _, m := range h.Messages[2:] {
				result := m.Content[0].(prompty.ToolResultPart)
				require.True(t, result.IsError)
				require.Equal(t, "Tool rejected the request.", result.Content[0].(prompty.TextPart).Text)
			}
		})
	}
}

func TestProjectionPolicy(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"internal", "user", "binary", "wrong-class", "invalid-json", "duplicate", "utf8", "mismatch", "charset", "empty", "unknown", "mislabeled", "private", "partial", "unknown-control", "denied", "late-cancel", "unknown-effect", "rejected"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			count := 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cause := errors.New("private marker")
			b, e := setup(
				t,
				dispatch.Config{
					Projection: dispatch.Projection{AllowBusinessError: true},
					Activity: func(_ context.Context, _ dispatch.Action) (toolsy.ToolOutcome, error) {
						count++
						o := success([]byte(`{"n":1}`), "application/json")
						switch name {
						case "internal":
							o.Envelope.Audience = toolsy.AudienceInternal
						case "user":
							o.Envelope.Audience = toolsy.AudienceUser
						case "binary":
							o.Envelope.DeliveryClass = toolsy.DeliveryClassBinary
						case "wrong-class":
							o.Envelope.DeliveryClass = toolsy.DeliveryClassText
						case "invalid-json":
							o = success([]byte("{"), "application/json")
						case "duplicate":
							o = success([]byte(`{"a":1,"a":2}`), "application/json")
						case "utf8":
							o = success([]byte{255}, "text/plain")
						case "mismatch":
							o.Envelope.Raw = []byte("private")
						case "charset":
							o = success([]byte("x"), "text/plain; charset=iso-8859-1")
						case "empty":
							o = success(nil, "text/plain")
							o.EmptyResult = true
							o.Status = toolsy.OutcomeEmptySuccess
						case "unknown":
							o.Status = ""
						case "mislabeled":
							o.ExecutionError = toolsy.NewValidationError("private")
						case "private":
							o = success([]byte("private"), "text/html")
						case "partial":
							return o, cause
						case "unknown-control":
							o.Controls = []toolsy.ControlSignal{nil}
						case "denied":
							o.Status = toolsy.OutcomeBusinessError
							o.ExecutionError = &toolsy.ToolError{Code: toolsy.CodePolicyDenied}
						case "late-cancel":
							cancel()
						case "unknown-effect":
							return o, &toolsy.OperationOutcomeError{Cause: cause, DispatchInvoked: true}
						case "rejected":
							o.Status = toolsy.OutcomeInfrastructureError
						}
						return o, nil
					},
				},
				probe{name: "lookup", calls: &calls},
			)
			r, ids := pair()
			batch, err := b.Admit(ctx, e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(ctx)
			retry := batch.Run(t.Context())
			history, blocked := batch.Execution()
			// Assert
			require.Error(t, err)
			require.Error(t, retry)
			require.Error(t, blocked)
			require.Nil(t, history)
			require.Equal(t, 1, count)
			require.Empty(t, calls)
			if name == "partial" || name == "unknown-effect" {
				require.ErrorIs(t, err, cause)
			}
			if name == "late-cancel" {
				require.ErrorIs(t, err, context.Canceled)
			}
		})
	}
}

func TestActivityIsExclusive(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	var activity []dispatch.Identity
	var batch *dispatch.Batch
	var raw []byte
	b, e := setup(
		t,
		dispatch.Config{Activity: func(ctx context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
			activity = append(activity, a.Identity)
			require.ErrorIs(t, batch.Run(ctx), dispatch.ErrIncomplete)
			require.Equal(t, a.Identity.CallID, a.Call.Input.CallID)
			require.Equal(t, "lookup", a.Call.ToolName)
			require.Equal(t, `{"id":9007199254740993}`, string(a.Call.Input.ArgsJSON))
			raw = a.Call.Input.ArgsJSON
			return success(raw, "application/json"), nil
		}},
		probe{name: "lookup", calls: &calls},
	)
	r, ids := pair()
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	require.NoError(t, err)
	raw[0] = '!'
	batch.Outcomes()[1].Result[0] = '!'
	h, err := batch.Execution()
	// Assert
	require.NoError(t, err)
	require.Empty(t, calls)
	require.Equal(t, ids, activity)
	require.Equal(t, `{"id":9007199254740993}`, string(batch.Outcomes()[1].Result))
	require.Equal(
		t,
		`{"id":9007199254740993}`,
		h.Messages[3].Content[0].(prompty.ToolResultPart).Content[0].(prompty.TextPart).Text,
	)
}

func TestEmptyResultPolicy(t *testing.T) {
	t.Parallel()
	// Arrange
	o := success(nil, "text/plain")
	o.EmptyResult = true
	o.Status = toolsy.OutcomeEmptySuccess
	// Act
	part, err := (dispatch.Projection{AllowEmpty: true}).Project(
		"gemini",
		prompty.ToolCallPart{ID: "one", Name: "lookup"},
		o,
	)
	// Assert
	require.NoError(t, err)
	require.Equal(t, "No result.", part.Content[0].(prompty.TextPart).Text)
}

func TestFinalBinding(t *testing.T) {
	t.Parallel()
	type args struct {
		ID int64 `json:"id"`
	}
	for _, mode := range []string{"empty", "noop", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var bound, ran int
			tool, err := toolsy.NewTypedTool(
				toolsy.TypedToolSpec[toolsy.NoSubject, toolsy.NoScope, args, string, string]{
					Name:        "lookup",
					Description: "Fixture",
					ArgsBinder: func(_ context.Context, in toolsy.ArgsBindRequest) (toolsy.ValidatedArgs[args], error) {
						bound++
						require.Equal(t, "first", in.Input.CallID)
						require.Equal(t, `{"id":9007199254740993}`, string(in.Input.ArgsJSON))
						return toolsy.ValidatedArgs[args]{Value: args{ID: 7}, Raw: []byte(`{"id":7}`)}, nil
					},
					ArgValidator: func(a args) error {
						if mode == "invalid" && a.ID == 7 {
							return errors.New("transformed value rejected")
						}
						return nil
					},
					Handler: func(_ context.Context, _ toolsy.TypedCallContext[toolsy.NoSubject, toolsy.NoScope], _ *toolsy.RunEnv, a toolsy.ValidatedArgs[args]) (toolsy.ToolResult[string, string], error) {
						ran++
						require.Equal(t, int64(7), a.Value.ID)
						if mode == "noop" {
							return toolsy.NewNoopToolResult[string, string](), nil
						}
						return toolsy.NewEmptyToolResult[string, string](), nil
					},
				},
			)
			require.NoError(t, err)
			b, e := setup(t, dispatch.Config{Projection: dispatch.Projection{AllowEmpty: true}}, tool)
			r, ids := pair()
			r.Content = r.Content[:1]
			// Act
			batch, err := b.Admit(t.Context(), e, r, nil, ids[:1])
			require.NoError(t, err)
			require.Zero(t, bound)
			err = batch.Run(t.Context())
			// Assert
			require.Equal(t, 1, bound)
			if mode == "invalid" {
				require.Error(t, err)
				require.Zero(t, ran)
				return
			}
			require.NoError(t, err, "%+v", batch.Outcomes())
			require.Equal(t, 1, ran)
			h, err := batch.Execution()
			require.NoError(t, err)
			require.Equal(
				t,
				"No result.",
				h.Messages[2].Content[0].(prompty.ToolResultPart).Content[0].(prompty.TextPart).Text,
			)
		})
	}
}

func TestStrictDelivery(t *testing.T) {
	t.Parallel()
	for _, mt := range []string{"text/plaİn", "applİcation/json", "text/plain; charset*=utf-8''%zz", "text/plain; charset*=wtf", "text/plain; charset*3=abcd", "text/plain; unknown*=iso-8859-1''x", "text/plain; charset=utf-8; charset=utf-8", "text/plain;", "text/plain\r\n", "application/json; charset*=missing"} {
		// Arrange
		o := success([]byte("1"), mt)
		o.Envelope.DeliveryClass = toolsy.DeliveryClassText
		if mt == "applİcation/json" || mt == "application/json; charset*=missing" {
			o.Envelope.DeliveryClass = toolsy.DeliveryClassStructured
		}
		// Act
		part, err := (dispatch.Projection{}).Project("gemini", prompty.ToolCallPart{ID: "native", Name: "lookup"}, o)
		// Assert
		require.ErrorIs(t, err, dispatch.ErrProjection, mt)
		require.Empty(t, part.Content)
	}
}

func TestBusinessOutcomeContradiction(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"invalid", "code", "denial", "interrupted", "unknown", "control", "mime", "retryable", "envelope", "typed", "pending", "envelope-control", "unmarked"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			mapped := dispatch.MapBusinessErrors(
				probe{
					name:   "lookup",
					calls:  &calls,
					before: func(context.Context, func(toolsy.Chunk) error) error { return dispatch.NewBusinessError("fixture") },
				},
			)
			failure, ok := toolsy.AsToolError(mapped.Execute(t.Context(), nil, toolsy.ToolInput{CallID: "native"}, nil))
			require.True(t, ok)
			dispatch.ObserveExecution(
				t.Context(),
				toolsy.ToolCall{ToolName: "lookup", Input: toolsy.ToolInput{CallID: "native"}},
				toolsy.ExecutionSummary{ToolName: "lookup", CallID: "native", Error: failure},
				0,
			)
			o := toolsy.ToolOutcome{
				ToolName:       "lookup",
				Status:         toolsy.OutcomeBusinessError,
				ExecutionError: failure,
				Envelope:       *toolsy.NewErrorEnvelope(failure, nil, toolsy.MimeTypeToolErrorJSON, "", "", nil),
			}
			switch name {
			case "invalid":
				o.Envelope.Raw = []byte("{")
			case "code":
				o.Envelope.Raw = []byte(`{"code":"internal"}`)
			case "denial":
				failure.Err = &toolsy.ToolError{Code: toolsy.CodePolicyDenied}
			case "interrupted":
				failure.Err = context.Canceled
			case "unknown":
				failure.Err = &toolsy.OperationOutcomeError{DispatchInvoked: true}
			case "control":
				failure.Err = toolsy.ErrPause
			case "mime":
				o.ResultMimeType = "application/octet-stream"
			case "retryable":
				failure.Retryable = true
			case "envelope":
				o.Envelope.Error = toolsy.NewValidationError("other")
			case "pending":
				failure.Err = &toolsy.PendingApprovalError{}
			case "envelope-control":
				o.Envelope.Error = toolsy.NewValidationError("fixture")
				o.Envelope.Error.Err = toolsy.ErrPause
			case "unmarked":
				failure.Err = toolsy.ErrValidation
			case "typed":
				o.TypedResult = "partial"
			}
			// Act
			part, err := (dispatch.Projection{AllowBusinessError: true}).Project(
				"anthropic",
				prompty.ToolCallPart{ID: "native", Name: "lookup"},
				o,
			)
			// Assert
			require.ErrorIs(t, err, dispatch.ErrProjection)
			require.Empty(t, part.Content)
		})
	}
}

type joinedFailure struct{ toolsy.Tool }

func (m joinedFailure) Execute(
	ctx context.Context,
	env *toolsy.RunEnv,
	in toolsy.ToolInput,
	yield func(toolsy.Chunk) error,
) error {
	err := m.Tool.Execute(ctx, env, in, yield)
	return errors.Join(err, &toolsy.OperationOutcomeError{DispatchInvoked: true})
}

func TestBusinessErrorRequiresUnmixedObservation(t *testing.T) {
	t.Parallel()
	for _, joined := range []bool{false, true} {
		// Arrange
		var calls []toolsy.ToolInput
		builder := toolsy.NewRegistryBuilder().Use(dispatch.MapBusinessErrors)
		if joined {
			builder = toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
				Use(dispatch.MapBusinessErrors).
				Use(func(t toolsy.Tool) toolsy.Tool { return joinedFailure{t} })
		}
		registry, err := builder.Add(probe{name: "lookup", calls: &calls, before: func(context.Context, func(toolsy.Chunk) error) error { return dispatch.NewBusinessError("private") }}).
			Build()
		require.NoError(t, err)
		view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}})
		require.NoError(t, err)
		var observed error
		b, err := dispatch.New(
			t.Context(),
			view,
			dispatch.Config{
				Destination: destination("gemini"),
				Projection:  dispatch.Projection{AllowBusinessError: true},
				Access: func(context.Context) (dispatch.Grant, error) {
					return dispatch.Grant{ViewID: view.Snapshot().ID, Names: []string{"lookup"}}, nil
				},
				Record: func(_ context.Context, _ dispatch.Identity, _ toolsy.ToolOutcome, runErr error) error {
					observed = runErr
					return nil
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
		require.Len(t, calls, 1)
		if joined {
			var unknown *toolsy.OperationOutcomeError
			require.ErrorAs(t, err, &unknown)
			require.ErrorAs(t, observed, &unknown)
		} else {
			require.ErrorIs(t, err, dispatch.ErrProjection)
		}
		_, err = batch.Execution()
		require.Error(t, err)
	}
}

func TestProgressErrorStopsSuccess(t *testing.T) {
	t.Parallel()
	for _, port := range []string{"session", "activity"} {
		t.Run(port, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			failure := toolsy.NewErrorChunkFromErr(toolsy.NewValidationError("private"))
			failure.Event = toolsy.EventProgress
			out := success([]byte("1"), "application/json")
			out.Progress = []toolsy.Chunk{failure}
			cfg := dispatch.Config{Projection: dispatch.Projection{AllowBusinessError: true}}
			if port == "activity" {
				cfg.Activity = func(_ context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
					calls = append(calls, a.Call.Input)
					return out, nil
				}
			}
			b, e := setup(
				t,
				cfg,
				probe{
					name:   "lookup",
					calls:  &calls,
					before: func(_ context.Context, y func(toolsy.Chunk) error) error { return y(failure) },
				},
			)
			r, ids := pair()
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			projected, projectionErr := cfg.Projection.Project("gemini", r.Content[0].(prompty.ToolCallPart), out)
			// Assert
			var cause *toolsy.ToolError
			require.ErrorAs(t, err, &cause)
			require.Equal(t, toolsy.CodeValidationFailed, cause.Code)
			require.ErrorAs(t, projectionErr, &cause)
			require.Empty(t, projected.Content)
			require.Len(t, calls, 1)
			_, err = batch.Execution()
			require.Error(t, err)
		})
	}
}

func businessFixture(t *testing.T, mode string, count *int, lost error) toolsy.Tool {
	t.Helper()
	type args struct {
		ID int64 `json:"id"`
	}
	handler := func(context.Context, *toolsy.RunEnv, args) (args, error) {
		*count++
		rejection := dispatch.NewBusinessError("private")
		switch mode {
		case "mixed":
			return args{}, errors.Join(rejection, lost)
		case "validation":
			wrapped := toolsy.NewValidationError("fixture")
			wrapped.Err = rejection
			return args{}, errors.Join(wrapped, lost)
		case "internal":
			return args{}, errors.Join(toolsy.NewInternalError(rejection), lost)
		}
		return args{}, rejection
	}
	if mode != "without-wrapper" {
		handler = dispatch.BusinessHandler("lookup", handler)
	}
	tool, err := toolsy.NewTool("lookup", "fixture", handler)
	require.NoError(t, err)
	if mode == "typed" || mode == "typed-single" || mode == "typed-partial" {
		tool, err = toolsy.NewTypedTool(
			toolsy.TypedToolSpec[toolsy.NoSubject, toolsy.NoScope, args, string, string]{
				Name:        "lookup",
				Description: "fixture",
				Handler: dispatch.TypedBusinessHandler(
					"lookup",
					func(context.Context, toolsy.TypedCallContext[toolsy.NoSubject, toolsy.NoScope], *toolsy.RunEnv, toolsy.ValidatedArgs[args]) (toolsy.ToolResult[string, string], error) {
						*count++
						if mode == "typed-single" {
							return toolsy.ToolResult[string, string]{}, dispatch.NewBusinessError("private")
						}
						if mode == "typed-partial" {
							return toolsy.ToolResult[string, string]{
								Effects: []string{"receipt"},
							}, dispatch.NewBusinessError(
								"private",
							)
						}
						return toolsy.ToolResult[string, string]{
							Value: "partial",
						}, errors.Join(
							dispatch.NewBusinessError("private"),
							toolsy.NewInternalError(lost),
						)
					},
				),
			},
		)
		require.NoError(t, err)
	}
	return tool
}

func TestTypedBusinessIsolation(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"single", "mixed", "typed", "typed-single", "typed-partial", "internal", "validation", "without-wrapper"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			count := 0
			lost := errors.New("storage unavailable")
			tool := businessFixture(t, mode, &count, lost)
			b, e := setup(t, dispatch.Config{Projection: dispatch.Projection{AllowBusinessError: true}}, tool)
			r, ids := pair()
			batch, err := b.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			h, complete := batch.Execution()
			// Assert
			if mode == "single" || mode == "typed-single" {
				require.NoError(t, err)
				require.NoError(t, complete)
				require.Equal(t, 2, count)
				require.True(t, h.Messages[2].Content[0].(prompty.ToolResultPart).IsError)
				return
			}
			if mode == "mixed" || mode == "typed" || mode == "internal" || mode == "validation" {
				require.ErrorIs(t, err, lost)
			} else {
				require.Error(t, err)
			}
			require.Error(t, complete)
			require.Nil(t, h)
			require.Equal(t, 1, count)
		})
	}
}
