package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"

	"github.com/ollama/ollama/api"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

var errNativeConsumerStop = errors.New("ollama: native consumer stopped")

// SupportsToolNameCorrelation reports the name-preserving tool_name mapping.
// Execution helpers still require checked profile knowledge and unique names
// across the complete returned batch before any handler is invoked.
func (*Adapter) SupportsToolNameCorrelation() bool { return true }

// PrepareNativeRequest exposes the actual stream flag in translated capture.
// It does not mutate the caller's request or dispatch.
func (a *Adapter) PrepareNativeRequest(req *api.ChatRequest) (*api.ChatRequest, error) {
	if req == nil {
		return nil, adapter.ErrNilExecution
	}
	if _, err := adapter.ResolveModel(req.Model, nil); err != nil {
		return nil, err
	}
	if err := a.checkFormat(req.Model, len(req.Format) > 0); err != nil {
		return nil, err
	}
	copyRequest := *req
	stream := true
	copyRequest.Stream = &stream
	return &copyRequest, nil
}

// StreamEvents uses native Chat callbacks and stops the transport on consumer
// break. Tool arguments are complete snapshots; SDK indices are not presence-aware
// and are never used to invent provider correlation or JSON deltas.
//
//nolint:gocognit // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func (a *Adapter) StreamEvents(ctx context.Context, req *api.ChatRequest) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		if a.client == nil {
			yield(nil, adapter.ErrNoClient)
			return
		}
		request, err := a.PrepareNativeRequest(req)
		if err != nil {
			yield(nil, err)
			return
		}
		state := nativeStreamState{serial: 0, finished: false, hasTools: false, toolRefs: make(map[string]string)}
		if ctx.Err() != nil {
			yield(nil, ctx.Err())
			return
		}
		var finish *prompty.ResponseChunk
		stopped := false
		err = a.client.Chat(ctx, request, func(raw api.ChatResponse) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			frame, parseErr := state.frame(a, raw)
			if parseErr != nil && frame == nil && !state.finished {
				// A later failed frame may have no parts of its own. Revoke continuation
				// for the already accumulated prefix before publishing the error.
				frame = new(prompty.ResponseChunk)
				frame.Kind = prompty.StreamDelta
				frame.ContinuationUnavailable = true
			}
			data, marshalErr := json.Marshal(raw)
			var captureErr error
			if marshalErr != nil {
				parseErr = errors.Join(parseErr, adapter.ErrInvalidResponse)
				captureErr = adapter.RecordProviderChunkEncodingFailure(ctx)
			} else {
				captureErr = adapter.CaptureProviderChunk(
					ctx,
					string(data),
					prompty.CaptureRecordMetadata{
						ProviderResponseID: "",
						RequestID:          "",
						HTTPStatus:         nil,
						Usage:              nil,
						Outcome:            "",
						SchemaDigests:      nil,
					},
				)
			}
			// A required observation failed. Do not publish a frame that lets
			// consumer cancellation hide the failure.
			if captureErr != nil {
				return &chatCallbackError{cause: errors.Join(parseErr, captureErr)}
			}
			// Commit only after the SDK has drained the response without error.
			if frame != nil && frame.Kind == prompty.StreamFinish {
				finish = new(prompty.ResponseChunk)
				finish.Kind, finish.FinishReason, finish.Outcome = frame.Kind, frame.FinishReason, frame.Outcome
				frame.Kind, frame.FinishReason, frame.Outcome = prompty.StreamDelta, "", ""
				if len(frame.Content) == 0 {
					frame.Kind = prompty.StreamUsage
				}
			}
			if frame != nil && !yield(frame, nil) {
				stopped = true
				return errNativeConsumerStop
			}
			if parseErr != nil {
				return &chatCallbackError{cause: parseErr}
			}
			return nil
		})
		if stopped {
			return
		}
		callback, fromCallback := errors.AsType[*chatCallbackError](err)
		switch {
		case fromCallback:
			yield(nil, callback.cause)
		case errors.Is(err, io.ErrUnexpectedEOF) && ctx.Err() == nil:
			yield(nil, errors.Join(prompty.ErrStreamProtocol, adapter.ErrInvalidResponse))
		case err != nil:
			yield(nil, safeChatError(ctx, err))
		case ctx.Err() != nil:
			yield(nil, ctx.Err())
		case finish == nil:
			yield(nil, prompty.ErrStreamProtocol)
		default:
			yield(finish, nil)
		}
	}
}

type nativeStreamState struct {
	toolRefs map[string]string
	serial   int
	finished bool
	hasTools bool
}

//nolint:gocognit // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func (s *nativeStreamState) frame(a *Adapter, raw api.ChatResponse) (*prompty.ResponseChunk, error) {
	if err := validateOllamaMessage(raw.Message); err != nil {
		return nil, err
	}
	hasContent := raw.Message.Content != "" || raw.Message.Thinking != "" || len(raw.Message.ToolCalls) != 0
	if s.finished && (hasContent || raw.Done || raw.DoneReason != "") {
		return nil, prompty.ErrStreamProtocol
	}
	parts, err := a.ParseStreamChunk(&raw)
	usage, usageErr := usageFromOllama(&raw)
	if err != nil && len(parts) == 0 && len(usage.Known) == 0 {
		return nil, errors.Join(err, usageErr)
	}
	frame := &prompty.ResponseChunk{
		Identity:                prompty.StreamIdentity{MessageID: "", PartIDs: nil},
		ProviderState:           nil,
		StateUpdates:            nil,
		Finalizations:           nil,
		Annotations:             nil,
		MessageAnnotations:      nil,
		ContinuationUnavailable: false,
		Outcome:                 "",
		Diagnostics: prompty.ExecutionDiagnostics{
			Profile:    prompty.ProfileIdentity{Provider: "", Endpoint: "", Model: "", ModelFamily: ""},
			Snapshot:   "",
			Provenance: "",
			Override:   false,
			Checks:     nil,
			Schemas:    nil,
			Capture:    nil,
			Cache:      nil,
		},
		FinishReason: "",
		Result:       nil,
		Kind:         prompty.StreamDelta,
		Model:        raw.Model,
		Content:      parts,
		Usage:        usage,
	}
	if len(parts) == 0 {
		frame.Kind = prompty.StreamUsage
	}
	for _, part := range parts {
		var ref string
		switch value := part.(type) {
		case prompty.TextPart:
			ref = "text:0"
		case prompty.ReasoningPart:
			ref = "thinking:0"
		case prompty.ToolCallPart:
			s.hasTools = true
			if value.ID != "" {
				ref = s.toolRefs[value.ID]
			}
			if ref == "" {
				ref = fmt.Sprintf("tool:%d", s.serial)
				s.serial++
				if value.ID != "" {
					s.toolRefs[value.ID] = ref
				}
			}
		default:
			return nil, adapter.ErrUnsupportedContentType
		}
		frame.Identity.PartIDs = append(frame.Identity.PartIDs, ref)
	}
	if err != nil {
		frame.ContinuationUnavailable = true
		return frame, errors.Join(err, usageErr)
	}
	if raw.Done {
		s.finished = true
		frame.Kind, frame.FinishReason, frame.Outcome = prompty.StreamFinish, raw.DoneReason, prompty.OutcomeIncomplete
		if raw.DoneReason == "stop" {
			frame.Outcome = prompty.OutcomeCompleted
			if s.hasTools {
				frame.Outcome = prompty.OutcomeToolCalls
			}
		}
	}
	return frame, usageErr
}

// CaptureCoverage declares SDK semantic callbacks, not original NDJSON bytes,
// presence of zero counters, or physical-attempt evidence.
func (*Adapter) CaptureCoverage(mode prompty.StreamMode) prompty.CaptureCoverage {
	var coverage prompty.CaptureCoverage
	coverage.SDKBuild = adapter.DependencyBuildIdentity("github.com/ollama/ollama")
	if mode == prompty.StreamNative {
		coverage.Stages = make(map[prompty.CaptureStage]prompty.CaptureAccuracy)
		coverage.Stages[prompty.CaptureProviderChunk] = prompty.CaptureSemantic
	}
	return coverage
}

var _ adapter.StreamerAdapter[*api.ChatRequest] = (*Adapter)(nil)
