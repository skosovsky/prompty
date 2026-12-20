package prompty_test

import (
	"context"
	"iter"
	"testing"

	"github.com/stretchr/testify/require"

	p "github.com/skosovsky/prompty"
)

func TestStreamFailurePrefixShape(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := p.NewStream(ctx, p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(func(*p.ResponseChunk, error) bool) { cancel() }
	}, p.WithStreamFailurePrefix(func() *p.ResponseChunk {
		frame := new(p.ResponseChunk)
		frame.Kind = p.StreamUsage
		frame.Content = []p.ContentPart{p.TextPart{Text: "unexpected"}}
		frame.Identity.PartIDs = []string{"prefix:0"}
		return frame
	}))
	// Act
	for range s.Events() {
	}
	// Assert
	require.ErrorIs(t, s.Status().Err, p.ErrStreamProtocol)
	require.Empty(t, s.Status().Result.Content)
}

func TestStreamFailurePrefixMeter(t *testing.T) {
	t.Parallel()
	for _, start := range []bool{true, false} {
		// Arrange
		ctx, cancel := context.WithCancel(t.Context())
		s := p.NewStream(ctx, p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
			return func(yield func(*p.ResponseChunk, error) bool) {
				defer cancel()
				if start {
					c := new(p.ResponseChunk)
					c.Kind, c.Usage.Mode, c.Usage.TotalTokens = p.StreamStart, p.UsageCumulative, 12
					yield(c, nil)
				}
			}
		}, p.WithStreamFailurePrefix(func() *p.ResponseChunk {
			c := new(p.ResponseChunk)
			c.Kind, c.Usage.Mode, c.Usage.TotalTokens = p.StreamUsage, p.UsageCumulative, 5
			if !start {
				c.Usage.Known = []p.UsageCounter{p.UsageTotal, p.UsageTotal}
			}
			return c
		}))
		// Act
		for range s.Events() {
		}
		status := s.Status()
		cancel()
		// Assert
		require.ErrorIs(t, status.Err, context.Canceled)
		if start {
			require.Equal(t, 12, status.Result.Usage.TotalTokens)
		} else {
			require.Zero(t, status.Result.Usage.TotalTokens)
			require.ErrorIs(t, status.Err, p.ErrUsage)
		}
	}
}
