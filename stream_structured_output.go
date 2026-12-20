package prompty

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"iter"
	"net/url"
	"slices"

	"github.com/skosovsky/prompty/internal/errclass"
)

const streamBufferPreviewLimit = 1024

const streamMaxObjectSizeBytes = 10 * 1024 * 1024

// StructuredStreamOptions sets an invocation-local positive JSON object limit.
// It does not bound whole-document or upstream transport/SDK allocation.
type StructuredStreamOptions struct {
	MaxObjectBytes int
}

// ErrStructuredStream identifies invalid incremental JSON syntax/shape, not
// provider refusal or voluntary consumer cancellation.
var ErrStructuredStream = errors.New("prompty: invalid structured stream")

type streamJSONMode int

const (
	streamJSONModeUnknown streamJSONMode = iota
	streamJSONModeObject
	streamJSONModeArray
)

// StreamStructuredOutput yields provisional JSON objects. They are final only
// after successful iterator exhaustion and whole-document validation.
func StreamStructuredOutput[T any](
	ctx context.Context, invoker Invoker, exec *PromptExecution, mode StreamMode,
	options ...StructuredStreamOptions,
) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		limit, optionErr := structuredStreamObjectLimit(options)
		if optionErr != nil {
			yield(zero, optionErr)
			return
		}

		if invoker == nil {
			yield(zero, errors.New("stream structured output: invoker is nil"))
			return
		}

		workExec, err := prepareStructuredStreamExecution[T](exec)
		if err != nil {
			yield(zero, err)
			return
		}
		validator, err := compileSchemaSnapshot(
			workExec.Validator,
			workExec.ResponseFormat.Schema,
			workExec.ResponseFormat.Dialect,
		)
		if err != nil {
			yield(zero, err)
			return
		}
		if validator == nil {
			yield(zero, ErrSchemaValidatorRequired)
			return
		}

		streamCtx, cancel := newStreamContext(ctx)
		defer cancel()

		parser := newStructuredStreamParser[T]()
		parser.maxObjectBytes = limit
		if boundaryErr := validateDispatchBoundary(streamCtx, workExec); boundaryErr != nil {
			yield(zero, boundaryErr)
			return
		}
		stream := invoker.ExecuteStream(streamCtx, workExec.Clone(), mode)
		if stream == nil {
			yield(zero, ErrStreamProtocol)
			return
		}
		defer func() { _ = stream.Close() }()
		parser.contextErr = stream.lifetime.Err
		validation := &structuredStreamValidation[T]{
			parser:       parser,
			input:        documentIdentity{digest: sha256.New(), size: 0},
			validator:    validator,
			pending:      nil,
			parseFailure: nil,
			scanned:      false,
		}
		if bindErr := stream.attachValidation(ctx, validation); bindErr != nil {
			yield(zero, bindErr)
			return
		}
		validation.emit(stream, cancel, yield)
	}
}

// Without an explicit document schema the stream accepts one T object or an
// array of T objects. Explicit schemas describe the whole document, not an item.
func prepareStructuredStreamExecution[T any](exec *PromptExecution) (*PromptExecution, error) {
	working, err := prepareStructuredExecution[T](exec)
	if err != nil || exec.ResponseFormat != nil {
		return working, err
	}
	itemSchema, err := schemaForStructuredType[T]()
	if err != nil {
		return nil, err
	}
	documentSchema := map[string]any{
		schemaKeywordAnyOf: []any{
			itemSchema,
			map[string]any{schemaKeywordType: schemaTypeArray, schemaKeywordItems: itemSchema},
		},
	}
	if schemaHasReferenceScope(itemSchema) {
		// Give the item its own resource boundary so its local refs still address
		// the original item root, and include that resource only once.
		originalDocument, marshalErr := MapToJSONDocument(itemSchema)
		if marshalErr != nil {
			return nil, marshalErr
		}
		wrapperURI := fmt.Sprintf("%s?structured-stream=%x", schemaSourceURI, sha256.Sum256(originalDocument))
		sourceBase, _ := url.Parse(schemaSourceURI)
		declaredID, _ := itemSchema["$id"].(string)
		itemID, parseErr := url.Parse(declaredID)
		if parseErr != nil {
			return nil, fmt.Errorf("structured stream item id: %w", parseErr)
		}
		itemSchema["$id"] = sourceBase.ResolveReference(itemID).String()
		definitionsKeyword := "$defs"
		if working.ResponseFormat.Dialect == SchemaDialect7 {
			definitionsKeyword = "definitions"
		}
		reference := map[string]any{schemaKeywordRef: "#/" + definitionsKeyword + "/item"}
		documentSchema = map[string]any{
			"$id":              wrapperURI,
			definitionsKeyword: map[string]any{"item": itemSchema},
			schemaKeywordAnyOf: []any{
				reference,
				map[string]any{schemaKeywordType: schemaTypeArray, schemaKeywordItems: reference},
			},
		}
	}
	document, err := MapToJSONDocument(documentSchema)
	if err != nil {
		return nil, err
	}
	working.ResponseFormat.Schema = document
	return working, nil
}

func strictStreamText(part ContentPart) (string, error) {
	switch x := part.(type) {
	case TextPart:
		return x.Text, nil
	case *TextPart:
		if x == nil {
			return "", ErrEmptyTextResponse
		}
		return x.Text, nil
	default:
		return "", &NonTextResponseError{PartKinds: []string{contentPartKind(part)}}
	}
}

type structuredStreamParser[T any] struct {
	mode            streamJSONMode
	started         bool
	completed       bool
	capturing       bool
	depth           int
	inString        bool
	escape          bool
	current         bytes.Buffer
	deferred        []string
	rejected        error
	preview         [streamBufferPreviewLimit]byte
	previewPosition int
	previewCount    int
	arrayHasItem    bool
	arrayNeedsValue bool
	maxObjectBytes  int
	limitExceeded   bool
	invalidSyntax   bool
	domainRejected  bool
	contextErr      func() error
}

func newStructuredStreamParser[T any]() *structuredStreamParser[T] {
	parser := new(structuredStreamParser[T])
	parser.maxObjectBytes = streamMaxObjectSizeBytes
	return parser
}

func structuredStreamObjectLimit(options []StructuredStreamOptions) (int, error) {
	if len(options) == 0 {
		return streamMaxObjectSizeBytes, nil
	}
	if len(options) != 1 || options[0].MaxObjectBytes <= 0 {
		return 0, fmt.Errorf("%w: one positive object limit required", ErrStructuredStream)
	}
	return options[0].MaxObjectBytes, nil
}

//nolint:gocognit // Ordered JSON byte-state transitions preserve incremental parsing and exact error boundaries.
func (p *structuredStreamParser[T]) feed(text string) ([]T, error) {
	var out []T
	for i := range len(text) {
		ch := text[i]

		if p.completed {
			if isJSONWhitespace(ch) {
				continue
			}
			return nil, p.errorf("unexpected trailing data after structured output")
		}

		if !p.started {
			if isJSONWhitespace(ch) {
				continue
			}
			if ch == '`' {
				return nil, p.errorf("markdown code fences are not supported (JSON-only)")
			}
			switch ch {
			case '{':
				p.started = true
				p.mode = streamJSONModeObject
				p.startCapture(ch)
			case '[':
				p.started = true
				p.mode = streamJSONModeArray
				p.appendPreviewByte(ch)
			default:
				return nil, p.errorf("unexpected prefix byte %q before JSON payload", ch)
			}
			continue
		}

		switch p.mode {
		case streamJSONModeObject:
			item, completed, err := p.consumeObjectByte(ch)
			if err != nil {
				return nil, err
			}
			if completed && p.rejected == nil && p.deferred == nil {
				out = append(out, item)
			}
		case streamJSONModeArray:
			items, err := p.consumeArrayByte(ch)
			if err != nil {
				return nil, err
			}
			out = append(out, items...)
		case streamJSONModeUnknown:
			fallthrough
		default:
			return nil, p.errorf("unknown JSON stream mode")
		}
	}
	return out, nil
}

func (p *structuredStreamParser[T]) finish() error {
	if !p.started {
		if p.rejected != nil {
			return p.rejected
		}
		return ErrEmptyTextResponse
	}
	if p.capturing || p.depth != 0 || !p.completed {
		return errclass.Collect(p.rejected, p.errorf("incomplete JSON in stream"))
	}
	return p.rejected
}

func isJSONWhitespace(ch byte) bool {
	switch ch {
	case ' ', '\n', '\r', '\t':
		return true
	default:
		return false
	}
}

func (p *structuredStreamParser[T]) consumeObjectByte(ch byte) (T, bool, error) {
	var zero T

	if !p.capturing {
		return zero, false, p.errorf("object stream lost capture state")
	}

	if err := p.writeCapturedByte(ch); err != nil {
		return zero, false, err
	}
	if p.depth != 0 {
		return zero, false, nil
	}

	item := p.decodeCurrent()
	p.capturing = false
	p.completed = true
	return item, true, nil
}

func (p *structuredStreamParser[T]) consumeArrayByte(ch byte) ([]T, error) {
	if !p.capturing {
		if isJSONWhitespace(ch) {
			return nil, nil
		}
		switch ch {
		case ',':
			if !p.arrayHasItem || p.arrayNeedsValue {
				return nil, p.errorf("unexpected comma in JSON array stream")
			}
			p.arrayNeedsValue = true
			return nil, nil
		case ']':
			if p.arrayNeedsValue {
				return nil, p.errorf("trailing comma in JSON array stream")
			}
			p.appendPreviewByte(ch)
			p.completed = true
			return nil, nil
		case '{':
			if p.arrayHasItem && !p.arrayNeedsValue {
				return nil, p.errorf("missing comma in JSON array stream")
			}
			p.startCapture(ch)
			return nil, nil
		default:
			return nil, p.errorf("unsupported non-object item %q in JSON array stream", ch)
		}
	}

	if err := p.writeCapturedByte(ch); err != nil {
		return nil, err
	}
	if p.depth != 0 {
		return nil, nil
	}

	item := p.decodeCurrent()
	p.capturing = false
	p.arrayHasItem = true
	p.arrayNeedsValue = false
	if p.rejected == nil && p.deferred == nil {
		return []T{item}, nil
	}
	return nil, nil
}

func (p *structuredStreamParser[T]) startCapture(ch byte) {
	p.capturing = true
	p.depth = 1
	p.inString = false
	p.escape = false
	p.current.Reset()
	p.current.WriteByte(ch)
	p.appendPreviewByte(ch)
}

func (p *structuredStreamParser[T]) writeCapturedByte(ch byte) error {
	if p.current.Len()+1 > p.maxObjectBytes {
		p.limitExceeded = true
		p.appendPreviewByte(ch)
		return p.errorf("stream object too large (limit: %d bytes)", p.maxObjectBytes)
	}
	p.current.WriteByte(ch)
	p.appendPreviewByte(ch)

	if p.inString {
		if p.escape {
			p.escape = false
			return nil
		}
		switch ch {
		case '\\':
			p.escape = true
		case '"':
			p.inString = false
		}
		return nil
	}

	switch ch {
	case '"':
		p.inString = true
	case '{', '[':
		p.depth++
	case '}', ']':
		p.depth--
		if p.depth < 0 {
			return p.errorf("invalid JSON nesting while streaming structured output")
		}
	}
	return nil
}

// Check syntax in arrival order even if application decoding is delayed
// or has stopped. An error from Validate can itself wrap a [json.SyntaxError].
func (p *structuredStreamParser[T]) decodeCurrent() T {
	var zero T
	if p.rejected != nil || p.deferred != nil {
		p.checkSyntax(p.current.Bytes())
		if p.rejected == nil {
			p.deferred = append(p.deferred, p.current.String())
		}
		return zero
	}
	item, err := p.decodeObject(p.current.String())
	p.rejected = err
	return item
}

func (p *structuredStreamParser[T]) checkSyntax(raw []byte) {
	if p.invalidSyntax || json.Valid(raw) {
		return
	}
	var value json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		p.invalidSyntax = true
		p.rejected = errclass.Collect(p.rejected, p.errorf("invalid streamed JSON object: %w", err))
	}
}

func (p *structuredStreamParser[T]) decodeObject(raw string) (T, error) {
	var item T
	if p.contextErr != nil {
		if err := p.contextErr(); err != nil {
			p.checkSyntax([]byte(raw))
			return item, errclass.Collect(err, p.rejected)
		}
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&item); err != nil {
		p.invalidSyntax = p.invalidSyntax || !json.Valid([]byte(raw))
		return item, p.errorf("failed to decode streamed JSON object: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return item, p.errorf("trailing JSON after streamed object")
		}
		return item, p.errorf("failed to decode streamed JSON object: %w", err)
	}
	if isNilStructuredValue(item) {
		return item, p.errorf("decoded nil streamed result")
	}
	if p.contextErr != nil {
		if err := p.contextErr(); err != nil {
			return item, err
		}
	}
	if err := validateStructuredValue(&item); err != nil {
		p.domainRejected = true
		return item, &ValidationError{
			RawAssistantMessage: nil,
			FeedbackPrompt:      semanticFeedbackText(err),
			Err:                 fmt.Errorf("stream structured output: semantic validation failed: %w", err),
		}
	}
	return item, nil
}

func (p *structuredStreamParser[T]) appendPreviewByte(ch byte) {
	p.preview[p.previewPosition] = ch
	p.previewPosition = (p.previewPosition + 1) % streamBufferPreviewLimit
	if p.previewCount < streamBufferPreviewLimit {
		p.previewCount++
	}
}

func (p *structuredStreamParser[T]) previewText() string {
	if p.previewCount < streamBufferPreviewLimit {
		return string(p.preview[:p.previewCount])
	}
	var suffix [streamBufferPreviewLimit]byte
	n := copy(suffix[:], p.preview[p.previewPosition:])
	copy(suffix[n:], p.preview[:p.previewPosition])
	return string(suffix[:])
}

func (p *structuredStreamParser[T]) errorf(format string, args ...any) error {
	preview := p.previewText()
	if preview == "" && p.current.Len() > 0 {
		preview = p.current.String()
		if len(preview) > streamBufferPreviewLimit {
			preview = preview[len(preview)-streamBufferPreviewLimit:]
		}
	}
	values := append([]any{ErrStructuredStream}, args...)
	values = append(values, preview)
	return fmt.Errorf("%w: stream structured output: "+format+"; partial buffer tail: %q", values...)
}

func schemaHasReferenceScope(value any) bool {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			switch key {
			case schemaKeywordRef, schemaKeywordDynamicRef, "$recursiveRef", "$id", "$anchor", "$dynamicAnchor":
				return true
			}
			if schemaHasReferenceScope(child) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(node, schemaHasReferenceScope) {
			return true
		}
	}
	return false
}

type documentIdentity struct {
	digest hash.Hash
	size   int64
}

func (d *documentIdentity) record(text string) {
	_, _ = d.digest.Write([]byte(text))
	d.size += int64(len(text))
}

func (d *documentIdentity) matches(document string) bool {
	if int64(len(document)) != d.size {
		return false
	}
	sum := sha256.Sum256([]byte(document))
	return bytes.Equal(d.digest.Sum(nil), sum[:])
}

type structuredStreamValidation[T any] struct {
	parser       *structuredStreamParser[T]
	input        documentIdentity
	validator    ValueValidator
	pending      []T
	parseFailure error
	scanned      bool
}

func (v *structuredStreamValidation[T]) observe(chunk *ResponseChunk, stream *Stream) error {
	v.pending = nil
	finished := chunk.Kind == StreamFinish
	if finished && chunk.Outcome != OutcomeCompleted {
		return nil // Drain until the authoritative outcome and usage are available in finish.
	}
	if !finished && chunk.Outcome != "" && chunk.Outcome != OutcomeCompleted && v.parser.deferred == nil {
		// Keep scanning object boundaries and enforcing the byte limit,
		// without running the caller's decoder on a possible refusal.
		v.parser.deferred = []string{}
	}
	domainBefore := v.parser.domainRejected
	v.consumeContent(chunk.Content)
	if v.parser.limitExceeded {
		return errclass.Collect(v.parser.rejected, v.parseFailure)
	}
	if finished {
		v.releaseDeferred()
		if !domainBefore && v.parser.domainRejected {
			// Cancel even if a later separator in this frame was malformed.
			_, err := v.checkedDocument(stream.Status().Result)
			return err
		}
		v.scanned = true
	}
	if v.parser.rejected != nil || v.parseFailure != nil {
		v.pending = nil
	}
	return nil
}

func (v *structuredStreamValidation[T]) releaseDeferred() {
	for _, raw := range v.parser.deferred {
		item, err := v.parser.decodeObject(raw)
		if err != nil {
			v.parser.rejected = errclass.Collect(err, v.parser.rejected)
			break
		}
		v.pending = append(v.pending, item)
	}
	v.parser.deferred = nil
}

func (v *structuredStreamValidation[T]) consumeContent(parts []ContentPart) {
	for _, part := range parts {
		text, err := strictStreamText(part)
		if err != nil {
			// Reject the shape but keep counting bytes of text objects.
			if v.parser.rejected == nil {
				v.parser.rejected = err
			}
			continue
		}
		// Logical part order may differ from the incremental parser's input.
		v.input.record(text)
		// After a framing error, hash the suffix without restarting the parser.
		if v.parseFailure == nil {
			var items []T
			items, v.parseFailure = v.parser.feed(text)
			if v.parser.limitExceeded {
				return
			}
			v.pending = append(v.pending, items...)
		}
	}
}

// A completed document cannot change during late usage. Preserve the
// comparison on failed closeout without invoking the application validator.
func (v *structuredStreamValidation[T]) interrupted(stream *Stream) error {
	if !v.scanned {
		return nil
	}
	_, err := v.checkedDocument(stream.Status().Result)
	return err
}

func (v *structuredStreamValidation[T]) finish(ctx context.Context, response *Response) error {
	if response.Outcome != OutcomeCompleted {
		return &OutcomeError{Outcome: response.Outcome, FinishReason: response.FinishReason}
	}
	document, err := v.checkedDocument(response)
	if err != nil {
		return err
	}
	raw := JSONDocument(document)
	if err := ctx.Err(); err != nil {
		return err
	}
	return v.validator.ValidateJSON(raw)
}

// Even a rejected DTO can reveal a protocol violation. Compare the whole
// input including any suffix received after a framing error.
func (v *structuredStreamValidation[T]) checkedDocument(response *Response) (string, error) {
	finishErr := v.parseFailure
	if finishErr == nil {
		finishErr = v.parser.finish()
	} else {
		finishErr = errclass.Collect(v.parser.rejected, finishErr)
	}
	document, textErr := response.StrictText()
	if textErr != nil {
		return "", errclass.Collect(finishErr, textErr)
	}
	if !v.input.matches(document) {
		// Make protocol classification independent of a DTO error hook.
		return "", errclass.Collect(ErrStreamProtocol, finishErr)
	}
	return document, finishErr
}

func (v *structuredStreamValidation[T]) emit(stream *Stream, cancel context.CancelFunc, yield func(T, error) bool) {
	var zero T
	for chunk, err := range stream.Events() {
		if err != nil {
			cancel()
			yield(zero, err)
			return
		}
		if chunk == nil {
			cancel()
			yield(zero, errors.New("stream structured output: nil chunk"))
			return
		}
		if chunk.Kind == StreamTerminal {
			continue
		}
		// Finish can release provisional content even without new frame Content.
		for _, item := range v.pending {
			if stream.lifetime.Err() != nil {
				break
			}
			if !yield(item, nil) {
				// Events stops the source and records consumer stop before
				// the outer deferred cancel releases the invocation context.
				return
			}
		}
	}
}
