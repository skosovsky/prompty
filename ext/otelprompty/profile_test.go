package otelprompty

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"

	"github.com/skosovsky/prompty"
)

const privateField = "AUDIT_MARKER"

func TestDefaultProfile(t *testing.T) {
	t.Parallel()
	// Arrange
	tp, out := memoryTracer(t)
	failure := errors.New(privateField)
	e := prompty.SimplePrompt(privateField)
	e.ModelOptions = &prompty.ModelOptions{Model: privateField}
	r := prompty.NewResponse(
		[]prompty.ContentPart{
			prompty.TextPart{Text: privateField},
			prompty.ToolCallPart{Name: privateField, Args: `{"token":"AUDIT_MARKER"}`},
		},
	)
	r.FinishReason, r.Model = privateField, privateField
	r.Diagnostics.Profile.Provider = privateField
	r.Outcome = prompty.Outcome(privateField)
	inv := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{response: r, err: failure})
	// Act
	result, err := inv.Execute(t.Context(), e)
	// Assert
	require.ErrorIs(t, err, failure)
	require.Same(t, r, result)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.NotContains(t, fmt.Sprint(spans), privateField)
	require.Empty(t, spans[0].Events)
	require.Equal(
		t,
		"https://opentelemetry.io/schemas/semconv-genai-dev/0.1.0-dev",
		spans[0].InstrumentationScope.SchemaURL,
	)
	require.Equal(
		t,
		map[string]any{
			"gen_ai.operation.name":   "generate_content",
			"prompty.operation.scope": "logical",
			"error.type":              "operation_failure",
		},
		spanAttributes(spans[0]),
	)
}

func TestProjectionFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	tp, out := memoryTracer(t)
	r := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: privateField}})
	inv := WithTracing(
		WithTracerProvider(tp),
		WithProjection(func(context.Context, Observation) []attribute.KeyValue { panic(privateField) }),
	)(
		identityInvokerFixture{response: r},
	)
	// Act
	result, err := inv.Execute(t.Context(), prompty.SimplePrompt("fixture"))
	// Assert
	require.NoError(t, err)
	require.Same(t, r, result)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, true, spanAttributes(spans[0])["prompty.projection.failed"])
	require.NotContains(t, fmt.Sprint(spans), privateField)
}

func TestUntrustedRemoteStreamStatus(t *testing.T) {
	t.Parallel()
	// Arrange
	status := prompty.StreamStatus{State: prompty.StreamState(privateField), Mode: prompty.StreamMode(privateField)}
	// Act
	attrs := resultAttributes(Observation{StreamStatus: &status})
	// Assert
	require.Empty(t, attrs)
}

func TestInclusiveProfile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, provider              string
		candidates, thoughts, total int
		input, output               any
	}{
		{"gemini", "gemini", 4, 5, 19, int64(10), int64(9)},
		{"tool prompt", "gemini", 5, 2, 20, int64(13), int64(7)},
		{"raw", "", 5, 2, 17, nil, nil},
		{"included", "openai", 5, 2, 15, int64(10), int64(5)},
		{"invalid component", "openai", 4, 5, 14, int64(10), nil},
		{"overflow", "gemini", int(^uint(0) >> 1), 1, 19, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			tp, out := memoryTracer(t)
			r := prompty.NewResponse(nil)
			r.Diagnostics.Profile.Provider = tc.provider
			r.Usage = prompty.Usage{
				PromptTokens:              10,
				CompletionTokens:          tc.candidates,
				TotalTokens:               tc.total,
				CompletionTokensReasoning: tc.thoughts,
				Known: []prompty.UsageCounter{
					prompty.UsagePrompt,
					prompty.UsageCompletion,
					prompty.UsageTotal,
					prompty.UsageReasoning,
				},
			}
			inv := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{response: r})
			// Act
			result, err := inv.Execute(t.Context(), prompty.SimplePrompt("fixture"))
			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.candidates, result.Usage.CompletionTokens)
			attrs := spanAttributes(out.GetSpans()[0])
			require.Equal(t, tc.input, attrs["gen_ai.usage.input_tokens"])
			require.Equal(t, tc.output, attrs["gen_ai.usage.output_tokens"])
			require.Equal(t, int64(tc.thoughts), attrs["gen_ai.usage.reasoning.output_tokens"])
			require.Equal(t, int64(tc.total), attrs["prompty.usage.total_tokens"])
		})
	}
}

type failingHookError struct{}

func (*failingHookError) Error() string { return privateField }
func (*failingHookError) Is(error) bool { panic(privateField) }

func TestErrorHookIsolation(t *testing.T) {
	t.Parallel()
	// Arrange
	provider, out := memoryTracer(t)
	failure := new(failingHookError)
	r := prompty.NewResponse(nil)
	inv := WithTracing(WithTracerProvider(provider))(identityInvokerFixture{response: r, err: failure})
	// Act
	result, err := inv.Execute(t.Context(), prompty.SimplePrompt(privateField))
	// Assert
	require.Same(t, failure, err)
	require.Same(t, r, result)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Empty(t, spans[0].Events)
	require.Equal(t, "operation_failure", spanAttributes(spans[0])["error.type"])
	require.NotContains(t, fmt.Sprint(spans), privateField)
}

func TestPartialUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, provider string
		usage          prompty.Usage
		key            string
		expected       any
	}{
		{"input and reasoning", "openai", prompty.Usage{PromptTokens: 8, CompletionTokensReasoning: 3, TotalTokens: 10, Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageReasoning, prompty.UsageTotal}}, "input_tokens", nil},
		{"output and cache", "gemini", prompty.Usage{CompletionTokens: 5, CompletionTokensReasoning: 3, PromptTokensCached: 3, TotalTokens: 10, Known: []prompty.UsageCounter{prompty.UsageCompletion, prompty.UsageReasoning, prompty.UsageCacheRead, prompty.UsageTotal}}, "output_tokens", nil},
		{"overlap", "openai", prompty.Usage{CompletionTokens: 8, PromptTokensCached: 2, PromptTokensCacheCreation: 2, TotalTokens: 10, Known: []prompty.UsageCounter{prompty.UsageCompletion, prompty.UsageCacheRead, prompty.UsageCacheWrite, prompty.UsageTotal}}, "output_tokens", int64(8)},
		{"input", "openai", prompty.Usage{PromptTokens: 7, TotalTokens: 6, Known: []prompty.UsageCounter{prompty.UsagePrompt, prompty.UsageTotal}}, "input_tokens", nil},
		{"output", "gemini", prompty.Usage{CompletionTokens: 4, CompletionTokensReasoning: 5, TotalTokens: 6, Known: []prompty.UsageCounter{prompty.UsageCompletion, prompty.UsageReasoning, prompty.UsageTotal}}, "output_tokens", nil},
		{"raw", "", prompty.Usage{Mode: prompty.UsageCumulative, PromptTokens: 10, Known: []prompty.UsageCounter{prompty.UsagePrompt}}, "input_tokens", nil},
		{"zero", "", prompty.Usage{Mode: prompty.UsageCumulative, Known: []prompty.UsageCounter{prompty.UsagePrompt}}, "input_tokens", int64(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			tp, out := memoryTracer(t)
			r := prompty.NewResponse(nil)
			r.Diagnostics.Profile.Provider = tc.provider
			r.Usage = tc.usage
			inv := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{response: r})
			// Act
			_, err := inv.Execute(t.Context(), prompty.SimplePrompt("fixture"))
			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.expected, spanAttributes(out.GetSpans()[0])["gen_ai.usage."+tc.key])
		})
	}
}

func TestStreamUsageWithoutSnapshot(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{prompty.StreamNative, prompty.StreamBuffered} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange
			tp, out := memoryTracer(t)
			profile := prompty.ProfileIdentity{
				Provider: "gemini",
				Endpoint: "https://fixture.invalid",
				Model:    "fixture",
			}
			usage := prompty.Usage{
				Mode:                      prompty.UsageCumulative,
				PromptTokens:              10,
				CompletionTokens:          4,
				CompletionTokensReasoning: 5,
				TotalTokens:               19,
				Known: []prompty.UsageCounter{
					prompty.UsagePrompt,
					prompty.UsageCompletion,
					prompty.UsageReasoning,
					prompty.UsageTotal,
				},
			}
			stream := prompty.NewStream(
				t.Context(),
				mode,
				func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
					return func(yield func(*prompty.ResponseChunk, error) bool) {
						if yield(
							&prompty.ResponseChunk{
								Kind:        prompty.StreamFinish,
								Outcome:     prompty.OutcomeCompleted,
								Diagnostics: prompty.ExecutionDiagnostics{Profile: profile},
							},
							nil,
						) {
							yield(&prompty.ResponseChunk{Kind: prompty.StreamUsage, Usage: usage}, nil)
						}
					}
				},
			)
			inv := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{stream: stream})
			// Act
			for range inv.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), mode).Events() {
			}
			status := stream.Status()
			// Assert
			require.NoError(t, status.Err)
			require.Equal(t, profile, status.Result.Diagnostics.Profile)
			require.Empty(t, status.Result.Diagnostics.Snapshot)
			spans := out.GetSpans()
			require.Len(t, spans, 1)
			attrs := spanAttributes(spans[0])
			require.Equal(t, int64(10), attrs["gen_ai.usage.input_tokens"])
			require.Equal(t, int64(9), attrs["gen_ai.usage.output_tokens"])
			require.Equal(t, int64(19), attrs["prompty.usage.total_tokens"])
		})
	}
}
