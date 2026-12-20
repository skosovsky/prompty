package prompty

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

type stepValue struct {
	Value int   `json:"value"`
	Items []int `json:"items,omitempty"`
}

var errDomainDetail = errors.New("private fixture diagnostic")

func (v stepValue) Validate() error {
	if v.Value < 0 {
		return errDomainDetail
	}
	return nil
}

func stepResponse(text string) *Response {
	r := NewResponse([]ContentPart{TextPart{Text: text}})
	r.Model = "fixture"
	r.Usage.Known = []UsageCounter{UsageTotal}
	return r
}

func TestStructuredStepOwnership(t *testing.T) {
	t.Parallel()
	// Arrange
	exec := SimplePrompt("fixture")
	before := exec.Clone()
	var seen []*PromptExecution
	answer := stepResponse(`{"value":1,"items":[1,2]}`)
	answer.ProviderState = []PartState{
		{
			PartIndex: 0,
			Envelope: ProviderEnvelope{
				Scope:    ProfileIdentity{Provider: "gemini", Endpoint: "https://fixture.invalid", Model: "fixture"},
				Format:   ProviderStateFormat,
				Codec:    "fixture.signature",
				Payload:  []byte("preserved"),
				Required: true,
			},
		},
	}
	answer.Diagnostics.Profile = answer.ProviderState[0].Envelope.Scope
	answer.Diagnostics.Checks = []RequirementCheck{{Requirement: "tools", Status: CapabilitySupported}}
	inv := &scriptedInvoker{generate: func(_ context.Context, e *PromptExecution) (*Response, error) {
		seen = append(seen, e.Clone())
		e.Messages = nil
		e.ResponseFormat.Schema[0] = '!'
		return answer, nil
	}}
	steps := NewStructuredSteps[stepValue](inv, exec)
	require.Error(t, steps.Feedback("too early"))
	// Act
	value, r, err := steps.Step(t.Context())
	require.NoError(t, err)
	original, err := r.AssistantMessage()
	require.NoError(t, err)
	value.Items[0] = 8
	r.ProviderState[0].Envelope.Payload[0] = '!'
	r.Content[0] = TextPart{Text: "changed"}
	r.Usage.Known[0] = UsagePrompt
	r.Diagnostics.Checks[0].Requirement = "other"
	require.Error(t, steps.Feedback("  "))
	_, _, err = steps.Step(t.Context())
	require.Error(t, err)
	require.NoError(t, steps.Feedback("allowed"))
	require.Error(t, steps.Feedback("repeat"))
	require.Len(t, seen, 1)
	require.Equal(t, "tools", answer.Diagnostics.Checks[0].Requirement)
	require.Equal(t, []UsageCounter{UsageTotal}, answer.Usage.Known)
	answer.ProviderState[0].Envelope.Payload[0] = '?'
	_, _, err = steps.Step(t.Context())
	// Assert
	require.NoError(t, err)
	require.Len(t, seen, 2)
	require.Equal(t, original, seen[1].Messages[1])
	require.Equal(t, NewUserMessage("allowed"), seen[1].Messages[2])
	require.Equal(t, seen[0].ResponseFormat, seen[1].ResponseFormat)
	require.Equal(t, before, exec)
}

func TestStructuredPrivateGuidance(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"domain", "tool", "shape"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var seen []*PromptExecution
			inv := &scriptedInvoker{generate: func(_ context.Context, e *PromptExecution) (*Response, error) {
				seen = append(seen, e.Clone())
				if len(seen) > 1 {
					return stepResponse(`{"value":1}`), nil
				}
				switch kind {
				case "tool":
					r := NewResponse([]ContentPart{ToolCallPart{ID: "a", Name: "read", Args: "{}"}})
					r.Outcome = OutcomeToolCalls
					m, err := r.AssistantMessage()
					require.NoError(t, err)
					return nil, &ToolCallError{
						Response:            r,
						RawAssistantMessage: &m,
						ToolResults: []ContentPart{
							newToolErrorPart("a", "read", errDomainDetail.Error()),
						},
						Err: errDomainDetail,
					}
				case "shape":
					m := NewAssistantMessage("fixture")
					return nil, &ValidationError{
						RawAssistantMessage: &m,
						FeedbackPrompt:      errDomainDetail.Error(),
						Err:                 errDomainDetail,
					}
				default:
					return stepResponse(`{"value":-1}`), nil
				}
			}}
			steps := NewStructuredSteps[stepValue](inv, SimplePrompt("fixture"))
			// Act
			v, r, err := steps.Step(t.Context())
			require.Nil(t, v)
			require.ErrorIs(t, err, errDomainDetail)
			if kind != "shape" {
				require.NotNil(t, r)
			}
			if failure, ok := errors.AsType[*ValidationError](err); ok {
				failure.RawAssistantMessage.Content = nil
				failure.FeedbackPrompt = "other"
			}
			if failure, ok := errors.AsType[*ToolCallError](err); ok {
				failure.RawAssistantMessage.Content = nil
				failure.ToolResults = nil
			}
			require.Error(t, steps.Feedback("repeat"))
			out, _, err := steps.Step(t.Context())
			// Assert
			require.NoError(t, err)
			require.Equal(t, 1, out.Value)
			require.Len(t, seen, 2)
			require.Len(t, seen[1].Messages, 3)
			wire, err := MarshalExecution(seen[1], WirePolicy{State: StatePreserve})
			require.NoError(t, err)
			raw, err := json.Marshal(wire)
			require.NoError(t, err)
			require.NotContains(t, string(raw), errDomainDetail.Error())
			require.NotEmpty(t, seen[1].Messages[1].Content)
		})
	}
}

func TestStructuredStepEvidence(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"nil", "metadata", "invalid-and-transport", "refusal", "incomplete", "paused", "calls", "schema", "syntax", "constraint", "decode", "validate", "transport", "limited", "known", "omitted"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkStepEvidence(t, name)
		})
	}
}

func checkStepEvidence(t *testing.T, name string) {
	t.Helper()
	// Arrange
	source := SimplePrompt("fixture")
	r := stepResponse(`{"value":1}`)
	limited := errors.New("rate limited")
	var callErr, want error
	success := false
	calls, expected := 0, 1
	publish := true
	switch name {
	case "nil":
		r = nil
		publish = false
	case "metadata", "invalid-and-transport":
		r.Usage.TotalTokens = -1
		want = ErrUsage
		publish = false
		if name == "invalid-and-transport" {
			callErr = limited
		}
	case "refusal":
		r.Outcome = OutcomeRefusal
	case "incomplete":
		r.Outcome = OutcomeIncomplete
	case "paused":
		r.Outcome = OutcomePaused
	case "calls":
		r.Outcome = OutcomeToolCalls
		r.Content = []ContentPart{ToolCallPart{Name: "read", ID: "a", Args: "{}"}}
	case "schema":
		source.ResponseFormat = &SchemaDefinition{Schema: JSONDocument("{")}
		expected = 0
		publish = false
	case "syntax":
		r = stepResponse("{")
		want = ErrSchemaJSONDecode
	case "constraint":
		r = stepResponse(`{"value":"wrong"}`)
		want = ErrSchemaMismatch
	case "decode":
		source.ResponseFormat = &SchemaDefinition{Schema: JSONDocument(`{"type":"object"}`)}
		r = stepResponse(`{"value":"wrong"}`)
	case "validate":
		r = stepResponse(`{"value":-1}`)
		want = errDomainDetail
	case "transport":
		callErr = limited
	case "limited":
		callErr = limited
		r = nil
		publish = false
	case "known":
		success = true
	case "omitted":
		success = true
		r.Usage.Known = nil
	}
	inv := &scriptedInvoker{
		generate: func(context.Context, *PromptExecution) (*Response, error) { calls++; return r, callErr },
	}
	steps := NewStructuredSteps[stepValue](inv, source)
	// Act
	out, response, err := steps.Step(t.Context())
	// Assert
	if success {
		require.NoError(t, err)
		require.Equal(t, 1, out.Value)
	} else {
		require.Error(t, err)
		require.Nil(t, out)
		require.Error(t, steps.Feedback("rejected"))
	}
	if publish {
		require.Equal(t, r, response)
		require.NotSame(t, r, response)
	} else {
		require.Nil(t, response)
	}
	if want != nil {
		require.ErrorIs(t, err, want)
	}
	if name == "decode" {
		var v *ValidationError
		require.ErrorAs(t, err, &v)
	}
	if r != nil && r.Outcome != OutcomeCompleted {
		var o *OutcomeError
		require.ErrorAs(t, err, &o)
		require.Equal(t, r.Outcome, o.Outcome)
	}
	if callErr != nil {
		require.ErrorIs(t, err, limited)
		_, _, again := steps.Step(t.Context())
		require.ErrorIs(t, again, ErrStructuredStep)
	}
	require.Equal(t, expected, calls)
}

func TestStructuredStepStop(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"before", "during", "after", "unavailable", "prior", "rate-with-validation"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkStepStop(t, mode)
		})
	}
}

func checkStepStop(t *testing.T, mode string) {
	t.Helper()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	source := SimplePrompt("fixture")
	source.Messages[0].ContinuationUnavailable = mode == "prior"
	calls := 0
	if mode == "before" {
		cancel()
	}
	steps := NewStructuredSteps[stepValue](
		&scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
			calls++
			r := stepResponse(`{"value":1}`)
			r.ContinuationUnavailable = mode == "unavailable"
			if mode == "during" {
				cancel()
			}
			if mode == "rate-with-validation" {
				m := NewAssistantMessage("fixture")
				return r, errors.Join(
					errors.New("rate limit"),
					&ValidationError{RawAssistantMessage: &m, Err: errDomainDetail},
				)
			}
			return r, nil
		}},
		source,
	)
	// Act
	v, _, err := steps.Step(ctx)
	if mode == "after" {
		cancel()
	}
	feedbackErr := steps.Feedback("allowed")
	_, _, retryErr := steps.Step(t.Context())
	// Assert
	if mode == "after" || mode == "unavailable" {
		require.NoError(t, err)
		require.NotNil(t, v)
	} else {
		require.Error(t, err)
		require.Nil(t, v)
	}
	require.Error(t, feedbackErr)
	require.Error(t, retryErr)
	if mode == "before" || mode == "prior" {
		require.Zero(t, calls)
	} else {
		require.Equal(t, 1, calls)
	}
}

func TestStructuredArgumentCheck(t *testing.T) {
	t.Parallel()
	// Arrange
	exec := SimplePrompt("fixture")
	exec.Tools = []ToolDefinition{{Name: "lookup"}}
	seen := make([]*PromptExecution, 0, 2)
	steps := NewStructuredSteps[stepValue](
		&scriptedInvoker{generate: func(ctx context.Context, e *PromptExecution) (*Response, error) {
			seen = append(seen, e)
			if len(seen) > 1 {
				return stepResponse(`{"value":1}`), nil
			}
			r := NewResponse([]ContentPart{
				ToolCallPart{ID: "good", Name: "lookup", Args: `{}`},
				ToolCallPart{ID: "id", Name: "lookup", Args: `{"id":1}`},
			})
			_, err := AdmitToolCalls(ctx, e, r, admissionCheck(func(_, args string) error {
				if args == "{}" {
					return nil
				}
				return errDomainDetail
			}))
			return nil, err
		}},
		exec,
	)
	// Act
	_, r, first := steps.Step(t.Context())
	_, _, second := steps.Step(t.Context())
	// Assert
	require.ErrorIs(t, first, errDomainDetail)
	require.NotNil(t, r)
	require.NoError(t, second)
	require.Len(t, seen, 2)
	raw, err := json.Marshal(seen[1].Messages)
	require.NoError(t, err)
	require.NotContains(t, string(raw), errDomainDetail.Error())
	var failure *ToolCallError
	require.ErrorAs(t, first, &failure)
	require.Len(t, failure.ToolResults, 2)
	require.Equal(t, failure.ToolResults, seen[1].Messages[2].Content)
}

func TestStructuredInterruptedValidation(t *testing.T) {
	t.Parallel()
	// Arrange
	calls := 0
	inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
		calls++
		msg := NewAssistantMessage("fixture")
		return nil, &ValidationError{RawAssistantMessage: &msg, Err: context.Canceled}
	}}
	steps := NewStructuredSteps[stepValue](inv, SimplePrompt("fixture"))
	// Act
	_, _, err := steps.Step(t.Context())
	_, _, blocked := steps.Step(t.Context())
	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, blocked, ErrStructuredStep)
	require.Equal(t, 1, calls)
}

func TestStructuredSerialOwner(t *testing.T) {
	t.Parallel()
	// Arrange
	started := make(chan struct{})
	finish := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-finish:
		default:
			close(finish)
		}
	})
	steps := NewStructuredSteps[stepValue](
		&scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
			close(started)
			<-finish
			return stepResponse(`{"value":1}`), nil
		}},
		SimplePrompt("fixture"),
	)
	other := *steps
	finished := make(chan error, 1)
	// Act
	go func() { _, _, err := steps.Step(t.Context()); finished <- err }()
	<-started
	_, _, busy := other.Step(t.Context())
	early := other.Feedback("early")
	close(finish)
	// Assert
	require.NoError(t, <-finished)
	require.ErrorIs(t, busy, ErrStructuredStep)
	require.ErrorIs(t, early, ErrStructuredStep)
	require.NoError(t, other.Feedback("allowed"))
	require.ErrorIs(t, steps.Feedback("duplicate"), ErrStructuredStep)
}

func TestStructuredFeedbackCause(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	inv := &scriptedInvoker{
		generate: func(context.Context, *PromptExecution) (*Response, error) { return stepResponse(`{"value":1}`), nil },
	}
	steps := NewStructuredSteps[stepValue](inv, SimplePrompt("fixture"))
	_, _, err := steps.Step(ctx)
	require.NoError(t, err)
	// Act
	cancel(errDomainDetail)
	err = steps.Feedback("approved")
	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errDomainDetail)
	require.False(t, steps.Ready())
}

func TestStructuredRejectsArgumentFragment(t *testing.T) {
	t.Parallel()
	// Arrange
	exec := SimplePrompt("fixture")
	exec.Tools = []ToolDefinition{{Name: "lookup"}}
	inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
		r := NewResponse([]ContentPart{&ToolCallPart{ID: "id", Name: "lookup", ArgsChunk: "{}"}})
		r.Outcome = OutcomeToolCalls
		return nil, &ToolCallError{
			Response:    r,
			Err:         errDomainDetail,
			ToolResults: []ContentPart{newToolErrorPart("id", "lookup", "bad")},
		}
	}}
	steps := NewStructuredSteps[stepValue](inv, exec)
	// Act
	_, _, err := steps.Step(t.Context())
	// Assert
	require.ErrorIs(t, err, ErrIncompleteToolCallArgs)
	require.False(t, steps.Ready())
}

type stepCompiler struct{ cancel context.CancelCauseFunc }

func (c stepCompiler) CompileSchema(JSONDocument, string) (ValueValidator, error) {
	c.cancel(errDomainDetail)
	return nil, ErrSchemaUnsupported
}

func TestStructuredCompileCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	source := SimplePrompt("fixture")
	source.Validator = stepCompiler{cancel: cancel}
	steps := NewStructuredSteps[stepValue](new(scriptedInvoker), source)
	// Act
	out, r, err := steps.Step(ctx)
	// Assert
	require.Nil(t, out)
	require.Nil(t, r)
	require.False(t, steps.Ready())
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, errDomainDetail)
	require.ErrorIs(t, err, ErrSchemaUnsupported)
}

func TestSafeArgumentHint(t *testing.T) {
	t.Parallel()
	// Arrange
	text := TextPart{Text: skippedSibling}
	invalid := TextPart{Text: "private"}
	for _, tc := range []struct {
		parts []ContentPart
		want  string
	}{
		{[]ContentPart{text}, skippedSibling},
		{[]ContentPart{&text}, skippedSibling},
		{[]ContentPart{&invalid}, invalidArguments},
		{[]ContentPart{(*TextPart)(nil)}, invalidArguments},
		{[]ContentPart{text, invalid}, invalidArguments},
		{nil, invalidArguments},
	} {
		// Act
		got := safeArgumentHint(tc.parts)
		// Assert
		require.Equal(t, tc.want, got)
	}
}

type mixedStepCheck struct{ failure error }

func (v mixedStepCheck) CompileSchema(JSONDocument, string) (ValueValidator, error) { return v, nil }
func (v mixedStepCheck) ValidateJSON(JSONDocument) error                            { return v.failure }

func TestMixedStepFailureStopsChain(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{ErrProviderState, ErrStateUnavailable, ErrStateExpired, ErrStateDestination, ErrCapture, ErrCaptureUnsupported, ErrCaptureReport, ErrStreamProtocol, &net.DNSError{Err: "network"}} {
		for _, marker := range []error{ErrSchemaMismatch, ErrSchemaJSONDecode} {
			// Arrange
			ex := SimplePrompt("fixture")
			ex.Validator = mixedStepCheck{errors.Join(marker, cause)}
			calls := 0
			inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
				calls++
				return stepResponse("{\"value\":1}"), nil
			}}
			chain := NewStructuredSteps[stepValue](inv, ex)
			// Act
			v, r, err := chain.Step(t.Context())
			_, _, again := chain.Step(t.Context())
			// Assert
			require.Nil(t, v)
			require.NotNil(t, r)
			require.ErrorIs(t, err, marker)
			require.ErrorIs(t, err, cause)
			require.False(t, chain.Ready())
			require.ErrorIs(t, again, ErrStructuredStep)
			require.Equal(t, 1, calls)
		}
	}
}

type stepInspectionError struct{ label string }

func (e *stepInspectionError) Error() string { return e.label }
func (*stepInspectionError) Is(error) bool   { panic("cannot inspect") }
func (*stepInspectionError) As(any) bool     { panic("cannot inspect") }

func TestStepPreservesIndependentFailures(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stop := &stepInspectionError{label: "stop"}
	provider := &stepInspectionError{label: "provider"}
	inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
		cancel(stop)
		r := stepResponse("{}")
		r.Usage.TotalTokens = -1
		return r, provider
	}}
	steps := NewStructuredSteps[stepValue](inv, SimplePrompt("fixture"))
	// Act
	out, r, err := steps.Step(ctx)
	// Assert
	require.Nil(t, out)
	require.Nil(t, r)
	require.False(t, steps.Ready())
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, stop)
	require.ErrorIs(t, err, provider)
	require.ErrorIs(t, err, ErrUsage)
}

func TestArgumentInspectionFailureStopsCorrection(t *testing.T) {
	t.Parallel()
	// Arrange
	ex := SimplePrompt("fixture")
	ex.Tools = []ToolDefinition{{Name: "lookup"}}
	bad := &stepInspectionError{label: "first"}
	last := errors.New("second")
	inv := &scriptedInvoker{generate: func(ctx context.Context, work *PromptExecution) (*Response, error) {
		r := NewResponse(
			[]ContentPart{
				ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
				ToolCallPart{ID: "b", Name: "lookup", Args: "{\"x\":1}"},
			},
		)
		_, err := AdmitToolCalls(ctx, work, r, admissionCheck(func(_, args string) error {
			if args == "{}" {
				return bad
			}
			return last
		}))
		calls, ok := err.(*ToolCallError) //nolint:errorlint // Require the direct admission type.
		require.True(t, ok)
		calls.Err = fmt.Errorf("argument check: %w", calls.Err)
		return nil, calls
	}}
	steps := NewStructuredSteps[stepValue](inv, ex)
	// Act
	out, _, err := steps.Step(t.Context())
	// Assert
	require.Nil(t, out)
	require.ErrorIs(t, err, bad)
	require.ErrorIs(t, err, last)
	require.False(t, steps.Ready())
}

func TestStopsStructuredCorrection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cause error
		stop  bool
	}{
		{nil, false}, {errors.New("application rejection"), false},
		{context.Canceled, true}, {context.DeadlineExceeded, true},
		{ErrStateUnavailable, true}, {ErrCapture, true}, {ErrStreamProtocol, true},
		{&net.DNSError{Err: "lookup"}, true}, {&stepInspectionError{label: "broken"}, true},
	} {
		// Arrange
		err := errors.Join(errors.New("application"), tc.cause)
		// Act
		stop := StopsStructuredCorrection(err)
		// Assert
		require.Equal(t, tc.stop, stop)
	}
}

type markdownExample struct {
	Body string `json:"body"`
}

func (*markdownExample) UnmarshalJSON([]byte) error { return context.Canceled }

func TestMarkdownFieldCannotHideDecoderCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
		return stepResponse("{\"body\":\"```json\"}"), nil
	}}
	ex := SimplePrompt("fixture")
	ex.ResponseFormat = &SchemaDefinition{
		Schema: JSONDocument(`{"type":"object","properties":{"body":{"type":"string"}}}`),
	}
	steps := NewStructuredSteps[markdownExample](inv, ex)
	// Act
	value, response, err := steps.Step(t.Context())
	// Assert
	require.Nil(t, value)
	require.NotNil(t, response)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, steps.Ready())
}

func TestPriorStateRejectedWithoutDestination(t *testing.T) {
	t.Parallel()
	for _, prior := range []ChatMessage{
		{Role: RoleAssistant, Content: []ContentPart{TextPart{Text: "prior"}}, ProviderState: []PartState{{PartIndex: 0}}},
		{Role: RoleAssistant, Content: []ContentPart{TextPart{Text: "prior"}}, MessageAnnotations: []MessageAnnotation{{Kind: "sig", Required: true, Value: JSONDocument("{}")}}},
		{Role: RoleAssistant, Content: []ContentPart{TextPart{Text: "prior"}}, Annotations: []PartAnnotation{{PartIndex: 1, Kind: "note", Value: JSONDocument("{}")}}},
	} {
		// Arrange
		calls := 0
		inv := &scriptedInvoker{generate: func(context.Context, *PromptExecution) (*Response, error) {
			calls++
			return stepResponse("{\"value\":1}"), nil
		}}
		ex := SimplePrompt("fixture").AddMessage(prior).AddMessage(NewUserMessage("again"))
		steps := NewStructuredSteps[stepValue](inv, ex)
		// Act
		out, response, err := steps.Step(t.Context())
		// Assert
		require.Nil(t, out)
		require.Nil(t, response)
		require.ErrorIs(t, err, ErrProviderState)
		require.False(t, steps.Ready())
		require.ErrorIs(t, steps.Feedback("approved"), ErrStructuredStep)
		require.Zero(t, calls)
	}
}
