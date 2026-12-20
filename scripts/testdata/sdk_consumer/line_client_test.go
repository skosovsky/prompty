package main

import (
	"bufio"
	"context"
	"errors"
	p "github.com/skosovsky/prompty"
	"io"
	"iter"
	"net/http"
)

// A host-owned HTTP Invoker with a two-line response protocol.
type lineClient struct {
	url    string
	client *http.Client
}

func (c lineClient) read(ctx context.Context, emit func(string) bool) (*p.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("rejected")
	}
	input := bufio.NewScanner(res.Body)
	if !input.Scan() {
		return nil, io.ErrUnexpectedEOF
	}
	text := input.Text()
	if !emit(text) {
		return nil, context.Canceled
	}
	if !input.Scan() {
		return nil, io.ErrUnexpectedEOF
	}
	result := p.NewResponse([]p.ContentPart{p.TextPart{Text: text}})
	result.FinishReason = input.Text()
	switch input.Text() {
	case "length":
		result.Outcome = p.OutcomeIncomplete
	case "refusal":
		result.Outcome = p.OutcomeRefusal
	case "stop":
	default:
		return nil, p.ErrStreamProtocol
	}
	result.Usage = p.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5, Known: []p.UsageCounter{p.UsagePrompt, p.UsageCompletion, p.UsageTotal}}
	return result, ctx.Err()
}
func (c lineClient) Execute(ctx context.Context, e *p.PromptExecution) (*p.Response, error) {
	if len(e.Requirements.Capabilities) > 0 {
		return nil, errUnsupported
	}
	return c.read(ctx, func(string) bool { return true })
}
func (c lineClient) ExecuteStream(ctx context.Context, e *p.PromptExecution, mode p.StreamMode) *p.Stream {
	if len(e.Requirements.Capabilities) > 0 {
		return p.ErrorStream(ctx, mode, errUnsupported)
	}
	return p.NewStream(ctx, mode, func(ctx context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(yield func(*p.ResponseChunk, error) bool) {
			if !yield(&p.ResponseChunk{Kind: p.StreamStart}, nil) {
				return
			}
			stopped := false
			send := func(text string) bool {
				stopped = !yield(&p.ResponseChunk{Kind: p.StreamDelta, Identity: p.StreamIdentity{PartIDs: []string{"answer"}}, Content: []p.ContentPart{p.TextPart{Text: text}}}, nil)
				return !stopped
			}
			var r *p.Response
			var err error
			if mode == p.StreamBuffered {
				r, err = c.Execute(ctx, e)
				if err == nil && !send(r.Content[0].(p.TextPart).Text) {
					return
				}
			} else {
				r, err = c.read(ctx, send)
				if stopped {
					return
				}
			}
			if err != nil {
				yield(nil, err)
				return
			}
			yield(&p.ResponseChunk{Kind: p.StreamFinish, Outcome: r.Outcome, Usage: r.Usage, FinishReason: r.FinishReason}, nil)
		}
	})
}

var errUnsupported = errors.New("fixture supports only plain text")
