package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	openaisdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	openaiadapter "github.com/skosovsky/prompty/adapter/openai"
)

func TestDirectBYOTCheckedHTTP(t *testing.T) {
	t.Parallel()
	for _, finish := range []string{"stop", "length"} {
		t.Run(finish, func(t *testing.T) {
			t.Parallel()
			// Arrange: materialize the exact quickstart input and observe the actual SDK request.
			request := make(chan observedRequest, 1)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body observedRequest
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				select {
				case request <- body:
				default:
					t.Error("unexpected extra request")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(
					w,
					`{"id":"fixture","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"4"},"finish_reason":"%s"}]}`,
					finish,
				)
			}))
			defer server.Close()
			execution, err := materialize(t.Context(), Question{Text: "What is 2+2?"})
			require.NoError(t, err)
			sdk := openaisdk.NewClient(
				option.WithAPIKey("fixture"),
				option.WithMaxRetries(0),
				option.WithBaseURL(server.URL),
				option.WithHTTPClient(server.Client()),
			)
			client := adapter.NewClient(
				openaiadapter.New(
					openaiadapter.WithClient(&sdk),
					openaiadapter.WithModel("fixture"),
					openaiadapter.WithProfiles(server.URL),
				),
			)
			// Act.
			text, err := prompty.ExecuteAsText(t.Context(), client, execution)
			// Assert.
			if finish == "length" {
				require.ErrorIs(t, err, prompty.ErrResponseOutcome)
				require.Empty(t, text)
			} else {
				require.NoError(t, err)
				require.Equal(t, "4", text)
			}
			require.Len(t, request, 1)
			body := <-request
			require.Len(t, body.Messages, 2)
			require.Equal(t, "user", body.Messages[1].Role)
			require.Equal(t, "What is 2+2?", body.Messages[1].Content)
		})
	}
}

type observedRequest struct {
	Messages []observedMessage `json:"messages"`
}

type observedMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
