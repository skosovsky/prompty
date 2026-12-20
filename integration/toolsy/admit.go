package dispatch

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

// Identity binds the provider's CallID to distinct host-issued identifiers.
type Identity struct {
	CallID      string
	OperationID string
	AttemptID   string
	ActivityID  string
}

// Action is the owned input for a host activity. The activity is responsible
// for final toolsy validation and for persisting its operation outcomes.
type Action struct {
	Identity Identity
	Call     toolsy.ToolCall
}

type identityKey struct{}

// IdentityFromContext returns host correlation for a handler or operation profile.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	if ctx == nil {
		return Identity{}, false
	}
	id, ok := ctx.Value(identityKey{}).(Identity)
	return id, ok
}

func historyIDs(messages []prompty.ChatMessage) map[string]bool {
	seen := make(map[string]bool)
	for _, msg := range messages {
		for _, part := range msg.Content {
			switch v := part.(type) {
			case prompty.ToolCallPart:
				seen[v.ID] = true
			case *prompty.ToolCallPart:
				if v != nil {
					seen[v.ID] = true
				}
			case prompty.ToolResultPart:
				seen[v.ToolCallID] = true
			case *prompty.ToolResultPart:
				if v != nil {
					seen[v.ToolCallID] = true
				}
			}
		}
	}
	return seen
}

func verifyIDs(messages []prompty.ChatMessage, calls []prompty.ToolCallPart, ids []Identity) error {
	if len(ids) != len(calls) {
		return ErrIdentity
	}
	seen := historyIDs(messages)
	for i, id := range ids {
		if !validID(id.CallID) || seen[id.CallID] || id.CallID != calls[i].ID {
			return ErrIdentity
		}
		seen[id.CallID] = true
	}
	for _, id := range ids {
		for _, v := range []string{id.OperationID, id.AttemptID, id.ActivityID} {
			if !validID(v) || seen[v] {
				return ErrIdentity
			}
			seen[v] = true
		}
	}
	return nil
}

type manifestValidator []prompty.ToolDefinition

func (v manifestValidator) ValidateToolCall(name, _ string) error {
	for _, d := range v {
		if d.Name == name {
			return nil
		}
	}
	return ErrAccess
}

// AdmitStream uses only the immutable terminal result, after the host consumes Events.
func (b *Bridge) AdmitStream(
	ctx context.Context,
	e *prompty.PromptExecution,
	stream *prompty.Stream,
	ids []Identity,
) (*Batch, error) {
	if stream == nil {
		return nil, errors.Join(ErrIncomplete, canceled(ctx))
	}
	status := stream.Status()
	if status.State != prompty.StreamCompleted || status.Err != nil {
		return nil, errors.Join(ErrIncomplete, status.Err, canceled(ctx))
	}
	return b.Admit(ctx, e, status.Result, nil, ids)
}

// Admit snapshots the actual synchronous request and response. Pass dispatchErr
// even with a non-nil response. No handler, binder or Activity runs here.
func (b *Bridge) Admit(
	ctx context.Context,
	e *prompty.PromptExecution,
	r *prompty.Response,
	dispatchErr error,
	ids []Identity,
) (*Batch, error) {
	if err := errors.Join(dispatchErr, canceled(ctx)); err != nil {
		return nil, err
	}
	if e == nil || r == nil {
		return nil, ErrIncomplete
	}
	work := e.Clone()
	response := prompty.CloneResponse(r)
	identities := slices.Clone(ids)
	if err := b.check(ctx); err != nil {
		return nil, err
	}
	if err := b.match(work); err != nil {
		return nil, err
	}
	var zero prompty.ProfileIdentity
	if d := response.Diagnostics.Profile; d != zero && d != b.config.Destination {
		return nil, prompty.ErrStateDestination
	}
	validator := b.config.Validator
	if validator == nil {
		validator = manifestValidator(b.definitions)
	}
	calls, err := prompty.AdmitToolCalls(ctx, work, response, validator)
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return nil, err
	}
	if err = verifyIDs(work.Messages, calls, identities); err != nil {
		return nil, err
	}
	message, err := response.AssistantMessage()
	if err != nil {
		return nil, err
	}
	history := work.AddMessage(message)
	if err = prompty.ValidateContinuation(history.Messages, b.config.Destination, time.Now()); err != nil {
		return nil, err
	}
	if err = b.check(ctx); err != nil {
		return nil, err
	}
	return newBatch(b, work, response, history, calls, identities), nil
}
