package openai

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/openai/openai-go/v4/responses"

	"github.com/skosovsky/prompty"
)

const responsesReasoningCodec = "openai.responses.reasoning.json"

// Decode source fields rather than accepting SDK zero values for absent fields.
// Unknown provider fields stay in the original opaque bytes, never normalized.
func decodeResponseReasoning(source []byte) (responses.ResponseReasoningItem, string, error) {
	var item responses.ResponseReasoningItem
	var fields map[string]json.RawMessage
	if !uniqueResponseJSON(source) || json.Unmarshal(source, &fields) != nil ||
		json.Unmarshal(source, &item) != nil || item.Type != wireReasoning || strings.TrimSpace(item.ID) == "" {
		return item, "", prompty.ErrProviderState
	}
	var id, kind string
	if json.Unmarshal(fields["id"], &id) != nil || id != item.ID ||
		json.Unmarshal(fields[wireType], &kind) != nil || kind != wireReasoning {
		return item, "", prompty.ErrProviderState
	}
	var summaries []map[string]json.RawMessage
	if summary := fields["summary"]; len(summary) == 0 || bytes.Equal(bytes.TrimSpace(summary), []byte("null")) ||
		json.Unmarshal(summary, &summaries) != nil {
		return item, "", prompty.ErrProviderState
	}
	texts := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		var summaryType, text string
		if json.Unmarshal(summary[wireType], &summaryType) != nil || summaryType != wireSummaryText ||
			!responseSSEString(summary[wireText]) || json.Unmarshal(summary[wireText], &text) != nil {
			return item, "", prompty.ErrProviderState
		}
		texts = append(texts, text)
	}
	if status, present := fields["status"]; present {
		var value string
		if json.Unmarshal(status, &value) != nil ||
			(value != wireCompleted && value != wireInProgress && value != wireIncomplete) {
			return item, "", prompty.ErrProviderState
		}
	}
	if encrypted, present := fields["encrypted_content"]; present &&
		!bytes.Equal(bytes.TrimSpace(encrypted), []byte("null")) {
		var value string
		if json.Unmarshal(encrypted, &value) != nil {
			return item, "", prompty.ErrProviderState
		}
	}
	return item, strings.Join(texts, "\n\n"), nil
}

func preserveResponseReasoning(source []byte, response *prompty.Response, profile prompty.ProfileIdentity) error {
	item, summary, err := decodeResponseReasoning(source)
	if err != nil {
		return err
	}
	index := len(response.Content)
	response.Content = append(response.Content, prompty.ReasoningPart{CachePolicy: nil, Text: summary})
	if item.Status != "" && item.Status != wireCompleted &&
		(response.Outcome == prompty.OutcomeCompleted || response.Outcome == prompty.OutcomeToolCalls) {
		response.Outcome = prompty.OutcomeIncomplete
	}
	if item.EncryptedContent == "" {
		response.ContinuationUnavailable = true
		return nil
	}
	response.ProviderState = append(response.ProviderState, prompty.PartState{
		PartIndex: index,
		Envelope: prompty.ProviderEnvelope{ExpiresAt: nil,
			Format: prompty.ProviderStateFormat, Scope: profile, Codec: responsesReasoningCodec,
			Required: true, Payload: bytes.Clone(source),
		},
	})
	return nil
}

// Required message metadata proves incoming history support, not a request for
// new encrypted reasoning. Retain the existing explicit/part-state guarantee.
func responseRequiresOutputState(exec *prompty.PromptExecution) bool {
	if slices.Contains(exec.Requirements.Capabilities, prompty.CapabilityProviderState) {
		return true
	}
	for _, message := range exec.Messages {
		if len(message.ProviderState) > 0 {
			return true
		}
	}
	return false
}

func responseMessageInput(
	message prompty.ChatMessage,
	profile prompty.ProfileIdentity,
	account string,
) ([]responses.ResponseInputItemUnionParam, error) {
	if err := prompty.ValidateContinuation([]prompty.ChatMessage{message}, profile, time.Now()); err != nil {
		return nil, err
	}
	if message.Role == prompty.RoleAssistant {
		return responseHistoryInput(message, profile, account)
	}
	content, err := responseInputParts(message)
	if err != nil {
		return nil, err
	}
	return []responses.ResponseInputItemUnionParam{responseTextInput(message.Role, content)}, nil
}

func privateResponseInput(
	state prompty.PartState,
	part prompty.ContentPart,
) (responses.ResponseInputItemUnionParam, error) {
	var zero responses.ResponseInputItemUnionParam
	switch state.Envelope.Codec {
	case responsesFunctionCodec:
		return responseFunctionInput(state, part)
	case responsesReasoningCodec:
	default:
		return zero, prompty.ErrProviderState
	}
	var canonical prompty.ReasoningPart
	switch value := part.(type) {
	case prompty.ReasoningPart:
		canonical = value
	case *prompty.ReasoningPart:
		if value == nil {
			return zero, prompty.ErrProviderState
		}
		canonical = *value
	default:
		return zero, prompty.ErrProviderState
	}
	item, summary, err := decodeResponseReasoning(state.Envelope.Payload)
	if err != nil || canonical.Text != summary || canonical.CachePolicy != nil || item.EncryptedContent == "" ||
		(item.Status != "" && item.Status != wireCompleted) {
		return zero, prompty.ErrProviderState
	}
	params := item.ToParam()
	zero.OfReasoning = &params
	return zero, nil
}

func responseTextInput(
	role prompty.Role,
	content responses.ResponseInputMessageContentListParam,
) responses.ResponseInputItemUnionParam {
	//nolint:exhaustruct_v5 // SDK DTO: optional fields and unselected union arms stay zero.
	return responses.ResponseInputItemUnionParam{
		OfMessage: &responses.EasyInputMessageParam{ //nolint:exhaustruct_v5 // SDK DTO: omitted optional fields and other union arms retain their zero values.
			Role: responses.EasyInputMessageRole(role),
			//nolint:exhaustruct_v5 // SDK DTO: optional fields and unselected union arms stay zero.
			Content: responses.EasyInputMessageContentUnionParam{
				OfInputItemContentList: content,
			},
		},
	}
}
