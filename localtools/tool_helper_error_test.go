package localtools

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestOneShotOrdinaryErrorStopsAdmittedBatch(t *testing.T) {
	t.Parallel()
	// Arrange: a typed error, no cancellation or lifecycle policy.
	cause := errors.New("handler failed")
	failure := &fs.PathError{Op: "lookup", Path: "caller-owned", Err: cause}
	var effects []string
	first, err := NewTypedTool("first", func(_ context.Context, _ struct{}) (string, error) {
		effects = append(effects, "first")
		return "partial", failure
	})
	require.NoError(t, err)
	second, err := NewTypedTool("second", func(_ context.Context, _ struct{}) (string, error) {
		effects = append(effects, "second")
		return "done", nil
	})
	require.NoError(t, err)
	registry := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(registry, first))
	require.NoError(t, RegisterTool(registry, second))
	execution := prompty.SimplePrompt("lookup")
	execution.Tools = registry.Definitions()
	invoker := &scriptedInvoker{generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
		return prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{ID: "one", Name: "first", Args: `{}`},
			prompty.ToolCallPart{ID: "two", Name: "second", Args: `{}`}}), nil
	}}
	// Act.
	updated, err := ExecuteWithTypedTools(t.Context(), invoker, execution, registry)
	// Assert.
	require.ErrorIs(t, err, cause)
	var typed *fs.PathError
	require.ErrorAs(t, err, &typed)
	require.Same(t, failure, typed)
	var failed *CallError
	require.ErrorAs(t, err, &failed)
	require.Equal(t, "one", failed.ID)
	require.Equal(t, "first", failed.Name)
	require.NotContains(t, err.Error(), cause.Error())
	require.Equal(t, []string{"first"}, effects)
	require.Nil(t, updated)
	require.Len(t, execution.Messages, 1)
}
