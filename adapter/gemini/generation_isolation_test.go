package gemini

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestGenerationWrapperIsolation(t *testing.T) {
	t.Parallel()
	// Arrange. A host callback replaces its public Step during a different request.
	alt := strings.ReplaceAll(strings.ReplaceAll(firstJSON, `\"a\"`, `\"b\"`), "c2VjcmV0", "AQI=")
	f := generationServer(t, "", firstJSON, alt, lastJSON)
	first := f.provider.Start("acct", fixtureLimits())
	input := prompty.SimplePrompt("first")
	_, err := first.Execute(t.Context(), input)
	require.NoError(t, err)
	var second *Step
	limits := fixtureLimits()
	limits.Reserve = func(context.Context, int, prompty.Usage) bool { *second = *first; return true }
	second = f.provider.Start("acct", limits)
	// Act.
	_, err = second.Execute(t.Context(), prompty.SimplePrompt("other"))
	require.NoError(t, err)
	next, err := first.Continuation()
	require.NoError(t, err)
	result, err := f.provider.Resume("acct", next).Execute(t.Context(), input)
	// Assert.
	require.NoError(t, err)
	text, err := result.CompletedText()
	require.NoError(t, err)
	require.Equal(t, `{"a":12}`, text)
}

func TestGenerationTransportFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		for name, replies := range map[string][]string{
			"http": {firstJSON}, "usage": {firstJSON, strings.ReplaceAll(lastJSON, `"promptTokenCount":2`, `"promptTokenCount":-2`)},
		} {
			t.Run(name+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				// Arrange.
				f := generationServer(t, mode, replies...)
				exec := prompty.SimplePrompt("fixture")
				step := f.provider.Start("acct", fixtureLimits())
				first, err := checkedIngressInvoke(t.Context(), step, exec, mode)
				require.NoError(t, err)
				h, err := step.Continuation()
				require.NoError(t, err)
				// Act.
				r, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", h), exec, mode)
				// Assert.
				require.Error(t, err)
				require.NotNil(t, r)
				require.Equal(t, first.Content, r.Content)
				require.True(t, r.ContinuationUnavailable)
				require.NotContains(t, r.Usage.Known, prompty.UsagePrompt)
				if name == "http" {
					require.Equal(t, 5, r.Usage.TotalTokens)
					require.NotContains(t, r.Usage.Known, prompty.UsageTotal)
				} else {
					require.Equal(t, 10, r.Usage.TotalTokens)
					require.Contains(t, r.Usage.Known, prompty.UsageTotal)
				}
				require.EqualValues(t, 2, f.count.Load())
			})
		}
	}
}

func TestGenerationConflictingCalls(t *testing.T) {
	t.Parallel()
	const call = `{"candidates":[{"content":{"parts":[{"functionCall":{"id":"x","name":"lookup","args":{"n":1}}}]}`
	const done = `,"finishReason":"STOP"}]}`
	const terminal = `{"candidates":[{"finishReason":"STOP"}]}`
	const event = call + `}]}`
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		suffixes := map[string]string{
			"token":   call + `,"continuationToken":"c2VjcmV0"` + done,
			"partial": strings.Replace(call, `"args":{"n":1}`, `"partialArgs":[]`, 1) + done,
		}
		if mode == prompty.StreamNative {
			suffixes["duplicate"] = strings.Join([]string{event, event, terminal}, "\n\ndata: ")
		}
		for name, suffix := range suffixes {
			t.Run(name+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				// Arrange.
				f := generationServer(t, mode, firstJSON, suffix)
				exec := prompty.SimplePrompt("fixture")
				exec.Tools = []prompty.ToolDefinition{{Name: "lookup"}}
				step := f.provider.Start("acct", fixtureLimits())
				_, err := checkedIngressInvoke(t.Context(), step, exec, mode)
				require.ErrorIs(t, err, prompty.ErrResponseOutcome)
				next, err := step.Continuation()
				require.NoError(t, err)
				// Act.
				r, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", next), exec, mode)
				// Assert.
				require.Error(t, err)
				require.NotNil(t, r)
				require.True(t, r.ContinuationUnavailable)
				require.NotEqual(t, prompty.OutcomeToolCalls, r.Outcome)
				require.EqualValues(t, 2, f.count.Load())
			})
		}
	}
}
