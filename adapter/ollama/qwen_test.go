package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/ollama/ollama/api"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

const qwenModel = "qwen3:8b"
const qwenText = `{"message":{"role":"assistant","content":"Hanoi"}}`
const qwenStop = `{"done":true,"done_reason":"stop"}`

const qwenCall = `{"message":{"role":"assistant","tool_calls":[{"id":"id_7","function":{"name":"lookup","arguments":{"city":"Hanoi"}}}]}}`

type recordedChat struct {
	sdk    *api.Client
	frames []string
	cancel context.CancelFunc
}

func (r *recordedChat) Chat(ctx context.Context, req *api.ChatRequest, fn api.ChatResponseFunc) error {
	return r.sdk.Chat(ctx, req, func(raw api.ChatResponse) error {
		label := raw.Message.Content
		if raw.Done {
			label = "done"
		} else if len(raw.Message.ToolCalls) > 0 {
			label = "tool"
		}
		r.frames = append(r.frames, label)
		err := fn(raw)
		if raw.Done && r.cancel != nil {
			r.cancel()
		}
		return err
	})
}

func qwenServer(t *testing.T, lines []string) (*recordedChat, chan api.ChatRequest) {
	t.Helper()
	calls := make(chan api.ChatRequest, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.ChatRequest
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid Chat request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case calls <- req:
		default:
			t.Error("excess request")
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		for _, line := range lines {
			_, _ = fmt.Fprintln(w, line)
		}
	}))
	t.Cleanup(server.Close)
	endpoint, err := url.Parse(server.URL)
	require.NoError(t, err)
	var chat recordedChat
	chat.sdk = api.NewClient(endpoint, server.Client())
	return &chat, calls
}

func TestQwenCallbacks(t *testing.T) {
	t.Parallel()
	for _, tools := range []bool{false, true} {
		t.Run(fmt.Sprintf("tools=%t", tools), func(t *testing.T) {
			t.Parallel()
			// Arrange
			lines := []string{qwenText}
			want := []string{"Hanoi"}
			exec := prompty.SimplePrompt("fixture")
			if tools {
				lines = append(lines, qwenCall)
				want = append(want, "tool")
				exec.Tools = []prompty.ToolDefinition{
					{
						Name: "lookup",
						Parameters: prompty.JSONDocument(
							`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
						),
					},
				}
			}
			chat, calls := qwenServer(t, append(lines, qwenStop))
			a := New(WithClient(chat), WithModel(qwenModel))
			req, err := a.Translate(exec)
			require.NoError(t, err)
			// Act
			var parts []prompty.ContentPart
			var outcome prompty.Outcome
			for frame, frameErr := range a.StreamEvents(t.Context(), req) {
				require.NoError(t, frameErr)
				parts = append(parts, frame.Content...)
				if frame.Kind == prompty.StreamFinish {
					outcome = frame.Outcome
				}
			}
			// Assert
			require.Len(t, calls, 1)
			sent := <-calls
			require.Equal(t, qwenModel, sent.Model)
			require.True(t, *sent.Stream)
			require.Len(t, sent.Tools, len(exec.Tools))
			require.Equal(t, append(want, "done"), chat.frames)
			require.Len(t, parts, len(want))
			require.Equal(t, "Hanoi", parts[0].(prompty.TextPart).Text)
			if tools {
				require.Equal(t, prompty.OutcomeToolCalls, outcome)
				call := parts[1].(prompty.ToolCallPart)
				require.Equal(t, "id_7", call.ID)
				require.Equal(t, "lookup", call.Name)
				require.JSONEq(t, `{"city":"Hanoi"}`, call.Args)
			} else {
				require.Equal(t, prompty.OutcomeCompleted, outcome)
			}
		})
	}
}

func TestQwenAbort(t *testing.T) {
	t.Parallel()
	for _, native := range []bool{false, true} {
		for _, cancelled := range []bool{false, true} {
			t.Run(fmt.Sprintf("native=%t/cancel=%t", native, cancelled), func(t *testing.T) {
				t.Parallel()
				checkQwenAbort(t, native, cancelled)
			})
		}
	}
}

func checkQwenAbort(t *testing.T, native, cancelled bool) {
	t.Helper()
	// Arrange
	lines := []string{qwenText}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if cancelled {
		lines = []string{`{"message":{"content":"Hanoi"},"done":true,"done_reason":"stop"}`}
	}
	chat, calls := qwenServer(t, lines)
	if cancelled {
		chat.cancel = cancel
	}
	a := New(WithClient(chat), WithModel(qwenModel))
	req, err := a.Translate(prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	// Act
	var confirmed bool
	if native {
		for frame, frameErr := range a.StreamEvents(ctx, req) {
			if frameErr != nil {
				err = frameErr
				break
			}
			if frame.Kind == prompty.StreamFinish {
				confirmed = true
			}
		}
	} else {
		var resp *api.ChatResponse
		resp, err = a.Execute(ctx, req)
		confirmed = resp != nil
	}
	// Assert
	require.Len(t, calls, 1)
	require.False(t, confirmed)
	if cancelled {
		require.ErrorIs(t, err, context.Canceled)
	} else {
		require.Error(t, err)
	}
}

func TestCloudRejectsFormat(t *testing.T) {
	t.Parallel()
	// Arrange an incorrect positive claim.
	const endpoint = "https://ollama.com"
	a := New(WithModel("fixture"), WithProfiles(endpoint, task43Profile(endpoint)))
	exec := prompty.SimplePrompt("fixture")
	exec.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(formatFixtureSchema)}
	// Act
	req, err := a.Translate(exec)
	// Assert
	require.ErrorIs(t, err, adapter.ErrUnsupportedCapability)
	require.Nil(t, req)
}

func TestQwenProtocolEOF(t *testing.T) {
	t.Parallel()
	// Arrange
	client, calls := nativeFixture(t, []string{qwenText})
	// Act
	stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	// Assert
	require.ErrorIs(t, status.Err, prompty.ErrStreamProtocol)
	require.Equal(t, int32(1), calls.Load())
}

func TestChatCloudTag(t *testing.T) {
	t.Parallel()
	for model, cloud := range map[string]bool{"office-cloud": false, "localhost:5000/team/office-cloud": false, "fixture:cloud": true, "fixture:8b-cloud": true, "fixture:Cloud": true, "fixture:local": false} {
		t.Run(model, func(t *testing.T) {
			t.Parallel()
			// Arrange
			const endpoint = "http://localhost:11434"
			profile := task43Profile(endpoint)
			profile.Identity.Model = model
			a := New(WithModel(model), WithProfiles(endpoint, profile))
			exec := prompty.SimplePrompt("fixture")
			exec.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(formatFixtureSchema)}
			// Act
			_, err := a.Translate(exec)
			// Assert
			if cloud {
				require.ErrorIs(t, err, adapter.ErrUnsupportedCapability)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestChatPointerHistory(t *testing.T) {
	t.Parallel()
	// Arrange
	a := New(WithModel(qwenModel))
	image := &prompty.MediaPart{MIMEType: "image/png", Data: []byte{1, 2, 3}}
	call := &prompty.ToolCallPart{Name: "lookup", ID: "id_7", Args: "{}"}
	exec := prompty.SimplePrompt("fixture")
	exec.Messages[0].Content = append(exec.Messages[0].Content, image)
	exec = exec.AddMessage(prompty.ChatMessage{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{call}})
	original := exec.Messages[1].Content[0]
	// Act
	req, err := a.Translate(exec)
	// Assert
	require.NoError(t, err)
	require.Len(t, req.Messages[0].Images, 1)
	require.Equal(t, image.Data, []byte(req.Messages[0].Images[0]))
	require.Len(t, req.Messages[1].ToolCalls, 1)
	require.Equal(t, call.ID, req.Messages[1].ToolCalls[0].ID)
	require.Same(t, original, exec.Messages[1].Content[0])
}

func TestChatRejectPointerMedia(t *testing.T) {
	t.Parallel()
	for _, role := range []prompty.Role{prompty.RoleUser, prompty.RoleAssistant, prompty.RoleSystem} {
		// Arrange
		part := &prompty.MediaPart{MIMEType: "application/pdf", Data: []byte{1}}
		exec := prompty.SimplePrompt("fixture").
			AddMessage(prompty.ChatMessage{Role: role, Content: []prompty.ContentPart{part}})
		// Act
		req, err := New(WithModel(qwenModel)).Translate(exec)
		// Assert
		require.Error(t, err)
		require.Nil(t, req)
	}
}
