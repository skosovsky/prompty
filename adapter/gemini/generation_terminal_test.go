package gemini

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestGenerationRejectedSuffix(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		for name, suffix := range map[string]string{
			"citation outside text": strings.ReplaceAll(lastJSON, "\"endIndex\":2", "\"endIndex\":9000"),
			"citation":              strings.ReplaceAll(lastJSON, `"endIndex":2`, `"endIndex":2147483647`),
			"role":                  strings.ReplaceAll(lastJSON, `"model"`, `"user"`),
			"block":                 strings.ReplaceAll(lastJSON, `"candidates":`, `"promptFeedback":{"blockReason":"SAFETY"},"candidates":`),
			"candidate":             strings.ReplaceAll(lastJSON, `"content":`, `"index":1,"content":`),
			"invalid call":          strings.ReplaceAll(lastJSON, `{"text":"12}"}`, `{"text":"12}"},{"functionCall":{"name":""}}`),
			"size":                  strings.ReplaceAll(lastJSON, `"content":`, `"continuationToken":"`+strings.Repeat("AAAA", 500)+`","content":`),
		} {
			t.Run(name+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				// Arrange.
				f := generationServer(t, mode, firstJSON, suffix)
				f.provider.responseLimit = 1024
				exec := prompty.SimplePrompt("fixture")
				step := f.provider.Start("acct", fixtureLimits())
				_, err := checkedIngressInvoke(t.Context(), step, exec, mode)
				require.NoError(t, err)
				next, err := step.Continuation()
				require.NoError(t, err)
				// Act.
				r, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", next), exec, mode)
				// Assert.
				require.Error(t, err)
				require.NotNil(t, r)
				require.NotEmpty(t, r.Content)
				require.Equal(t, prompty.TextPart{Text: "{\"a\":"}, r.Content[0])
				require.NotEqual(t, prompty.OutcomeCompleted, r.Outcome)
				require.True(t, r.ContinuationUnavailable)
				require.Equal(t, 10, r.Usage.TotalTokens)
				require.Contains(t, r.Usage.Known, prompty.UsageTotal)
				require.NotContains(t, r.Usage.Known, prompty.UsageCompletion)
				require.EqualValues(t, 2, f.count.Load())
			})
		}
	}
}

func TestGenerationOptionalCaptureFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run("capture/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			f := generationServer(t, mode, firstJSON)
			exec, sink := generationCapture(mode)
			exec.Requirements.Capture = prompty.CaptureRequirement{}
			sink.failStage = prompty.CaptureTerminal
			step := f.provider.Start("acct", fixtureLimits())
			// Act.
			r, err := checkedIngressInvoke(t.Context(), step, exec, mode)
			_, access := step.Continuation()
			// Assert.
			require.NoError(t, err)
			require.NotEmpty(t, r.Diagnostics.Capture.Failures)
			require.ErrorIs(t, access, ErrContinuation)
			require.EqualValues(t, 1, f.count.Load())
		})
	}
}

type deadlineValidator struct{ deadline time.Time }

func (v *deadlineValidator) CompileSchema(src prompty.JSONDocument, dialect string) (prompty.ValueValidator, error) {
	if !v.deadline.IsZero() {
		time.Sleep(time.Until(v.deadline))
	}
	return prompty.NewJSONSchemaValidator(nil).CompileSchema(src, dialect)
}

func TestGenerationExpiryDuringReservationChecks(t *testing.T) {
	t.Parallel()
	// Arrange. Compilation of the options policy can outlive the grant.
	f := generationServer(t, "", firstJSON)
	f.provider.profiles[0].ModelOptionsSchema = prompty.JSONDocument(`{"type":"object"}`)
	validator := new(deadlineValidator)
	exec := prompty.SimplePrompt("fixture")
	exec.Validator = validator
	limits := fixtureLimits()
	limits.ExpiresAt = time.Now().Add(300 * time.Millisecond)
	limits.Reserve = func(context.Context, int, prompty.Usage) bool {
		validator.deadline = limits.ExpiresAt
		return true
	}
	// Act.
	_, err := f.provider.Start("acct", limits).Execute(t.Context(), exec)
	// Assert.
	require.ErrorIs(t, err, ErrContinuation)
	require.Zero(t, f.count.Load())
}
