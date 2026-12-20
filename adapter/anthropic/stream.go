package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

// StreamEvents exposes native Messages SSE without retry or buffered fallback.
// Signed reasoning is published only when its block closes with complete state.
func (a *Adapter) StreamEvents(
	ctx context.Context, req *anthropic.MessageNewParams,
) iter.Seq2[*prompty.ResponseChunk, error] {
	destination := prompty.ProfileIdentity{Model: "", ModelFamily: "", Provider: wireAnthropic, Endpoint: a.endpoint}
	if req != nil {
		destination.Model = req.Model
	}
	return a.StreamEventsForProfile(ctx, req, destination)
}

func (a *Adapter) checkStream(req *anthropic.MessageNewParams, destination prompty.ProfileIdentity) error {
	if a.client == nil {
		return adapter.ErrNoClient
	}
	if req == nil {
		return adapter.ErrNilExecution
	}
	if _, err := adapter.ResolveModel(req.Model, nil); err != nil {
		return err
	}
	if destination.Model != req.Model || destination.Provider != wireAnthropic || destination.Endpoint != a.endpoint {
		return adapter.ErrInvalidProfile
	}
	return nil
}

// StreamEventsForProfile preserves the full checked destination on opaque state.
func (a *Adapter) StreamEventsForProfile(
	ctx context.Context, req *anthropic.MessageNewParams, destination prompty.ProfileIdentity,
) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		if err := a.checkStream(req, destination); err != nil {
			yield(nil, err)
			return
		}

		state := messageStreamState{
			started:      false,
			stopped:      false,
			finish:       "",
			stopSequence: "",
			published:    0,
			ids:          nil,
			completed:    nil,
			destination:  destination,
			blocks:       make(map[int64]*messageStreamBlock),
			usage:        make(map[string]json.RawMessage),
		}
		stream := a.client.Messages.NewStreaming(
			ctx,
			*req,
			option.WithMaxRetries(0),
			option.WithHeader("Anthropic-Version", messagesVersion),
		)
		closeStream := sync.OnceValue(stream.Close)
		defer func() { _ = closeStream() }()
		var finish *prompty.ResponseChunk
		var pending pendingUsage
		var protocolErr error
		for ctx.Err() == nil && stream.Next() {
			event := stream.Current()
			captureErr := adapter.CaptureProviderChunk(
				ctx,
				event.RawJSON(),
				prompty.CaptureRecordMetadata{
					ProviderResponseID: "",
					RequestID:          "",
					HTTPStatus:         nil,
					Usage:              nil,
					Outcome:            "",
					SchemaDigests:      nil,
				},
			)
			chunk, err := state.acceptWithEvidence(event)
			if ctx.Err() != nil {
				break
			}
			if chunk != nil && chunk.Kind == prompty.StreamFinish {
				finish, chunk = chunk, nil
			}
			if !pending.publish(chunk, yield) {
				return
			}
			if protocolErr = errors.Join(err, captureErr); protocolErr != nil {
				break
			}
		}
		terminalErr := errors.Join(stream.Err(), closeStream())
		if pending.flush(yield) {
			publishTerminal(ctx, protocolErr, terminalErr, finish, yield)
		}
	}
}

func publishTerminal(
	ctx context.Context,
	protocolErr, streamErr error,
	finish *prompty.ResponseChunk,
	yield func(*prompty.ResponseChunk, error) bool,
) {
	switch {
	case ctx.Err() != nil:
		yield(nil, ctx.Err())
	case protocolErr != nil:
		yield(nil, protocolErr)
	case streamErr != nil:
		yield(nil, adapter.SafeProviderError(ctx, streamErr))
	case finish == nil:
		yield(nil, prompty.ErrStreamProtocol)
	default:
		yield(finish, nil)
	}
}

type messageStreamBlock struct {
	kind, id, name, thinking, signature, data string
	closed, arguments                         bool
	initialArguments                          bool
	source                                    map[string]json.RawMessage
	input                                     string
	text                                      strings.Builder
	privateSource                             []byte
}

type messageStreamState struct {
	destination  prompty.ProfileIdentity
	blocks       map[int64]*messageStreamBlock
	usage        map[string]json.RawMessage
	started      bool
	stopped      bool
	finish       string
	stopSequence string
	published    int64
	ids          map[string]string
	completed    map[string]bool
}

//nolint:funlen,gocognit // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func (s *messageStreamState) accept(event anthropic.MessageStreamEventUnion) (*prompty.ResponseChunk, error) {
	if err := validateNativeEventSource(event); err != nil {
		return nil, err
	}
	if s.stopped {
		return nil, prompty.ErrStreamProtocol
	}
	if event.Type == "ping" {
		return nil, nil //nolint:nilnil // No mapped value or emitted frame is a successful absence, not an operation failure.
	}
	if event.Type == wireMessageStart {
		if s.started || len(event.Message.Content) != 0 || event.Message.ID == "" ||
			event.Message.Role != wireAssistant || event.Message.Type != wireMessage {
			return nil, prompty.ErrStreamProtocol
		}
		s.started = true
		usage, err := s.mergeUsage(event.Message.Usage.RawJSON())
		return &prompty.ResponseChunk{
			Identity:                prompty.StreamIdentity{MessageID: "", PartIDs: nil},
			Content:                 nil,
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
			Kind:         prompty.StreamStart,
			Model:        event.Message.Model,
			Usage:        usage,
		}, err
	}
	if !s.started {
		return nil, prompty.ErrStreamProtocol
	}
	switch event.Type {
	case wireContentBlockStart:
		return s.startBlock(event)
	case wireContentBlockDelta, wireContentBlockStop:
		if !event.JSON.Index.Valid() || event.Index < 0 {
			return nil, prompty.ErrStreamProtocol
		}
		block := s.blocks[event.Index]
		if block == nil || block.closed || s.finish != "" {
			return nil, prompty.ErrStreamProtocol
		}
		if event.Type == wireContentBlockStop {
			chunk, err := s.closeBlock(event.Index, block)
			if err != nil {
				return nil, err
			}
			block.closed = true
			return s.publishHostedPrefix(chunk)
		}
		return s.delta(event, block)
	case wireMessageDelta:
		for _, block := range s.blocks {
			if !block.closed {
				return nil, prompty.ErrStreamProtocol
			}
		}
		if event.Delta.StopReason != "" {
			if s.finish != "" {
				return nil, prompty.ErrStreamProtocol
			}
			s.finish = string(event.Delta.StopReason)
			s.stopSequence = event.Delta.StopSequence
		}
		usage, err := s.mergeUsage(event.Usage.RawJSON())
		return &prompty.ResponseChunk{
			Model:                   "",
			Identity:                prompty.StreamIdentity{MessageID: "", PartIDs: nil},
			Content:                 nil,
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
			Kind:         prompty.StreamUsage,
			Usage:        usage,
		}, err
	case "message_stop":
		if s.finish == "" {
			return nil, prompty.ErrStreamProtocol
		}
		chunk, err := s.finishHosted()
		if err != nil {
			return nil, err
		}
		s.stopped = true
		return chunk, nil
	default:
		// Unknown content/event semantics must not become successful lossy output.
		return nil, adapter.ErrUnsupportedContentType
	}
}

//nolint:gocognit // Ordered provider protocol checks preserve capture, partial-result and terminal-state semantics.
func (s *messageStreamState) startBlock(event anthropic.MessageStreamEventUnion) (*prompty.ResponseChunk, error) {
	if !event.JSON.Index.Valid() || event.Index != int64(len(s.blocks)) || s.finish != "" {
		return nil, prompty.ErrStreamProtocol
	}
	for _, prior := range s.blocks {
		if !prior.closed && (prior.kind == wireThinking || prior.kind == wireRedactedThinking) {
			return nil, prompty.ErrStreamProtocol
		}
	}
	value := event.ContentBlock
	block := &messageStreamBlock{
		closed:           false,
		arguments:        false,
		initialArguments: false,
		source:           nil,
		input:            "",
		text:             strings.Builder{},
		privateSource:    nil,
		kind:             value.Type,
		id:               value.ID,
		name:             value.Name,
		thinking:         value.Thinking,
		signature:        value.Signature,
		data:             value.Data,
	}
	if !uniqueSyntheticJSON([]byte(value.RawJSON())) || json.Unmarshal([]byte(value.RawJSON()), &block.source) != nil {
		return nil, adapter.ErrInvalidResponse
	}
	s.blocks[event.Index] = block
	switch block.kind {
	case wireText:
		if err := validateHostedText([]byte(value.RawJSON())); err != nil {
			return nil, err
		}
		block.text.WriteString(value.Text)
		chunk := blockChunk(event.Index, prompty.TextPart{CachePolicy: nil, Text: value.Text})
		for _, citation := range value.Citations {
			chunk.Annotations = append(chunk.Annotations, prompty.PartAnnotation{
				PartIndex: 0, Kind: wireAnthropicCitation, Value: prompty.JSONDocument(citation.RawJSON()),
			})
		}
		return chunk, nil
	case wireToolUse:
		if block.id == "" || block.name == "" {
			return nil, prompty.ErrStreamProtocol
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal([]byte(value.RawJSON()), &raw) != nil {
			return nil, adapter.ErrInvalidResponse
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(raw["input"], &object) != nil || object == nil {
			return nil, adapter.ErrMalformedArgs
		}
		part := prompty.ToolCallPart{Args: "", ArgsChunk: "", CachePolicy: nil, ID: block.id, Name: block.name}
		if len(object) > 0 {
			part.ArgsChunk = string(raw["input"])
			block.arguments, block.initialArguments = true, true
			block.input = string(raw["input"])
		}
		return blockChunk(event.Index, part), nil
	case wireServerToolUse:
		return nil, s.startHostedCall(block)
	case wireWebSearchToolResult, wireWebFetchToolResult:
		_, _, _, err := validateHostedSource([]byte(value.RawJSON()))
		return nil, err
	case wireThinking, wireRedactedThinking:
		return nil, block.validatePrivateStart()
	default:
		return nil, adapter.ErrUnsupportedContentType
	}
}

func (s *messageStreamState) delta(
	event anthropic.MessageStreamEventUnion, block *messageStreamBlock,
) (*prompty.ResponseChunk, error) {
	d := event.Delta
	if block.kind == wireThinking && block.signature != "" {
		return nil, prompty.ErrStreamProtocol
	}
	switch {
	case block.kind == wireText && d.Type == "text_delta":
		block.text.WriteString(d.Text)
		return blockChunk(event.Index, prompty.TextPart{CachePolicy: nil, Text: d.Text}), nil
	case block.kind == wireText && d.Type == "citations_delta":
		if err := block.appendCitation([]byte(d.Citation.RawJSON())); err != nil {
			return nil, err
		}
		chunk := blockChunk(event.Index, prompty.TextPart{Text: "", CachePolicy: nil})
		chunk.Annotations = []prompty.PartAnnotation{{
			PartIndex: 0, Kind: wireAnthropicCitation, Value: prompty.JSONDocument(d.Citation.RawJSON()),
		}}
		return chunk, nil
	case block.kind == wireToolUse && d.Type == wireInputJSONDelta:
		if block.initialArguments {
			return nil, prompty.ErrStreamProtocol
		}
		block.arguments = true
		block.input += d.PartialJSON
		return blockChunk(event.Index, prompty.ToolCallPart{Args: "", CachePolicy: nil,
			ID: block.id, Name: block.name, ArgsChunk: d.PartialJSON,
		}), nil
	case block.kind == wireServerToolUse && d.Type == wireInputJSONDelta:
		if block.initialArguments {
			return nil, prompty.ErrStreamProtocol
		}
		block.arguments = true
		block.input += d.PartialJSON
		return nil, nil //nolint:nilnil // No mapped value or emitted frame is a successful absence, not an operation failure.
	case block.kind == wireThinking && d.Type == "thinking_delta":
		block.thinking += d.Thinking
		return nil, nil //nolint:nilnil // No mapped value or emitted frame is a successful absence, not an operation failure.
	case block.kind == wireThinking && d.Type == "signature_delta":
		if strings.TrimSpace(d.Signature) == "" {
			return nil, prompty.ErrStreamProtocol
		}
		block.signature = d.Signature
		return nil, nil //nolint:nilnil // No mapped value or emitted frame is a successful absence, not an operation failure.
	default:
		return nil, adapter.ErrUnsupportedContentType
	}
}

func (s *messageStreamState) closeBlock(index int64, block *messageStreamBlock) (*prompty.ResponseChunk, error) {
	switch block.kind {
	case wireServerToolUse:
		return nil, block.finishInput()
	case wireToolUse:
		if err := block.finishInput(); err != nil {
			return nil, err
		}
		if !block.arguments {
			return block.finalPart(
				index,
				blockChunk(
					index,
					prompty.ToolCallPart{Args: "", CachePolicy: nil, ID: block.id, Name: block.name, ArgsChunk: "{}"},
				),
			)
		}
		return block.finalPart(index, nil)
	case wireText:
		block.source[wireText], _ = json.Marshal(block.text.String())
		return block.finalPart(index, nil)
	case wireThinking, wireRedactedThinking:
		value := anthropic.ContentBlockUnion{ //nolint:exhaustruct_v5 // SDK DTO: omitted optional fields and other union arms retain their zero values.
			Type:      block.kind,
			Thinking:  block.thinking,
			Signature: block.signature,
			Data:      block.data,
		}
		state, part, err := thinkingState(value, 0, s.destination)
		if err != nil {
			return nil, err
		}
		chunk := blockChunk(index, part)
		chunk.ProviderState = []prompty.PartState{state}
		block.privateSource = bytes.Clone(state.Envelope.Payload)
		if json.Unmarshal(state.Envelope.Payload, &block.source) != nil {
			return nil, prompty.ErrProviderState
		}
		return chunk, nil
	}
	return nil, nil //nolint:nilnil // No mapped value or emitted frame is a successful absence, not an operation failure.
}

func blockChunk(index int64, part prompty.ContentPart) *prompty.ResponseChunk {
	return &prompty.ResponseChunk{
		Model:                   "",
		ProviderState:           nil,
		StateUpdates:            nil,
		Finalizations:           nil,
		Annotations:             nil,
		MessageAnnotations:      nil,
		ContinuationUnavailable: false,
		Usage: prompty.Usage{
			PromptTokens:              0,
			CompletionTokens:          0,
			TotalTokens:               0,
			PromptTokensCached:        0,
			PromptTokensCacheCreation: 0,
			CompletionTokensReasoning: 0,
			Known:                     nil,
			Mode:                      "",
		},
		Outcome: "",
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
		Content:      []prompty.ContentPart{part},
		Identity: prompty.StreamIdentity{
			MessageID: "",
			PartIDs:   []string{fmt.Sprintf("block:%d", index)},
		},
	}
}

func (s *messageStreamState) mergeUsage(raw string) (prompty.Usage, error) {
	if raw != "" {
		var update map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &update) != nil {
			return prompty.Usage{}, prompty.ErrUsage
		}
		if raw, exists := update[outputDetails]; exists {
			if _, present, err := reasoningSource(raw); !present && err == nil {
				delete(update, outputDetails)
			}
		}
		maps.Copy(s.usage, update)
	}
	data, err := json.Marshal(s.usage)
	if err != nil {
		return prompty.Usage{}, prompty.ErrUsage
	}
	var usage anthropic.Usage
	if err = usage.UnmarshalJSON(data); err != nil {
		return prompty.Usage{}, prompty.ErrUsage
	}
	return usageFromAnthropic(usage)
}

// CaptureCoverage promises SDK semantic events, not HTTP/SSE wire bytes.
func (*Adapter) CaptureCoverage(mode prompty.StreamMode) prompty.CaptureCoverage {
	var coverage prompty.CaptureCoverage
	coverage.SDKBuild = adapter.DependencyBuildIdentity("github.com/anthropics/anthropic-sdk-go/v2")
	if mode == prompty.StreamNative {
		coverage.Stages = make(map[prompty.CaptureStage]prompty.CaptureAccuracy)
		coverage.Stages[prompty.CaptureProviderChunk] = prompty.CaptureSemantic
	}
	return coverage
}

var _ adapter.StreamerAdapter[*anthropic.MessageNewParams] = (*Adapter)(nil)

// Counter evidence is independent of the terminal discriminator. Never
// consume an ambiguous object or admit content from the rejected event.
func (s *messageStreamState) failedEventUsage(event anthropic.MessageStreamEventUnion) *prompty.ResponseChunk {
	if s.stopped || !uniqueSyntheticJSON([]byte(event.RawJSON())) {
		return nil
	}
	fields, err := nativeSourceObject([]byte(event.RawJSON()))
	if err != nil || !sourceEnum(fields, wireType, event.Type) {
		return nil
	}
	switch {
	case !s.started && event.Type == wireMessageStart:
		fields, err = nativeSourceObject(fields[wireMessage])
		if err != nil {
			return nil
		}
	case s.started && event.Type == wireMessageDelta:
	default:
		return nil
	}
	counters, err := nativeSourceObject(fields["usage"])
	if err != nil {
		return nil
	}
	for _, key := range observedCounterKeys() {
		if _, ok := sourceIndex(counters, key); ok {
			s.usage[key] = counters[key]
		}
	}
	if raw, ok := counters[outputDetails]; ok {
		if _, present, reasonErr := reasoningSource(raw); reasonErr == nil && present {
			s.usage[outputDetails] = raw
		}
	}
	usage, _ := s.mergeUsage("")
	if len(usage.Known) == 0 {
		return nil
	}
	chunk := new(prompty.ResponseChunk)
	chunk.Kind, chunk.Usage = prompty.StreamUsage, usage
	return chunk
}

func (s *messageStreamState) acceptWithEvidence(
	event anthropic.MessageStreamEventUnion,
) (*prompty.ResponseChunk, error) {
	chunk, err := s.accept(event)
	if err != nil && chunk == nil {
		chunk = s.failedEventUsage(event)
	}
	return chunk, err
}

// The stream accumulator merges sparse snapshots and cannot retract an
// earlier Known counter. Publish independent counters immediately, then
// publish the derived sums and reasoning subset against the final values.
type pendingUsage struct {
	last prompty.Usage
}

func (p *pendingUsage) publish(chunk *prompty.ResponseChunk, yield func(*prompty.ResponseChunk, error) bool) bool {
	if chunk == nil {
		return true
	}
	if chunk.Kind == prompty.StreamStart || chunk.Kind == prompty.StreamUsage {
		usage := &chunk.Usage
		p.last = *usage
		usage.Known = slices.DeleteFunc(slices.Clone(usage.Known), func(c prompty.UsageCounter) bool {
			return c == prompty.UsageTotal || c == prompty.UsagePrompt || c == prompty.UsageReasoning
		})
		usage.PromptTokens, usage.TotalTokens, usage.CompletionTokensReasoning = 0, 0, 0
	}
	return yield(chunk, nil)
}

func (p *pendingUsage) flush(yield func(*prompty.ResponseChunk, error) bool) bool {
	if len(p.last.Known) == 0 {
		return true
	}
	chunk := new(prompty.ResponseChunk)
	chunk.Kind, chunk.Usage = prompty.StreamUsage, p.last
	return yield(chunk, nil)
}
