package gemini

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestGenerationBinding(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run("binding/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			f := generationServer(t, mode, firstJSON, lastJSON)
			exec := prompty.SimplePrompt("fixture")
			initial := f.provider.Start("acct", fixtureLimits())
			_, err := checkedIngressInvoke(t.Context(), initial, exec, mode)
			require.NoError(t, err)
			next, err := initial.Continuation()
			require.NoError(t, err)
			*next = Continuation{}
			next, err = initial.Continuation()
			require.NoError(t, err)
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			foreign := *f.provider
			modified := exec.Clone()
			modified.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
			override := exec.Clone()
			override.Requirements.Override = &f.provider.profiles[0]
			// Act and assert denied attempts.
			for _, denied := range []struct {
				step  *Step
				input *prompty.PromptExecution
			}{
				{initial, exec},
				{f.provider.Resume("acct", nil), exec},
				{f.provider.Resume("acct", new(Continuation)), exec},
				{foreign.Resume("acct", next), exec},
				{f.provider.Resume("other", next), exec},
				{f.provider.Resume("acct", next), modified},
				{f.provider.Resume("acct", next), override},
				{f.provider.Resume("acct", next), prompty.SimplePrompt("different")},
			} {
				_, err = checkedIngressInvoke(t.Context(), denied.step, denied.input, mode)
				require.ErrorIs(t, err, ErrContinuation)
			}
			_, err = checkedIngressInvoke(canceled, f.provider.Resume("acct", next), exec, mode)
			require.ErrorIs(t, err, context.Canceled)
			require.EqualValues(t, 1, f.count.Load())
			// Race copied handles. Exactly one may send.
			var group sync.WaitGroup
			outcomes := make(chan error, 2)
			for range 2 {
				group.Go(func() {
					copyToken := *next
					_, callErr := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", &copyToken), exec, mode)
					outcomes <- callErr
				})
			}
			group.Wait()
			left, right := <-outcomes, <-outcomes
			require.NotEqual(t, left == nil, right == nil)
			require.ErrorIs(t, errors.Join(left, right), ErrContinuation)
			require.EqualValues(t, 2, f.count.Load())
		})
	}
}

func TestGenerationLimits(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"expired", "steps", "budget", "missing", "cycle", "failed capture", "invalid schema"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			exec, sink := generationCapture("")
			limits := fixtureLimits()
			first, last := firstJSON, lastJSON
			switch scenario {
			case "expired":
				limits.ExpiresAt = time.Now().Add(-time.Hour)
			case "steps":
				limits.MaxSteps = 1
			case "budget":
				limits.Reserve = func(_ context.Context, n int, spent prompty.Usage) bool {
					return n == 1 && spent.TotalTokens == 0
				}
			case "missing":
				first = strings.ReplaceAll(firstJSON, `"continuationToken":"c2VjcmV0",`, "")
			case "cycle":
				last = first
				limits.MaxSteps = 3
			case "failed capture":
				sink.failStage = prompty.CaptureTerminal
			case "invalid schema":
				exec.ResponseFormat = &prompty.SchemaDefinition{
					Schema: prompty.JSONDocument(
						`{"type":"object","properties":{"a":{"type":"integer","maximum":11}}}`,
					),
				}
			}
			f := generationServer(t, "", first, last)
			start := f.provider.Start("acct", limits)
			// Act.
			_, err := start.Execute(t.Context(), exec)
			next, accessErr := start.Continuation()
			// Assert.
			switch scenario {
			case "expired":
				require.ErrorIs(t, err, ErrContinuation)
				require.ErrorIs(t, accessErr, ErrContinuation)
				require.Zero(t, f.count.Load())
			case "budget", "cycle", "invalid schema":
				require.NoError(t, accessErr)
				assertGenerationLimit(t, f, exec, next, scenario)
			default:
				if scenario == "failed capture" {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.ErrorIs(t, accessErr, ErrContinuation)
				require.EqualValues(t, 1, f.count.Load())
			}
		})
	}
}

func TestGenerationNativeCumulative(t *testing.T) {
	t.Parallel()
	// Arrange. Prefix includes a signed empty part and multibyte text.
	const prefix = `{"candidates":[{"content":{"parts":[{"thoughtSignature":"AQI="},{"text":"я"}]},"finishReason":"FINISH_REASON_UNSPECIFIED","continuationToken":"YWJj"}],"usageMetadata":{"totalTokenCount":3}}`
	f := generationServer(t, prompty.StreamNative, prefix+"\n\ndata: "+firstJSON, lastJSON)
	input := prompty.SimplePrompt("fixture")
	step := f.provider.Start("acct", fixtureLimits())
	// Act.
	_, err := checkedIngressInvoke(t.Context(), step, input, prompty.StreamNative)
	require.NoError(t, err)
	next, err := step.Continuation()
	require.NoError(t, err)
	result, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", next), input, prompty.StreamNative)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, 10, result.Usage.TotalTokens)
	require.Len(t, result.Content, 4)
	require.Len(t, result.ProviderState, 1)
	require.Zero(t, result.ProviderState[0].PartIndex)
	require.Contains(t, string(result.MessageAnnotations[0].Value), `"startIndex":7`)
	require.EqualValues(t, 2, f.count.Load())
}

func assertGenerationLimit(
	t *testing.T,
	f *generationFixture,
	exec *prompty.PromptExecution,
	next *Continuation,
	scenario string,
) {
	t.Helper()
	step := f.provider.Resume("acct", next)
	_, err := step.Execute(t.Context(), exec)
	if scenario == "budget" {
		require.ErrorIs(t, err, ErrContinuation)
		require.EqualValues(t, 1, f.count.Load())
	} else {
		if scenario == "invalid schema" {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.EqualValues(t, 2, f.count.Load())
	}
	_, err = step.Continuation()
	require.ErrorIs(t, err, ErrContinuation)
}
