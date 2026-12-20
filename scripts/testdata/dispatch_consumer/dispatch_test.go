package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	"github.com/skosovsky/prompty/adapter/gemini"
	"github.com/skosovsky/prompty/adapter/openai"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
	"google.golang.org/genai"
)

type denied struct{ calls *atomic.Int32 }

func (denied) Manifest() toolsy.ToolManifest {
	return toolsy.ToolManifest{Name: "lookup", Parameters: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}}
}
func (d denied) Execute(context.Context, *toolsy.RunEnv, toolsy.ToolInput, func(toolsy.Chunk) error) error {
	d.calls.Add(1)
	return dispatch.NewBusinessError("private-marker")
}
func host(t *testing.T, identity p.ProfileIdentity, calls *atomic.Int32) (*dispatch.Bridge, *p.PromptExecution) {
	t.Helper()
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).Use(dispatch.MapBusinessErrors).Add(denied{calls}).Build()
	must(t, err)
	v, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"lookup"}})
	must(t, err)
	cfg := dispatch.Config{Destination: identity, Projection: dispatch.Projection{AllowBusinessError: true}, Access: func(context.Context) (dispatch.Grant, error) {
		return dispatch.Grant{ViewID: v.Snapshot().ID, Names: []string{"lookup"}}, nil
	}}
	bridge, err := dispatch.New(t.Context(), v, cfg)
	must(t, err)
	e, err := bridge.Request(t.Context(), p.SimplePrompt("fixture"))
	must(t, err)
	return bridge, e
}

func TestDispatchBusinessFailureHTTP(t *testing.T) {
	for _, provider := range []string{"anthropic", "gemini", "openai", "ollama"} {
		t.Run(provider, func(t *testing.T) {
			// Arrange
			var calls, requests atomic.Int32
			body := make(chan string, 4)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				raw, _ := io.ReadAll(r.Body)
				body <- string(raw)
				w.Header().Set("Content-Type", "application/json")
				if provider == "gemini" {
					_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"done"}]},"finishReason":"STOP"}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"id":"msg_fixture","type":"message","role":"assistant","model":"fixture","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":4,"output_tokens":1}}`)
			}))
			defer server.Close()
			client := sdkConsumer(t, provider, server)
			if provider == "gemini" {
				sdkClient, err := genai.NewClient(t.Context(), &genai.ClientConfig{APIKey: "fixture", Backend: genai.BackendGeminiAPI, HTTPClient: server.Client(), HTTPOptions: genai.HTTPOptions{BaseURL: server.URL, APIVersion: "v1beta"}})
				must(t, err)
				profile := p.CapabilityProfile{Identity: p.ProfileIdentity{Provider: provider, Endpoint: server.URL, Model: "fixture"}, Provenance: "local", Capabilities: map[string]p.CapabilitySupport{p.CapabilityTools: p.CapabilitySupported}}
				client = adapter.NewClient(gemini.New(gemini.WithNativeJSONSchema(), gemini.WithClient(sdkClient), gemini.WithModel("fixture"), gemini.WithProfiles(server.URL, profile)))
			}
			b, e := host(t, p.ProfileIdentity{Provider: provider, Endpoint: server.URL, Model: "fixture"}, &calls)
			call := p.ToolCallPart{ID: "native", Name: "lookup", Args: "{}"}
			response := p.NewResponse([]p.ContentPart{call})
			batch, err := b.Admit(t.Context(), e, response, nil, []dispatch.Identity{{CallID: "native", OperationID: "order", AttemptID: "try", ActivityID: "activity"}})
			must(t, err)
			// Act
			err = batch.Run(t.Context())
			// Assert
			check(t, calls.Load() == 1, "expected one local execution")
			if provider == "openai" || provider == "ollama" {
				check(t, errors.Is(err, dispatch.ErrProjection), "unsupported provider admitted business error")
				// Exercise the adapter independently with an explicit error result.
				e = e.AddMessage(p.ChatMessage{Role: p.RoleAssistant, Content: response.Content}).AddMessage(p.ChatMessage{Role: p.RoleTool, Content: []p.ContentPart{p.ToolResultPart{Name: "lookup", ToolCallID: "native", IsError: true, Content: []p.ContentPart{p.TextPart{Text: "safe"}}}}})
				_, err = client.Execute(t.Context(), e)
				check(t, errors.Is(err, adapter.ErrUnsupportedContentType) && requests.Load() == 0, "error flag not rejected before HTTP")
				return
			}
			must(t, err)
			next, err := batch.Execution()
			must(t, err)
			_, err = client.Execute(t.Context(), next)
			must(t, err)
			check(t, requests.Load() == 1, "wrong provider attempt count")
			wire := <-body
			check(t, !strings.Contains(wire, "private-marker") && strings.Contains(wire, "Tool rejected the request."), "unsafe projection")
			if provider == "gemini" {
				check(t, strings.Contains(wire, `"error":`) && !strings.Contains(wire, `"output":`), "missing function error")
			} else {
				check(t, strings.Contains(wire, `"is_error":true`), "missing is_error")
			}
		})
	}
}

func TestDispatchResponsesHosted(t *testing.T) {
	// Arrange
	var calls, requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_fixture","model":"fixture","status":"completed","output":[{"type":"web_search_call","id":"ws_fixture","status":"completed","action":{"type":"search","queries":["reference"]}},{"id":"fc_fixture","type":"function_call","call_id":"native","name":"lookup","arguments":"{}","status":"completed"}]}`)
	}))
	defer server.Close()
	identity := p.ProfileIdentity{Provider: "openai.responses", Endpoint: server.URL + "/v1", Model: "fixture"}
	client := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(identity.Endpoint), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))
	profile := p.CapabilityProfile{Identity: identity, Provenance: "local", Capabilities: map[string]p.CapabilitySupport{}}
	for _, key := range []string{p.CapabilityResponseCreate, p.CapabilityTools, p.CapabilityProviderState, p.CapabilityHostedWebSearch} {
		profile.Capabilities[key] = p.CapabilitySupported
	}
	manager := openai.NewResponses("fixture", openai.WithClient(&client), openai.WithModel(identity.Model), openai.WithProfiles(identity.Endpoint, profile))
	bridge, e := host(t, identity, &calls)
	e.HostedTools = []p.HostedToolRequest{{Kind: openai.HostedWebSearch}}
	original, err := manager.Create(t.Context(), p.RemoteResponseRequest{Execution: e, Store: new(false)})
	must(t, err)
	check(t, requests.Load() == 1, "first turn missing")
	// Act
	b, err := bridge.Admit(t.Context(), e, original.Response, nil, []dispatch.Identity{{CallID: "native", OperationID: "order", AttemptID: "attempt", ActivityID: "activity"}})
	must(t, err)
	err = b.Run(t.Context())
	// Assert
	check(t, errors.Is(err, dispatch.ErrProjection) && calls.Load() == 1, "hosted search entered local queue or error escaped")
	msg, err := original.Response.AssistantMessage()
	must(t, err)
	next := e.AddMessage(msg).AddMessage(p.ChatMessage{Role: p.RoleTool, Content: []p.ContentPart{p.ToolResultPart{Name: "lookup", ToolCallID: "native", IsError: true, Content: []p.ContentPart{p.TextPart{Text: "safe"}}}}})
	_, err = manager.Create(t.Context(), p.RemoteResponseRequest{Execution: next, Store: new(false)})
	check(t, errors.Is(err, adapter.ErrUnsupportedCapability) && requests.Load() == 1, "unsupported continuation sent")
}

func TestDispatchGeminiRepeatedID(t *testing.T) {
	// Arrange
	var requests, calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"new","name":"lookup","args":{}}},{"functionCall":{"id":"prior","name":"lookup","args":{}}}]},"finishReason":"STOP"}]}`)
	}))
	defer server.Close()
	sdkClient, err := genai.NewClient(t.Context(), &genai.ClientConfig{APIKey: "fixture", Backend: genai.BackendGeminiAPI, HTTPClient: server.Client(), HTTPOptions: genai.HTTPOptions{BaseURL: server.URL, APIVersion: "v1beta"}})
	must(t, err)
	d := p.ProfileIdentity{Provider: "gemini", Endpoint: server.URL, Model: "fixture"}
	profile := p.CapabilityProfile{Identity: d, Provenance: "test", Capabilities: map[string]p.CapabilitySupport{p.CapabilityTools: p.CapabilitySupported}}
	client := adapter.NewClient(gemini.New(gemini.WithNativeJSONSchema(), gemini.WithClient(sdkClient), gemini.WithModel(d.Model), gemini.WithProfiles(server.URL, profile)))
	b, e := host(t, d, &calls)
	e = e.AddMessage(p.ChatMessage{Role: p.RoleAssistant, Content: []p.ContentPart{p.ToolCallPart{ID: "prior", Name: "lookup", Args: "{}"}}}).AddMessage(p.ChatMessage{Role: p.RoleTool, Content: []p.ContentPart{p.ToolResultPart{Name: "lookup", ToolCallID: "prior", Content: []p.ContentPart{p.TextPart{Text: "done"}}}}})
	ids := []dispatch.Identity{{CallID: "new", OperationID: "op1", AttemptID: "try1", ActivityID: "act1"}, {CallID: "prior", OperationID: "op2", AttemptID: "try2", ActivityID: "act2"}}
	// Act
	reply, sendErr := client.Execute(t.Context(), e)
	must(t, sendErr)
	batch, err := b.Admit(t.Context(), e, reply, sendErr, ids)
	// Assert
	check(t, errors.Is(err, dispatch.ErrIdentity) && batch == nil, "admission allowed reuse of a native ID")
	check(t, requests.Load() == 1 && calls.Load() == 0, "unexpected dispatch")
}
