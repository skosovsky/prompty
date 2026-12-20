package prompty

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type chainStep struct {
	Invoker

	name   string
	events *string
	deny   error
}

func (s chainStep) Execute(ctx context.Context, _ *PromptExecution) (*Response, error) {
	*s.events += s.name
	defer func() { *s.events += "/" + s.name }()
	if s.deny != nil {
		return nil, s.deny
	}
	return s.Invoker.Execute(ctx, SimplePrompt(s.name))
}

func TestChain(t *testing.T) {
	t.Parallel()
	for _, denied := range []error{nil, errors.New("blocked")} {
		// Arrange.
		var events, received string
		calls := 0
		base := &scriptedInvoker{generate: func(_ context.Context, e *PromptExecution) (*Response, error) {
			calls++
			text, err := e.Text(true)
			received = text
			return NewResponse([]ContentPart{TextPart{Text: "ok"}}), err
		}}
		step := func(name string, deny error) Middleware {
			return func(next Invoker) Invoker { return chainStep{next, name, &events, deny} }
		}
		client := Chain(base, step("A", nil), step("B", denied))
		// Act.
		result, err := GenerateText(t.Context(), client, "q")
		// Assert.
		require.Equal(t, "AB/B/A", events)
		if denied != nil {
			require.ErrorIs(t, err, denied)
			require.Empty(t, result)
			require.Zero(t, calls)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, "ok", result)
		require.Equal(t, "B", received)
		require.Equal(t, 1, calls)
	}
}
