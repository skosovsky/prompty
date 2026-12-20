package prompty

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAdmitToolCallsWholeBatchAndSnapshots(t *testing.T) {
	t.Parallel()
	// Arrange: pure admission with an explicit input schema.
	registry := acceptCalls{}
	execution := SimplePrompt("lookup")
	execution.Tools = []ToolDefinition{
		{
			Name:       "lookup",
			Parameters: JSONDocument(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`),
		},
	}
	response := NewResponse([]ContentPart{
		ToolCallPart{ID: "one", Name: "lookup", Args: `{"id":9007199254740993}`},
		ToolCallPart{ID: "two", Name: "lookup", Args: `{"id":"invalid"}`},
	})
	// Act.
	calls, err := AdmitToolCalls(t.Context(), execution, response, registry)
	// Assert.
	require.Nil(t, calls)
	var batchErr *ToolCallError
	require.ErrorAs(t, err, &batchErr)

	response.Content[1] = ToolCallPart{ID: "two", Name: "lookup", Args: `{"id":9007199254740993}`}
	calls, err = AdmitToolCalls(t.Context(), execution, response, registry)
	require.NoError(t, err)
	require.Equal(t, "one", calls[0].ID)
	require.Equal(t, "two", calls[1].ID)
	require.Equal(t, `{"id":9007199254740993}`, calls[0].Args)
	calls[0].ID = "mutated"
	require.Equal(t, "one", response.Content[0].(ToolCallPart).ID)
	require.JSONEq(t, `{"id":"invalid"}`, batchErr.Response.Content[1].(ToolCallPart).Args)
}

func TestAdmitToolCallsFailClosed(t *testing.T) {
	t.Parallel()
	// Arrange.
	registry := acceptCalls{}
	execution := SimplePrompt("lookup")
	execution.Tools = []ToolDefinition{{Name: "lookup"}}
	for _, tc := range []struct {
		name     string
		response *Response
		want     error
	}{
		{"nil", nil, ErrResponseOutcome},
		{"refusal", &Response{Outcome: OutcomeRefusal}, ErrResponseOutcome},
		{"incomplete", &Response{Outcome: OutcomeIncomplete}, ErrResponseOutcome},
		{"paused", &Response{Outcome: OutcomePaused}, ErrResponseOutcome},
		{"unavailable", &Response{Outcome: OutcomeCompleted, ContinuationUnavailable: true}, ErrStateUnavailable},
		{"duplicate", NewResponse([]ContentPart{ToolCallPart{ID: "same", Name: "lookup", Args: `{}`}, ToolCallPart{ID: "same", Name: "lookup", Args: `{}`}}), ErrToolScope},
		{"idless", NewResponse([]ContentPart{ToolCallPart{Name: "lookup", Args: `{}`}}), ErrToolScope},
		{"unknown", NewResponse([]ContentPart{ToolCallPart{ID: "one", Name: "admin", Args: `{}`}}), ErrToolScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act.
			calls, admissionErr := AdmitToolCalls(t.Context(), execution, tc.response, registry)
			// Assert.
			require.ErrorIs(t, admissionErr, tc.want)
			require.Nil(t, calls)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls, err := AdmitToolCalls(ctx, execution, NewResponse(nil), registry)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, calls)
}

func TestIncompleteBatchRejected(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		part ContentPart
	}{
		{"nil", nil}, {"typed nil", (*ToolCallPart)(nil)},
		{"chunk", ToolCallPart{Name: "lookup", ID: "b", ArgsChunk: "{}"}},
		{"mixed", ToolCallPart{Name: "lookup", ID: "b", Args: "{}", ArgsChunk: "{}"}},
		{"binary", ToolCallPart{Name: "lookup", ID: "\xff", Args: "{}"}},
		{"blank", ToolCallPart{Name: "lookup", ID: "  ", Args: "{}"}},
		{"duplicate", ToolCallPart{Name: "lookup", ID: "b", Args: `{"child":{"bad":true},"child":{}}`}},
		{"missing", nil},
		{"bad text", TextPart{Text: "\xff"}},
		{"bad reasoning", &ReasoningPart{Text: "\xff"}},
		{"bad media", MediaPart{URL: "\xff"}},
		{"result", ToolResultPart{ToolCallID: "a", Name: "lookup", Content: []ContentPart{TextPart{Text: "fake"}}}},
		{"result pointer", &ToolResultPart{ToolCallID: "a", Name: "lookup", Content: []ContentPart{ToolCallPart{ArgsChunk: "{"}}}},
		{"nested", ToolResultPart{ToolCallID: "b", Name: "lookup", Content: []ContentPart{nil}}},
		{"cache", ToolCallPart{ID: "b", Name: "lookup", Args: "{}", CachePolicy: &CachePolicy{Mechanism: "bad"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			e := SimplePrompt("fixture")
			e.Tools = []ToolDefinition{{Name: "lookup"}}
			response := NewResponse([]ContentPart{ToolCallPart{Name: "lookup", ID: "a", Args: "{}"}, tc.part})
			response.Outcome = OutcomeToolCalls
			if tc.name == "missing" {
				response.Content = nil
			}
			// Act
			calls, err := AdmitToolCalls(t.Context(), e, response, acceptCalls{})
			// Assert
			require.Error(t, err)
			require.Nil(t, calls)
		})
	}
}

type admissionCheck func(string, string) error

func (f admissionCheck) ValidateToolCall(name, raw string) error { return f(name, raw) }

type admissionCompiler func(JSONDocument, string) (ValueValidator, error)

func (f admissionCompiler) CompileSchema(doc JSONDocument, dialect string) (ValueValidator, error) {
	return f(doc, dialect)
}

func TestMissingAdmissionPorts(t *testing.T) {
	t.Parallel()
	// Arrange
	e := SimplePrompt("fixture")
	e.Tools = []ToolDefinition{{Name: "lookup"}}
	r := NewResponse([]ContentPart{ToolCallPart{ID: "x", Name: "lookup", Args: "{}"}})
	var check admissionCheck
	var compiler admissionCompiler
	// Act
	calls, err := AdmitToolCalls(t.Context(), e, r, check)
	e.Validator = compiler
	plan, compileErr := PrepareToolAdmission(t.Context(), e)
	// Assert
	require.Nil(t, calls)
	require.Error(t, err)
	require.Nil(t, plan)
	require.ErrorIs(t, compileErr, ErrSchemaValidatorRequired)
}

func TestAdmissionCompilerCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	marker, invalid := errors.New("host"), &stepInspectionError{label: "compile"}
	e := SimplePrompt("fixture")
	e.Tools = []ToolDefinition{{Name: "lookup"}, {Name: "second"}}
	count := 0
	e.Validator = admissionCompiler(
		func(JSONDocument, string) (ValueValidator, error) { count++; cancel(marker); return nil, invalid },
	)
	// Act
	plan, err := PrepareToolAdmission(ctx, e)
	// Assert
	require.Nil(t, plan)
	require.Equal(t, 1, count)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, marker)
	require.ErrorIs(t, err, invalid)
}

func TestToolHistoryBeforeDispatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mutate func(*PromptExecution)
	}{
		{"missing state", func(e *PromptExecution) { e.Messages[0].ContinuationUnavailable = true }},
		{"dangling annotation", func(e *PromptExecution) {
			e.Messages[0].Annotations = []PartAnnotation{{PartIndex: 3, Kind: "fixture"}}
		}},
		{"non-object arguments", func(e *PromptExecution) {
			e.Messages[0].Role = RoleAssistant
			e.Messages[0].Content = []ContentPart{ToolCallPart{ID: "x", Name: "lookup", Args: "[]"}}
		}},
		{"duplicate anonymous", func(e *PromptExecution) {
			e.Messages[0].Role = RoleAssistant
			call := ToolCallPart{Name: "lookup", Args: "{}"}
			e.Messages[0].Content = []ContentPart{call, call}
		}},
		{"bad result ID", func(e *PromptExecution) {
			e.Messages[0].Role = RoleTool
			e.Messages[0].Content = []ContentPart{ToolResultPart{ToolCallID: " "}}
		}},
		{"duplicate call", func(e *PromptExecution) {
			e.Messages[0].Role = RoleAssistant
			call := ToolCallPart{ID: "x", Name: "lookup", Args: "{}"}
			e.Messages[0].Content = []ContentPart{call, call}
		}},
		{"assistant result", func(e *PromptExecution) {
			e.Messages[0].Role = RoleAssistant
			e.Messages[0].Content = []ContentPart{ToolResultPart{Name: "lookup", ToolCallID: "x"}}
		}},
		{"duplicate constraint", func(e *PromptExecution) {
			e.Tools[0].Parameters = JSONDocument(`{"type":"object","minimum":10,"minimum":0}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			e := SimplePrompt("fixture")
			e.Tools = []ToolDefinition{{Name: "lookup"}}
			tc.mutate(e)
			// Act
			plan, err := PrepareToolAdmission(t.Context(), e)
			// Assert
			require.Error(t, err)
			require.Nil(t, plan)
		})
	}
}

func TestToolResponseRequiresValidWireMetadata(t *testing.T) {
	t.Parallel()
	for _, check := range []RequirementCheck{
		{Requirement: "tools", Status: "typo"},
		{Requirement: "tools", Status: CapabilitySupported, Kind: "unknown"},
		{Requirement: "tools", Status: CapabilitySupported, Kind: CheckMIME},
		{Requirement: "tools", Status: CapabilitySupported, Kind: CheckModelOptions},
	} {
		// Arrange
		e := SimplePrompt("fixture")
		e.Tools = []ToolDefinition{{Name: "lookup"}}
		r := NewResponse([]ContentPart{ToolCallPart{Name: "lookup", ID: "x", Args: "{}"}})
		r.Diagnostics.Checks = []RequirementCheck{check}
		// Act
		calls, err := AdmitToolCalls(t.Context(), e, r, acceptCalls{})
		// Assert
		require.ErrorIs(t, err, ErrSchemaMismatch)
		require.Nil(t, calls)
	}
}

func TestAdmitToolContinuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		want error
	}{
		{"family", nil}, {"expired", ErrStateExpired}, {"expired history", ErrStateExpired}, {"foreign state", ErrStateDestination}, {"foreign annotation", ErrStateDestination}, {"foreign history", ErrStateDestination},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			e := SimplePrompt("fixture")
			e.Tools = []ToolDefinition{{Name: "lookup"}}
			dest := ProfileIdentity{
				Provider:    "fixture",
				Endpoint:    "https://fixture.invalid",
				Model:       "a",
				ModelFamily: "family",
			}
			other := ProfileIdentity{Provider: dest.Provider, Endpoint: dest.Endpoint, Model: "b"}
			r := NewResponse([]ContentPart{ToolCallPart{Name: "lookup", ID: "x", Args: "{}"}})
			r.Diagnostics.Profile = dest
			state := []PartState{
				{
					PartIndex: 0,
					Envelope: ProviderEnvelope{
						Format:   ProviderStateFormat,
						Codec:    "fixture",
						Payload:  []byte("fixture"),
						Scope:    dest,
						Required: true,
					},
				},
			}
			r.ProviderState = state
			expired := time.Unix(1, 0).UTC()
			switch tc.name {
			case "family":
				state[0].Envelope.Scope.Model = "b"
			case "expired":
				state[0].Envelope.ExpiresAt = &expired
			case "expired history":
				state[0].Envelope.ExpiresAt = &expired
				e.Messages[0].ProviderState = state
				r.ProviderState = nil
			case "foreign state":
				state[0].Envelope.Scope = other
			case "foreign annotation":
				r.MessageAnnotations = []MessageAnnotation{
					{Kind: "fixture", Required: true, Scope: &other, Value: JSONDocument("{}")},
				}
			case "foreign history":
				state[0].Envelope.Scope = other
				e.Messages[0].ProviderState = state
				r.ProviderState = nil
			}
			// Act
			calls, err := AdmitToolCalls(t.Context(), e, r, acceptCalls{})
			// Assert
			require.ErrorIs(t, err, tc.want)
			if tc.want == nil {
				require.Len(t, calls, 1)
			} else {
				require.Nil(t, calls)
			}
		})
	}
}

func TestAdmissionKeepsIndependentArgumentFailures(t *testing.T) {
	t.Parallel()
	// Arrange
	ex := SimplePrompt("fixture")
	ex.Tools = []ToolDefinition{{Name: "lookup"}}
	r := NewResponse([]ContentPart{
		ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
		ToolCallPart{ID: "b", Name: "lookup", Args: "{\"x\":1}"},
	})
	first := &stepInspectionError{label: "first"}
	second := &ToolScopeError{Tool: "lookup", Reason: "second"}
	checked := 0
	check := admissionCheck(func(string, string) error {
		checked++
		if checked == 1 {
			return first
		}
		return second
	})
	// Act
	calls, err := AdmitToolCalls(t.Context(), ex, r, check)
	// Assert
	require.Nil(t, calls)
	require.Equal(t, 2, checked)
	require.ErrorIs(t, err, first)
	require.ErrorIs(t, err, second)
	var scope *ToolScopeError
	require.ErrorAs(t, err, &scope)
	require.Same(t, second, scope)
}
