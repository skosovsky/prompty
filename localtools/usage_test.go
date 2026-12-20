package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestToolHelperRejectsMalformedUsageBeforeHandler(t *testing.T) {
	t.Parallel()
	// Arrange.
	invoked := 0
	tool, err := NewTypedTool("fn", func(_ context.Context, _ struct{}) (string, error) {
		invoked++
		return "fixture", nil
	})
	require.NoError(t, err)
	registry := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(registry, tool))
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = registry.Definitions()
	invoker := &scriptedInvoker{generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
		response := prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{ID: "a", Name: "fn", Args: `{}`}})
		response.Usage = prompty.Usage{Mode: "invalid"}
		return response, nil
	}}
	// Act.
	_, err = ExecuteWithTypedTools(context.Background(), invoker, exec, registry)
	// Assert.
	require.ErrorIs(t, err, prompty.ErrUsage)
	require.Zero(t, invoked)
}
