// Package responsehistory rebuilds a Responses snapshot offline from a trusted
// copy of the original exchange. It is never used by normal adapter dispatch.
package responsehistory

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"time"

	sdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter/openai"
)

// Binding comes from the host's independent record of the original exchange.
// Digest covers the exact archive bytes, including both handle and response.
type Binding struct {
	Account   string
	ID        string
	Digest    [32]byte
	Profile   prompty.CapabilityProfile
	Schema    *prompty.SchemaDefinition
	Tools     []prompty.ToolDefinition
	Validator prompty.SchemaValidator
}

type archiveReader []byte

func (raw archiveReader) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return nil, prompty.ErrRemoteResponse
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return &http.Response{
		Request:       req,
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(raw)),
		ContentLength: int64(len(raw)),
	}, nil
}

// Rebuild validates a copy of {"handle": ..., "response": ...} through the
// checked retrieval decoder. Its HTTP client has no network transport.
// Only a round-trippable StatePreserve response can be returned.
func Rebuild(ctx context.Context, source []byte, binding Binding) (prompty.JSONDocument, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	document := prompty.CloneJSONDocument(source)
	var archive map[string]json.RawMessage
	if sha256.Sum256(document) != binding.Digest || !document.IsValid() ||
		json.Unmarshal(document, &archive) != nil || len(archive) != 2 || len(archive["response"]) == 0 {
		return nil, prompty.ErrRemoteResponse
	}
	handle, err := prompty.DecodeRemoteResponseHandle(archive["handle"])
	if err != nil || handle.Status != prompty.RemoteResponseCompleted || handle.ProviderID != binding.ID ||
		handle.AccountBinding != binding.Account ||
		handle.Identity != binding.Profile.Identity {
		return nil, prompty.ErrRemoteResponseScope
	}
	client := sdk.NewClient(option.WithAPIKey("offline"), option.WithBaseURL("https://archive.invalid/v1"),
		option.WithHTTPClient(archiveReader(archive["response"])), option.WithMaxRetries(0))
	manager := openai.NewResponses(binding.Account, openai.WithClient(&client),
		openai.WithProfiles(binding.Profile.Identity.Endpoint, binding.Profile))
	var options prompty.RemoteResponseOperationOptions
	options.OutputSchema, options.Tools, options.Validator = binding.Schema, binding.Tools, binding.Validator
	result, err := manager.Get(ctx, handle, options)
	if err != nil {
		return nil, err
	}
	if result.Handle == nil || result.Handle.Status != prompty.RemoteResponseCompleted || result.Response == nil {
		return nil, prompty.ErrStateUnavailable
	}
	return verifyCopy(result.Response, binding.Profile.Identity)
}

func verifyCopy(response *prompty.Response, profile prompty.ProfileIdentity) (prompty.JSONDocument, error) {
	wire, err := prompty.MarshalResponse(response, prompty.WirePolicy{State: prompty.StatePreserve})
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	restored, err := prompty.DecodeResponseJSON(encoded)
	if err != nil {
		return nil, err
	}
	message, err := restored.AssistantMessage()
	if err != nil {
		return nil, err
	}
	if err = prompty.ValidateContinuation([]prompty.ChatMessage{message}, profile, time.Now()); err != nil {
		return nil, err
	}
	again, err := prompty.MarshalResponse(restored, prompty.WirePolicy{State: prompty.StatePreserve})
	if err != nil {
		return nil, err
	}
	reencoded, err := json.Marshal(again)
	if err != nil || !bytes.Equal(encoded, reencoded) {
		return nil, prompty.ErrStateUnavailable
	}
	return encoded, nil
}
