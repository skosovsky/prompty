package structuredsteps

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type invoice struct {
	Value int `json:"value"`
}

type invoiceModel struct {
	requests []*prompty.PromptExecution
	firstBad bool
	limited  error
}

func (m *invoiceModel) Execute(_ context.Context, e *prompty.PromptExecution) (*prompty.Response, error) {
	m.requests = append(m.requests, e.Clone())
	if m.limited != nil && (!m.firstBad || len(m.requests) > 1) {
		return nil, m.limited
	}
	if m.firstBad && len(m.requests) == 1 {
		return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: `{"value":"wrong type"}`}}), nil
	}
	r := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: `{ "value" : 1 }`}})
	r.ProviderState = []prompty.PartState{
		{
			PartIndex: 0,
			Envelope: prompty.ProviderEnvelope{
				Format: prompty.ProviderStateFormat,
				Scope: prompty.ProfileIdentity{
					Provider: "gemini",
					Endpoint: "https://fixture.invalid",
					Model:    "model",
				},
				Codec:    "test.signature",
				Payload:  []byte("signed-state"),
				Required: true,
			},
		},
	}
	return r, nil
}

func TestStructuredValidatorCanonicalFeedbackAndBudget(t *testing.T) {
	t.Parallel()
	for _, budget := range []int{2, 3} {
		t.Run(strconv.Itoa(budget), func(t *testing.T) {
			t.Parallel()
			// Arrange
			model := &invoiceModel{firstBad: true}
			exec := prompty.SimplePrompt("fixture")
			before := exec.Clone()
			cause := errors.New("private fixture diagnostic")
			checks := 0
			validate := func(_ context.Context, raw []byte) error {
				require.Equal(t, `{"value":1}`, string(raw))
				checks++
				if checks == 1 {
					return &CorrectionError{Cause: cause, Text: "A required property is missing."}
				}
				return nil
			}
			// Act
			out, err := Run[invoice](t.Context(), model, exec, budget, validate)
			// Assert
			require.Equal(t, before, exec)
			require.Len(t, model.requests, budget)
			require.Equal(t, budget-1, checks)
			if budget == 2 {
				require.ErrorIs(t, err, cause)
				require.Nil(t, out)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, out.Value)
			msgs := model.requests[2].Messages
			require.Len(t, msgs, 5)
			require.Equal(t, prompty.RoleAssistant, msgs[1].Role)
			require.Equal(t, prompty.RoleUser, msgs[2].Role)
			require.Contains(t, msgs[2].Content[0].(prompty.TextPart).Text, "schema")
			require.Equal(t, prompty.RoleAssistant, msgs[3].Role)
			require.Equal(t, `{ "value" : 1 }`, msgs[3].Content[0].(prompty.TextPart).Text)
			require.Equal(t, []byte("signed-state"), msgs[3].ProviderState[0].Envelope.Payload)
			require.Equal(t, prompty.NewUserMessage("A required property is missing."), msgs[4])
			wire, err := prompty.MarshalExecution(model.requests[2], prompty.WirePolicy{State: prompty.StatePreserve})
			require.NoError(t, err)
			raw, err := json.Marshal(wire)
			require.NoError(t, err)
			require.Contains(t, string(raw), "wrong type")
			require.NotContains(t, string(raw), cause.Error())
		})
	}
}

func TestTerminalDecision(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"unknown", "blank", "limited", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			stop := errors.New("stopped by application")
			model := new(invoiceModel)
			cause := errors.New("private fixture error")
			if mode == "limited" {
				model.limited = cause
			}
			validate := func(context.Context, []byte) error {
				switch mode {
				case "blank":
					return &CorrectionError{Text: "  ", Cause: cause}
				case "cancel":
					cancel(stop)
					return &CorrectionError{Text: "approved", Cause: cause}
				case "limited":
					t.Fatal("unexpected validation")
				}
				return cause
			}
			// Act
			v, err := Run[invoice](ctx, model, prompty.SimplePrompt("fixture"), 3, validate)
			// Assert
			require.ErrorIs(t, err, cause)
			require.Nil(t, v)
			require.Len(t, model.requests, 1)
			if mode == "cancel" {
				require.ErrorIs(t, err, context.Canceled)
				require.ErrorIs(t, err, stop)
			}
		})
	}
}

func TestShortAndStep(t *testing.T) {
	t.Parallel()
	// Arrange
	e := prompty.SimplePrompt("fixture")
	simple, full := new(invoiceModel), new(invoiceModel)
	// Act
	short, shortErr := prompty.ExecuteWithStructuredOutput[invoice](t.Context(), simple, e)
	out, response, err := prompty.NewStructuredSteps[invoice](full, e).Step(t.Context())
	// Assert
	require.NoError(t, shortErr)
	require.NoError(t, err)
	require.Equal(t, short, out)
	require.Equal(t, simple.requests, full.requests)
	require.Len(t, response.ProviderState, 1)
}

func TestStructuredTerminalCause(t *testing.T) {
	t.Parallel()
	// Arrange
	cause := errors.New("missing assistant")
	inv := &invoiceModel{firstBad: true, limited: &prompty.ValidationError{Err: cause}}
	// Act
	out, err := Run[invoice](t.Context(), inv, prompty.SimplePrompt("fixture"), 3, nil)
	// Assert
	require.Nil(t, out)
	require.ErrorIs(t, err, cause)
	require.Len(t, inv.requests, 2)
}

type hostInspectionError struct {
	cancel func()
	fail   bool
}

func (*hostInspectionError) Error() string { return "host inspection" }

func (e *hostInspectionError) Is(target error) bool {
	e.cancel()
	if e.fail {
		panic("failed inspection")
	}
	return target == context.Canceled
}

func TestRunChecksCancellationAfterInspection(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		// Arrange
		ctx, cancel := context.WithCancelCause(t.Context())
		reason := errors.New("budget exhausted")
		cause := &hostInspectionError{cancel: func() { cancel(reason) }, fail: fail}
		model := new(invoiceModel)
		validate := func(context.Context, []byte) error { return &CorrectionError{Cause: cause, Text: "check amount"} }

		// Act
		out, err := Run[invoice](ctx, model, prompty.SimplePrompt("fixture"), 2, validate)

		// Assert
		require.Nil(t, out)
		require.Len(t, model.requests, 1)
		require.ErrorIs(t, err, context.Canceled)
		require.ErrorIs(t, err, reason)
		require.ErrorIs(t, err, cause)
		cancel(nil)
	}
}

type failedStopError struct{}

func (*failedStopError) Error() string { return "stop" }
func (*failedStopError) Is(error) bool { panic("stop inspection") }
func (*failedStopError) As(any) bool   { panic("stop inspection") }

func TestApplicationFailureDuringCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stop := new(failedStopError)
	rejection := &CorrectionError{Cause: errors.New("private"), Text: "correct the value"}
	model := new(invoiceModel)
	// Act
	out, err := Run[invoice](ctx, model, prompty.SimplePrompt("fixture"), 2, func(context.Context, []byte) error {
		cancel(stop)
		return rejection
	})
	// Assert
	require.Nil(t, out)
	require.Len(t, model.requests, 1)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, stop)
	require.ErrorIs(t, err, rejection.Cause)
	var typed *CorrectionError
	require.ErrorAs(t, err, &typed)
	require.Same(t, rejection, typed)
}

type failingArgumentCheck struct{ first error }

func (c failingArgumentCheck) ValidateToolCall(_, raw string) error {
	if raw == "{}" {
		return c.first
	}
	return errors.New("other argument")
}

func TestNestedAdmissionFailureCannotAuthorizeFeedback(t *testing.T) {
	t.Parallel()
	// Arrange
	ex := prompty.SimplePrompt("fixture")
	ex.Tools = []prompty.ToolDefinition{{Name: "check"}}
	response := prompty.NewResponse([]prompty.ContentPart{
		prompty.ToolCallPart{ID: "a", Name: "check", Args: "{}"},
		prompty.ToolCallPart{ID: "b", Name: "check", Args: "{\"x\":1}"},
	})
	first := new(failedStopError)
	_, cause := prompty.AdmitToolCalls(t.Context(), ex, response, failingArgumentCheck{first: first})
	require.ErrorIs(t, cause, first)
	model := new(invoiceModel)
	// Act
	out, err := Run[invoice](
		t.Context(),
		model,
		prompty.SimplePrompt("fixture"),
		2,
		func(context.Context, []byte) error {
			return &CorrectionError{Text: "check the value", Cause: cause}
		},
	)
	// Assert
	require.Nil(t, out)
	require.Len(t, model.requests, 1)
	require.ErrorIs(t, err, first)
}
