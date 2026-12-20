package gemini

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestGenerationCancellationAfterSend(t *testing.T) {
	t.Parallel()
	for _, buffered := range []bool{false, true} {
		for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
			t.Run("cancel/"+string(mode), func(t *testing.T) {
				t.Parallel()
				// Arrange. Cancel only after the fixture receives the second request.
				f := generationServer(t, mode, firstJSON, lastJSON)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				client := f.provider.client.ClientConfig().HTTPClient
				base := client.Transport
				client.Transport = sourceFixtureTransport(func(req *http.Request) (*http.Response, error) {
					r, err := base.RoundTrip(req)
					if f.count.Load() == 2 {
						return cancelResponse(cancel, r, err, buffered)
					}
					return r, err
				})
				input, sink := generationCapture(mode)
				first := f.provider.Start("acct", fixtureLimits())
				prefix, err := checkedIngressInvoke(ctx, first, input, mode)
				require.NoError(t, err)
				next, err := first.Continuation()
				require.NoError(t, err)
				n := len(sink.records)
				// Act.
				step := f.provider.Resume("acct", next)
				r, err := checkedIngressInvoke(ctx, step, input, mode)
				// Assert.
				require.ErrorIs(t, err, context.Canceled)
				require.NotNil(t, r)
				require.True(t, r.ContinuationUnavailable)
				require.Greater(t, len(sink.records), n)
				require.NotNil(t, r.Diagnostics.Capture)
				require.Equal(t, sink.records[n].InvocationID, r.Diagnostics.Capture.InvocationID)
				require.NotEmpty(t, r.Diagnostics.Capture.Failures)
				require.Equal(t, prefix.Content, r.Content)
				if !buffered {
					require.Equal(t, 5, r.Usage.TotalTokens)
				} else {
					require.GreaterOrEqual(t, r.Usage.TotalTokens, 5)
				}
				if !buffered {
					require.Empty(t, r.Usage.Known)
				}
				require.EqualValues(t, 2, f.count.Load())
			})
		}
	}
}

func cancelResponse(cancel context.CancelFunc, r *http.Response, err error, buffered bool) (*http.Response, error) {
	defer cancel()
	if buffered && r != nil {
		data, readErr := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		r.Body = io.NopCloser(strings.NewReader(string(data)))

		return r, err
	}

	if r != nil {
		_ = r.Body.Close()
	}
	return nil, context.Canceled
}

func TestGenerationMeterOnlyPrefix(t *testing.T) {
	t.Parallel()
	// Arrange.
	const first = `{"candidates":[{"finishReason":"CONTINUATION","continuationToken":"AQI="}],"usageMetadata":{"totalTokenCount":5}}`
	f := generationServer(
		t,
		prompty.StreamNative,
		first,
		`{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`,
	)
	input := prompty.SimplePrompt("fixture")
	step := f.provider.Start("acct", fixtureLimits())
	_, err := checkedIngressInvoke(t.Context(), step, input, prompty.StreamNative)
	require.NoError(t, err)
	h, err := step.Continuation()
	require.NoError(t, err)
	// Act.
	r, err := checkedIngressInvoke(t.Context(), f.provider.Resume("acct", h), input, prompty.StreamNative)
	// Assert.
	require.NoError(t, err)
	require.Equal(t, 5, r.Usage.TotalTokens)
	require.Empty(t, r.Usage.Known)
}

func TestGenerationLateCheckpoint(t *testing.T) {
	t.Parallel()
	for _, response := range []string{firstJSON, lastJSON} {
		// Arrange.
		f := generationServer(
			t,
			prompty.StreamNative,
			response+"\n\ndata: "+`{"candidates":[{"continuationToken":"AQI="}]}`,
		)
		step := f.provider.Start("acct", fixtureLimits())
		// Act.
		_, err := checkedIngressInvoke(t.Context(), step, prompty.SimplePrompt("fixture"), prompty.StreamNative)
		_, access := step.Continuation()
		// Assert.
		require.Error(t, err)
		require.ErrorIs(t, access, ErrContinuation)
		require.EqualValues(t, 1, f.count.Load())
	}
}

func TestBatchRejectsTokenAtStop(t *testing.T) {
	t.Parallel()
	const canonical = `"finishReason":"STOP","continuationToken":"AQI="`
	for mode, bad := range map[string]string{
		"inline": canonical, "file": canonical,
		"duplicate": canonical + `,"CONTINUATIONTOKEN":null`,
		"alias":     `"finishReason":"STOP","continuation_token":"AQI="`,
	} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			const call = `{"functionCall":{"name":"lookup","id":"one","args":{"n":1}}}`
			output := strings.ReplaceAll(
				strings.ReplaceAll(inlineBatchFixtureOutput, `{"text":"label"}`, call),
				`"finishReason":"STOP"`,
				bad,
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost:
					_, _ = io.WriteString(w, `{"name":"batches/fixture","metadata":{"state":"JOB_STATE_PENDING"}}`)
				case mode == "inline":
					_, _ = io.WriteString(w, output)
				default:
					_, _ = io.WriteString(
						w,
						`{"name":"batches/fixture","metadata":{"state":"JOB_STATE_SUCCEEDED","output":{"responsesFile":"files/output"}}}`,
					)
				}
			}))
			defer srv.Close()
			base, _ := batchOperationFixture(t, srv)
			base.profiles[0].Capabilities[prompty.CapabilityTools] = prompty.CapabilitySupported
			opts := []Option{WithClient(base.client), WithModel("fixture"), WithProfiles(srv.URL, base.profiles...)}
			batches := NewBatches("account-fixture", opts...)
			if mode != "inline" {
				port := &batchFixtureFiles{
					binding: prompty.BatchFileBinding{
						Provider:       wireGemini,
						Endpoint:       srv.URL,
						AccountBinding: "account-fixture",
					},
					status: http.StatusOK,
					output: `{"key":"one","response":{"candidates":[{"content":{"parts":[` + call + `]},` + bad + `}]}}` + "\n",
				}
				batches = NewFileBatches("account-fixture", port, BatchFileOptions{}, opts...)
			}
			input, bindings := inlineBatchFixtureInputs()
			input.Items[0].Execution.Tools = []prompty.ToolDefinition{{Name: "lookup"}}
			created, err := batches.Submit(t.Context(), input)
			require.NoError(t, err)
			observed, err := batches.Get(t.Context(), *created.Handle)
			require.NoError(t, err)
			// Act.
			result, err := batches.Results(t.Context(), *observed.Handle, bindings)
			// Assert.
			require.NoError(t, err)
			require.NotEmpty(t, result.Items)
			item := result.Items[len(result.Items)-1]
			require.Equal(t, "one", item.ID)
			require.NotContains(t, string(item.SourceJSON), "AQI=")
			require.Equal(t, prompty.BatchItemIncomplete, item.Outcome)
		})
	}
}

func TestGenerationEstimateCancellation(t *testing.T) {
	t.Parallel()

	// Arrange first usage known, second absent, third known. First+third give an estimate.
	const first = `{"candidates":[{"finishReason":"CONTINUATION","continuationToken":"AQI="}],"usageMetadata":{"totalTokenCount":5}}`
	const second = `{"candidates":[{"finishReason":"CONTINUATION","continuationToken":"AwQ="}]}`
	const third = `{"usageMetadata":{"totalTokenCount":7}}` + "\n\ndata: " + `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`
	f := generationServer(t, prompty.StreamNative, first, second, third)
	limits := fixtureLimits()
	limits.MaxSteps = 3
	input := prompty.SimplePrompt("fixture")
	step := f.provider.Start("acct", limits)
	for range 2 {
		_, err := checkedIngressInvoke(t.Context(), step, input, prompty.StreamNative)
		require.NoError(t, err)
		h, err := step.Continuation()
		require.NoError(t, err)
		step = f.provider.Resume("acct", h)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Act
	s := step.ExecuteStream(ctx, input, prompty.StreamNative)
	seen := false
	for c, err := range s.Events() {
		if err == nil && c.Usage.TotalTokens == 12 {
			seen = true
			cancel()
		}
	}
	// Assert
	require.True(t, seen)
	require.ErrorIs(t, s.Status().Err, context.Canceled)

	require.Equal(t, 12, s.Status().Result.Usage.TotalTokens)
}

func TestGenerationAccountAndMiddleware(t *testing.T) {
	t.Parallel()
	// Arrange
	f := generationServer(t, "", firstJSON)
	step := f.provider.Start("acct\xff", fixtureLimits())
	outcome := &prompty.OutcomeError{Outcome: prompty.OutcomeIncomplete, FinishReason: "CONTINUATION"}
	// Act
	_, err := step.Execute(t.Context(), prompty.SimplePrompt("fixture"))
	joined := errors.Join(outcome, context.Canceled)
	// Assert
	require.ErrorIs(t, err, ErrContinuation)
	require.Zero(t, f.count.Load())
	require.True(t, IsContinuationOutcome(outcome))
	require.False(t, IsContinuationOutcome(joined))
}
func TestBatchSizeBeforeRedaction(t *testing.T) {
	t.Parallel()
	// Arrange

	output := strings.Replace(
		inlineBatchFixtureOutput,
		`"finishReason":"STOP"`,
		`"finishReason":"CONTINUATION","continuationToken":"`+strings.Repeat("AAAA", 512)+`"`,
		1,
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"name":"batches/fixture","metadata":{"state":"JOB_STATE_PENDING"}}`)
			return
		}
		_, _ = io.WriteString(w, output)
	}))
	defer srv.Close()
	base, _ := batchOperationFixture(t, srv)
	b := NewBatches(
		"account-fixture",
		WithClient(base.client),
		WithModel("fixture"),
		WithProfiles(srv.URL, base.profiles...),
	)
	input, opts := inlineBatchFixtureInputs()
	opts.MaxLineBytes = 512
	result, err := b.Submit(t.Context(), input)
	require.NoError(t, err)
	handle, err := b.Get(t.Context(), *result.Handle)
	require.NoError(t, err)
	// Act
	observed, err := b.Results(t.Context(), *handle.Handle, opts)
	// Assert
	require.False(t, observed.Completeness.DownloadComplete)
	require.ErrorIs(t, err, prompty.ErrBatchResults)
}
