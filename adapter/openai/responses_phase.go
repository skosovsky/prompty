package openai

import (
	"encoding/json"

	"github.com/openai/openai-go/v4/responses"

	"github.com/skosovsky/prompty"
)

const wireAssistant = "assistant"
const jsonNullPhase = "null"
const (
	phaseCommentary = "commentary"
	phaseFinal      = "final_answer"
)

func validResponsePhase(item responses.ResponseOutputItemUnion) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(item.RawJSON()), &fields) != nil {
		return false
	}
	phase, present := fields["phase"]
	if !present || string(phase) == jsonNullPhase {
		return item.Phase == ""
	}
	var name string
	return json.Unmarshal(phase, &name) == nil && name == string(item.Phase) &&
		(name == phaseCommentary || name == phaseFinal)
}

func checkResponseMessage(item responses.ResponseOutputItemUnion) error {
	if !validResponsePhase(item) || !item.JSON.Content.Valid() {
		return prompty.ErrRemoteResponse
	}
	for _, part := range item.Content {
		switch part.Type {
		case wireOutputText:
			if !part.JSON.Text.Valid() {
				return prompty.ErrRemoteResponse
			}
		case wireRefusal:
			if !part.JSON.Refusal.Valid() {
				return prompty.ErrRemoteResponse
			}
		default:
			return prompty.ErrRemoteResponse
		}
	}
	return nil
}

// Only a single message can supply the answer. Function turns may carry
// commentary without a final answer. They are never schema-checked as text.
func checkResponseSelection(items []responses.ResponseOutputItemUnion, toolTurn bool) error {
	phased, answer := false, false
	for _, item := range items {
		// Refusal takes precedence in the public outcome, but cannot make
		// another item eligible for continuation.
		if item.Status == wireInProgress || item.Status == wireIncomplete {
			return prompty.ErrRemoteResponse
		}
		if item.Type != wireMessage {
			continue
		}
		if answer || item.Status != wireCompleted || len(item.Content) == 0 {
			return prompty.ErrRemoteResponse
		}
		switch item.Phase {
		case phaseCommentary:
			phased = true
		case phaseFinal:
			answer = true
		case "":
			if phased {
				return prompty.ErrRemoteResponse
			}
			answer = true
		default:
			return prompty.ErrRemoteResponse
		}
	}
	if !answer && !toolTurn {
		return prompty.ErrRemoteResponse
	}
	return nil
}

func projectResponseOutput(items []responses.ResponseOutputItemUnion, response *prompty.Response,
	handle prompty.RemoteResponseHandle, tools responseToolContract) error {
	if err := parseResponseParts(items, response, handle.HostedTools, handle.Identity, tools, true); err != nil {
		// A malformed earlier item cannot conceal an independently observed refusal.
		if containsResponseRefusal(items) {
			response.Outcome = prompty.OutcomeRefusal
		}
		return err
	}
	if response.Outcome != prompty.OutcomeCompleted && response.Outcome != prompty.OutcomeToolCalls {
		response.ContinuationUnavailable = response.ContinuationUnavailable ||
			handle.Status == prompty.RemoteResponseCompleted
		if response.Outcome == prompty.OutcomeRefusal && handle.Status == prompty.RemoteResponseCompleted {
			return checkResponseSelection(items, false)
		}
		return nil
	}
	if err := checkResponseSelection(items, response.Outcome == prompty.OutcomeToolCalls); err != nil {
		return err
	}
	return preserveResponseHistory(items, response, handle)
}

// Source fields on the path to the refusal must be unique. Other
// parts may be damaged and are never copied into this fallback result.
func explicitResponseRefusal(raw *responses.Response) bool {
	if len(raw.RawJSON()) > 16*1024*1024 || !containsResponseRefusal(raw.Output) {
		return false
	}
	output, err := sourceField(raw.RawJSON(), wireOutput)
	return err == nil && output != nil
}

func containsResponseRefusal(items []responses.ResponseOutputItemUnion) bool {
	for _, item := range items {
		if item.Type != wireMessage || item.Role != wireAssistant {
			continue
		}
		for _, part := range item.Content {
			if part.Type != wireRefusal || !part.JSON.Refusal.Valid() ||
				!uniqueResponseJSON([]byte(part.RawJSON())) || !validResponseRecord([]byte(part.RawJSON())) {
				continue
			}
			content, err := sourceField(item.RawJSON(), wireContent)
			if err == nil && content != nil && verifiedID(item.RawJSON(), wireType, wireMessage) &&
				verifiedID(item.RawJSON(), "role", wireAssistant) {
				return true
			}
			break
		}
	}
	return false
}

func hasResponseFunction(items []responses.ResponseOutputItemUnion) bool {
	for _, item := range items {
		if item.Type == wireFunctionCall {
			return true
		}
	}
	return false
}
