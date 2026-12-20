package prompty

import (
	"context"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStreamFinalizerRunsAfterUsageAndAssemblyOnIsolatedResult(t *testing.T) {
	t.Parallel()
	// Arrange.
	sourceEnded := false
	finalized := 0
	stream := NewStream(context.Background(), StreamNative, func(context.Context) iter.Seq2[*ResponseChunk, error] {
		return func(yield func(*ResponseChunk, error) bool) {
			for _, event := range []*ResponseChunk{
				{Identity: StreamIdentity{MessageID: "", PartIDs: []string{"tool:a"}}, Kind: StreamDelta, Content: []ContentPart{ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: `{"x":`}}},
				{Identity: StreamIdentity{MessageID: "", PartIDs: []string{"tool:a"}}, Kind: StreamDelta, Content: []ContentPart{ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: `1}`}}},
				{Kind: StreamFinish, Outcome: OutcomeToolCalls},
				{Kind: StreamUsage, Usage: Usage{TotalTokens: 9, Known: []UsageCounter{UsageTotal}, Mode: UsageCumulative}},
			} {
				if !yield(event, nil) {
					return
				}
			}
			sourceEnded = true
		}
	}, WithStreamFinalizer(func(_ context.Context, response *Response) error {
		finalized++
		require.True(t, sourceEnded)
		require.Equal(t, 9, response.Usage.TotalTokens)
		require.Len(t, response.Content, 1)
		call := response.Content[0].(ToolCallPart)
		require.Empty(t, call.ArgsChunk)
		require.JSONEq(t, `{"x":1}`, call.Args)
		response.Content[0] = TextPart{Text: "mutated snapshot"}
		return ErrSchemaMismatch
	}))
	// Act.
	terminals := 0
	for event, err := range stream.Events() {
		if event.Kind == StreamTerminal {
			terminals++
			require.ErrorIs(t, err, ErrSchemaMismatch)
		}
	}
	// Assert.
	require.Equal(t, 1, finalized)
	require.Equal(t, 1, terminals)
	status := stream.Status()
	require.Equal(t, StreamFailed, status.State)
	require.Equal(t, 9, status.Result.Usage.TotalTokens)
	require.IsType(t, ToolCallPart{}, status.Result.Content[0])
}

func TestCloseCancelsFinalizerWithoutHoldingStatusLock(t *testing.T) {
	t.Parallel()
	// Arrange.
	entered := make(chan struct{})
	done := make(chan struct{})
	terminals := 0
	stream := NewStream(context.Background(), StreamNative, func(context.Context) iter.Seq2[*ResponseChunk, error] {
		return func(yield func(*ResponseChunk, error) bool) {
			yield(&ResponseChunk{Kind: StreamFinish, Outcome: OutcomeCompleted}, nil)
		}
	}, WithStreamFinalizer(func(ctx context.Context, _ *Response) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}))
	go func() {
		defer close(done)
		for event := range stream.Events() {
			if event.Kind == StreamTerminal {
				terminals++
			}
		}
	}()
	// Act.
	<-entered
	require.Equal(t, StreamRunning, stream.Status().State)
	require.NoError(t, stream.Close())
	<-done
	// Assert.
	require.Equal(t, StreamCanceled, stream.Status().State)
	require.ErrorIs(t, stream.Status().Err, context.Canceled)
	require.Equal(t, 1, terminals)
}

func TestMaterializeCannotRewriteCanceledPartialResult(t *testing.T) {
	t.Parallel()
	// Arrange: cancellation wins before EOF materialization takes the status lock.
	stream := NewStream(context.Background(), StreamNative, nil)
	require.NoError(t, stream.begin())
	for _, chunk := range []string{`{"x":`, `1}`} {
		require.NoError(
			t,
			stream.accumulateFrame(&ResponseChunk{Identity: StreamIdentity{MessageID: "", PartIDs: []string{"tool:a"}},
				Kind: StreamDelta, Content: []ContentPart{ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: chunk}},
			}, liveFrame),
		)
	}
	require.NoError(t, stream.Close())
	before := stream.Status()
	// Act.
	err := stream.materialize()
	// Assert.
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, before, stream.Status())
	require.Len(t, stream.Status().Result.Content, 2)
}

type brokenClassificationError struct{}

func (*brokenClassificationError) Error() string { return "failed finalizer" }
func (*brokenClassificationError) Unwrap() error { panic("broken hook") }

func TestStreamFinalizerClassificationFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []StreamMode{StreamNative, StreamBuffered} {
		for _, cancelled := range []bool{false, true} {
			checkFinalizerClassification(t, mode, cancelled)
		}
	}
}
func checkFinalizerClassification(t *testing.T, mode StreamMode, cancelled bool) {
	t.Helper()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	failure := new(brokenClassificationError)
	stream := NewStream(ctx, mode, func(context.Context) iter.Seq2[*ResponseChunk, error] {
		return func(yield func(*ResponseChunk, error) bool) {
			if yield(&ResponseChunk{Kind: StreamFinish, Outcome: OutcomeCompleted}, nil) {
				yield(
					&ResponseChunk{
						Kind:  StreamUsage,
						Usage: Usage{TotalTokens: 9, Known: []UsageCounter{UsageTotal}},
					},
					nil,
				)
			}
		}
	}, WithStreamFinalizer(func(context.Context, *Response) error {
		if cancelled {
			cancel()
		}
		return failure
	}))
	// Act
	terminals := 0
	var terminalErr error
	for event, err := range stream.Events() {
		if event.Kind == StreamTerminal {
			terminals++
			terminalErr = err
		}
	}
	cancel()
	// Assert
	require.Equal(t, 1, terminals)
	require.ErrorIs(t, terminalErr, failure)
	require.Equal(t, 9, stream.Status().Result.Usage.TotalTokens)
	want := StreamFailed
	if cancelled {
		want = StreamCanceled
	}
	require.Equal(t, want, stream.Status().State)
}

type pausedClassificationError struct {
	entered chan struct{}
	resume  chan struct{}
}

func (*pausedClassificationError) Error() string { return "classification paused" }
func (e *pausedClassificationError) Is(error) bool {
	close(e.entered)
	<-e.resume
	panic("classification failed")
}

func TestStreamCancelWhileClassifying(t *testing.T) {
	t.Parallel()
	for _, mode := range []StreamMode{StreamNative, StreamBuffered} {
		for _, closeHandle := range []bool{false, true} {
			checkCancelWhileClassifying(t, mode, closeHandle)
		}
	}
}

func checkCancelWhileClassifying(t *testing.T, mode StreamMode, closeHandle bool) {
	t.Helper()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	failure := &pausedClassificationError{entered: make(chan struct{}), resume: make(chan struct{})}
	stream := ErrorStream(ctx, mode, failure)
	done := make(chan struct{})
	var terminal error
	// Act
	go func() {
		defer close(done)
		for frame, err := range stream.Events() {
			if frame.Kind == StreamTerminal {
				terminal = err
			}
		}
	}()
	select {
	case <-failure.entered:
	case <-done:
		t.Fatal("classification was skipped")
	}
	want := StreamStopCanceled
	if closeHandle {
		want = StreamStopClosed
		require.NoError(t, stream.Close())
	} else {
		cancel(ErrStreamMode)
	}
	close(failure.resume)
	<-done
	// Assert
	require.ErrorIs(t, terminal, context.Canceled)
	require.ErrorIs(t, terminal, failure)
	if !closeHandle {
		require.ErrorIs(t, terminal, ErrStreamMode)
	}
	require.Equal(t, StreamCanceled, stream.Status().State)
	require.Equal(t, want, stream.Status().StopReason)
}

type brokenCancelCauseError struct{}

func (*brokenCancelCauseError) Error() string { return "canceled by caller" }

func (*brokenCancelCauseError) Is(error) bool { panic("inspection") }

func TestCancellationCausePreservesProtocolMarker(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cause := new(brokenCancelCauseError)
	stream := NewStream(
		ctx,
		StreamNative,
		nil,
		WithStreamCaptureObserver(func(context.Context, StreamStatus, error) (*CaptureReport, error) {
			cancel(cause)
			report := validFixtureCaptureReport()
			return &report, nil
		}),
	)

	// Act
	var terminal error
	for _, err := range stream.Events() {
		terminal = err
	}

	// Assert
	require.ErrorIs(t, terminal, context.Canceled)
	require.ErrorIs(t, terminal, ErrStreamProtocol)
	require.ErrorIs(t, terminal, cause)
	require.Equal(t, StreamCanceled, stream.Status().State)
}
