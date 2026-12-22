package anthropic

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

// Caller-constructed SDK values have no source attestation. Observed block values
// must be checked before SDK coercions can become canonical text/tool identities.
func validateConsumedBlockSource(block sdk.ContentBlockUnion) error {
	if block.Type == wireToolUse && block.ToolsetName != "" {
		return adapter.ErrUnsupportedContentType
	}
	raw := block.RawJSON()
	if raw == "" {
		return validateTypedBlock(block)
	}
	if block.Type != wireText && block.Type != wireToolUse {
		return nil
	}
	if !uniqueSyntheticJSON([]byte(raw)) {
		return adapter.ErrInvalidResponse
	}
	fields, err := nativeSourceObject([]byte(raw))
	if err != nil {
		return err
	}
	kind, ok := sourceString(fields, wireType, true)
	if !ok || kind != block.Type || !validBlockFields(kind, fields) {
		return adapter.ErrInvalidResponse
	}
	switch kind {
	case wireText:
		if err := validateTextCitations(fields); err != nil {
			return err
		}
		if _, ok := sourceString(fields, wireText, false); !ok {
			return adapter.ErrInvalidResponse
		}
	case wireToolUse:
		if err := validateLocalCall(fields); err != nil {
			return err
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(fields["input"], &object) != nil || object == nil {
			return adapter.ErrMalformedArgs
		}
	}
	return nil
}

// Invalid observed counters cannot use the SDK's coerced number. Preserve the
// independently valid counters, while preventing derived totals from using it.
func sanitizeObservedUsage(usage *sdk.Usage) (map[string]bool, error) {
	invalid := make(map[string]bool)
	if usage.RawJSON() == "" {
		return invalid, nil
	}
	fields, err := nativeSourceObject([]byte(usage.RawJSON()))
	if err != nil {
		return nil, prompty.ErrUsage
	}
	for key, counter := range map[string]*int64{
		"input_tokens":                &usage.InputTokens,
		"output_tokens":               &usage.OutputTokens,
		"cache_read_input_tokens":     &usage.CacheReadInputTokens,
		"cache_creation_input_tokens": &usage.CacheCreationInputTokens,
	} {
		if _, present := fields[key]; !present {
			continue
		}
		if _, valid := sourceIndex(fields, key); !valid {
			invalid[key] = true
			*counter = 0
		}
	}
	if len(invalid) > 0 {
		return invalid, prompty.ErrUsage
	}
	return invalid, nil
}

// Local invocation has no toolset, deferred execution or server caller.
func directLocalCall(fields map[string]json.RawMessage) bool {
	if _, ok := fields["status"]; ok {
		return false
	}
	if raw, ok := fields["toolset_name"]; ok && string(raw) != wireNull {
		return false
	}
	return sourceCaller(fields)
}

func invalidStop(message *sdk.Message) *prompty.Response {
	r := new(prompty.Response)
	r.Usage, _ = usageFromAnthropic(message.Usage)
	r.ContinuationUnavailable = true
	return r
}

// Stop details describe a refusal. Never discard them in favor of a
// conflicting success marker, including in synthetic and batch responses.
func consistentStop(message *sdk.Message) bool {
	if message.Type != "" && message.Type != wireMessage || message.Role != "" && message.Role != wireAssistant ||
		message.StopReason != "" && !acceptedStopReason(string(message.StopReason)) ||
		!utf8.ValidString(
			message.StopSequence,
		) || (message.StopSequence != "") != (message.StopReason == sdk.StopReasonStopSequence) {
		return false
	}
	return consistentFinish(message)
}
func consistentFinish(message *sdk.Message) bool {
	if message.StopReason == sdk.StopReasonEndTurn || message.StopReason == sdk.StopReasonStopSequence {
		for _, block := range message.Content {
			if block.Type == wireToolUse {
				return false
			}
		}
	}
	details := message.StopDetails
	if details.Type != "" || details.Category != "" || details.Explanation != "" {
		if message.StopReason != sdk.StopReasonRefusal || details.Type != "refusal" {
			return false
		}
	}
	if message.RawJSON() == "" {
		return true
	}
	fields, err := nativeSourceObject([]byte(message.RawJSON()))
	if err != nil || !validMessageEnvelope(fields) || !validStopDetails(fields) {
		return false
	}
	if raw := fields["stop_reason"]; len(raw) > 0 && string(raw) != wireNull {
		reason, ok := sourceString(fields, "stop_reason", true)
		return ok && reason == string(message.StopReason)
	}
	return false
}

func validStopDetails(fields map[string]json.RawMessage) bool {
	if sourceEnum(fields, "stop_reason", "stop_sequence") {
		if sequence, ok := sourceString(fields, "stop_sequence", false); !ok || sequence == "" {
			return false
		}
	} else if raw := fields["stop_sequence"]; len(raw) > 0 && string(raw) != wireNull {
		return false
	}
	raw := fields["stop_details"]
	if len(raw) == 0 || string(raw) == wireNull {
		return true
	}
	details, err := nativeSourceObject(raw)
	return err == nil && sourceEnum(fields, "stop_reason", "refusal") && sourceEnum(details, wireType, "refusal")
}

func carriesStop(fields map[string]json.RawMessage) bool {
	for _, key := range []string{"stop_reason", "stop_sequence", "stop_details"} {
		if raw, present := fields[key]; present && string(raw) != wireNull {
			return true
		}
	}
	return false
}

func validateLocalCall(fields map[string]json.RawMessage) error {
	if !directLocalCall(fields) {
		return adapter.ErrUnsupportedContentType
	}
	for _, key := range []string{"id", "name"} {
		if _, ok := sourceString(fields, key, true); !ok {
			return adapter.ErrInvalidResponse
		}
	}
	return nil
}

func acceptedStopReason(reason string) bool {
	switch sdk.StopReason(reason) {
	case sdk.StopReasonSchemaEnforcementFailed:
		// The provider requires discarding the output, including any tool calls.
		return false
	case sdk.StopReasonEndTurn,
		sdk.StopReasonStopSequence,
		sdk.StopReasonMaxTokens,
		sdk.StopReasonModelContextWindowExceeded,
		sdk.StopReasonPauseTurn,
		sdk.StopReasonRefusal,
		sdk.StopReasonToolUse:
		return true
	default:
		return false
	}
}

func validMessageEnvelope(fields map[string]json.RawMessage) bool {
	_, ok := sourceString(fields, "id", true)
	return ok && sourceEnum(fields, wireType, "message") && sourceEnum(fields, "role", wireAssistant) &&
		semanticFields(
			fields,
			"id",
			wireType,
			"role",
			"model",
			"content",
			"usage",
			"stop_reason",
			"stop_details",
			"stop_sequence",
			"container",
		) && len(fields["content"]) > 0 && fields["content"][0] == '['
}

func hasAnyField(fields map[string]json.RawMessage, keys ...string) bool {
	for _, key := range keys {
		if _, ok := fields[key]; ok {
			return true
		}
	}
	return false
}

// Preserve provider extensions, but never silently project away another union arm.
func semanticFields(fields map[string]json.RawMessage, allowed ...string) bool {
	for key := range fields {
		switch key {
		case wireType, "error", "status", "result", "is_error", "stop_reason", "stop_details", "stop_sequence",
			wireMessage, "delta", "content_block", "role", "usage", "model", "index", "container",
			"id", "name", "input", "caller", "toolset_name", "content", "tool_use_id", "file_id",
			wireText, "citations", wireCitation, wireThinking, wireSignature, wireData, "partial_json",
			"cited_text", "encrypted_index", "title", "url", "source", wireDocumentIndex, wireDocumentTitle,
			"start_page_number", "end_page_number", "start_char_index", "end_char_index", wireStartBlock, wireEndBlock, "search_result_index":
			if !slices.Contains(allowed, key) {
				return false
			}
		}
	}
	return true
}

func validBlockFields(kind string, fields map[string]json.RawMessage) bool {
	switch kind {
	case wireText:
		return semanticFields(fields, wireType, wireText, "citations")
	case wireToolUse:
		return semanticFields(fields, wireType, "id", "name", "input", "caller", "toolset_name", "status")
	default:
		return true // hosted and thinking blocks have dedicated strict validators
	}
}

func validateTextCitations(fields map[string]json.RawMessage) error {
	if raw, present := fields["citations"]; present && string(raw) != wireNull {
		var citations []json.RawMessage
		if json.Unmarshal(raw, &citations) != nil || citations == nil {
			return adapter.ErrInvalidResponse
		}
		for _, citation := range citations {
			if err := validateCitation(citation, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func validCallSet(message *sdk.Message) bool {
	calls := make(map[string]bool)
	for _, block := range message.Content {
		if block.Type != wireToolUse {
			continue
		}
		if calls[block.ID] {
			return false
		}
		calls[block.ID] = true
	}
	return message.StopReason != sdk.StopReasonToolUse || len(calls) > 0
}

// Hand-built SDK unions lack presence bits. Check every observable arm
// before using a field as text, signed state or a local action.
func validateTypedBlock(block sdk.ContentBlockUnion) error {
	switch block.Type {
	case wireText, wireThinking, wireRedactedThinking, wireToolUse:
	default:
		return adapter.ErrUnsupportedContentType
	}
	if block.ToolUseID != "" || !reflect.ValueOf(block.Content).IsZero() {
		return adapter.ErrInvalidResponse
	}
	if block.Type != wireThinking && (block.Thinking != "" || block.Signature != "") ||
		block.Type != wireRedactedThinking && block.Data != "" ||
		block.Type != wireText && (block.Text != "" || block.Citations != nil) ||
		block.Type != wireToolUse &&
			(block.ID != "" || block.Name != "" || block.Input != nil || block.ToolsetName != "") {
		return adapter.ErrInvalidResponse
	}
	switch block.Type {
	case wireToolUse:
		return validateTypedLocalCall(block)
	case wireText:
		return validateTypedText(block)
	}
	return nil
}

func validateTypedLocalCall(block sdk.ContentBlockUnion) error {
	if strings.TrimSpace(block.ID) == "" || strings.TrimSpace(block.Name) == "" ||
		!utf8.ValidString(block.ID) || !utf8.ValidString(block.Name) {
		return adapter.ErrInvalidResponse
	}
	var object map[string]json.RawMessage
	if !uniqueSyntheticJSON(block.Input) || json.Unmarshal(block.Input, &object) != nil || object == nil {
		return adapter.ErrMalformedArgs
	}
	return nil
}

func validateTypedText(block sdk.ContentBlockUnion) error {
	if !utf8.ValidString(block.Text) {
		return adapter.ErrInvalidResponse
	}
	for _, citation := range block.Citations {
		if _, err := citationDocument(citation); err != nil {
			return err
		}
	}
	return nil
}

// SDK unions serialize inactive zero values when constructed by hand.
func citationDocument(c sdk.TextCitationUnion) (prompty.JSONDocument, error) {
	raw := json.RawMessage(c.RawJSON())
	if len(raw) == 0 {
		var err error
		raw, err = typedCitation(c)
		if err != nil {
			return nil, adapter.ErrInvalidResponse
		}
	}
	if !uniqueSyntheticJSON(raw) || validateCitation(raw, false) != nil {
		return nil, adapter.ErrInvalidResponse
	}
	return raw, nil
}
func typedCitation(c sdk.TextCitationUnion) (json.RawMessage, error) {
	allowed, _ := citationFields(c.Type)
	if allowed == nil {
		return nil, adapter.ErrInvalidResponse
	}
	for _, value := range []string{c.CitedText, c.Title, c.DocumentTitle, c.FileID, c.EncryptedIndex, c.URL, c.Source} {
		if !utf8.ValidString(value) {
			return nil, adapter.ErrInvalidResponse
		}
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	fields, err := nativeSourceObject(raw)
	if err != nil {
		return nil, err
	}
	for key, value := range fields {
		if slices.Contains(allowed, key) {
			continue
		}
		if string(value) != "0" && string(value) != `""` {
			return nil, adapter.ErrInvalidResponse
		}
		delete(fields, key)
	}
	if c.FileID == "" {
		delete(fields, "file_id")
	}
	return json.Marshal(fields)
}

const outputDetails = "output_tokens_details"

// Thinking tokens are a subset of output, never an additional charge.
func addReasoningUsage(out *prompty.Usage, usage sdk.Usage, outputKnown bool) error {
	details := usage.OutputTokensDetails
	value := details.ThinkingTokens
	present := details.JSON.ThinkingTokens.Valid() || value != 0
	if raw := usage.RawJSON(); raw != "" {
		fields, err := nativeSourceObject([]byte(raw))
		if err != nil {
			return prompty.ErrUsage
		}
		if source, exists := fields[outputDetails]; exists {
			value, present, err = reasoningSource(source)
			if err != nil {
				return err
			}
		}
	}
	if !present {
		return nil
	}
	count, err := adapter.SumUsageCounters(value)
	if err != nil || outputKnown && count > out.CompletionTokens {
		return prompty.ErrUsage
	}
	out.CompletionTokensReasoning = count
	out.Known = append(out.Known, prompty.UsageReasoning)
	return nil
}

func reasoningSource(raw json.RawMessage) (int64, bool, error) {
	fields, err := nativeSourceObject(raw)
	if err != nil {
		return 0, false, prompty.ErrUsage
	}
	const key = "thinking_tokens"
	if _, ok := fields[key]; !ok {
		return 0, false, nil
	}
	value, ok := sourceIndex(fields, key)
	if !ok {
		return 0, false, prompty.ErrUsage
	}
	return value, true, nil
}
