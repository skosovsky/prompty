package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type greetArgs struct {
	Name string `json:"name"`
}

func TestDecodeToolArgs_RejectsTrailingJSON(t *testing.T) {
	t.Parallel()
	_, err := DecodeToolArgs[greetArgs](`{"name":"Ada"}{"extra":1}`)
	require.Error(t, err)
}

func TestDecodeToolArgs_DisallowUnknownFields(t *testing.T) {
	t.Parallel()
	_, err := DecodeToolArgs[greetArgs](`{"name":"Ada","extra":1}`)
	require.Error(t, err)
}

func TestTypedToolRegistry_ValidateToolCall(t *testing.T) {
	t.Parallel()
	tool, err := NewTypedTool("greet", func(_ context.Context, a greetArgs) (string, error) {
		return "hi " + a.Name, nil
	})
	require.NoError(t, err)

	reg := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(reg, tool))
	require.NoError(t, reg.ValidateToolCall("greet", `{"name":"Bob"}`))
	assert.Len(t, reg.Definitions(), 1)
}

func TestTypedToolRegistry_ValidateDoesNotInvokeHandler(t *testing.T) {
	t.Parallel()
	var invoked bool
	tool, err := NewTypedTool("greet", func(_ context.Context, a greetArgs) (string, error) {
		invoked = true
		return "hi " + a.Name, nil
	})
	require.NoError(t, err)

	reg := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(reg, tool))
	require.NoError(t, reg.ValidateToolCall("greet", `{"name":"Bob"}`))
	assert.False(t, invoked, "ValidateToolCall must not run the handler")
}

func TestTypedToolRegistry_Prepare(t *testing.T) {
	t.Parallel()
	tool, err := NewTypedTool("greet", func(_ context.Context, a greetArgs) (string, error) {
		return "hi " + a.Name, nil
	})
	require.NoError(t, err)

	reg := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(reg, tool))
	out, err := runRegistered(context.Background(), reg, "greet", `{"name":"Ada"}`)
	require.NoError(t, err)
	assert.JSONEq(t, `"hi Ada"`, string(out))
}

func TestEncodeToolResult_RejectsInvalidJSONBytes(t *testing.T) {
	t.Parallel()
	_, err := encodeToolResult([]byte(`{bad`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not valid JSON")
}

func TestTypedToolRegistry_Prepare_RejectsUnknownFields(t *testing.T) {
	t.Parallel()
	tool, err := NewTypedTool("greet", func(_ context.Context, _ greetArgs) (string, error) {
		return "hi", nil
	})
	require.NoError(t, err)

	reg := NewTypedToolRegistry()
	require.NoError(t, RegisterTool(reg, tool))
	_, err = runRegistered(context.Background(), reg, "greet", `{"name":"Ada","extra":1}`)
	require.Error(t, err)
}

type malformedDTO struct {
	Count int `json:"count"`
}

func (malformedDTO) JSONSchema() prompty.JSONDocument { return prompty.JSONDocument(`{"type":`) }

type constrainedInt int

func (constrainedInt) JSONSchema() prompty.JSONDocument {
	return prompty.JSONDocument(`{"type":"integer","const":42}`)
}

func TestBindingRejectsInvalidDeclaredSchema(t *testing.T) {
	t.Parallel()
	// Arrange
	type quoted struct {
		Count constrainedInt `json:"count,string"`
	}
	// Act
	_, malformed := NewTypedTool("count", func(context.Context, malformedDTO) (string, error) { return "", nil })
	_, unsupported := NewTypedTool("count", func(context.Context, quoted) (string, error) { return "", nil })
	// Assert
	require.Error(t, malformed)
	require.ErrorIs(t, unsupported, prompty.ErrSchemaUnsupported)
}

type handlerInspectionError struct{}

func (*handlerInspectionError) Error() string { return "handler" }
func (*handlerInspectionError) Is(error) bool { panic("inspection") }

func TestIndependentCancellationDuringInvoke(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stop := assert.AnError
	failure := new(handlerInspectionError)
	tool, err := NewTypedTool("fixture", func(context.Context, struct{}) (string, error) {
		cancel(stop)
		return "", failure
	})
	require.NoError(t, err)
	// Act
	_, err = tool.Invoke(ctx, "{}")
	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, stop)
	require.ErrorIs(t, err, failure)
}
