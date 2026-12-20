package prompty

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdmitToolCalls_InvalidToolCallReturnsToolCallError(t *testing.T) {
	t.Parallel()

	callNum := 0
	invoker := &scriptedInvoker{
		generate: func(_ context.Context, exec *PromptExecution) (*Response, error) {
			callNum++
			require.Len(t, exec.Messages, 1)
			return NewResponse([]ContentPart{
				TextPart{Text: "Calling tool"},
				ToolCallPart{ID: "tool-1", Name: "lookup", Args: `{"city":1}`},
			}), nil
		},
	}

	exec := SimplePrompt("hi")
	exec.Tools = []ToolDefinition{{Name: "lookup"}}
	response, modelErr := invoker.Execute(t.Context(), exec)
	require.NoError(t, modelErr)
	result, err := AdmitToolCalls(t.Context(), exec, response,
		stubValidator{
			validate: func(name string, argsJSON string) error {
				assert.Equal(t, "lookup", name)
				assert.JSONEq(t, `{"city":1}`, argsJSON)
				return errors.New("city must be a string")
			},
		},
	)
	require.Error(t, err)
	require.Nil(t, result)
	assert.Equal(t, 1, callNum)

	assert.Len(t, exec.Messages, 1)

	var toolErr *ToolCallError
	require.ErrorAs(t, err, &toolErr)
	require.NotNil(t, toolErr.RawAssistantMessage)
	assert.Equal(t, RoleAssistant, toolErr.RawAssistantMessage.Role)
	require.Len(t, toolErr.ToolResults, 1)
	part := toolErr.ToolResults[0].(ToolResultPart)
	assert.Equal(t, "tool-1", part.ToolCallID)
	assert.Equal(t, "lookup", part.Name)
	assert.True(t, part.IsError)
	assert.Equal(t, "Tool arguments failed validation.", part.Content[0].(TextPart).Text)
}

func TestAdmitToolCalls_MultipleInvalidToolCallsReturnAllResults(t *testing.T) {
	t.Parallel()

	invoker := &scriptedInvoker{
		generate: func(_ context.Context, _ *PromptExecution) (*Response, error) {
			return NewResponse([]ContentPart{
				ToolCallPart{ID: "tool-1", Name: "lookup", Args: `{}`},
				ToolCallPart{ID: "tool-2", Name: "weather", Args: `{}`},
			}), nil
		},
	}

	exec := SimplePrompt("hi")
	exec.Tools = []ToolDefinition{{Name: "lookup"}, {Name: "weather"}}
	response, modelErr := invoker.Execute(t.Context(), exec)
	require.NoError(t, modelErr)
	result, err := AdmitToolCalls(t.Context(), exec, response,
		stubValidator{
			validate: func(name string, _ string) error {
				return errors.New(name + " invalid")
			},
		},
	)
	require.Error(t, err)
	require.Nil(t, result)

	var toolErr *ToolCallError
	require.ErrorAs(t, err, &toolErr)
	require.Len(t, toolErr.ToolResults, 2)
	assert.Equal(
		t,
		"Tool arguments failed validation.",
		toolErr.ToolResults[0].(ToolResultPart).Content[0].(TextPart).Text,
	)
	assert.Equal(
		t,
		"Tool arguments failed validation.",
		toolErr.ToolResults[1].(ToolResultPart).Content[0].(TextPart).Text,
	)
}
