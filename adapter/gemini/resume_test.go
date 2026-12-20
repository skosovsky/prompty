package gemini

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type countedSchema struct{ calls atomic.Int32 }
type countedValue struct {
	prompty.ValueValidator

	owner *countedSchema
}

func (c *countedSchema) CompileSchema(src prompty.JSONDocument, dialect string) (prompty.ValueValidator, error) {
	v, err := prompty.NewJSONSchemaValidator(nil).CompileSchema(src, dialect)
	return countedValue{ValueValidator: v, owner: c}, err
}
func (c countedValue) ValidateJSON(value prompty.JSONDocument) error {
	c.owner.calls.Add(1)
	return c.ValueValidator.ValidateJSON(value)
}
func fixtureLimits() GenerationLimits {
	return GenerationLimits{
		MaxSteps:  2,
		ExpiresAt: time.Now().Add(time.Hour),
		Reserve:   func(context.Context, int, prompty.Usage) bool { return true },
	}
}

func TestExplicitJSONResume(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run("json/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			f := generationServer(t, mode, firstJSON, lastJSON)
			exec, sink := generationCapture(mode)
			validator := new(countedSchema)
			exec.Validator = validator
			exec.ResponseFormat = &prompty.SchemaDefinition{
				Schema: prompty.JSONDocument(
					`{"type":"object","required":["a"],"properties":{"a":{"type":"integer","maximum":15}}}`,
				),
			}
			start := f.provider.Start("acct", fixtureLimits())
			// Act and assert before authorization.
			first, err := checkedIngressInvoke(t.Context(), start, exec, mode)
			require.ErrorIs(t, err, prompty.ErrResponseOutcome)
			require.Equal(t, prompty.OutcomeIncomplete, first.Outcome)
			require.Zero(t, validator.calls.Load())
			require.EqualValues(t, 1, f.count.Load())
			next, err := start.Continuation()
			require.NoError(t, err)
			_, err = json.Marshal(next)
			require.ErrorIs(t, err, ErrContinuation)
			first.Content = nil
			// Act and assert after authorization.
			resume := f.provider.Resume("acct", next)
			result, err := checkedIngressInvoke(t.Context(), resume, exec, mode)
			require.NoError(t, err)
			require.EqualValues(t, 2, f.count.Load())
			require.EqualValues(t, 1, validator.calls.Load())
			value, err := result.CompletedText()
			require.NoError(t, err)
			require.Equal(t, `{"a":12}`, value)
			require.Equal(t, 10, result.Usage.TotalTokens)
			require.Equal(t, 5, result.Usage.PromptTokens)
			require.NotContains(t, result.Usage.Known, prompty.UsageCompletion)
			require.Len(t, result.MessageAnnotations, 1)
			require.Contains(t, string(result.MessageAnnotations[0].Value), `"startIndex":5`)
			require.Contains(t, string(result.MessageAnnotations[0].Value), `"endIndex":7`)
			var original, repeated map[string]any
			require.NoError(t, json.Unmarshal([]byte(<-f.bodies), &original))
			require.NoError(t, json.Unmarshal([]byte(<-f.bodies), &repeated))
			require.Equal(t, "c2VjcmV0", repeated["continuationToken"])
			delete(repeated, "continuationToken")
			require.Equal(t, original, repeated)
			for _, r := range sink.records {
				require.NotContains(t, string(r.Projection.Payload), "c2VjcmV0")
			}
			_, err = checkedIngressInvoke(t.Context(), f.provider.Resume("acct", next), exec, mode)
			require.ErrorIs(t, err, ErrContinuation)
			require.EqualValues(t, 2, f.count.Load())
		})
	}
}
