package localtools

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type countArgs struct {
	Count int64 `json:"count"`
}

func TestWholeBatchPreflightAndOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, second string
		ok           bool
	}{
		{"success", `{"count":2}`, true},
		{"overflow", `{"count":9223372036854775808}`, false},
		{"extra", `{"count":2,"x":1}`, false},
		{"nil", "null", false},
		{"wrong root", "[]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			registry := NewTypedToolRegistry()
			var seen []int64
			for _, name := range []string{"first", "second"} {
				tool, err := NewTypedTool(name, func(_ context.Context, args *countArgs) (int64, error) {
					seen = append(seen, args.Count)
					return args.Count, nil
				})
				require.NoError(t, err)
				require.NoError(t, RegisterTool(registry, tool))
				require.Error(t, RegisterTool(registry, tool))
			}
			exec := prompty.SimplePrompt("fixture")
			exec.Tools = registry.Definitions()
			model := &scriptedInvoker{
				generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
					return prompty.NewResponse([]prompty.ContentPart{
						prompty.ToolCallPart{ID: "z", Name: "first", Args: `{"count":9007199254740993}`},
						prompty.ToolCallPart{ID: "a", Name: "second", Args: tc.second},
					}), nil
				},
			}
			// Act
			history, err := ExecuteWithTypedTools(t.Context(), model, exec, registry)
			// Assert
			require.Len(t, exec.Messages, 1)
			if !tc.ok {
				require.Error(t, err)
				require.Empty(t, seen)
				require.Nil(t, history)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []int64{9007199254740993, 2}, seen)
			require.Len(t, history.Messages, 4)
			require.Equal(t, prompty.RoleAssistant, history.Messages[1].Role)
			for i, id := range []string{"z", "a"} {
				message := history.Messages[i+2]
				require.Equal(t, prompty.RoleTool, message.Role)
				part := message.Content[0].(prompty.ToolResultPart)
				require.Equal(t, id, part.ToolCallID)
				require.False(t, part.IsError)
				require.Equal(t, []string{"9007199254740993", "2"}[i], mustTextFromParts(t, part.Content))
			}
		})
	}
}

func TestRegistryHasNoDispatchPort(t *testing.T) {
	t.Parallel()
	// Arrange
	var tool *TypedTool[countArgs, int]
	registry := NewTypedToolRegistry()
	// Act
	_, exposed := reflect.TypeOf(registry).MethodByName("InvokeTool")
	err := RegisterTool(registry, tool)
	// Assert
	require.False(t, exposed)
	require.Error(t, err)
	require.Error(t, RegisterTool(registry, new(TypedTool[countArgs, int])))
	require.Empty(t, registry.Definitions())
}

func TestRegisteredFunctionSnapshot(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"cancel", "raw", "bytes", "nested", "invalid utf8", "null"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			marker := errors.New("stop")
			registry := NewTypedToolRegistry()
			calls := 0
			f, err := NewTypedTool("lookup", func(context.Context, struct{}) (any, error) {
				calls++
				switch scenario {
				case "cancel":
					cancel(marker)
				case "raw":
					return json.RawMessage{}, nil
				case "invalid utf8":
					return struct{ Value string }{Value: "\xff"}, nil
				case "nested":
					return struct{ Value json.RawMessage }{json.RawMessage(`{"x":1,"x":2}`)}, nil
				case "bytes":
					return []byte{}, nil
				}
				return json.RawMessage("null"), nil
			})
			require.NoError(t, err)
			require.NoError(t, RegisterTool(registry, f))
			other, err := NewTypedTool("other", func(context.Context, struct{}) (any, error) {
				t.Fatal("replaced registered function")
				return "unexpected", nil
			})
			require.NoError(t, err)
			*f = *other
			e := prompty.SimplePrompt("fixture")
			e.Tools = registry.Definitions()
			model := &scriptedInvoker{
				generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
					return prompty.NewResponse([]prompty.ContentPart{
						prompty.ToolCallPart{ID: "first", Name: "lookup", Args: "{}"},
						prompty.ToolCallPart{ID: "next", Name: "lookup", Args: "{}"},
					}), nil
				},
			}
			// Act
			history, err := ExecuteWithTypedTools(ctx, model, e, registry)
			// Assert
			if scenario == "null" {
				require.NoError(t, err)
				require.Equal(t, 2, calls)
				result := history.Messages[2].Content[0].(prompty.ToolResultPart)
				require.Equal(t, "null", mustTextFromParts(t, result.Content))
				return
			}
			var failed *CallError
			require.ErrorAs(t, err, &failed)
			require.Equal(t, "first", failed.ID)
			require.Equal(t, 1, calls)
			require.Nil(t, history)
			if scenario == "cancel" {
				require.ErrorIs(t, err, marker)
				require.ErrorIs(t, err, context.Canceled)
			}
		})
	}
}

type localModelFunc func(context.Context, *prompty.PromptExecution) (*prompty.Response, error)

func (f localModelFunc) Execute(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
	return f(ctx, exec)
}

func TestMissingInvoker(t *testing.T) {
	t.Parallel()
	// Arrange
	var invoker localModelFunc
	// Act
	history, err := ExecuteWithTypedTools(t.Context(), invoker, prompty.SimplePrompt("fixture"), NewTypedToolRegistry())
	// Assert
	require.Error(t, err)
	require.Nil(t, history)
}

type localValueCheck func(prompty.JSONDocument) error

func (f localValueCheck) ValidateJSON(doc prompty.JSONDocument) error { return f(doc) }

func TestDirectInvokeCanceledDuringDecode(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	marker, invalid := errors.New("canceled"), errors.New("invalid")
	tool, err := NewTypedTool("lookup", func(context.Context, struct{}) (int, error) {
		t.Fatal("unexpected handler invocation")
		return 0, nil
	})
	require.NoError(t, err)
	tool.validator = localValueCheck(func(prompty.JSONDocument) error { cancel(marker); return invalid })
	// Act
	_, err = tool.Invoke(ctx, "{}")
	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, marker)
	require.ErrorIs(t, err, invalid)
}

type limitedArgs struct {
	Count int `json:"count"`
}

func (limitedArgs) JSONSchema() prompty.JSONDocument {
	return prompty.JSONDocument(
		`{"type":"object","properties":{"count":{"type":"integer","maximum":15}},"required":["count"]}`,
	)
}

type duplicateLimits struct {
	Count int `json:"count"`
}

func (duplicateLimits) JSONSchema() prompty.JSONDocument {
	return prompty.JSONDocument(`{"type":"object","properties":{"count":{"maximum":15,"maximum":99}}}`)
}

func TestStrictTypedSchema(t *testing.T) {
	t.Parallel()
	// Arrange
	type nested struct {
		Item duplicateLimits `json:"item"`
	}
	// Act
	_, direct := NewTypedTool("direct", func(context.Context, duplicateLimits) (int, error) { return 0, nil })
	_, child := NewTypedTool("nested", func(context.Context, nested) (int, error) { return 0, nil })
	// Assert
	require.ErrorIs(t, direct, prompty.ErrSchemaUnsupported)
	require.ErrorIs(t, child, prompty.ErrSchemaUnsupported)
}

func TestExactArgumentNamesBeforeExecution(t *testing.T) {
	t.Parallel()
	// Arrange
	registry := NewTypedToolRegistry()
	called := 0
	tool, err := NewTypedTool(
		"limited",
		func(_ context.Context, a limitedArgs) (int, error) { called++; return a.Count, nil },
	)
	require.NoError(t, err)
	require.NoError(t, RegisterTool(registry, tool))
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = registry.Definitions()
	model := localModelFunc(func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
		return prompty.NewResponse([]prompty.ContentPart{
			prompty.ToolCallPart{ID: "first", Name: "limited", Args: `{"count":12}`},
			prompty.ToolCallPart{ID: "second", Name: "limited", Args: `{"count":12,"COUNT":21}`},
		}), nil
	})
	// Act
	history, err := ExecuteWithTypedTools(t.Context(), model, exec, registry)
	_, nestedErr := DecodeToolArgs[struct {
		Item limitedArgs `json:"item"`
	}](`{"item":{"count":12,"COUNT":21}}`)
	// Assert
	require.Error(t, err)
	require.Error(t, nestedErr)
	require.Zero(t, called)
	require.Nil(t, history)
}
