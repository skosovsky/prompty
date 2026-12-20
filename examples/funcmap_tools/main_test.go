package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	openaisdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/skosovsky/prompty"
)

func TestToolPromptDelivery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		finish, message string
		outcome         prompty.Outcome
	}{
		{"stop", `"content":"done"`, prompty.OutcomeCompleted},
		{"length", `"content":"part"`, prompty.OutcomeIncomplete},
		{"stop", `"refusal":"part"`, prompty.OutcomeRefusal},
		{"tool_calls", `"tool_calls":[{"id":"one","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]`, prompty.OutcomeToolCalls},
	} {
		t.Run(string(tc.outcome), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				checkToolRequest(t, r)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(
					w,
					fmt.Sprintf(
						`{"id":"fixture","model":"fixture","choices":[{"index":0,"message":{"role":"assistant",%s},"finish_reason":"%s"}]}`,
						tc.message,
						tc.finish,
					),
				)
			}))
			defer server.Close()
			sdk := openaisdk.NewClient(
				option.WithHTTPClient(server.Client()), option.WithBaseURL(server.URL),
				option.WithAPIKey("fixture"),
				option.WithMaxRetries(0),
			)
			// Act.
			text, err := run(t.Context(), toolClient(&sdk, server.URL, "fixture"))
			// Assert.
			if calls.Load() != 1 {
				t.Fatalf("requests %d, err %v", calls.Load(), err)
			}
			if tc.outcome == prompty.OutcomeCompleted {
				if err != nil || text != "done" {
					t.Fatalf("completed text length %d, err %v", len(text), err)
				}
				return
			}
			var outcome *prompty.OutcomeError
			if text != "" || !errors.As(err, &outcome) || outcome.Outcome != tc.outcome {
				t.Fatalf("text length %d, err %v", len(text), err)
			}
		})
	}
}

func checkToolRequest(t *testing.T, r *http.Request) {
	t.Helper()
	var request struct {
		Model string `json:"model"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).
		Decode(&request); err != nil || request.Model != "fixture" || len(request.Tools) != 1 ||
		request.Tools[0].Function.Name != "get_weather" {
		t.Error("expected the YAML tool and selected model")
	}
}
