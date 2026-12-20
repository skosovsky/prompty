package gemini

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

func TestGenerationVertexBatchDenied(t *testing.T) {
	t.Parallel()
	// Arrange.
	var calls atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusBadRequest) },
		),
	)
	defer server.Close()
	a := mediaResultFixtureAdapter(t, server, genai.BackendVertexAI)
	a.profiles[0].Capabilities[prompty.CapabilityBatchSubmit] = prompty.CapabilitySupported
	files := &batchFixtureFiles{
		binding: prompty.BatchFileBinding{Provider: wireGemini, Endpoint: a.endpoint, AccountBinding: "acct"},
	}
	input, _ := inlineBatchFixtureInputs()
	// Act.
	_, inlineErr := (&Batches{base: a, account: "acct"}).Submit(t.Context(), input)
	_, fileErr := (&Batches{base: a, account: "acct", fileMode: true, files: files}).Submit(t.Context(), input)
	// Assert.
	require.ErrorIs(t, inlineErr, adapter.ErrUnsupportedCapability)
	require.ErrorIs(t, fileErr, adapter.ErrUnsupportedCapability)
	require.Zero(t, files.uploads)
	require.Zero(t, calls.Load())
}

func TestGenerationProfileWire(t *testing.T) {
	t.Parallel()
	for _, backend := range []genai.Backend{genai.BackendGeminiAPI, genai.BackendVertexAI} {
		t.Run(backend.String(), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			var calls atomic.Int32
			bodies := make(chan []byte, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body, _ := io.ReadAll(r.Body)
				bodies <- body
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(
					w,
					`{"candidates":[{"content":{"role":"model","parts":[{"text":"done"}]},"groundingMetadata":{"webSearchQueries":["fixture"]},"finishReason":"STOP"}]}`,
				)
			}))
			defer server.Close()
			a := mediaResultFixtureAdapter(t, server, backend)
			a.profiles[0].Capabilities[prompty.CapabilityReasoning] = prompty.CapabilitySupported
			a.profiles[0].ModelOptionsSchema = prompty.JSONDocument(
				`{"type":"object","properties":{"provider_settings":{"properties":{"thinking_budget":{"maximum":512}}}}}`,
			)
			exec := mediaResultExecution(
				prompty.MediaPart{MediaType: "image", MIMEType: "image/png", Data: []byte("first")},
			)
			part := exec.Messages[2].Content[0].(prompty.ToolResultPart)
			part.IsError = true
			exec.Messages[2].Content[0] = part
			exec.ModelOptions = &prompty.ModelOptions{ProviderSettings: prompty.JSONDocument(`{"thinking_budget":513}`)}
			client := adapter.NewClient(a)
			// Act.
			_, err := client.Execute(t.Context(), exec)
			require.Error(t, err)
			require.Zero(t, calls.Load())
			exec.ModelOptions.ProviderSettings = prompty.JSONDocument(`{"thinking_budget":512}`)
			result, err := client.Execute(t.Context(), exec)
			// Assert.
			require.NoError(t, err)
			require.EqualValues(t, 1, calls.Load())
			require.Equal(t, prompty.OutcomeCompleted, result.Outcome)
			require.Len(t, result.MessageAnnotations, 1)
			require.Equal(t, groundingAnnotation, result.MessageAnnotations[0].Kind)
			require.Equal(t, []prompty.ContentPart{prompty.TextPart{Text: "done"}}, result.Content)
			var request struct {
				Contents []genai.Content             `json:"contents"`
				Config   genai.GenerateContentConfig `json:"generationConfig"`
			}
			require.NoError(t, json.Unmarshal(<-bodies, &request))
			require.EqualValues(t, 512, *request.Config.ThinkingConfig.ThinkingBudget)
			response := request.Contents[2].Parts[0].FunctionResponse
			require.Equal(t, "call_a", response.ID)
			require.Contains(t, response.Response, "error")
			require.NotContains(t, response.Response, "output")
			require.Len(t, response.Parts, 2)
			require.Equal(t, []byte("first"), response.Parts[0].InlineData.Data)
			require.Equal(t, []byte("second"), response.Parts[1].InlineData.Data)
		})
	}
}
