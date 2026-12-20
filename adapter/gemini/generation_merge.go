package gemini

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/internal/cast"
)

func (a *Adapter) prefix() *prompty.Response {
	if a.exchange == nil || a.exchange.previous == nil {
		return nil
	}
	return a.exchange.previous.prefix
}

// Each response replaces the host preview. Prefix material is independent of
// both the earlier caller-visible response and this exchange's capture.
func (a *Adapter) mergeGeneration(r *prompty.Response) error {
	old := prompty.CloneResponse(a.prefix())
	if old == nil {
		return nil
	}
	if err := combineUsage(old.Usage, &r.Usage, false); err != nil {
		return err
	}
	if err := shiftMetadata(old, a.exchange.previous.providerParts, r.MessageAnnotations); err != nil {
		return err
	}
	for i := range r.ProviderState {
		r.ProviderState[i].PartIndex += len(old.Content)
	}
	for i := range r.Annotations {
		r.Annotations[i].PartIndex += len(old.Content)
	}
	r.Content = append(old.Content, r.Content...)
	r.ProviderState = append(old.ProviderState, r.ProviderState...)
	r.Annotations = append(old.Annotations, r.Annotations...)
	r.MessageAnnotations = append(old.MessageAnnotations, r.MessageAnnotations...)
	return nil
}

func prefixDelta(prefix *prompty.Response) *prompty.ResponseChunk {
	old := prompty.CloneResponse(prefix)
	if old == nil {
		return nil
	}
	frame := new(prompty.ResponseChunk)
	frame.Kind = prompty.StreamDelta
	if len(old.Content) == 0 {
		frame.Kind = prompty.StreamUsage
	}
	frame.Usage = old.Usage
	frame.Usage.Mode = prompty.UsageCumulative
	frame.Usage.Known = nil
	frame.Content, frame.ProviderState = old.Content, old.ProviderState
	frame.Annotations, frame.MessageAnnotations = old.Annotations, old.MessageAnnotations
	for i := range old.Content {
		frame.Identity.PartIDs = append(frame.Identity.PartIDs, fmt.Sprintf("prefix:%d", i))
	}
	return frame
}

func (a *Adapter) mergeFrame(frame *prompty.ResponseChunk) error {
	if frame == nil {
		return nil
	}
	if frame.FinishReason == string(genai.FinishReasonContinuation) {
		frame.ContinuationUnavailable = true
	}
	old := a.prefix()
	if old == nil {
		return nil
	}
	if err := combineUsage(old.Usage, &frame.Usage, true); err != nil {
		return err
	}
	return shiftMetadata(old, a.exchange.previous.providerParts, frame.MessageAnnotations)
}

// Native counters are cumulative within the physical request. The stream
// accumulator replaces each present field. Never promote a partial sum.
func combineUsage(prior prompty.Usage, current *prompty.Usage, sparse bool) error {
	var failure error
	current.Mode = prompty.UsageCumulative
	known := current.Known
	current.Known = nil
	for _, field := range []struct {
		key    prompty.UsageCounter
		before int
		now    *int
	}{
		{prompty.UsagePrompt, prior.PromptTokens, &current.PromptTokens},
		{prompty.UsageTotal, prior.TotalTokens, &current.TotalTokens},
		{prompty.UsageCompletion, prior.CompletionTokens, &current.CompletionTokens},
		{prompty.UsageCacheRead, prior.PromptTokensCached, &current.PromptTokensCached},
		{prompty.UsageReasoning, prior.CompletionTokensReasoning, &current.CompletionTokensReasoning},
	} {
		if sparse && !slices.Contains(known, field.key) {
			continue
		}
		if *field.now < 0 || field.before > math.MaxInt-*field.now {
			*field.now = field.before
			failure = prompty.ErrUsage
			continue
		}
		*field.now += field.before
		if slices.Contains(known, field.key) && slices.Contains(prior.Known, field.key) {
			current.Known = append(current.Known, field.key)
		}
	}
	return failure
}

func shiftMetadata(old *prompty.Response, providerParts int, annotations []prompty.MessageAnnotation) error {
	if len(annotations) == 0 {
		return nil
	}
	length := prefixTextBytes(old)
	for i, ann := range annotations {
		var value any
		switch ann.Kind {
		case citationAnnotation:
			var meta genai.CitationMetadata
			if json.Unmarshal(ann.Value, &meta) != nil {
				return ErrContinuation
			}
			if err := shiftCitations(meta, length); err != nil {
				return err
			}
			value = meta
		case groundingAnnotation:
			var meta genai.GroundingMetadata
			if json.Unmarshal(ann.Value, &meta) != nil {
				return ErrContinuation
			}
			if err := shiftGrounding(old, providerParts, &meta); err != nil {
				return err
			}
			value = meta
		default:
			continue
		}
		data, err := json.Marshal(value)
		if err != nil {
			return ErrContinuation
		}
		annotations[i].Value = data
	}
	return nil
}

func shiftGrounding(old *prompty.Response, providerParts int, meta *genai.GroundingMetadata) error {
	count := 0
	for _, ann := range old.MessageAnnotations {
		if ann.Kind == groundingAnnotation {
			var prior genai.GroundingMetadata
			if json.Unmarshal(ann.Value, &prior) != nil {
				return ErrContinuation
			}
			count += len(prior.GroundingChunks)
		}
	}
	for _, support := range meta.GroundingSupports {
		if support == nil || support.Segment != nil && !shiftIndex(&support.Segment.PartIndex, providerParts) {
			return ErrContinuation
		}
		for i := range support.GroundingChunkIndices {
			if !shiftIndex(&support.GroundingChunkIndices[i], count) {
				return ErrContinuation
			}
		}
	}
	return nil
}

func shiftIndex(index *int32, offset int) bool {
	value, err := cast.ToInt32(offset)
	if err != nil || *index < 0 || *index > math.MaxInt32-value {
		return false
	}
	*index += value
	return true
}

func shiftCitations(meta genai.CitationMetadata, length int) error {
	for _, citation := range meta.Citations {
		if citation == nil || !shiftIndex(&citation.StartIndex, length) ||
			!shiftIndex(&citation.EndIndex, length) {
			return ErrContinuation
		}
	}
	return nil
}

func prefixTextBytes(old *prompty.Response) int {
	length := 0
	for _, part := range old.Content {
		if text, ok := part.(prompty.TextPart); ok {
			length += len(text.Text)
		}
	}
	return length
}

// A failed suffix still contributes its observed counters. Never expose the
// previous incomplete outcome as the outcome of a failed request.
func (a *Adapter) failedGeneration(raw *genai.GenerateContentResponse) *prompty.Response {
	r := sdkUsageFailure(raw)
	if a.prefix() == nil {
		return r
	}
	if r == nil {
		r = new(prompty.Response)
		r.ContinuationUnavailable = true
	}
	prior := prompty.CloneResponse(a.prefix())
	_ = combineUsage(
		prior.Usage,
		&r.Usage, false,
	) // Each invalid field is unknown. The original error is returned by the parser.
	r.Content, r.ProviderState = prior.Content, prior.ProviderState
	r.Annotations, r.MessageAnnotations = prior.Annotations, prior.MessageAnnotations
	return r
}

func (a *Adapter) failedUsageFrame(raw *genai.GenerateContentResponse) *prompty.ResponseChunk {
	usage := sdkUsageFailureChunk(raw)
	if previous := a.prefix(); usage != nil && previous != nil {
		_ = combineUsage(previous.Usage, &usage.Usage, true)
	}
	return usage
}
