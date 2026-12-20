package experiments

import (
	"encoding/json"
	"testing"

	openai "github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai/interactions/models/decisions"
)

func TestRecordedShapes(t *testing.T) {
	// Arrange. Same questions, different wire representations.
	const questionCount = 3
	// Act. Decode with the SDK versions in the repository workspace.
	o := fixture[openai.Decision](t, "openai")
	g := fixture[decisions.CreateDecisionResponse](t, "gemini")
	// Assert. The first answer in the OpenAI array is deliberately not review.
	require.Len(t, o.Answers, questionCount)
	require.Equal(t, "severity", o.Answers[0].Name)
	require.Equal(t, 0.75, o.Answers[0].AsScore().Score)
	require.Equal(t, "review", o.Answers[1].Name)
	require.True(t, o.Answers[1].JSON.Probability.Valid())
	require.Zero(t, o.Answers[1].Probability)
	require.Equal(t, "kind", o.Answers[2].Name)
	require.Equal(t, "invoice", o.Answers[2].AsChoice().Choice.AsString())
	require.Len(t, g.Answers, questionCount)
	require.NotNil(t, g.Answers["review"].NoulAnswer)
	require.Zero(t, g.Answers["review"].NoulAnswer.Noul)
	require.NotNil(t, g.Answers["severity"].ScoreAnswer)
	require.Equal(t, 0.75, g.Answers["severity"].ScoreAnswer.Score)
	require.NotNil(t, g.Answers["kind"].ChoiceAnswer)
	require.Equal(t, "invoice", g.Answers["kind"].ChoiceAnswer.Choice)
}

// TestGeminiPresenceCounterexample documents what is lost by typed decoding alone.
// The decision protocol must distinguish these cases before the SDK map projection.
func TestGeminiPresenceCounterexample(t *testing.T) {
	// Arrange.
	for _, tc := range []struct{ name, wire string }{
		{"duplicate", `{"answers":{"review":{"type":"noul","noul":1,"confidence":1},"review":{"type":"noul","noul":0,"confidence":1}}}`},
		{"missing", `{"answers":{"review":{"type":"noul","confidence":1}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var good, bad decisions.CreateDecisionResponse
			require.NoError(t, json.Unmarshal([]byte(`{"answers":{"review":{"type":"noul","noul":0,"confidence":1}}}`), &good))
			// Act.
			err := json.Unmarshal([]byte(tc.wire), &bad)
			// Assert.
			require.NoError(t, err)
			require.Equal(t, good, bad)
		})
	}
}
