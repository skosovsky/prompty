package gemini

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestGenerationUnsupportedSignedParts(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		for _, field := range []string{"toolCall", "toolResponse"} {
			t.Run(field+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				// Arrange.
				signed := `{"` + field + `":{"id":"t","toolType":"GOOGLE_SEARCH"},"thoughtSignature":"AQI="}`
				f := generationServer(t, mode, strings.Replace(firstJSON, `"parts":[`, `"parts":[`+signed+",", 1))
				step := f.provider.Start("acct", fixtureLimits())
				// Act.
				_, err := checkedIngressInvoke(t.Context(), step, prompty.SimplePrompt("fixture"), mode)
				_, access := step.Continuation()
				// Assert.
				require.Error(t, err)
				require.ErrorIs(t, access, ErrContinuation)
				require.EqualValues(t, 1, f.count.Load())
			})
		}
	}
}

func TestUnrequestedPartialArguments(t *testing.T) {
	t.Parallel()
	for _, fixture := range []struct {
		name   string
		create func(*testing.T, ...string) (prompty.Invoker, *atomic.Int32)
	}{{"developer", geminiNativeFixture}, {"vertex", vertexPartialFixture}} {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()
			// Arrange. A tool declaration alone does not opt into Vertex fragments.
			client, calls := fixture.create(
				t,
				functionEvent(`{"id":"x","name":"lookup","partialArgs":[{"jsonPath":"$.n","stringValue":"one"}]}`),
				`{"candidates":[{"finishReason":"STOP"}]}`,
			)
			exec := prompty.SimplePrompt("fixture")
			exec.Tools = []prompty.ToolDefinition{{Name: "lookup"}}
			// Act.
			result, err := checkedIngressInvoke(t.Context(), client, exec, prompty.StreamNative)
			// Assert.
			require.ErrorIs(t, err, prompty.ErrStreamProtocol)
			require.Empty(t, result.Content)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}
