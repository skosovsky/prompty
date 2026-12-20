package otelprompty

import (
	"context"
	"errors"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type changingCauseError struct{ calls int }

func (*changingCauseError) Error() string { return "failure" }

func (e *changingCauseError) Unwrap() error {
	e.calls++
	if e.calls == 1 {
		panic("inspection")
	}
	return context.Canceled
}

func TestStreamInspectionFailureIsFinal(t *testing.T) {
	t.Parallel()
	// Arrange
	tp, out := memoryTracer(t)
	cause := new(changingCauseError)
	source := func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		return func(yield func(*prompty.ResponseChunk, error) bool) { yield(nil, cause) }
	}
	stream := prompty.NewStream(t.Context(), prompty.StreamNative, source)
	invoker := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{stream: stream})

	// Act
	observed := invoker.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	var terminal error
	for _, err := range observed.Events() {
		terminal = err
	}

	// Assert
	require.ErrorIs(t, terminal, cause)
	require.Equal(t, 1, cause.calls)
	require.Equal(t, prompty.StreamFailed, stream.Status().State)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, operationFailure, spanAttributes(spans[0])["error.type"])
}

func TestCaptureCancellationAfterInspectionFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	tp, out := memoryTracer(t)
	cause := new(changingCauseError)
	source := func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		return func(yield func(*prompty.ResponseChunk, error) bool) { yield(nil, cause) }
	}
	record := prompty.WithStreamCaptureObserver(
		func(context.Context, prompty.StreamStatus, error) (*prompty.CaptureReport, error) {
			return nil, context.Canceled
		},
	)
	stream := prompty.NewStream(t.Context(), prompty.StreamNative, source, record)
	invoker := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{stream: stream})
	// Act
	observed := invoker.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range observed.Events() {
	}
	// Assert
	require.Equal(t, 1, cause.calls)
	require.Equal(t, prompty.StreamCanceled, stream.Status().State)
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, "cancellation", spanAttributes(spans[0])["error.type"])
}

type diagnosticPanicError struct{ attempts int }

func (*diagnosticPanicError) Error() string { return privateField }
func (e *diagnosticPanicError) Is(target error) bool {
	if target != prompty.ErrCapture && target != prompty.ErrCaptureUnsupported {
		return false
	}
	e.attempts++
	if e.attempts == 1 {
		panic(privateField)
	}
	return true
}
func TestIndependentFailureStopsDiagnosticInspection(t *testing.T) {
	// Arrange.
	tp, out := memoryTracer(t)
	failure := new(diagnosticPanicError)
	source := func(context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		return func(yield func(*prompty.ResponseChunk, error) bool) { yield(nil, failure) }
	}
	observer := prompty.WithStreamCaptureObserver(
		func(context.Context, prompty.StreamStatus, error) (*prompty.CaptureReport, error) {
			return nil, errors.New("independent failure")
		},
	)
	stream := prompty.NewStream(t.Context(), prompty.StreamNative, source, observer)
	inv := WithTracing(WithTracerProvider(tp))(identityInvokerFixture{stream: stream})
	// Act.
	observed := inv.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range observed.Events() {
	}
	// Assert.
	spans := out.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, 1, failure.attempts)
	require.Equal(t, operationFailure, spanAttributes(spans[0])["error.type"])
	require.Equal(t, prompty.StreamFailed, observed.Status().State)
	require.ErrorIs(t, observed.Status().Err, failure)
}
