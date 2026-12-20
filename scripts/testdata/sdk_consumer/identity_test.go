package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	p "github.com/skosovsky/prompty"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

type trackedStream struct {
	p.Invoker
	stream *p.Stream
}

func (c *trackedStream) ExecuteStream(ctx context.Context, e *p.PromptExecution, m p.StreamMode) *p.Stream {
	c.stream = c.Invoker.ExecuteStream(ctx, e, m)
	return c.stream
}

func writeIdentity(w http.ResponseWriter, provider string) {
	w.Header().Set("Content-Type", "text/event-stream")
	if provider == "ollama" {
		w.Header().Set("Content-Type", "application/x-ndjson")
	}
	event := func(name string, data any) {
		b, _ := json.Marshal(data)
		if name != "" {
			fmt.Fprintf(w, "event: %s\n", name)
		}
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	type obj = map[string]any
	if provider == "anthropic" {
		event("message_start", obj{"type": "message_start", "message": obj{"type": "message", "role": "assistant", "model": "fixture", "id": "msg_fixture", "content": []obj{}, "usage": obj{"input_tokens": 3, "output_tokens": 0}}})
	}
	for i, text := range []string{`{"amount":`, "2", "1", "}"} {
		switch provider {
		case "openai":
			event("", obj{"id": "chatcmpl_fixture", "model": "fixture", "object": "chat.completion.chunk", "choices": []obj{{"index": 0, "delta": obj{"content": text}}}})
		case "gemini":
			candidate := obj{"content": obj{"role": "model", "parts": []obj{{"text": text}}}}
			if i == 3 {
				candidate["finishReason"] = "STOP"
			}
			event("", obj{"candidates": []obj{candidate}})
		case "ollama":
			json.NewEncoder(w).Encode(obj{"model": "fixture", "message": obj{"role": "assistant", "content": text}, "done": false})
		case "anthropic":
			index := []int{0, 1, 0, 2}[i]
			if i == 2 {
				event("content_block_delta", obj{"type": "content_block_delta", "index": index, "delta": obj{"type": "text_delta", "text": text}})
			} else {
				event("content_block_start", obj{"type": "content_block_start", "index": index, "content_block": obj{"type": "text", "text": text}})
			}
		}
	}
	switch provider {
	case "anthropic":
		for i := range 3 {
			event("content_block_stop", obj{"type": "content_block_stop", "index": i})
		}
		event("message_delta", obj{"type": "message_delta", "delta": obj{"stop_reason": "end_turn"}, "usage": obj{"output_tokens": 3}})
		event("message_stop", obj{"type": "message_stop"})
	case "openai":
		event("", obj{"id": "chatcmpl_fixture", "model": "fixture", "object": "chat.completion.chunk", "choices": []obj{{"index": 0, "delta": obj{}, "finish_reason": "stop"}}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	case "ollama":
		json.NewEncoder(w).Encode(obj{"model": "fixture", "message": obj{"role": "assistant"}, "done": true, "done_reason": "stop"})
	}
}

func TestConsumerStructuredIdentity(t *testing.T) {
	type payment struct {
		Amount int `json:"amount"`
	}
	for _, provider := range []string{"anthropic", "openai", "gemini", "ollama"} {
		t.Run(provider, func(t *testing.T) {
			// Arrange
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); writeIdentity(w, provider) }))
			defer server.Close()
			client := &trackedStream{Invoker: sdkConsumer(t, provider, server)}
			e := p.SimplePrompt("fixture")
			e.ResponseFormat = &p.SchemaDefinition{Name: "payment", Schema: p.JSONDocument(`{"type":"object","properties":{"amount":{"type":"integer"}},"required":["amount"],"additionalProperties":false}`)}
			if provider == "gemini" {
				// Gemini's mapped schema dialect omits additionalProperties.
				e.ResponseFormat.Schema = p.JSONDocument(`{"type":"object","properties":{"amount":{"type":"integer"}},"required":["amount"]}`)
			}
			// Act
			var failure error
			var items []payment
			for item, err := range p.StreamStructuredOutput[payment](t.Context(), client, e, p.StreamNative) {
				if err != nil {
					failure = err
					break
				}
				items = append(items, item)
			}
			// Assert
			t.Logf("requests=%d items=%v err=%v", calls.Load(), items, failure)
			check(t, calls.Load() == 1, "expected one request")
			status := client.stream.Status()
			text, err := status.Result.StrictText()
			must(t, err)
			t.Logf("assembled %s", text)
			if provider == "anthropic" {
				check(t, len(items) == 1 && items[0].Amount == 21 && errors.Is(failure, p.ErrStreamProtocol) && status.Result.ContinuationUnavailable && text == `{"amount":12}`, "interleaved blocks must fail")
				return
			}
			must(t, failure)
			check(t, len(items) == 1 && items[0].Amount == 21 && text == `{"amount":21}` && status.State == p.StreamCompleted, "ordered stream")
		})
	}
}

type checkedPayment struct {
	Amount int `json:"amount"`
}

func (v checkedPayment) Validate() error {
	if v.Amount == 0 {
		return errors.New("zero amount")
	}
	return nil
}

func TestConsumerLateRefusal(t *testing.T) {
	for _, text := range []string{"No thank you", "{", `{"amount":0}`} {
		// Arrange
		var calls atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `event: message_start
data: {"type":"message_start","message":{"type":"message","role":"assistant","model":"fixture","id":"msg_fixture","content":[],"usage":{"input_tokens":3,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":%q}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"refusal"},"usage":{"output_tokens":9}}

event: message_stop
data: {"type":"message_stop"}

`, text)
		}))
		defer server.Close()
		c := &trackedStream{Invoker: sdkConsumer(t, "anthropic", server)}
		e := p.SimplePrompt("fixture")
		e.ResponseFormat = &p.SchemaDefinition{Name: "payment", Schema: p.JSONDocument(`{"type":"object","properties":{"amount":{"type":"integer"}},"required":["amount"],"additionalProperties":false}`)}
		// Act
		var terminal error
		for _, err := range p.StreamStructuredOutput[checkedPayment](t.Context(), c, e, p.StreamNative) {
			terminal = err
		}
		st := c.stream.Status()
		// Assert
		if !errors.Is(terminal, p.ErrResponseOutcome) || st.Result.Outcome != p.OutcomeRefusal || calls.Load() != 1 || st.Result.Usage.CompletionTokens != 9 {
			t.Error("refusal lost")
		}
	}
}
