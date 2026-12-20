package otelprompty

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/skosovsky/prompty"
)

type batchProbe struct {
	batchOperationFixture

	err error
}

func (p batchProbe) Submit(context.Context, prompty.BatchSubmitRequest) (*prompty.BatchResult, error) {
	return p.result, p.err
}

type cacheProbe struct {
	cacheOperationFixture

	err error
}

func (p cacheProbe) Create(context.Context, prompty.CacheResourceCreateRequest) (*prompty.CacheResourceResult, error) {
	return p.result, p.err
}

type traceCase struct {
	name    string
	outcome prompty.Outcome
	err     error
}

func TestLogicalSpanMatrix(t *testing.T) {
	t.Parallel()
	for _, port := range []string{"sync", "native", "buffered", "remote", "remote_stream", "batch", "cache"} {
		for _, scenario := range []traceCase{
			{"success", prompty.OutcomeCompleted, nil},
			{"refusal", prompty.OutcomeRefusal, &prompty.OutcomeError{Outcome: prompty.OutcomeRefusal}},
			{"cancel", prompty.OutcomeCompleted, context.Canceled},
			{"callback", prompty.OutcomeCompleted, nil},
			{"failure", prompty.OutcomeCompleted, errors.New(privateField)},
		} {
			t.Run(port+"/"+scenario.name, func(t *testing.T) {
				t.Parallel()
				checkSpanCase(t, port, scenario)
			})
		}
	}
}

func checkSpanCase(t *testing.T, port string, scenario traceCase) {
	t.Helper()
	// Arrange
	provider, out := memoryTracer(t)
	calls := 0
	opts := []Option{
		WithTracerProvider(provider),
		WithProjection(func(context.Context, Observation) []attribute.KeyValue {
			calls++
			if scenario.name == "callback" {
				panic(privateField)
			}
			return nil
		}),
	}
	response := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: privateField}})
	response.Outcome = scenario.outcome
	response.Model = privateField
	response.Usage = prompty.Usage{Known: []prompty.UsageCounter{prompty.UsageTotal}, TotalTokens: 9}
	// Act
	err := observePort(t, port, opts, response, scenario.err)
	// Assert
	require.ErrorIs(t, err, scenario.err)
	require.Equal(t, 1, calls)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Empty(t, spans[0].Events)
	require.NotContains(t, fmt.Sprint(spans), privateField)
	attrs := spanAttributes(spans[0])
	_, standard := attrs["gen_ai.operation.name"]
	_, custom := attrs["prompty.operation.name"]
	require.NotEqual(t, standard, custom)
	require.NotContains(t, attrs, "prompty.error.category")
	if port == "batch" || port == "cache" {
		require.NotContains(t, attrs, "prompty.usage.total_tokens")
		require.NotContains(t, attrs, "prompty.resource.status")
	} else {
		require.Equal(t, int64(9), attrs["prompty.usage.total_tokens"])
		require.Equal(t, string(scenario.outcome), attrs["prompty.outcome"])
	}
	if scenario.name == "callback" {
		require.Equal(t, true, attrs["prompty.projection.failed"])
	}
	if scenario.err == nil {
		require.NotContains(t, attrs, "error.type")
		require.Equal(t, codes.Unset, spans[0].Status.Code)
	} else {
		require.Contains(t, attrs, "error.type")
		if scenario.name != "refusal" || port == "batch" || port == "cache" {
			require.Equal(t, codes.Error, spans[0].Status.Code)
		} else {
			require.Equal(t, codes.Unset, spans[0].Status.Code)
		}
	}
}

func observePort(t *testing.T, port string, opts []Option, response *prompty.Response, failure error) error {
	t.Helper()
	ctx := t.Context()
	switch port {
	case "sync":
		got, err := WithTracing(
			opts...)(
			identityInvokerFixture{response: response, err: failure},
		).Execute(ctx, prompty.SimplePrompt(privateField))
		require.Same(t, response, got)
		return err
	case "remote":
		r := &prompty.RemoteResponseResult{
			Response: response,
			Handle:   &prompty.RemoteResponseHandle{Status: prompty.RemoteResponseStatus(privateField)},
		}
		got, err := WrapRemoteResponses(
			&responseOperationFixture{result: r, err: failure},
			opts...).Create(ctx, prompty.RemoteResponseRequest{})
		require.Same(t, r, got)
		return err
	case "batch":
		r := &prompty.BatchResult{
			Handle: &prompty.BatchHandle{Status: prompty.BatchStatus(privateField)},
			Items:  []prompty.BatchItemResult{{Response: response}},
		}
		got, err := WrapBatch(
			batchProbe{batchOperationFixture{r}, failure},
			opts...).Submit(ctx, prompty.BatchSubmitRequest{})
		require.Same(t, r, got)
		return err
	case "cache":
		r := &prompty.CacheResourceResult{
			Handle: &prompty.CacheResourceHandle{State: prompty.CacheResourceState(privateField)},
		}
		got, err := WrapCache(
			cacheProbe{cacheOperationFixture{r}, failure},
			opts...).Create(ctx, prompty.CacheResourceCreateRequest{})
		require.Same(t, r, got)
		return err
	default:
		return observeStream(t, port, opts, response, failure)
	}
}

func observeStream(t *testing.T, port string, opts []Option, response *prompty.Response, failure error) error {
	t.Helper()
	mode := prompty.StreamNative
	if port == "buffered" {
		mode = prompty.StreamBuffered
	}
	finalized := 0
	stream := prompty.NewStream(t.Context(), mode, func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		return func(yield func(*prompty.ResponseChunk, error) bool) {
			if yield(
				&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: response.Outcome, Model: privateField},
				nil,
			) {
				yield(&prompty.ResponseChunk{Kind: prompty.StreamUsage, Usage: response.Usage}, nil)
			}
		}
	}, prompty.WithStreamFinalizer(func(context.Context, *prompty.Response) error { finalized++; return failure }))
	if port == "remote_stream" {
		original := &responseStreamFixture{Stream: stream}
		wrapped := WrapResponseStreaming(
			responseStreamingFixture{original},
			opts...).CreateStream(t.Context(), prompty.RemoteResponseRequest{})
		require.Same(t, original, wrapped)
	} else {
		wrapped := WithTracing(
			opts...)(
			identityInvokerFixture{stream: stream},
		).ExecuteStream(t.Context(), prompty.SimplePrompt(privateField), mode)
		require.Same(t, stream, wrapped)
	}
	for range stream.Events() {
	}
	require.Equal(t, 1, finalized)
	require.NoError(t, stream.Close())
	return stream.Status().Err
}

type brokenRemoteResult struct{ *prompty.Stream }

func (*brokenRemoteResult) RemoteResult() *prompty.RemoteResponseResult { panic(privateField) }

func TestRemoteResultPanic(t *testing.T) {
	t.Parallel()
	for _, reason := range []prompty.StreamStopReason{"", prompty.StreamStopConsumer, prompty.StreamStopClosed, prompty.StreamStopCanceled} {
		t.Run(string(reason), func(t *testing.T) {
			t.Parallel()
			checkRemotePanic(t, reason)
		})
	}
}

func checkRemotePanic(t *testing.T, reason prompty.StreamStopReason) {
	t.Helper()
	// Arrange
	provider, out := memoryTracer(t)
	stream := prompty.NewStream(
		t.Context(),
		prompty.StreamNative,
		func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
			return func(yield func(*prompty.ResponseChunk, error) bool) {
				if reason == "" &&
					!yield(&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: prompty.OutcomeCompleted}, nil) {
					return
				}
				if yield(
					&prompty.ResponseChunk{
						Kind:  prompty.StreamUsage,
						Usage: prompty.Usage{TotalTokens: 9, Known: []prompty.UsageCounter{prompty.UsageTotal}},
					},
					nil,
				) &&
					reason == prompty.StreamStopCanceled {
					yield(nil, context.Canceled)
				}
			}
		},
	)
	manager := WrapResponseStreaming(
		responseStreamingFixture{&brokenRemoteResult{stream}},
		WithTracerProvider(provider),
	)
	// Act
	handle := manager.CreateStream(t.Context(), prompty.RemoteResponseRequest{})
	// Assert
	require.PanicsWithValue(t, privateField, func() {
		for range handle.Events() {
			if reason == prompty.StreamStopConsumer {
				break
			}
			if reason == prompty.StreamStopClosed {
				_ = handle.Close()
			}
		}
	})
	state := prompty.StreamCompleted
	if reason != "" {
		state = prompty.StreamCanceled
		require.Equal(t, reason, handle.Status().StopReason)
	}
	require.Equal(t, state, handle.Status().State)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.NotContains(t, fmt.Sprint(spans), privateField)
	attrs := spanAttributes(spans[0])
	require.Equal(t, codes.Error, spans[0].Status.Code)
	require.Equal(t, string(state), attrs["prompty.stream.state"])
	require.Equal(t, "caller_panic", attrs["error.type"])
	require.Equal(t, int64(9), attrs["prompty.usage.total_tokens"])
}
