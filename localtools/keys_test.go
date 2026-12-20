package localtools

import (
	"context"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestEmbeddedJSONNamesAgreeWithInferredSchema(t *testing.T) {
	t.Parallel()
	// Arrange
	type Left struct {
		Value int `json:"left"`
	}
	type Right struct {
		Value int `json:"right"`
	}
	type Pair struct {
		Left
		Right

		Value int `json:"own"`
	}
	tool, err := NewTypedTool(
		"sum",
		func(_ context.Context, p Pair) (int, error) { return p.Left.Value + p.Right.Value + p.Value, nil },
	)
	require.NoError(t, err)
	// Act
	sum, err := tool.Invoke(t.Context(), `{"left":1,"right":2,"own":3}`)
	// Assert
	require.NoError(t, err)
	require.Equal(t, 6, sum)
}

type hiddenCount struct {
	Upper int `json:"COUNT"`
}

type boundedCount struct {
	hiddenCount `json:"-"`

	Count int `json:"count"`
}

func (boundedCount) JSONSchema() prompty.JSONDocument { return limitedArgs{}.JSONSchema() }

func TestEmbeddedAliasCannotChangeValidatedValue(t *testing.T) {
	t.Parallel()
	// Arrange
	const raw = `{"count":12,"COUNT":21}`
	type Nested struct {
		hiddenCount `json:"nested"`

		Count int `json:"count"`
	}
	called := false
	tool, err := NewTypedTool(
		"bounded",
		func(_ context.Context, x boundedCount) (int, error) { called = true; return x.Count, nil },
	)
	require.NoError(t, err)
	// Act
	_, ignored := tool.Invoke(t.Context(), raw)
	_, nested := DecodeToolArgs[Nested](raw)
	// Assert
	require.Error(t, ignored)
	require.Error(t, nested)
	require.False(t, called)
}

type addressCosts struct {
	Costs map[netip.Addr]int `json:"costs"`
}

func (addressCosts) JSONSchema() prompty.JSONDocument {
	return prompty.JSONDocument(
		`{"type":"object","properties":{"costs":{"type":"object","additionalProperties":{"type":"integer"}}},"required":["costs"],"additionalProperties":false}`,
	)
}
func TestTextKeys(t *testing.T) {
	t.Parallel()
	// Arrange
	addr := netip.MustParseAddr("192.0.2.1")
	tool, err := NewTypedTool(
		"cost",
		func(_ context.Context, v addressCosts) (int, error) { return v.Costs[addr], nil },
	)
	require.NoError(t, err)
	// Act
	value, valid := tool.Invoke(t.Context(), `{"costs":{"192.0.2.1":12}}`)
	_, alias := tool.Invoke(t.Context(), `{"costs":{"::1":12,"0:0:0:0:0:0:0:1":21}}`)
	// Assert
	require.NoError(t, valid)
	require.Equal(t, 12, value)
	require.Error(t, alias)
}
