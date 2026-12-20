package openai

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/openai/openai-go/v4/responses"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

const hostedHistoryAnnotation = "openai.responses.output_order.v2"

type responseHistoryEntry struct {
	Source prompty.JSONDocument `json:"source,omitempty"`
	Part   *int                 `json:"part,omitempty"`
}

type responseHistoryManifest struct {
	ID      string                  `json:"response_id"`
	Account string                  `json:"account"`
	Schema  string                  `json:"schema,omitempty"`
	Digest  string                  `json:"digest,omitempty"`
	Scope   prompty.ProfileIdentity `json:"scope"`
	Items   []responseHistoryEntry  `json:"items"`
}

func (m responseHistoryManifest) checksum(states []prompty.PartState) string {
	m.Digest = ""
	data, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write(data)
	ordered := slices.Clone(states)
	slices.SortFunc(ordered, func(a, b prompty.PartState) int { return cmp.Compare(a.PartIndex, b.PartIndex) })
	for _, state := range ordered {
		decoder := json.NewDecoder(bytes.NewReader(state.Envelope.Payload))
		decoder.UseNumber()
		var native any
		if decoder.Decode(&native) != nil {
			return ""
		}
		normalized, encodeErr := json.Marshal(native)
		if encodeErr != nil {
			return ""
		}
		digest := sha256.Sum256(normalized)
		h.Write(digest[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func preserveResponseHistory(items []responses.ResponseOutputItemUnion, response *prompty.Response,
	handle prompty.RemoteResponseHandle,
) error {
	profile := handle.Identity
	manifest := responseHistoryManifest{Items: nil, Scope: profile, Account: handle.AccountBinding,
		ID: handle.ProviderID, Schema: handle.OutputSchemaDigest, Digest: ""}
	part := 0
	for _, item := range items {
		entry := responseHistoryEntry{Source: nil, Part: nil}
		if item.Type == wireReasoning || item.Type == wireFunctionCall {
			entry.Part = new(part)
			part++
		} else {
			entry.Source = []byte(item.RawJSON())
			if item.Type == wireMessage && item.Phase != phaseCommentary {
				part += len(item.Content)
			}
		}
		manifest.Items = append(manifest.Items, entry)
	}
	manifest.Digest = manifest.checksum(response.ProviderState)
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return prompty.ErrRemoteResponse
	}
	response.MessageAnnotations = append(response.MessageAnnotations, prompty.MessageAnnotation{
		Kind: hostedHistoryAnnotation, Value: encoded, Scope: new(profile), Required: true,
	})
	return nil
}

func decodeHostedHistory(message prompty.ChatMessage) (responseHistoryManifest, error) {
	var manifest responseHistoryManifest
	found := false
	for _, annotation := range message.MessageAnnotations {
		if !annotation.Required || annotation.Scope == nil {
			return manifest, prompty.ErrProviderState
		}
		if annotation.Kind != hostedHistoryAnnotation {
			if annotation.Kind != hostedItemAnnotation {
				return manifest, adapter.ErrUnsupportedCapability
			}
			continue
		}
		if found || !uniqueResponseJSON(annotation.Value) {
			return manifest, prompty.ErrProviderState
		}
		found = true
		decoder := json.NewDecoder(bytes.NewReader(annotation.Value))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&manifest) != nil || len(manifest.Items) == 0 {
			return manifest, prompty.ErrProviderState
		}
	}
	if !found || !responseResourceID.MatchString(manifest.ID) || manifest.Digest == "" ||
		manifest.Digest != manifest.checksum(message.ProviderState) {
		return manifest, prompty.ErrProviderState
	}
	for _, annotation := range message.MessageAnnotations {
		if *annotation.Scope != manifest.Scope {
			return manifest, prompty.ErrProviderState
		}
	}
	return manifest, nil
}

func responseHistoryInput(message prompty.ChatMessage, profile prompty.ProfileIdentity, account string,
) ([]responses.ResponseInputItemUnionParam, error) {
	manifest, err := decodeHostedHistory(message)
	if err != nil {
		return nil, err
	}
	if manifest.Account != account || manifest.Scope != profile || message.Role != prompty.RoleAssistant ||
		message.CachePolicy != nil ||
		len(message.Metadata) != 0 {
		return nil, prompty.ErrProviderState
	}
	expected := prompty.NewResponse(nil)
	states := make(map[int]prompty.PartState)
	for _, state := range message.ProviderState {
		states[state.PartIndex] = state
	}
	return replayResponseHistory(message, manifest, states, expected)
}

func replayResponseHistory(
	message prompty.ChatMessage,
	manifest responseHistoryManifest,
	states map[int]prompty.PartState,
	expected *prompty.Response,
) ([]responses.ResponseInputItemUnionParam, error) {
	profile := manifest.Scope
	var out []responses.ResponseInputItemUnionParam
	seen := make(map[string]bool)
	var messages []responses.ResponseOutputItemUnion
	toolTurn := false
	for index, entry := range manifest.Items {
		if (entry.Part == nil) == (len(entry.Source) == 0) {
			return nil, prompty.ErrProviderState
		}
		if entry.Part != nil {
			item, itemErr := responseHistoryPrivateItem(message, states, *entry.Part, expected, profile)
			if itemErr != nil {
				return nil, itemErr
			}
			toolTurn = toolTurn || item.OfFunctionCall != nil
			out = append(out, item)
			continue
		}
		var raw responses.ResponseOutputItemUnion
		if json.Unmarshal(entry.Source, &raw) != nil {
			return nil, prompty.ErrProviderState
		}
		messages = append(messages, raw)
		item, itemErr := responseHistoryPublicItem(raw, entry.Source, index, expected, profile)
		if itemErr != nil {
			return nil, itemErr
		}
		id := responseHistoryItemID(entry.Source)
		if id == "" || seen[id] {
			return nil, prompty.ErrProviderState
		}
		seen[id] = true
		out = append(out, item)
	}
	if checkResponseSelection(messages, toolTurn) != nil || len(states) != 0 ||
		!equalHostedHistoryProjection(message, expected) {
		return nil, prompty.ErrProviderState
	}
	return out, nil
}

func responseHistoryPrivateItem(message prompty.ChatMessage, states map[int]prompty.PartState,
	index int, expected *prompty.Response, profile prompty.ProfileIdentity,
) (responses.ResponseInputItemUnionParam, error) {
	var zero responses.ResponseInputItemUnionParam
	state, present := states[index]
	if !present || index != len(expected.Content) || index >= len(message.Content) {
		return zero, prompty.ErrProviderState
	}
	if !state.Envelope.Required || state.Envelope.Scope != profile {
		return zero, prompty.ErrProviderState
	}
	item, err := privateResponseInput(state, message.Content[index])
	if err != nil {
		return zero, err
	}
	delete(states, index)
	expected.Content = append(expected.Content, message.Content[index])
	return item, nil
}

func responseHistoryPublicItem(
	item responses.ResponseOutputItemUnion,
	source prompty.JSONDocument,
	index int,
	expected *prompty.Response,
	profile prompty.ProfileIdentity,
) (responses.ResponseInputItemUnionParam, error) {
	var zero responses.ResponseInputItemUnionParam
	if !uniqueResponseJSON(source) {
		return zero, prompty.ErrProviderState
	}
	switch item.Type {
	case wireMessage:
		if item.Status != wireCompleted || parseResponseParts(
			[]responses.ResponseOutputItemUnion{item},
			expected,
			nil,
			profile,
			responseToolContract{schemas: nil, digests: nil, forced: ""},
			true,
		) != nil || expected.Outcome == prompty.OutcomeRefusal {
			return zero, prompty.ErrProviderState
		}
	case wireWebSearchCall, wireFileSearchCall:
		if item.Status != wireCompleted && item.Status != "failed" {
			return zero, prompty.ErrProviderState
		}
		if preserveHostedItem(
			index,
			string(source),
			[]string{HostedWebSearch, HostedFileSearch},
			expected,
			profile,
		) != nil {
			return zero, prompty.ErrProviderState
		}
	default:
		return zero, prompty.ErrProviderState
	}
	var native responses.ResponseInputItemUnion
	if json.Unmarshal(source, &native) != nil {
		return zero, prompty.ErrProviderState
	}
	return native.ToParam(), nil
}

func responseHistoryItemID(source prompty.JSONDocument) string {
	var id string
	value, err := sourceField(string(source), "id")
	if err != nil || json.Unmarshal(value, &id) != nil {
		return ""
	}
	return id
}

func equalHostedHistoryProjection(message prompty.ChatMessage, expected *prompty.Response) bool {
	var annotations []prompty.MessageAnnotation
	for _, annotation := range message.MessageAnnotations {
		if annotation.Kind != hostedHistoryAnnotation {
			annotations = append(annotations, annotation)
		}
	}
	type projection struct {
		Content     []prompty.ContentPart       `json:"content"`
		Annotations []prompty.PartAnnotation    `json:"annotations"`
		Message     []prompty.MessageAnnotation `json:"message"`
	}
	want, err := json.Marshal(projection{message.Content, message.Annotations, annotations})
	got, gotErr := json.Marshal(projection{expected.Content, expected.Annotations, expected.MessageAnnotations})
	return err == nil && gotErr == nil && equalSSEJSON(string(want), string(got))
}
