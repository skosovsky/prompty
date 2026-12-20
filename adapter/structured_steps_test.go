package adapter

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type stepFixture struct {
	*checkedFixture

	bad      string
	messages int
}

func (f *stepFixture) Execute(_ context.Context, e *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	f.messages = len(e.Messages)
	text := f.bad
	if f.calls > 1 {
		text = `{"value":1}`
	}
	return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: text}}), nil
}

type stepInvoice struct {
	Value int `json:"value"`
}

func TestStructuredAdapterCorrection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text     string
		cause    error
		messages int
	}{
		{" \t\n", prompty.ErrSchemaJSONDecode, 1},
		{"", prompty.ErrEmptyTextResponse, 3},
		{`{"value":"wrong"}`, prompty.ErrSchemaMismatch, 3}, {`{"value":`, prompty.ErrSchemaJSONDecode, 1}} {
		// Arrange
		f := &stepFixture{checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()}, bad: tc.text}
		steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), prompty.SimplePrompt("fixture"))
		// Act
		_, r, first := steps.Step(t.Context())
		ready := steps.Ready()
		out, _, second := steps.Step(t.Context())
		// Assert
		require.ErrorIs(t, first, tc.cause)
		require.NotNil(t, r)
		require.True(t, ready)
		require.NoError(t, second)
		require.Equal(t, &stepInvoice{Value: 1}, out)
		require.Equal(t, 2, f.calls)
		require.Equal(t, tc.messages, f.messages)
	}
}

type stepWrapper func(context.Context, *prompty.PromptExecution) (*prompty.Response, error)

func (w stepWrapper) Execute(ctx context.Context, e *prompty.PromptExecution) (*prompty.Response, error) {
	return w(ctx, e)
}

func TestStructuredAdapterStopsOnChangedResult(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"joined", "substitution", "replay", "refusal", "edit"} {
		// Arrange
		f := &stepFixture{checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()}, bad: `{"value":"wrong"}`}
		if mode == "refusal" {
			f.bad = "{"
		}
		client := NewClient(f)
		transport := errors.New("transport failed")
		var saved *prompty.Response
		var cause error
		inv := stepWrapper(func(ctx context.Context, e *prompty.PromptExecution) (*prompty.Response, error) {
			if saved == nil {
				saved, cause = client.Execute(ctx, e)
			}
			switch mode {
			case "refusal":
				saved.Outcome = prompty.OutcomeRefusal
				return saved, cause
			case "edit":
				saved.Content[0] = prompty.TextPart{Text: `{"value":42}`}
				return saved, cause
			case "joined":
				return saved, errors.Join(cause, transport)
			case "substitution":
				return prompty.CloneResponse(saved), cause
			default:
				return saved, cause
			}
		})
		steps := prompty.NewStructuredSteps[stepInvoice](inv, prompty.SimplePrompt("fixture"))
		if mode == "replay" {
			_, _, err := steps.Step(t.Context())
			require.ErrorIs(t, err, prompty.ErrSchemaMismatch)
			require.True(t, steps.Ready())
		}
		// Act
		out, r, err := steps.Step(t.Context())
		// Assert
		require.Nil(t, out)
		require.NotNil(t, r)
		if mode == "refusal" {
			require.ErrorIs(t, err, prompty.ErrSchemaJSONDecode)
		} else {
			require.ErrorIs(t, err, prompty.ErrSchemaMismatch)
		}

		if mode == "joined" {
			require.ErrorIs(t, err, transport)
		}
		require.False(t, steps.Ready())
		require.Equal(t, 1, f.calls)
	}
}

type phaseFailureFixture struct {
	*checkedFixture

	failure        error
	beforeDispatch bool
}

func (f *phaseFailureFixture) Translate(e *prompty.PromptExecution) (*prompty.PromptExecution, error) {
	f.translations++
	if f.beforeDispatch {
		return nil, f.failure
	}
	return e, nil
}

func (f *phaseFailureFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "partial"}}), f.failure
}

func TestAdapterPhaseFailureDoesNotAuthorizeCorrection(t *testing.T) {
	t.Parallel()
	cause := errors.New("request failed")
	msg := prompty.NewAssistantMessage("unverified")
	for _, issue := range []error{
		&prompty.ValidationError{RawAssistantMessage: &msg, Err: cause},
		&prompty.ToolCallError{
			Response:    prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{ID: "call", Name: "lookup", Args: "{}"}}),
			ToolResults: []prompty.ContentPart{prompty.ToolResultPart{ToolCallID: "call", Name: "lookup", IsError: true}},
			Err:         cause,
		},
	} {
		for _, calls := range []int{0, 1} {
			// Arrange
			f := &phaseFailureFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				failure:        issue,
				beforeDispatch: calls == 0,
			}
			f.descriptor.Profiles[0].ForbiddenCombinations = nil
			steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), prompty.SimplePrompt("fixture"))

			// Act
			value, response, err := steps.Step(t.Context())
			_, _, second := steps.Step(t.Context())

			// Assert
			require.Nil(t, value)
			require.Nil(t, response)
			require.ErrorIs(t, err, cause)
			require.ErrorIs(t, err, issue)
			require.False(t, steps.Ready())
			require.ErrorIs(t, second, prompty.ErrStructuredStep)
			require.Equal(t, 1, f.translations)
			require.Equal(t, calls, f.calls)
		}
	}
}

type stepToolFixture struct {
	*checkedFixture

	response *prompty.Response
}

func (f *stepToolFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	return f.response, nil
}

func TestStepValidatesAllToolCallParts(t *testing.T) {
	t.Parallel()
	valid := prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{\"x\":1}"}
	invalid := prompty.ToolCallPart{ID: "b", Name: "lookup", Args: "{}"}
	for _, tc := range []struct {
		name  string
		parts []prompty.ContentPart
		want  error
	}{
		{"value", []prompty.ContentPart{valid}, prompty.ErrResponseOutcome},
		{"pointer", []prompty.ContentPart{&valid}, prompty.ErrResponseOutcome},
		{"invalid pointer", []prompty.ContentPart{&invalid}, prompty.ErrSchemaMismatch},
		{"mixed", []prompty.ContentPart{valid, &invalid}, prompty.ErrSchemaMismatch},
		{"nil", []prompty.ContentPart{valid, (*prompty.ToolCallPart)(nil)}, ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := &stepToolFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				response:       prompty.NewResponse(tc.parts),
			}
			f.descriptor.Profiles[0].ForbiddenCombinations = nil
			f.response.Outcome = prompty.OutcomeToolCalls
			ex := prompty.SimplePrompt("fixture")
			ex.Tools = []prompty.ToolDefinition{
				{Name: "lookup", Parameters: prompty.JSONDocument("{\"type\":\"object\",\"required\":[\"x\"]}")},
			}
			steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), ex)

			// Act
			out, _, err := steps.Step(t.Context())

			// Assert
			require.Nil(t, out)
			require.ErrorIs(t, err, tc.want)
			require.False(t, steps.Ready())
			require.Equal(t, 1, f.calls)
		})
	}
}

func TestStepRetainsOutcomeAndToolFailure(t *testing.T) {
	t.Parallel()
	for _, outcome := range []prompty.Outcome{prompty.OutcomeRefusal, prompty.OutcomeIncomplete, prompty.OutcomePaused, prompty.OutcomeToolCalls} {
		// Arrange
		f := &stepToolFixture{
			checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
			response: prompty.NewResponse([]prompty.ContentPart{
				prompty.TextPart{Text: "not a document"},
				prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{\"x\":1}"},
				&prompty.ToolCallPart{ID: "b", Name: "lookup", Args: "{}"},
			}),
		}
		f.descriptor.Profiles[0].ForbiddenCombinations = nil
		f.response.Outcome = outcome
		f.response.FinishReason = "fixture"
		ex := prompty.SimplePrompt("fixture")
		ex.Tools = []prompty.ToolDefinition{
			{Name: "lookup", Parameters: prompty.JSONDocument("{\"type\":\"object\",\"required\":[\"x\"]}")},
		}
		steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), ex)

		// Act
		out, resp, err := steps.Step(t.Context())

		// Assert
		require.Nil(t, out)
		require.NotNil(t, resp)
		require.Equal(t, outcome, resp.Outcome)
		var failure *prompty.OutcomeError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, outcome, failure.Outcome)
		require.Equal(t, "fixture", failure.FinishReason)
		require.ErrorIs(t, err, prompty.ErrSchemaMismatch)
		require.NotErrorIs(t, err, prompty.ErrSchemaJSONDecode)
		require.False(t, steps.Ready())
		require.Equal(t, 1, f.calls)
	}
}

type recordingArgumentValidator struct {
	checked  []string
	failures []error
}

func (v *recordingArgumentValidator) CompileSchema(prompty.JSONDocument, string) (prompty.ValueValidator, error) {
	return v, nil
}

func (v *recordingArgumentValidator) ValidateJSON(doc prompty.JSONDocument) error {
	v.checked = append(v.checked, string(doc))
	return v.failures[len(v.checked)-1]
}

func TestStepCollectsAllArgumentFailures(t *testing.T) {
	t.Parallel()
	// Arrange
	first, second := errors.New("first"), errors.New("second")
	v := &recordingArgumentValidator{failures: []error{first, second}}
	f := &stepToolFixture{
		checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
		response: prompty.NewResponse([]prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
			(*prompty.ToolCallPart)(nil),
			&prompty.ToolCallPart{ID: "b", Name: "lookup", Args: "{\"y\":2}"},
		}),
	}
	f.descriptor.Profiles[0].ForbiddenCombinations = nil
	f.response.Outcome = prompty.OutcomeToolCalls
	ex := prompty.SimplePrompt("fixture")
	ex.Validator = v
	ex.Tools = []prompty.ToolDefinition{{Name: "lookup", Parameters: prompty.JSONDocument("{\"type\":\"object\"}")}}
	steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), ex)

	// Act
	out, _, err := steps.Step(t.Context())

	// Assert
	require.Nil(t, out)
	require.ErrorIs(t, err, first)
	require.ErrorIs(t, err, ErrInvalidResponse)
	require.ErrorIs(t, err, second)
	require.Equal(t, []string{"{}", "{\"y\":2}"}, v.checked)
	require.False(t, steps.Ready())
	require.Equal(t, 1, f.calls)
}

type stepCaptureFailure struct{ captureBindingFixture }

func (f stepCaptureFailure) WriteCapture(
	ctx context.Context,
	record prompty.CaptureRecord,
) (prompty.CaptureAck, error) {
	if record.Stage == prompty.CaptureTerminal {
		return prompty.CaptureAck{}, errors.New("storage unavailable")
	}
	return f.captureBindingFixture.WriteCapture(ctx, record)
}

func TestStepRetainsOutcomeOnCaptureFailure(t *testing.T) {
	t.Parallel()
	for _, outcome := range []prompty.Outcome{prompty.OutcomePaused, prompty.OutcomeToolCalls, prompty.OutcomeRefusal, prompty.OutcomeIncomplete} {
		// Arrange
		var records []prompty.CaptureRecord
		ports := stepCaptureFailure{captureBindingFixture{records: &records}}
		f := &stepToolFixture{
			checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
			response: prompty.NewResponse(
				[]prompty.ContentPart{prompty.ToolCallPart{ID: "one", Name: "lookup", Args: "{}"}},
			),
		}
		f.descriptor.Profiles[0].ForbiddenCombinations = nil
		f.response.Outcome = outcome
		f.response.FinishReason = "fixture"
		ex := prompty.SimplePrompt("fixture")
		ex.Tools = []prompty.ToolDefinition{{Name: "lookup", Parameters: prompty.JSONDocument("{\"type\":\"object\"}")}}
		ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
		ex.Requirements.Capture = prompty.CaptureRequirement{
			Stages:   []prompty.CaptureStage{prompty.CaptureTerminal},
			Accuracy: prompty.CaptureSemantic,
		}
		steps := prompty.NewStructuredSteps[stepInvoice](NewClient(f), ex)
		// Act
		out, resp, err := steps.Step(t.Context())
		// Assert
		require.Nil(t, out)
		require.NotNil(t, resp)
		require.Equal(t, outcome, resp.Outcome)
		var failure *prompty.OutcomeError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, outcome, failure.Outcome)
		require.Equal(t, "fixture", failure.FinishReason)
		require.ErrorIs(t, err, prompty.ErrCapture)
		require.False(t, steps.Ready())
		require.Equal(t, 1, f.calls)
	}
}

type cancelDispatchFixture struct {
	nativeCheckedFixture

	checks int
	cancel func()
}

func (f *cancelDispatchFixture) ValidateProviderState(*prompty.PromptExecution, prompty.ProfileIdentity) error {
	f.checks++
	if f.checks == 2 {
		f.cancel()
	}
	return nil
}

func TestCancelDuringDispatchCheck(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange
			desc := fixtureDescriptor()
			desc.Profiles[0].Capabilities[prompty.CapabilityProviderState] = prompty.CapabilitySupported
			desc.MessageAnnotationCapabilities = map[string][]string{"fixture.history": {}}
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			cause := errors.New("state check")
			f := &cancelDispatchFixture{
				nativeCheckedFixture: nativeCheckedFixture{&checkedFixture{descriptor: desc}},
				cancel:               func() { cancel(cause) },
			}
			client := NewClient(f)
			ex := requiredAnnotationExecution(desc)
			var records []prompty.CaptureRecord
			ports := captureBindingFixture{records: &records}
			ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
			ex.Requirements.Capture = prompty.CaptureRequirement{
				Stages:   []prompty.CaptureStage{prompty.CaptureTerminal},
				Accuracy: prompty.CaptureSemantic,
			}
			// Act
			var err error
			if mode == "" {
				steps := prompty.NewStructuredSteps[stepInvoice](client, ex)
				v, r, stepErr := steps.Step(ctx)
				err = stepErr
				require.Nil(t, v)
				require.Nil(t, r)
				require.False(t, steps.Ready())
			} else {
				for _, streamErr := range client.ExecuteStream(ctx, ex, mode).Events() {
					err = streamErr
				}
			}
			// Assert
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorIs(t, err, cause)
			require.Equal(t, 2, f.checks)
			require.Zero(t, f.calls)
			for _, record := range records {
				require.False(t, record.AfterDispatch)
				require.NotEqual(t, prompty.CaptureTerminal, record.Stage)
			}
			var terminal *prompty.CaptureError
			require.ErrorAs(t, err, &terminal)
			require.Equal(t, prompty.CaptureTerminal, terminal.Stage)
			require.False(t, terminal.AfterDispatch)
		})
	}
}
