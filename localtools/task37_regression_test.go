package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestToolExecutionScopeFailsBeforeAnyHandler(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		tools  []prompty.ToolDefinition
		forced string
		calls  []prompty.ContentPart
	}{
		{"outside", []prompty.ToolDefinition{{Name: "lookup"}}, "", []prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
			prompty.ToolCallPart{ID: "b", Name: "delete_all", Args: "{}"},
		}},
		{"empty scope", nil, "", []prompty.ContentPart{prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"}}},
		{"unknown tool", []prompty.ToolDefinition{{Name: "lookup"}}, "", []prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
			prompty.ToolCallPart{ID: "b", Name: "unknown", Args: "{}"},
		}},
		{"forced", []prompty.ToolDefinition{{Name: "lookup"}, {Name: "delete_all"}}, "lookup",
			[]prompty.ContentPart{prompty.ToolCallPart{ID: "a", Name: "delete_all", Args: "{}"}}},
		{"duplicate IDs", []prompty.ToolDefinition{{Name: "lookup"}}, "", []prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
		}},
		{"duplicate identity-only calls", []prompty.ToolDefinition{{Name: "lookup"}}, "", []prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup"},
			prompty.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"},
		}},
		{"duplicate delta calls", []prompty.ToolDefinition{{Name: "lookup"}}, "", []prompty.ContentPart{
			prompty.ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: "{"},
			prompty.ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: "}"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			invoked := 0
			reg := NewTypedToolRegistry()
			for _, name := range []string{"lookup", "delete_all"} {
				tool, err := NewTypedTool(name, func(_ context.Context, _ struct{}) (string, error) {
					invoked++
					return "fixture", nil
				})
				require.NoError(t, err)
				require.NoError(t, RegisterTool(reg, tool))
			}
			exec := prompty.SimplePrompt("fixture")
			exec.Tools, exec.ForcedTool = tc.tools, tc.forced
			invoker := &scriptedInvoker{
				generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
					return prompty.NewResponse(tc.calls), nil
				},
			}
			// Act.
			_, err := ExecuteWithTypedTools(context.Background(), invoker, exec, reg)
			// Assert.
			require.ErrorIs(t, err, prompty.ErrToolScope)
			require.Zero(t, invoked)
		})
	}
}
