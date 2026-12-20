package otelprompty_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/ext/otelprompty"
)

type schemaSource struct{ calls int }

func (c *schemaSource) Translate(e *prompty.PromptExecution) (*prompty.PromptExecution, error) {
	return e, nil
}

func (c *schemaSource) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	c.calls++
	return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "{}"}}), nil
}

func (c *schemaSource) ParseResponse(r *prompty.Response) (*prompty.Response, error) { return r, nil }

func (c *schemaSource) MapSchema(r prompty.SchemaMappingRequest) (prompty.SchemaMapping, error) {
	return prompty.SchemaMapping{Schema: prompty.CloneJSONDocument(r.Source)}, nil
}

func (c *schemaSource) RuntimeDescriptor() adapter.RuntimeDescriptor {
	i := prompty.ProfileIdentity{Provider: "fixture", Endpoint: "https://fixture.invalid", Model: "known"}
	return adapter.RuntimeDescriptor{
		Name:         i.Provider,
		Endpoint:     i.Endpoint,
		DefaultModel: i.Model,
		Profiles: []prompty.CapabilityProfile{
			{
				Identity:   i,
				Provenance: "fixture",
				Capabilities: map[string]prompty.CapabilitySupport{
					prompty.CapabilityStructuredOutput: prompty.CapabilitySupported,
				},
			},
		},
	}
}

type inspectionError struct{ failed bool }

func (v *inspectionError) CompileSchema(prompty.JSONDocument, string) (prompty.ValueValidator, error) {
	return v, nil
}

func (v *inspectionError) ValidateJSON(prompty.JSONDocument) error { return v }

func (v *inspectionError) Error() string { return "invalid" }

func (v *inspectionError) Is(target error) bool {
	if errors.Is(target, context.Canceled) && !v.failed {
		v.failed = true
		panic("once")
	}
	return false
}

func TestStructuredCorrectionWithTracing(t *testing.T) {
	t.Parallel()
	for _, trace := range []bool{false, true} {
		// Arrange
		f := new(schemaSource)
		inv := adapter.NewClient(f)
		if trace {
			inv = otelprompty.WithTracing()(inv)
		}
		v := new(inspectionError)
		e := prompty.SimplePrompt("fixture")
		e.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
		e.Validator = v
		chain := prompty.NewStructuredSteps[struct{}](inv, e)
		// Act
		_, _, first := chain.Step(t.Context())
		ready := chain.Ready()
		_, _, next := chain.Step(t.Context())
		// Assert
		require.True(t, v.failed)
		require.ErrorIs(t, first, v)
		var validation *prompty.ValidationError
		require.NotErrorAs(t, first, &validation)
		require.False(t, ready)
		require.ErrorIs(t, next, prompty.ErrStructuredStep)
		require.Equal(t, 1, f.calls)
	}
}

type rejectedAttempt struct {
	prompty.Invoker

	calls int
}

func (f *rejectedAttempt) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	message := prompty.NewAssistantMessage("{}")
	return nil, &prompty.ValidationError{RawAssistantMessage: &message, Err: new(inspectionError)}
}

func TestDirectCorrectionWithTracing(t *testing.T) {
	t.Parallel()
	// Arrange
	f := new(rejectedAttempt)
	e := prompty.SimplePrompt("fixture")
	e.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
	chain := prompty.NewStructuredSteps[struct{}](otelprompty.WithTracing()(f), e)

	// Act
	_, _, first := chain.Step(t.Context())
	_, _, next := chain.Step(t.Context())

	// Assert
	var cause *inspectionError
	require.ErrorAs(t, first, &cause)
	require.True(t, cause.failed)
	require.ErrorIs(t, next, prompty.ErrStructuredStep)
	require.Equal(t, 1, f.calls)
}

type captureHookError struct{ checks int }

func (*captureHookError) Error() string { return "fixture" }

func (e *captureHookError) Is(target error) bool {
	if target != prompty.ErrCapture {
		return false
	}
	e.checks++
	if e.checks == 1 {
		panic("private")
	}
	return true
}

type captureHookSource struct {
	schemaSource

	failure error
}

func (f *captureHookSource) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	return nil, f.failure
}

func (*captureHookSource) Capabilities() prompty.CaptureSinkCapabilities {
	return prompty.CaptureSinkCapabilities{}
}

func (*captureHookSource) WriteCapture(context.Context, prompty.CaptureRecord) (prompty.CaptureAck, error) {
	return prompty.CaptureAck{}, nil
}

type wrappingInvoker struct {
	prompty.Invoker
}

func (w wrappingInvoker) Execute(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
	response, err := w.Invoker.Execute(ctx, exec)
	if err != nil {
		return response, fmt.Errorf("operation: %w", errors.Join(err))
	}
	return response, nil
}

func TestCaptureInspectionFailureWithTracing(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamBuffered} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange
			out := tracetest.NewInMemoryExporter()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(out))
			t.Cleanup(func() { require.NoError(t, tp.Shutdown(context.Background())) })
			failure := new(captureHookError)
			f := &captureHookSource{failure: failure}
			inv := otelprompty.WithTracing(otelprompty.WithTracerProvider(tp))(wrappingInvoker{adapter.NewClient(f)})
			e := prompty.SimplePrompt("fixture")
			e.Capture = &prompty.CaptureBinding{Sink: f}
			// Act
			var err error
			if mode == "" {
				_, err = inv.Execute(t.Context(), e)
			} else {
				handle := inv.ExecuteStream(t.Context(), e, mode)
				for range handle.Events() {
				}
				err = handle.Status().Err
			}
			// Assert
			require.ErrorIs(t, err, failure)
			require.Equal(t, 1, failure.checks)
			spans := out.GetSpans()
			require.Len(t, spans, 1)
			require.Equal(t, "operation_failure", spans[0].Status.Description)
			require.Empty(t, spans[0].Events)
		})
	}
}

type bufferedGeminiSource struct{ schemaSource }

func (f *bufferedGeminiSource) RuntimeDescriptor() adapter.RuntimeDescriptor {
	r := f.schemaSource.RuntimeDescriptor()
	r.Name = "gemini"
	r.Profiles[0].Identity.Provider = r.Name
	return r
}
func (f *bufferedGeminiSource) ParseResponse(r *prompty.Response) (*prompty.Response, error) {
	r.Usage = prompty.Usage{
		PromptTokens:              10,
		CompletionTokens:          4,
		CompletionTokensReasoning: 5,
		TotalTokens:               19,
		Mode:                      prompty.UsageCumulative,
		Known: []prompty.UsageCounter{
			prompty.UsagePrompt,
			prompty.UsageCompletion,
			prompty.UsageReasoning,
			prompty.UsageTotal,
		},
	}
	return r, nil
}

type cancelValidation struct{ cancel context.CancelFunc }

func (v *cancelValidation) CompileSchema(prompty.JSONDocument, string) (prompty.ValueValidator, error) {
	return v, nil
}
func (v *cancelValidation) ValidateJSON(prompty.JSONDocument) error { v.cancel(); return nil }
func TestBufferedGeminiProfileDuringCancellation(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		name := "ok"
		if stop {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := tracetest.NewInMemoryExporter()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(out))
			t.Cleanup(func() { require.NoError(t, tp.Shutdown(context.Background())) })
			f := new(bufferedGeminiSource)
			inv := adapter.NewClient(f, otelprompty.WithTracing(otelprompty.WithTracerProvider(tp)))
			exec := prompty.SimplePrompt("fixture")
			exec.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
			v := &cancelValidation{cancel: func() {}}
			if stop {
				v.cancel = cancel
			}
			exec.Validator = v
			// Act
			handle := inv.ExecuteStream(ctx, exec, prompty.StreamBuffered)
			for range handle.Events() {
			}
			// Assert
			st := handle.Status()
			require.Equal(t, 1, f.calls)
			if stop {
				require.ErrorIs(t, st.Err, context.Canceled)
				require.Empty(t, st.Result.Content)
				require.Empty(t, st.Result.Outcome)
				require.True(t, st.Result.ContinuationUnavailable)
			} else {
				require.NoError(t, st.Err)
			}
			require.Equal(t, "gemini", st.Result.Diagnostics.Profile.Provider)
			require.Equal(t, 19, st.Result.Usage.TotalTokens)
			spans := out.GetSpans()
			require.Len(t, spans, 1)
			attrs := map[string]any{}
			for _, kv := range spans[0].Attributes {
				attrs[string(kv.Key)] = kv.Value.AsInterface()
			}

			require.Equal(t, int64(10), attrs["gen_ai.usage.input_tokens"])
			require.Equal(t, int64(9), attrs["gen_ai.usage.output_tokens"])
		})
	}
}
