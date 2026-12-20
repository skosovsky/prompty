package gemini

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
)

func TestBatchGenerationToken(t *testing.T) {
	t.Parallel()
	// Arrange.
	var response genai.GenerateContentResponse
	require.NoError(t, json.Unmarshal([]byte(firstJSON), &response))
	job := &genai.BatchJob{
		Dest: &genai.BatchJobDestination{InlinedResponses: []*genai.InlinedResponse{{Response: &response}}},
	}
	file := []byte(`{"key":"test","response":` + firstJSON + `}`)
	// Act.
	source, err := observeBatchOperation(
		t.Context(),
		defaultResponsePayloadLimit,
		func(context.Context) (*genai.BatchJob, error) { return job, nil },
	)
	item, fileErr := new(Batches).parseFileItem(file, nil, nil)
	// Assert.
	require.NoError(t, err)
	require.NotContains(t, string(batchSourceJSON(source)), "c2VjcmV0")
	require.NoError(t, fileErr)
	require.NotContains(t, string(item.SourceJSON), "c2VjcmV0")
}

func TestOversizedGenerationToken(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run("size/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange. The token counts towards the SDK representation limit even after redaction.
			f := generationServer(t, mode, strings.ReplaceAll(firstJSON, "c2VjcmV0", strings.Repeat("AAAA", 500)))
			f.provider.responseLimit = 1024
			step := f.provider.Start("acct", fixtureLimits())
			// Act.
			r, err := checkedIngressInvoke(t.Context(), step, prompty.SimplePrompt("fixture"), mode)
			// Assert.
			require.ErrorIs(t, err, prompty.ErrProviderState)
			require.Empty(t, r.Content)
			require.Equal(t, 5, r.Usage.TotalTokens)
			_, err = step.Continuation()
			require.ErrorIs(t, err, ErrContinuation)
		})
	}
}
