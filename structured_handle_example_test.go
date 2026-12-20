package prompty_test

import (
	"context"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"

	p "github.com/skosovsky/prompty"
)

// Example for a single consumer. Only read status after iteration.
type streamTap struct {
	p.Invoker

	stream *p.Stream
}

func (t *streamTap) ExecuteStream(ctx context.Context, exec *p.PromptExecution, mode p.StreamMode) *p.Stream {
	t.stream = t.Invoker.ExecuteStream(ctx, exec, mode)
	return t.stream
}

type itemHandle struct {
	tap    *streamTap
	items  iter.Seq2[struct{}, error]
	cancel context.CancelFunc
}

func openItems(ctx context.Context, source p.Invoker, e *p.PromptExecution) *itemHandle {
	ctx, cancel := context.WithCancel(ctx)
	tap := &streamTap{Invoker: source}
	return &itemHandle{tap: tap, items: p.StreamStructuredOutput[struct{}](ctx, tap, e, p.StreamNative), cancel: cancel}
}

func (h *itemHandle) Items() iter.Seq2[struct{}, error] { return h.items }
func (h *itemHandle) Status() p.StreamStatus {
	if h.tap.stream == nil {
		return p.StreamStatus{State: p.StreamCreated}
	}
	return h.tap.stream.Status()
}
func (h *itemHandle) Close() { h.cancel() }

func compareItems(ctx context.Context, prototype, early bool) (int, p.StreamStatus, bool, error) {
	src := &auditSource{frames: []*p.ResponseChunk{
		auditDelta("A", "[{}"),
		{Kind: p.StreamFinish, Outcome: p.OutcomeRefusal},
		{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
	}}
	e := p.SimplePrompt("fixture")
	var items iter.Seq2[struct{}, error]
	var status func() p.StreamStatus
	if prototype {
		h := openItems(ctx, src, e)
		defer h.Close()
		items, status = h.Items(), h.Status
	} else {
		tap := &streamTap{Invoker: src}
		items = p.StreamStructuredOutput[struct{}](ctx, tap, e, p.StreamNative)
		status = func() p.StreamStatus { return tap.stream.Status() }
	}
	count := 0
	for _, err := range items {
		if err != nil {
			return count, status(), src.stopped, err
		}
		count++
		if early {
			break
		}
	}
	return count, status(), src.stopped, nil
}

func TestItemHandleExample(t *testing.T) {
	t.Parallel()
	for _, prototype := range []bool{false, true} {
		// Arrange
		ctx := t.Context()
		// Act
		n, status, stopped, err := compareItems(ctx, prototype, false)
		first, early, closed, earlyErr := compareItems(ctx, prototype, true)
		// Assert
		require.Equal(t, 1, n)
		require.ErrorIs(t, err, p.ErrResponseOutcome)
		require.True(t, stopped)
		require.Equal(t, p.StreamFailed, status.State)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.Equal(t, 1, first)
		require.NoError(t, earlyErr)
		require.True(t, closed)
		require.Equal(t, p.StreamCanceled, early.State)
	}
}

func BenchmarkItemHandle(b *testing.B) {
	for _, name := range []string{"iterator", "prototype"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				n, status, stopped, err := compareItems(b.Context(), name == "prototype", false)
				if n != 1 || err == nil || status.State != p.StreamFailed || !stopped {
					b.Fatal("invalid terminal")
				}
			}
		})
	}
}
