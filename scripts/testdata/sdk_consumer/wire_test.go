package main

import (
	"fmt"
	p "github.com/skosovsky/prompty"
	"net/http"
)

func (x *exchange) serve(w http.ResponseWriter, r *http.Request) {
	n := x.calls.Add(1)
	w.Header().Set("Content-Type", "application/json")
	if x.scenario == "rate" || x.scenario == "controlled" && n == 1 {
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":"fixture rate"}`)
		return
	}
	native := x.mode == p.StreamNative
	if native {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	if x.provider == "ollama" || x.provider == "external" {
		w.Header().Set("Content-Type", "application/x-ndjson")
	}
	first, end := x.wire(native)
	if !native && x.scenario == "cut" {
		fmt.Fprint(w, "{")
		return
	}
	fmt.Fprint(w, first)
	if !native {
		return
	}
	w.(http.Flusher).Flush()
	switch x.scenario {
	case "cancel-first":
		fmt.Fprint(w, end)
	case "cut":
		return
	case "unknown":
		if x.provider == "ollama" || x.provider == "external" {
			fmt.Fprintln(w, `{"type":"future"}`)
		} else {
			fmt.Fprint(w, "event: future\ndata: {\"type\":\"future\"}\n\n")
		}
	default:
		fmt.Fprint(w, end)
	}
}

func (x *exchange) wire(native bool) (string, string) {
	reason := "stop"
	if x.scenario == "length" {
		reason = "length"
	}
	switch x.provider {
	case "openai":
		msg := `{"role":"assistant","content":"ok"}`
		if x.scenario == "refusal" {
			msg = `{"role":"assistant","refusal":"no"}`
		}
		if native {
			return `data: {"id":"c","model":"fixture","object":"chat.completion.chunk","choices":[{"index":0,"delta":` + msg + `}]}` + "\n\n",
				`data: {"id":"c","model":"fixture","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"` + reason + `"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\ndata: [DONE]\n\n"
		}
		return `{"id":"c","model":"fixture","choices":[{"index":0,"message":` + msg + `,"finish_reason":"` + reason + `"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`, ""
	case "anthropic":
		reason = map[string]string{"stop": "end_turn", "length": "max_tokens"}[reason]
		if x.scenario == "refusal" {
			reason = "refusal"
		}
		if native {
			return `event: message_start
data: {"type":"message_start","message":{"id":"m","model":"fixture","role":"assistant","type":"message","content":[],"usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"ok"}}

`, `event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"` + reason + `"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`
		}
		return `{"id":"m","model":"fixture","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"` + reason + `","usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":2}}`, ""
	case "gemini":
		reason = map[string]string{"stop": "STOP", "length": "MAX_TOKENS"}[reason]
		if x.scenario == "refusal" {
			reason = "SAFETY"
		}
		first := `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]}`
		last := `"finishReason":"` + reason + `"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`
		if native {
			return "data: " + first + "}]}\n\n", "data: {\"candidates\":[{" + last + "\n\n"
		}
		return first + "," + last, ""
	case "ollama":
		first := `{"message":{"role":"assistant","content":"ok"}`
		last := `"done":true,"done_reason":"` + reason + `","prompt_eval_count":3,"eval_count":2}`
		if native {
			return first + "}\n", "{" + last + "\n"
		}
		return first + "," + last, ""
	default:
		if x.scenario == "refusal" {
			reason = "refusal"
		}
		if !native {
			return "ok\n" + reason + "\n", ""
		}
		return "ok\n", reason + "\n"
	}
}
