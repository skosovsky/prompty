package gemini

import (
	"testing"

	"encoding/json"
	"fmt"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	p "github.com/skosovsky/prompty"
)

func TestGenerationGroundingPositions(t *testing.T) {
	t.Parallel()
	for _, mode := range []p.StreamMode{"", p.StreamNative, p.StreamBuffered} {
		t.Run("grounding/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange. A is provider Part 1 after an empty placeholder; B is provider Part 0 in the next hop.
			const tmpl = `{"candidates":[{"content":{"parts":[%s{"text":"%s"}]},"groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://%s.invalid"}}],"groundingSupports":[{"groundingChunkIndices":[0],"segment":{"partIndex":%d,"startIndex":0,"endIndex":1,"text":"%s"}}]},"finishReason":%s}]}`
			first := fmt.Sprintf(tmpl, "{},", "A", "a", 1, "A", `"CONTINUATION","continuationToken":"AQI="`)
			last := fmt.Sprintf(tmpl, "", "B", "b", 0, "B", `"STOP"`)
			f := generationServer(t, mode, first, last)
			input := p.SimplePrompt("fixture")
			step := f.provider.Start("acct", fixtureLimits())
			_, err := checkedIngressInvoke(t.Context(), step, input, mode)
			require.NoError(t, err)
			h, err := step.Continuation()
			require.NoError(t, err)
			// Act
			result, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", h), input, mode)
			// Assert
			require.NoError(t, err)
			require.Len(t, result.MessageAnnotations, 2)
			var indices []int32
			for _, m := range result.MessageAnnotations {
				var gm genai.GroundingMetadata
				require.NoError(t, json.Unmarshal(m.Value, &gm))
				indices = append(indices, gm.GroundingSupports[0].Segment.PartIndex)
			}
			require.Equal(t, []int32{1, 2}, indices)
		})
	}
}

func TestGenerationOldCheckpoint(t *testing.T) {
	t.Parallel()

	// Arrange: provider repeats an older checkpoint after a different terminal token was already used.
	const a = `{"candidates":[{"content":{"parts":[{"text":"a"}]},"continuationToken":"YQ==","finishReason":"FINISH_REASON_UNSPECIFIED"}]}`
	const b = `{"candidates":[{"content":{"parts":[{"text":"b"}]},"continuationToken":"Yg==","finishReason":"CONTINUATION"}]}`
	const c = `{"candidates":[{"content":{"parts":[{"text":"c"}]},"continuationToken":"YQ==","finishReason":"CONTINUATION"}]}`
	f := generationServer(t, p.StreamNative, a+"\n\ndata: "+b, c)
	e := p.SimplePrompt("fixture")
	l := fixtureLimits()
	l.MaxSteps = 3
	s := f.provider.Start("acct", l)
	// Act
	_, err := checkedIngressInvoke(t.Context(), s, e, p.StreamNative)
	require.NoError(t, err)
	h, err := s.Continuation()
	require.NoError(t, err)
	s = f.provider.Resume("acct", h)
	_, err = checkedIngressInvoke(t.Context(), s, e, p.StreamNative)

	// Assert
	require.NoError(t, err)
	_, err = s.Continuation()
	require.ErrorIs(t, err, ErrContinuation)
	require.EqualValues(t, 2, f.count.Load())
}

func TestGenerationRepeatedWithinExchange(t *testing.T) {
	t.Parallel()
	// Arrange
	provisional := `{"candidates":[{"content":{"parts":[{"text":"a"}]},"continuationToken":"c2VjcmV0"}]}`
	f := generationServer(t, p.StreamNative, provisional+"\n\ndata: "+firstJSON)
	step := f.provider.Start("acct", fixtureLimits())
	// Act
	_, err := checkedIngressInvoke(t.Context(), step, p.SimplePrompt("fixture"), p.StreamNative)
	_, access := step.Continuation()
	// Assert
	require.NoError(t, err)
	require.ErrorIs(t, access, ErrContinuation)
	require.EqualValues(t, 1, f.count.Load())
}
