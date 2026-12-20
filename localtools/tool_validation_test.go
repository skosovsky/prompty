package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestExecuteWithTypedTools_ValidToolCallInvokesHandler(t *testing.T) {
	t.Parallel()

	var invoked bool
	tool, err := NewTypedTool("lookup", func(_ context.Context, _ struct{}) (string, error) {
		invoked = true
		return "ok", nil
	})
	require.NoError(t, err)

	reg := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(reg, tool))

	callNum := 0
	invoker := &scriptedInvoker{
		generate: func(_ context.Context, _ *prompty.PromptExecution) (*prompty.Response, error) {
			callNum++
			return prompty.NewResponse([]prompty.ContentPart{
				prompty.ToolCallPart{ID: "tool-1", Name: "lookup", Args: `{}`},
			}), nil
		},
	}

	exec := prompty.SimplePrompt("hi")
	exec.Tools = reg.Definitions()
	result, err := ExecuteWithTypedTools(
		context.Background(),
		invoker,
		exec,
		reg,
	)
	require.NoError(t, err)
	require.True(t, invoked)
	require.NotNil(t, result)
	assert.Equal(t, 1, callNum)
	require.Len(t, result.Messages, 3)
	assert.Equal(t, prompty.RoleTool, result.Messages[2].Role)
}

func TestExecuteWithTypedTools_PlainTextResponseReturnsImmediately(t *testing.T) {
	t.Parallel()

	invoker := &scriptedInvoker{
		generate: func(_ context.Context, _ *prompty.PromptExecution) (*prompty.Response, error) {
			return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "plain text"}}), nil
		},
	}

	result, err := ExecuteWithTypedTools(
		context.Background(),
		invoker,
		prompty.SimplePrompt("hi"),
		NewTypedToolRegistry(),
	)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Len(t, result.Messages, 2)
}

func TestExecuteWithTypedTools_NilValidatorWithToolCall(t *testing.T) {
	t.Parallel()

	invoker := &scriptedInvoker{
		generate: func(_ context.Context, _ *prompty.PromptExecution) (*prompty.Response, error) {
			return prompty.NewResponse([]prompty.ContentPart{
				prompty.ToolCallPart{ID: "tool-1", Name: "lookup", Args: `{}`},
			}), nil
		},
	}

	_, err := ExecuteWithTypedTools(context.Background(), invoker, prompty.SimplePrompt("hi"), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "registry are required")
}

func TestTypedGreetingScope(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"greet", "admin"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			var calls []string
			tool, err := NewTypedTool("greet", func(_ context.Context, args greetArgs) (string, error) {
				calls = append(calls, args.Name)
				return "ok", nil
			})
			require.NoError(t, err)
			registry := NewTypedToolRegistry()
			require.NoError(t, RegisterTool(registry, tool))
			execution := prompty.SimplePrompt("hi")
			execution.Tools = registry.Definitions()
			allowed := prompty.ToolManifestFromDefinition(execution.Tools[0])
			execution, err = execution.WithToolScope(prompty.ToolScope{Allowed: []prompty.ToolManifest{allowed}})
			require.NoError(t, err)
			admin, err := NewTypedTool("admin", func(_ context.Context, args greetArgs) (string, error) {
				calls = append(calls, "admin:"+args.Name)
				return "denied", nil
			})
			require.NoError(t, err)
			require.NoError(t, RegisterTool(registry, admin))
			expanded := execution.Clone()
			expanded.Tools = registry.Definitions()
			invoker := &scriptedInvoker{
				generate: func(_ context.Context, input *prompty.PromptExecution) (*prompty.Response, error) {
					require.Equal(t, execution.ToolScope(), input.ToolScope())
					return prompty.NewResponse(
						[]prompty.ContentPart{prompty.ToolCallPart{ID: "tool-1", Name: name, Args: `{"name":"Ada"}`}},
					), nil
				},
			}

			// Act.
			expansionErr := prompty.ValidateExecutionToolScope(expanded)
			result, err := ExecuteWithTypedTools(t.Context(), invoker, execution, registry)

			// Assert.
			require.NotNil(t, execution.ToolScope())
			require.ErrorIs(t, expansionErr, prompty.ErrToolScope)
			if name != "greet" {
				require.ErrorIs(t, err, prompty.ErrToolScope)
				require.Empty(t, calls)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{"Ada"}, calls)
			require.Len(t, result.Messages, 3)
			message := result.Messages[2]
			require.Equal(t, prompty.RoleTool, message.Role)
			require.Len(t, message.Content, 1)
			part, ok := message.Content[0].(prompty.ToolResultPart)
			require.True(t, ok)
			require.Equal(t, "tool-1", part.ToolCallID)
		})
	}
}
