package gemini

import (
	"context"
	"encoding/json"
	"fmt"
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

const firstJSON = `{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"a\":"}]},"continuationToken":"c2VjcmV0","finishReason":"CONTINUATION"}],"usageMetadata":{"promptTokenCount":3,"totalTokenCount":5}}`

const lastJSON = `{"candidates":[{"content":{"role":"model","parts":[{"text":"12}"}]},"finishReason":"STOP","citationMetadata":{"citationSources":[{"startIndex":0,"endIndex":2,"uri":"https://example.org"}]}}],"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":3,"totalTokenCount":5}}`

type generationFixture struct {
	provider *Adapter
	count    atomic.Int32
	bodies   chan string
}

func generationServer(t *testing.T, mode prompty.StreamMode, replies ...string) *generationFixture {
	t.Helper()
	f := &generationFixture{bodies: make(chan string, 10)}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(f.count.Add(1)) - 1
		if i >= len(replies) {
			http.Error(w, "unexpected dispatch", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.bodies <- string(b)
		if mode == prompty.StreamNative {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\n", replies[i])
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, replies[i])
		}
	}))
	t.Cleanup(srv.Close)
	sdk, err := genai.NewClient(
		t.Context(),
		&genai.ClientConfig{
			APIKey:      "fixture",
			Backend:     genai.BackendGeminiAPI,
			HTTPClient:  srv.Client(),
			HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL, APIVersion: "v1beta"},
		},
	)
	require.NoError(t, err)
	profile := prompty.CapabilityProfile{
		Identity:   prompty.ProfileIdentity{Provider: "gemini", Endpoint: srv.URL, Model: "fixture"},
		Provenance: "local generation fixture",
		OutputMIME: []string{"application/json"},
		Capabilities: map[string]prompty.CapabilitySupport{
			prompty.CapabilityStructuredOutput: prompty.CapabilitySupported,
			prompty.CapabilityTools:            prompty.CapabilitySupported,
			prompty.CapabilityProviderState:    prompty.CapabilitySupported,
			prompty.CapabilityNativeStream:     prompty.CapabilitySupported,
		},
	}
	f.provider = New(WithClient(sdk), WithModel("fixture"), WithNativeJSONSchema(), WithProfiles(srv.URL, profile))
	return f
}

func generationCapture(mode prompty.StreamMode) (*prompty.PromptExecution, *cacheCaptureSink) {
	sink := new(cacheCaptureSink)
	exec := prompty.SimplePrompt("fixture")
	exec.Capture = &prompty.CaptureBinding{Sink: sink, Projector: cacheCaptureProjector{}}
	stage := prompty.CaptureProviderResponse
	if mode == prompty.StreamNative {
		stage = prompty.CaptureProviderChunk
	}
	exec.Requirements.Capture = prompty.CaptureRequirement{
		Stages:   []prompty.CaptureStage{prompty.CaptureTranslatedRequest, stage, prompty.CaptureTerminal},
		Accuracy: prompty.CaptureSemantic,
	}
	return exec, sink
}

func TestExplicitSingleExchange(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{"", prompty.StreamNative, prompty.StreamBuffered} {
		t.Run("generation/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			f := generationServer(t, mode, firstJSON, lastJSON)
			exec, sink := generationCapture(mode)
			// Act.
			res, err := checkedIngressInvoke(context.Background(), adapter.NewClient(f.provider), exec, mode)
			// Assert.
			t.Logf("physical requests=%d", f.count.Load())
			require.NoError(t, err)
			require.EqualValues(t, 1, f.count.Load())
			require.Equal(t, prompty.OutcomeIncomplete, res.Outcome)
			require.NotEmpty(t, sink.records)
			for _, r := range sink.records {
				require.NotContains(t, string(r.Projection.Payload), "c2VjcmV0")
			}
			require.True(t, res.ContinuationUnavailable)
		})
		t.Run("signed/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			const signed = `{"candidates":[{"content":{"role":"model","parts":[{},{"thoughtSignature":"AQI="},{"functionCall":{"name":"lookup","id":"x","args":{"n":1}},"thoughtSignature":"AAH/"}]},"finishReason":"STOP"}]}`
			f := generationServer(t, mode, signed, lastJSON)
			client := adapter.NewClient(f.provider)
			// Act.
			res, err := checkedIngressInvoke(t.Context(), client, prompty.SimplePrompt("fixture"), mode)
			require.NoError(t, err)
			wire, err := prompty.MarshalResponse(res, prompty.WirePolicy{State: prompty.StatePreserve})
			require.NoError(t, err)
			restored, err := prompty.UnmarshalResponse(wire)
			require.NoError(t, err)
			msg, err := restored.AssistantMessage()
			require.NoError(t, err)
			exec := prompty.SimplePrompt("fixture").AddMessage(msg)
			exec = exec.AddMessage(
				prompty.ChatMessage{
					Role: prompty.RoleTool,
					Content: []prompty.ContentPart{
						prompty.ToolResultPart{
							ToolCallID: "x",
							Name:       "lookup",
							Content:    []prompty.ContentPart{prompty.TextPart{Text: "ok"}},
						},
					},
				},
			)
			_, err = checkedIngressInvoke(t.Context(), client, exec, mode)
			// Assert.
			require.NoError(t, err)
			require.Len(t, msg.ProviderState, 2)
			require.Equal(t, 0, msg.ProviderState[0].PartIndex)
			require.Equal(t, 1, msg.ProviderState[1].PartIndex)
			require.EqualValues(t, 2, f.count.Load())
			<-f.bodies
			var body struct {
				Contents []*genai.Content `json:"contents"`
			}
			require.NoError(t, json.Unmarshal([]byte(<-f.bodies), &body))
			require.Len(t, body.Contents, 3)
			parts := body.Contents[1].Parts
			require.Len(t, parts, 2)
			require.Equal(t, []byte{1, 2}, parts[0].ThoughtSignature)
			require.Equal(t, []byte{0, 1, 255}, parts[1].ThoughtSignature)
			require.Equal(t, "x", parts[1].FunctionCall.ID)
			require.Equal(t, "x", body.Contents[2].Parts[0].FunctionResponse.ID)
		})
	}
}
