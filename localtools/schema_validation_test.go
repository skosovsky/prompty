package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestToolBatchUsesOriginalExecutionSchemasBeforeAnyHandler(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"value":1}`, `{}`, `{"value":null}`} {
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			// Arrange: typed registry allows integers; execution requires minimum 10.
			type input struct {
				Value int `json:"value"`
			}
			invoked := 0
			registry := NewTypedToolRegistry()
			tool, err := NewTypedTool(
				"lookup",
				func(_ context.Context, _ input) (string, error) { invoked++; return "fixture", nil },
			)
			require.NoError(t, err)
			require.NoError(t, RegisterTool(registry, tool))
			exec := prompty.SimplePrompt("fixture")
			exec.Tools = []prompty.ToolDefinition{{Name: "lookup", Parameters: prompty.JSONDocument(
				`{"type":"object","properties":{"value":{"type":"integer","minimum":10}},"required":["value"]}`)}}
			invoker := &scriptedInvoker{
				generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
					return prompty.NewResponse([]prompty.ContentPart{
						prompty.ToolCallPart{ID: "first", Name: "lookup", Args: `{"value":10}`},
						prompty.ToolCallPart{ID: "second", Name: "lookup", Args: raw},
					}), nil
				},
			}
			// Act.
			_, executionErr := ExecuteWithTypedTools(context.Background(), invoker, exec, registry)
			// Assert: a valid earlier sibling also remains unexecuted.
			require.ErrorIs(t, executionErr, prompty.ErrSchemaMismatch)
			require.Zero(t, invoked)
		})
	}
}

func TestUnsupportedToolSchemaStopsBeforeInvocation(t *testing.T) {
	t.Parallel()
	// Arrange.
	called := false
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = []prompty.ToolDefinition{
		{Name: "lookup", Parameters: prompty.JSONDocument(`{"$ref":"https://fixture.invalid/not-provided"}`)},
	}
	invoker := &scriptedInvoker{generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
		called = true
		return prompty.NewResponse(nil), nil
	}}
	// Act.
	_, err := ExecuteWithTypedTools(context.Background(), invoker, exec, NewTypedToolRegistry())
	// Assert.
	require.ErrorIs(t, err, prompty.ErrSchemaUnsupported)
	require.False(t, called)
}
