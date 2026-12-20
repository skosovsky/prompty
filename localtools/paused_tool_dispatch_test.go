package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestPausedOutcomeDoesNotAuthorizeTypedHandlers(t *testing.T) {
	t.Parallel()
	// Arrange: even a valid-looking local call cannot turn a paused operation into tool dispatch.
	handlers := 0
	tool, err := NewTypedTool(
		"greet",
		func(context.Context, greetArgs) (string, error) { handlers++; return "hi", nil },
	)
	require.NoError(t, err)
	registry := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(registry, tool))
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = registry.Definitions()
	invoker := &scriptedInvoker{generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
		response := prompty.NewResponse(
			[]prompty.ContentPart{prompty.ToolCallPart{ID: "call", Name: "greet", Args: `{"name":"Ada"}`}},
		)
		response.Outcome, response.FinishReason = prompty.OutcomePaused, "pause_turn"
		return response, nil
	}}
	// Act.
	result, err := ExecuteWithTypedTools(t.Context(), invoker, exec, registry)
	// Assert: the response remains available for caller policy, and the execution is unchanged.
	require.ErrorIs(t, err, prompty.ErrResponseOutcome)
	var dispatch *prompty.ToolDispatchError
	require.ErrorAs(t, err, &dispatch)
	require.Equal(t, prompty.OutcomePaused, dispatch.Response.Outcome)
	require.Zero(t, handlers)
	require.Nil(t, result)
}
