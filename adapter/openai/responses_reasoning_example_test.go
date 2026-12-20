package openai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/skosovsky/prompty"
)

func ExampleNewResponses_reasoningState() {
	// Offline SDK fixture; the host owns storage and the model-specific profile.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeReasoningResponse(w, responseReasoningFixture)
	}))
	defer server.Close()
	manager := reasoningFixtureAdapter(server)
	exec := prompty.SimplePrompt("First question")
	exec.Requirements.Capabilities = []string{prompty.CapabilityProviderState}
	first, err := manager.Create(
		context.Background(),
		prompty.RemoteResponseRequest{Execution: exec, Store: new(false)},
	)
	if err != nil {
		panic(err)
	}
	// Preserve required state with the exact assistant content, not summary alone.
	next := prompty.SimplePrompt("Follow-up question")
	history, err := first.Response.AssistantMessage()
	if err != nil {
		panic(err)
	}
	next.Messages = append([]prompty.ChatMessage{history}, next.Messages...)
	result, err := manager.Create(
		context.Background(),
		prompty.RemoteResponseRequest{Execution: next, Store: new(false)},
	)
	if err != nil {
		panic(err)
	}
	answer := result.Response
	if prompty.ValidateResponseMetadata(answer) != nil || answer.Outcome != prompty.OutcomeCompleted ||
		len(answer.Content) != 2 {
		return
	}
	if _, ok := answer.Content[0].(prompty.ReasoningPart); !ok {
		return
	}
	text, textErr := prompty.StrictTextFromParts(answer.Content[1:])
	if textErr != nil {
		return
	}
	fmt.Println(text)
	// Output:
	// answer
}
