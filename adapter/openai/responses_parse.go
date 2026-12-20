package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/openai/openai-go/v4/responses"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

//nolint:cyclop,funlen,gocognit,gocyclo // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func parseRemoteResponse(
	raw *responses.Response,
	handle prompty.RemoteResponseHandle,
	result *prompty.RemoteResponseResult,
	schema *prompty.CompiledProviderSchema,
	tools responseToolContract,
) (*prompty.RemoteResponseResult, error) {
	if raw == nil {
		return result, prompty.ErrRemoteResponseUnknown
	}
	// Safe identity can remain reconcilable after malformed accepted output.
	validID := verifiedID(raw.RawJSON(), "id", raw.ID)
	if validID && responseResourceID.MatchString(raw.ID) && (handle.ProviderID == "" || handle.ProviderID == raw.ID) {
		handle.Status = prompty.RemoteResponseUnknown
		handle.ToolCalls = nil
		handle.ProviderID = raw.ID
		result.Handle = &handle
	}
	model, modelErr := observedModel(raw.RawJSON(), raw.Model)
	// Retain an independently observed resource ID for reconciliation. A
	// malformed or foreign model cannot authorize Previous, even after Get.
	if modelErr != nil || !raw.JSON.Model.Valid() || model != handle.Identity.Model {
		handle.Status = prompty.RemoteResponseUnknown
		handle.ToolCalls = nil
	}
	if !validID || !uniqueResponseJSON([]byte(raw.RawJSON())) || !raw.JSON.ID.Valid() ||
		!raw.JSON.Status.Valid() || handle.ProviderID == "" || raw.ID != handle.ProviderID ||
		(modelErr == nil && (!raw.JSON.Model.Valid() || model != handle.Identity.Model)) {
		return invalidRemoteStatus(raw, result, modelErr)
	}
	status := prompty.RemoteResponseStatus(raw.Status)
	if raw.Status == responses.ResponseStatusCancelled {
		status = prompty.RemoteResponseCanceled
	}
	switch status {
	case prompty.RemoteResponseQueued, prompty.RemoteResponseRunning, prompty.RemoteResponseCompleted,
		prompty.RemoteResponseFailed, prompty.RemoteResponseIncomplete, prompty.RemoteResponseCanceled:
		if modelErr == nil {
			handle.Status = status
		}
	case prompty.RemoteResponseUnknown:
		fallthrough
	default:
		return invalidRemoteStatus(raw, result, modelErr)
	}
	result.Handle = &handle
	response := prompty.NewResponse(nil)
	response.ContinuationUnavailable = modelErr != nil
	response.Model = model
	response.Diagnostics = prompty.CloneExecutionDiagnostics(result.Diagnostics)
	response.FinishReason = string(raw.Status)
	if handle.Status != prompty.RemoteResponseCompleted {
		response.Outcome = prompty.OutcomeIncomplete
	}
	result.Response = response
	usage, usageErr := responseUsage(raw.Usage)
	response.Usage = usage
	parseErr := errors.Join(
		modelErr,
		projectResponseOutput(raw.Output, response, handle, tools),
	)
	if status == prompty.RemoteResponseCompleted && !validResponseObject([]byte(raw.RawJSON())) {
		parseErr = errors.Join(parseErr, prompty.ErrRemoteResponse)
	}
	// Only a verified projection can establish the complete pending call set.
	// Keep the resource ID, but do not grant Previous while selection is pending.
	if handle.Status == prompty.RemoteResponseCompleted &&
		(parseErr != nil || response.Outcome != prompty.OutcomeRefusal || hasResponseFunction(raw.Output)) {
		handle.Status = prompty.RemoteResponseUnknown
	}
	if parseErr != nil {
		response.ContinuationUnavailable = true
	}
	if parseErr != nil && response.Outcome != prompty.OutcomeRefusal {
		response.Outcome = prompty.OutcomeIncomplete
	}
	metadataErr := prompty.ValidateResponseMetadata(response)
	if handle.ProviderStateRequired && response.ContinuationUnavailable {
		metadataErr = errors.Join(metadataErr, prompty.ErrStateUnavailable)
	}
	if handle.Status == prompty.RemoteResponseQueued || handle.Status == prompty.RemoteResponseRunning {
		return result, errors.Join(usageErr, parseErr, metadataErr)
	}
	if response.Outcome != prompty.OutcomeCompleted && response.Outcome != prompty.OutcomeToolCalls {
		return result, errors.Join(usageErr, parseErr, metadataErr,
			&prompty.OutcomeError{Outcome: response.Outcome, FinishReason: response.FinishReason})
	}
	if len(response.Content) == 0 {
		return result, errors.Join(usageErr, parseErr, metadataErr, adapter.ErrInvalidResponse)
	}
	selectionErr := validateResponseToolSelection(response, tools)
	if parseErr == nil && selectionErr == nil && status == prompty.RemoteResponseCompleted {
		handle.Status = prompty.RemoteResponseCompleted
		handle.ToolCalls = nil
		if response.Outcome == prompty.OutcomeToolCalls {
			handle.ToolCalls = make(map[string]string)
			for _, part := range response.Content {
				if call, ok := part.(prompty.ToolCallPart); ok {
					handle.ToolCalls[call.ID] = call.Name
				}
			}
		}
	}
	if response.Outcome == prompty.OutcomeToolCalls {
		if selectionErr != nil {
			response.Outcome = prompty.OutcomeIncomplete
			response.ContinuationUnavailable = true
		}
		return result, errors.Join(usageErr, parseErr, metadataErr, selectionErr)
	}
	outputErr := validateRemoteOutput(schema, response)
	if outputErr != nil || selectionErr != nil {
		handle.Status = prompty.RemoteResponseUnknown
		handle.ToolCalls = nil
		response.Outcome = prompty.OutcomeIncomplete
		response.ContinuationUnavailable = true
	}
	return result, errors.Join(usageErr, parseErr, metadataErr, selectionErr, outputErr)
}

//nolint:gocognit // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func parseResponseParts(
	items []responses.ResponseOutputItemUnion,
	response *prompty.Response,
	hosted []string,
	profile prompty.ProfileIdentity,
	tools responseToolContract,
	project bool,
) error {
	seen := make(map[string]bool)
	callIDs := make(map[string]bool)
	for index, item := range items {
		if !prompty.JSONDocument(item.RawJSON()).IsValid() || !validResponseRecord([]byte(item.RawJSON())) {
			if item.Type == wireReasoning {
				return prompty.ErrProviderState
			}
			return prompty.ErrRemoteResponse
		}
		if strings.TrimSpace(item.ID) != item.ID || (item.ID == "" && item.Type != wireFunctionCall) ||
			(item.ID != "" && seen[item.ID]) {
			return prompty.ErrRemoteResponse
		}
		if item.ID != "" {
			seen[item.ID] = true
		}
		if item.Type == wireFunctionCall {
			if err := parseResponseFunction([]byte(item.RawJSON()), response, profile, tools, callIDs); err != nil {
				return err
			}
			continue
		}
		if item.Type == wireReasoning {
			if err := preserveResponseReasoning([]byte(item.RawJSON()), response, profile); err != nil {
				return err
			}
			continue
		}
		if item.Type == wireWebSearchCall || item.Type == wireFileSearchCall {
			if item.Status != wireCompleted && item.Status != "failed" &&
				response.Outcome != prompty.OutcomeIncomplete {
				return prompty.ErrRemoteResponse
			}
			if err := preserveHostedItem(index, item.RawJSON(), hosted, response, profile); err != nil {
				return err
			}
			continue
		}
		if err := projectMessage(item, response, project); err != nil {
			return err
		}
	}
	return nil
}

func projectMessage(item responses.ResponseOutputItemUnion, response *prompty.Response, project bool) error {
	if item.Type != wireMessage || item.Role != wireAssistant {
		return prompty.ErrRemoteResponse
	}
	if item.Status != wireCompleted && item.Status != wireInProgress && item.Status != wireIncomplete {
		return prompty.ErrRemoteResponse
	}
	if item.Status != wireCompleted &&
		(response.Outcome == prompty.OutcomeCompleted || response.Outcome == prompty.OutcomeToolCalls) {
		response.Outcome = prompty.OutcomeIncomplete
	}
	if err := checkResponseMessage(item); err != nil {
		return err
	}
	if project && item.Phase == phaseCommentary {
		for _, part := range item.Content {
			if part.Type == wireRefusal {
				response.Outcome = prompty.OutcomeRefusal
			}
		}
		return nil
	}
	return appendResponseContent(item, response)
}

func appendResponseContent(item responses.ResponseOutputItemUnion, response *prompty.Response) error {
	for _, content := range item.Content {
		index := len(response.Content)
		switch content.Type {
		case wireOutputText:
			response.Content = append(response.Content, prompty.TextPart{CachePolicy: nil, Text: content.Text})
			for _, annotation := range content.Annotations {
				response.Annotations = append(response.Annotations, prompty.PartAnnotation{
					PartIndex: index, Kind: "openai.responses.annotation", Value: []byte(annotation.RawJSON()),
				})
			}
		case wireRefusal:
			response.Outcome = prompty.OutcomeRefusal
			response.Content = append(response.Content, prompty.TextPart{CachePolicy: nil, Text: content.Refusal})
		default:
			return prompty.ErrRemoteResponse
		}
	}
	return nil
}

func responseUsage(usage responses.ResponseUsage) (prompty.Usage, error) {
	if source := usage.RawJSON(); source != "" {
		return wireUsage(source, "input_tokens", "output_tokens")
	}
	var out prompty.Usage
	out.Mode = prompty.UsageCumulative
	var failure error
	for _, field := range []struct {
		counter     prompty.UsageCounter
		present     bool
		value       int64
		destination *int
	}{
		{prompty.UsagePrompt, usage.JSON.InputTokens.Valid(), usage.InputTokens, &out.PromptTokens},
		{prompty.UsageCompletion, usage.JSON.OutputTokens.Valid(), usage.OutputTokens, &out.CompletionTokens},
		{prompty.UsageTotal, usage.JSON.TotalTokens.Valid(), usage.TotalTokens, &out.TotalTokens},
		{prompty.UsageCacheRead, usage.InputTokensDetails.JSON.CachedTokens.Valid(), usage.InputTokensDetails.CachedTokens, &out.PromptTokensCached},
		{prompty.UsageReasoning, usage.OutputTokensDetails.JSON.ReasoningTokens.Valid(), usage.OutputTokensDetails.ReasoningTokens, &out.CompletionTokensReasoning},
	} {
		if !field.present {
			continue
		}
		value, err := adapter.SumUsageCounters(field.value)
		if err != nil {
			failure = errors.Join(failure, err)
			continue
		}
		*field.destination = value
		out.Known = append(out.Known, field.counter)
	}
	return out, failure
}

func uniqueResponseJSON(document []byte) bool {
	if len(document) > 16*1024*1024 || !json.Valid(document) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(document))
	decoder.UseNumber()
	return uniqueResponseValue(decoder, 0)
}

const remoteResponseMaxDepth = 256

func uniqueResponseValue(decoder *json.Decoder, depth int) bool {
	if depth > remoteResponseMaxDepth {
		return false
	}
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return true
	}
	keys := make(map[string]bool)
	for decoder.More() {
		if token == json.Delim('{') {
			key, keyErr := decoder.Token()
			name, ok := key.(string)
			if keyErr != nil || !ok || keys[name] {
				return false
			}
			keys[name] = true
		}
		if !uniqueResponseValue(decoder, depth+1) {
			return false
		}
	}
	_, err = decoder.Token()
	return err == nil
}

func invalidRemoteStatus(
	raw *responses.Response,
	result *prompty.RemoteResponseResult,
	modelErr error,
) (*prompty.RemoteResponseResult, error) {
	// Keep only an independently verifiable refusal when a malformed
	// sibling prevents decoding the exchange as a whole.
	if explicitResponseRefusal(raw) {
		result.Response = prompty.NewResponse(nil)
		result.Response.Outcome = prompty.OutcomeRefusal
		result.Response.ContinuationUnavailable = true
		result.Response.Diagnostics = prompty.CloneExecutionDiagnostics(result.Diagnostics)
		return result, errors.Join(
			prompty.ErrRemoteResponseUnknown,
			modelErr,
			&prompty.OutcomeError{Outcome: prompty.OutcomeRefusal, FinishReason: ""},
		)
	}
	return result, errors.Join(prompty.ErrRemoteResponseUnknown, modelErr)
}
