package main

import (
	"bytes"
	"context"
	"errors"
	p "github.com/skosovsky/prompty"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type exchange struct {
	provider, scenario string
	mode               p.StreamMode
	calls              atomic.Int32
	client             p.Invoker
	callbacks          []string
	result             *p.Response
	err                error
	terminal           int
	seen               bool
}
type controlledRetry struct{ base http.RoundTripper }

func (c controlledRetry) RoundTrip(r *http.Request) (*http.Response, error) {
	// The fixture explicitly rejects the first attempt before execution.
	// Buffer only this synthetic input, never an arbitrary model request.
	retry := r.Clone(r.Context())
	if r.Body != nil {
		data, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			return nil, err
		}
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewReader(data))
		retry.Body = io.NopCloser(bytes.NewReader(data))
	}
	res, err := c.base.RoundTrip(r)
	if err != nil || res.StatusCode != 429 {
		return res, err
	}
	res.Body.Close()
	return c.base.RoundTrip(retry)
}
func newExchange(t *testing.T, provider string, mode p.StreamMode, scenario string) *exchange {
	x := &exchange{provider: provider, mode: mode, scenario: scenario}
	server := httptest.NewTLSServer(http.HandlerFunc(x.serve))
	t.Cleanup(server.Close)
	client := server.Client()
	if scenario == "controlled" {
		client.Transport = controlledRetry{client.Transport}
	}
	if provider == "external" {
		x.client = lineClient{server.URL, client}
	} else {
		x.client = sdkConsumer(t, provider, server)
	}
	x.client = p.Chain(x.client, x.observe("outer"), x.observe("inner"))
	return x
}

type observer struct {
	p.Invoker
	log func(string)
}

func (x *exchange) observe(name string) p.Middleware {
	return func(next p.Invoker) p.Invoker {
		return observer{next, func(event string) { x.callbacks = append(x.callbacks, name+event) }}
	}
}
func (o observer) Execute(ctx context.Context, e *p.PromptExecution) (*p.Response, error) {
	o.log("+")
	defer o.log("-")
	return o.Invoker.Execute(ctx, e)
}
func (o observer) ExecuteStream(ctx context.Context, e *p.PromptExecution, m p.StreamMode) *p.Stream {
	o.log("+")
	defer o.log("-")
	stream := o.Invoker.ExecuteStream(ctx, e, m)
	if err := stream.ObserveLifecycle(func(ctx context.Context) (context.Context, func(p.StreamStatus)) {
		o.log(" begin")
		return ctx, func(_ p.StreamStatus) { o.log(" end") }
	}); err != nil {
		panic(err)
	}
	return stream
}
func (x *exchange) invoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if x.scenario == "cancel-before" {
		cancel()
	}
	req := p.SimplePrompt("fixture")
	if x.scenario == "unsupported" {
		req.Requirements.Capabilities = []string{p.CapabilityBatchSubmit}
	}
	if x.mode == "" {
		x.result, x.err = x.client.Execute(ctx, req)
		return
	}
	stream := x.client.ExecuteStream(ctx, req, x.mode)
	defer stream.Close()
	check(t, x.calls.Load() == 0, "eager stream")
	for frame, err := range stream.Events() {
		check(t, x.terminal == 0, "event after terminal")
		if frame != nil && frame.Kind == p.StreamTerminal {
			x.terminal++
			x.callbacks = append(x.callbacks, "terminal")
			x.err = err
			continue
		}
		if err != nil {
			x.err = err
			continue
		}
		if len(frame.Content) > 0 {
			x.seen = true
			if x.scenario == "cancel-first" {
				cancel()
			}
		}
	}
	status := stream.Status()
	x.result = status.Result
	check(t, errors.Is(status.Err, x.err) && errors.Is(x.err, status.Err), "terminal status mismatch")
	if status.Err == nil {
		check(t, status.State == p.StreamCompleted, "unfinished")
	} else if errors.Is(x.err, context.Canceled) {
		check(t, status.State == p.StreamCanceled, "wrong cancellation state")
	} else {
		check(t, status.State == p.StreamFailed, "wrong failure state")
	}
}
func (x *exchange) verify(t *testing.T) {
	want := int32(1)
	if x.scenario == "cancel-before" || x.scenario == "unsupported" {
		want = 0
	}
	if x.scenario == "controlled" {
		want = 2
	}
	t.Logf("http=%d terminal=%d data=%t error=%v", x.calls.Load(), x.terminal, x.seen, x.err)
	check(t, x.calls.Load() == want, "physical request count")
	order := []string{"outer+", "inner+", "inner-", "outer-"}
	if x.mode != "" {
		order = append(order, "outer begin", "inner begin", "terminal", "inner end", "outer end")
	}
	check(t, slices.Equal(x.callbacks, order), "middleware order")
	if x.mode != "" {
		check(t, x.terminal == 1, "missing terminal")
	}
	switch x.scenario {
	case "cancel-first", "cancel-before":
		check(t, errors.Is(x.err, context.Canceled), "cancellation lost")
		if x.scenario == "cancel-first" {
			check(t, x.seen, "no fragment")
		}
	case "unsupported", "unknown", "rate", "cut":
		check(t, x.err != nil, "accepted incomplete input")
	default:
		must(t, x.err)
		check(t, x.result != nil && x.result.Usage.PromptTokens == 3 && x.result.Usage.CompletionTokens == 2, "wrong usage")
		text, err := x.result.CompletedText()
		if x.scenario == "length" || x.scenario == "refusal" {
			expected := p.OutcomeIncomplete
			if x.scenario == "refusal" {
				expected = p.OutcomeRefusal
			}
			check(t, x.result.Outcome == expected && text == "" && errors.Is(err, p.ErrResponseOutcome), "unsafe outcome")
		} else {
			must(t, err)
			check(t, text == "ok", "wrong text")
		}
	}
}
