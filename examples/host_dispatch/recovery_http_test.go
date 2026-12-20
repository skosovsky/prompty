package hostdispatch

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	openaiadapter "github.com/skosovsky/prompty/adapter/openai"
)

func recoveryModel(t *testing.T) *Fixture {
	t.Helper()
	f := &Fixture{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.requests = append(f.requests, raw)
		count := len(f.requests)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if count == 1 {
			_, _ = io.WriteString(
				w,
				`{"id":"fixture","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"native-one","type":"function","function":{"name":"alpha","arguments":"{\"id\":9007199254740993}"}},{"id":"native-two","type":"function","function":{"name":"beta","arguments":"{\"id\":9007199254740993}"}}]},"finish_reason":"tool_calls"}]}`,
			)
			return
		}
		_, _ = io.WriteString(
			w,
			`{"id":"final","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`,
		)
	}))
	t.Cleanup(f.Server.Close)
	sdk := openai.NewClient(
		option.WithBaseURL(f.Server.URL),
		option.WithHTTPClient(f.Server.Client()),
		option.WithAPIKey("offline-fixture"),
		option.WithMaxRetries(0),
	)
	f.Destination = prompty.ProfileIdentity{Provider: "openai", Endpoint: f.Server.URL, Model: "fixture"}
	profile := prompty.CapabilityProfile{
		Identity:     f.Destination,
		Provenance:   "offline recovery test",
		Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported},
	}
	f.Client = adapter.NewClient(
		openaiadapter.New(
			openaiadapter.WithClient(&sdk),
			openaiadapter.WithModel("fixture"),
			openaiadapter.WithProfiles(f.Server.URL, profile),
		),
	)
	return f
}

func verifyNextRequest(t *testing.T, f *Fixture, execution *prompty.PromptExecution) {
	t.Helper()
	require.Len(t, f.Requests(), 1)
	final, err := f.Client.Execute(t.Context(), execution)
	require.NoError(t, err)
	text, err := final.CompletedText()
	require.NoError(t, err)
	require.Equal(t, "done", text)
	requests := f.Requests()
	require.Len(t, requests, 2)
	body, err := DecodeRequests(requests[1])
	require.NoError(t, err)
	messages := body["messages"].([]any)
	require.Len(t, messages, 4)
	assistant := messages[1].(map[string]any)
	require.Equal(t, "assistant", assistant["role"])
	calls := assistant["tool_calls"].([]any)
	require.Len(t, calls, 2)
	for i, id := range fixtureIDs() {
		require.Equal(t, id.CallID, calls[i].(map[string]any)["id"])
		result := messages[2+i].(map[string]any)
		require.Equal(t, "tool", result["role"])
		require.Equal(t, id.CallID, result["tool_call_id"])
	}
}
