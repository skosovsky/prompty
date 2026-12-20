package prompty

import (
	"context"

	"iter"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type scriptedInvoker struct {
	generate       func(context.Context, *PromptExecution) (*Response, error)
	generateStream func(context.Context, *PromptExecution) iter.Seq2[*ResponseChunk, error]
}

func fixtureStreamKind(finished bool) StreamEventKind {
	if finished {
		return StreamFinish
	}
	return StreamDelta
}

func (s *scriptedInvoker) Execute(ctx context.Context, exec *PromptExecution) (*Response, error) {
	if s.generate == nil {
		return nil, nil //nolint:nilnil // Test invoker models an empty successful provider response.
	}
	return s.generate(ctx, exec)
}

func (s *scriptedInvoker) ExecuteStream(ctx context.Context, exec *PromptExecution, mode StreamMode) *Stream {
	return NewStream(ctx, mode, func(ctx context.Context) iter.Seq2[*ResponseChunk, error] {
		if s.generateStream != nil {
			return s.generateStream(ctx, exec)
		}
		return func(yield func(*ResponseChunk, error) bool) {
			resp, err := s.Execute(ctx, exec)
			if err != nil {
				yield(nil, err)
				return
			}
			if resp == nil {
				yield(nil, nil)
				return
			}
			yield(&ResponseChunk{
				Identity: StreamIdentity{MessageID: "", PartIDs: fixtureCompletePartIDs(len(resp.Content))},
				Content:  cloneContentParts(resp.Content), Usage: resp.Usage,
				Kind: StreamFinish, Outcome: resp.Outcome,
			}, nil)
		}
	})
}

// The scripted sync-result source emits one complete frame, not correlated deltas.
func fixtureCompletePartIDs(count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = "result:" + strconv.Itoa(i)
	}
	return ids
}

type acceptCalls struct{}

func (acceptCalls) ValidateToolCall(string, string) error { return nil }

type stubValidator struct{ validate func(string, string) error }

func (s stubValidator) ValidateToolCall(name, raw string) error { return s.validate(name, raw) }

func mustTextFromParts(t *testing.T, parts []ContentPart) string {
	t.Helper()
	text, err := StrictTextFromParts(parts)
	require.NoError(t, err)
	return text
}

func collectSeq[T any](seq iter.Seq2[T, error]) ([]T, error) {
	var out []T
	for item, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, item)
	}
	return out, nil
}
