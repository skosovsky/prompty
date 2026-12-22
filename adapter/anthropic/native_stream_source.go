package anthropic

import (
	"bytes"
	"encoding/json"

	"github.com/skosovsky/prompty"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/skosovsky/prompty/adapter"
)

// Validate consumed source fields before SDK conveniences can coerce a value.
// Optional provider fields remain allowed; unknown semantic variants are rejected
// by the stream state machine rather than an accidental source-field whitelist.
func validateNativeEventSource(event anthropic.MessageStreamEventUnion) error {
	raw := []byte(event.RawJSON())
	var fields map[string]json.RawMessage
	if !uniqueSyntheticJSON(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return adapter.ErrInvalidResponse
	}
	kind, ok := sourceString(fields, wireType, true)
	if !ok || kind != event.Type || !validEventFields(kind, fields) {
		return adapter.ErrInvalidResponse
	}
	switch kind {
	case wireContentBlockStart, wireContentBlockDelta, wireContentBlockStop:
		index, validIndex := sourceIndex(fields, "index")
		if !validIndex || index != event.Index {
			return adapter.ErrInvalidResponse
		}
	}
	switch kind {
	case wireMessageStart:
		return validateNativeMessageStart(fields)
	case wireMessageDelta:
		return validateNativeMessageDelta(fields)
	case wireContentBlockStart:
		return validateNativeBlockStart(fields)
	}
	if kind != wireContentBlockDelta {
		return nil
	}
	return validateNativeContentDelta(fields["delta"], event.Delta.Type)
}
func validateNativeContentDelta(raw json.RawMessage, expected string) error {
	var delta map[string]json.RawMessage
	if json.Unmarshal(raw, &delta) != nil || delta == nil {
		return adapter.ErrInvalidResponse
	}
	deltaType, ok := sourceString(delta, wireType, true)
	if !ok || deltaType != expected || carriesStop(delta) ||
		hasAnyField(delta, "error", "status", "container") {
		return adapter.ErrInvalidResponse
	}
	var key string
	switch deltaType {
	case "text_delta":
		key = wireText
	case wireInputJSONDelta:
		key = "partial_json"
	case "thinking_delta":
		key = wireThinking
	case "signature_delta":
		key = wireSignature
	case "citations_delta":
		key = wireCitation
	default:
		return nil // Existing state machine rejects unsupported variants/context.
	}
	if !semanticFields(delta, wireType, key) {
		return adapter.ErrInvalidResponse
	}
	if key == wireCitation {
		return validateHostedCitation(delta[key])
	}
	if _, ok := sourceString(delta, key, false); !ok {
		return adapter.ErrInvalidResponse
	}
	return nil
}

func nativeSourceObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, adapter.ErrInvalidResponse
	}
	return fields, nil
}

func validateNativeMessageStart(fields map[string]json.RawMessage) error {
	message, err := nativeSourceObject(fields["message"])
	if err != nil {
		return err
	}
	for _, key := range []string{"id", "model", wireType, "role"} {
		if _, ok := sourceString(message, key, true); !ok {
			return adapter.ErrInvalidResponse
		}
	}
	if !validMessageEnvelope(message) || carriesStop(message) {
		return adapter.ErrInvalidResponse
	}
	var content []json.RawMessage
	if json.Unmarshal(message["content"], &content) != nil || content == nil {
		return adapter.ErrInvalidResponse
	}
	return validateNativeUsageSource(message["usage"])
}

func validateNativeMessageDelta(fields map[string]json.RawMessage) error {
	delta, err := nativeSourceObject(fields["delta"])
	if err != nil {
		return err
	}
	if !validStopDetails(delta) || !semanticFields(delta, "stop_reason", "stop_sequence", "stop_details", "container") {
		return adapter.ErrInvalidResponse
	}
	if raw, present := delta["stop_reason"]; present && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		reason, ok := sourceString(delta, "stop_reason", true)
		if !ok || !acceptedStopReason(reason) {
			return adapter.ErrInvalidResponse
		}
	}
	return validateNativeUsageSource(fields["usage"])
}

func validateNativeUsageSource(raw json.RawMessage) error {
	usage, err := nativeSourceObject(raw)
	if err != nil {
		return prompty.ErrUsage
	}
	for _, key := range observedCounterKeys() {
		if _, present := usage[key]; present {
			if _, ok := sourceIndex(usage, key); !ok {
				return prompty.ErrUsage
			}
		}
	}
	return nil
}

func validateNativeBlockStart(fields map[string]json.RawMessage) error {
	block, err := nativeSourceObject(fields["content_block"])
	if err != nil {
		return err
	}
	if carriesStop(block) || hasAnyField(block, "error", "status") {
		return adapter.ErrInvalidResponse
	}
	kind, ok := sourceString(block, wireType, true)
	if !ok || !validBlockFields(kind, block) {
		return adapter.ErrInvalidResponse
	}
	switch kind {
	case wireToolUse:
		return validateLocalCall(block)
	case wireThinking:
		if _, ok := sourceString(block, wireThinking, false); !ok {
			return adapter.ErrInvalidResponse
		}
	case wireRedactedThinking:
		if _, ok := sourceString(block, wireData, true); !ok {
			return adapter.ErrInvalidResponse
		}
	}
	return nil
}

func validEventFields(kind string, fields map[string]json.RawMessage) bool {
	switch kind {
	case wireMessageStart:
		return semanticFields(fields, wireType, wireMessage)
	case wireMessageDelta:
		return semanticFields(fields, wireType, "delta", "usage")
	case wireContentBlockStart:
		return semanticFields(fields, wireType, "index", "content_block")
	case wireContentBlockDelta:
		return semanticFields(fields, wireType, "index", "delta")
	case wireContentBlockStop:
		return semanticFields(fields, wireType, "index")
	default:
		return semanticFields(fields, wireType)
	}
}

func observedCounterKeys() []string {
	return []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"}
}
