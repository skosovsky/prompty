package localtools

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestToolAssemblerAndDynamicDecodePreserveNumbers(t *testing.T) {
	t.Parallel()
	// Arrange: JSON numbers remain valid beyond the float64 range and precision.
	arguments := `{"id":9007199254740993,"values":[1.234567890123456789,1e1000]}`
	for name, parts := range map[string][]prompty.ContentPart{
		"snapshot": {prompty.ToolCallPart{ID: "a", Name: "lookup", Args: arguments}},
		"deltas": {
			prompty.ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: `{"id":9007199254740993,`},
			prompty.ToolCallPart{ID: "a", Name: "lookup", ArgsChunk: `"values":[1.234567890123456789,1e1000]}`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Act.
			assembled, err := prompty.AssembleToolCallParts(parts)
			require.NoError(t, err)
			args, err := DecodeToolArgs[map[string]any](assembled[0].(prompty.ToolCallPart).Args)
			// Assert: dynamic DTOs see exact numbers, not rounded interface floats.
			require.NoError(t, err)
			require.Equal(t, json.Number("9007199254740993"), args["id"])
			require.Equal(t, []any{json.Number("1.234567890123456789"), json.Number("1e1000")}, args["values"])
		})
	}
}

type dynamicValue any

func TestNamedDynamicValue(t *testing.T) {
	t.Parallel()
	// Arrange
	type record struct {
		Number dynamicValue `json:"number"`
	}
	// Act
	decoded, err := DecodeToolArgs[record](`{"number":9007199254740993}`)
	// Assert
	require.NoError(t, err)
	require.Equal(t, json.Number("9007199254740993"), decoded.Number)
}

func TestExactNamesBeforeCustomDecoding(t *testing.T) {
	t.Parallel()
	// Arrange
	type record struct {
		Count  int         `json:"count,case:ignore"`
		Values map[int]int `json:"values"`
	}
	// Act
	_, mixed := DecodeToolArgs[record](`{"count":12,"COUNT":21}`)
	_, folded := DecodeToolArgs[record](`{"COUNT":21}`)
	_, duplicate := DecodeToolArgs[record](`{"values":{"1":12,"01":21}}`)
	_, padded := DecodeToolArgs[record](`{"values":{"01":21}}`)
	got, ok := DecodeToolArgs[record](`{"count":12,"values":{"1":12}}`)
	// Assert
	require.Error(t, mixed)
	require.Error(t, folded)
	require.Error(t, duplicate)
	require.Error(t, padded)
	require.NoError(t, ok)
	require.Equal(t, 12, got.Count)
	require.Equal(t, 12, got.Values[1])
}
