package compat_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/prompty"
	"github.com/skosovsky/routery"
	"github.com/skosovsky/toolsy"
)

type contextKey struct{}
type routeScope struct{ Tenant, Request string }

func scopeFor(n int) routeScope {
	return routeScope{fmt.Sprintf("tenant-%d", n), fmt.Sprintf("request-%d", n)}
}

type fakeModel struct {
	calls       atomic.Int64
	streamCalls atomic.Int64
}

func (m *fakeModel) Execute(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope, ok := ctx.Value(contextKey{}).(routeScope)
	text, err := exec.Text(true)
	if !ok || err != nil || text != scope.Request || scope.Tenant == "" {
		return nil, errors.New("lost scope")
	}
	m.calls.Add(1)
	return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: scope.Tenant}}), nil
}
func (m *fakeModel) ExecuteStream(ctx context.Context, exec *prompty.PromptExecution, mode prompty.StreamMode) *prompty.Stream {
	return prompty.NewStream(ctx, mode, func(ctx context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
		return func(yield func(*prompty.ResponseChunk, error) bool) {
			m.streamCalls.Add(1)
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			yield(&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: prompty.OutcomeCompleted}, nil)
		}
	})
}

var _ prompty.Invoker = (*fakeModel)(nil)

func TestRouterTimeoutPromptyStreamOwnership(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing_lifetime_cancels_lazy_source", true: "explicit_lifetime_works"}[own], func(t *testing.T) {
			// Arrange: the same lazy public stream through a generic router.
			m := &fakeModel{}
			var child context.Context
			leaf := func(call routery.RouteCall[*prompty.PromptExecution]) (routery.RouteResult[string, string, *prompty.Stream], error) {
				child = call.Context
				s := m.ExecuteStream(call.Context, call.Request, prompty.StreamNative)
				r := routery.Handled("model", "selected", s)
				if own {
					r.Lifetime = routery.NewLifetime(s.Close)
				}
				return r, nil
			}
			wrapped := routery.Timeout[*prompty.PromptExecution, string, string, *prompty.Stream](time.Minute)(leaf)
			// Act.
			result, err := routery.InvokeRouteHandler(context.Background(), &prompty.PromptExecution{}, wrapped)
			if err != nil {
				t.Fatal(err)
			}
			for range result.Payload.Events() {
			}
			// Assert.
			if own {
				if result.Payload.Status().State != prompty.StreamCompleted {
					t.Fatalf("%+v", result.Payload.Status())
				}
				if child.Err() != nil {
					t.Fatal(child.Err())
				}
				_ = result.Lifetime.Close()
				if !errors.Is(child.Err(), context.Canceled) {
					t.Fatal("lifetime did not cancel")
				}
			} else {
				if result.Payload.Status().State != prompty.StreamCanceled {
					t.Fatalf("%+v", result.Payload.Status())
				}
				if m.streamCalls.Load() != 0 {
					t.Fatal("canceled source dispatched")
				}
			}
		})
	}
}

func TestRouterRetryDoesNotReplayLazyStreamFailure(t *testing.T) {
	// Arrange: stream creation succeeds; transport fails during iteration.
	var opens atomic.Int64
	var predicates atomic.Int64
	failure := errors.New("after-dispatch unknown")
	leaf := func(call routery.RouteCall[int]) (routery.RouteResult[string, string, *prompty.Stream], error) {
		opens.Add(1)
		s := prompty.ErrorStream(call.Context, prompty.StreamNative, failure)
		r := routery.Handled("model", "selected", s)
		r.Lifetime = routery.NewLifetime(s.Close)
		return r, nil
	}
	retry := routery.RetryIf[int, string, string, *prompty.Stream](3, 0, func(context.Context, int, error) bool { predicates.Add(1); return true })(leaf)
	// Act.
	result, err := routery.InvokeRouteHandler(context.Background(), 1, retry)
	if err != nil {
		t.Fatal(err)
	}
	defer result.Lifetime.Close()
	for range result.Payload.Events() {
	}
	// Assert: generic RetryIf owns invocation errors, never stream-consumption errors.
	if opens.Load() != 1 || predicates.Load() != 0 || !errors.Is(result.Payload.Status().Err, failure) {
		t.Fatalf("opens=%d predicates=%d status=%+v", opens.Load(), predicates.Load(), result.Payload.Status())
	}
}

func TestFlowRouterPromptyToolsyConcurrentRuns(t *testing.T) {
	// Arrange: user-owned state and glue; libs retain their independent types.
	type args struct {
		X int `json:"x"`
	}
	type result struct {
		Y int `json:"y"`
	}
	type state struct {
		ID   int
		Done bool
	}
	var toolCalls atomic.Int64
	m := &fakeModel{}
	tool, err := toolsy.NewTool("double", "double", func(ctx context.Context, _ *toolsy.RunEnv, a args) (result, error) {
		if ctx.Value(contextKey{}) != scopeFor(a.X) {
			return result{}, errors.New("lost tool scope")
		}
		toolCalls.Add(1)
		return result{a.X * 2}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := toolsy.NewRegistry(tool)
	if err != nil {
		t.Fatal(err)
	}
	leaf := func(call routery.RouteCall[*prompty.PromptExecution]) (routery.RouteResult[string, string, *prompty.Response], error) {
		r, e := m.Execute(call.Context, call.Request)
		return routery.Handled("model", "selected", r), e
	}
	builder := flowy.NewGraph[state, flowy.NoEffect](func(_ state, next state) state { return next })
	builder.AddNode("invoke", func(ctx context.Context, s state) (state, flowy.Directive, error) {
		want := scopeFor(s.ID)
		answer, e := routery.InvokeRouteHandler(ctx, prompty.SimplePrompt(want.Request), leaf)
		if e != nil {
			return s, flowy.Fail("model"), e
		}
		text, err := answer.Payload.CompletedText()
		if err != nil || text != want.Tenant {
			return s, flowy.Fail("model"), errors.New("foreign response")
		}
		e = registry.Execute(ctx, toolsy.ToolCall{ToolName: "double", Input: toolsy.ToolInput{CallID: fmt.Sprintf("call-%d", s.ID), ArgsJSON: []byte(fmt.Sprintf(`{"x":%d}`, s.ID))}}, func(c toolsy.Chunk) error {
			if string(c.Data) != fmt.Sprintf(`{"y":%d}`, s.ID*2) {
				return errors.New("bad result")
			}
			return nil
		})
		if e != nil {
			return s, flowy.Fail("tool"), e
		}
		return state{ID: s.ID, Done: true}, flowy.End(), nil
	})
	builder.SetEntryPoint("invoke")
	builder.AllowNoOutgoingRoute("invoke")
	graph, err := builder.Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	// A mismatched context must never count as a model or tool invocation.
	foreign := context.WithValue(ctx, contextKey{}, scopeFor(2))
	if _, e := m.Execute(foreign, prompty.SimplePrompt(scopeFor(1).Request)); e == nil {
		t.Fatal("accepted foreign model context")
	}
	_ = registry.Execute(foreign, toolsy.ToolCall{ToolName: "double", Input: toolsy.ToolInput{CallID: "crossed", ArgsJSON: []byte(`{"x":1}`)}}, func(toolsy.Chunk) error { return nil })
	if toolCalls.Load() != 0 {
		t.Fatal("accepted foreign tool context")
	}
	// Act.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			key := scopeFor(i + 1)
			scoped := context.WithValue(ctx, contextKey{}, key)
			r, e := graph.NewRunner(nil).Start(scoped, key.Request, state{ID: i + 1})
			if e != nil || !r.State.Done || r.State.ID != i+1 {
				t.Errorf("result=%+v err=%v", r, e)
			}
		})
	}
	wg.Wait()
	// Assert.
	if m.calls.Load() != 12 || toolCalls.Load() != 12 {
		t.Fatalf("models=%d tools=%d", m.calls.Load(), toolCalls.Load())
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = graph.NewRunner(nil).Start(canceled, "canceled", state{})
	if m.calls.Load() != 12 || toolCalls.Load() != 12 {
		t.Fatal("pre-canceled graph dispatched")
	}
}

func TestCloseBeforeConsumptionRetainsPermit(t *testing.T) {
	// Arrange
	release := make(chan struct{})
	started := make(chan struct{})
	var calls atomic.Int64
	leaf := func(call routery.RouteCall[int]) (routery.RouteResult[string, string, *prompty.Stream], error) {
		calls.Add(1)
		stream := prompty.ErrorStream(call.Context, prompty.StreamNative, errors.New("unused"))
		r := routery.Handled("model", "selected", stream)
		r.Lifetime = routery.NewLifetime(func() error { err := stream.Close(); close(started); <-release; return err })
		return r, nil
	}
	bounded := routery.Bulkhead[int, string, string, *prompty.Stream](1)(leaf)
	first, err := routery.InvokeRouteHandler(t.Context(), 1, bounded)
	if err != nil {
		t.Fatal(err)
	}
	// Act
	done := make(chan error, 1)
	go func() { done <- first.Lifetime.Close() }()
	<-started
	_, blocked := routery.InvokeRouteHandler(t.Context(), 2, bounded)
	close(release)
	// Assert
	if err := <-done; err != nil || blocked == nil || calls.Load() != 1 || first.Payload.Status().State != prompty.StreamCanceled {
		t.Fatalf("closed=%v blocked=%v calls=%d", err, blocked, calls.Load())
	}
}

func TestHostAwaitedStreamCleanupRetainsRouterPermit(t *testing.T) {
	// Arrange: this bridge fixture is explicitly ACTIVE-OWNED: the host promises
	// to consume each admitted handle and calls Lifetime.Close outside its iterator.
	// A production lazy wrapper additionally needs an atomic never-consumed branch.
	type ownedStream struct {
		stream *prompty.Stream
		done   chan struct{}
	}
	entered := make(chan struct{})
	canceled := make(chan struct{})
	cleanup := make(chan struct{})
	var calls atomic.Int64
	leaf := func(call routery.RouteCall[int]) (routery.RouteResult[string, string, ownedStream], error) {
		n := calls.Add(1)
		s := prompty.NewStream(call.Context, prompty.StreamNative, func(ctx context.Context) iter.Seq2[*prompty.ResponseChunk, error] {
			return func(yield func(*prompty.ResponseChunk, error) bool) {
				if n == 1 {
					close(entered)
					<-ctx.Done()
					close(canceled)
					<-cleanup
					yield(nil, ctx.Err())
					return
				}
				yield(&prompty.ResponseChunk{Kind: prompty.StreamFinish, Outcome: prompty.OutcomeCompleted}, nil)
			}
		})
		owner := ownedStream{s, make(chan struct{})}
		r := routery.Handled("model", "selected", owner)
		r.Lifetime = routery.NewLifetime(func() error { err := s.Close(); <-owner.done; return err })
		return r, nil
	}
	consume := func(owner ownedStream) {
		for range owner.stream.Events() {
		}
		close(owner.done)
	}
	bounded := routery.Bulkhead[int, string, string, ownedStream](1)(leaf)
	first, err := routery.InvokeRouteHandler(context.Background(), 1, bounded)
	if err != nil {
		t.Fatal(err)
	}
	go consume(first.Payload)
	<-entered
	// Act: cancellation request happens while source cleanup is deliberately gated.
	closed := make(chan struct{})
	go func() { _ = first.Lifetime.Close(); close(closed) }()
	<-canceled
	_, blockedErr := routery.InvokeRouteHandler(context.Background(), 2, bounded)
	// Assert: canonical lifetime and permit survive cancellation until iterator return.
	if !errors.Is(blockedErr, routery.ErrBulkheadFull) {
		t.Errorf("expected occupied permit, got %v", blockedErr)
	}
	if calls.Load() != 1 {
		t.Errorf("premature dispatches: %d", calls.Load())
	}
	select {
	case <-closed:
		t.Error("lifetime finished before cleanup")
	default:
	}
	close(cleanup)
	<-closed
	second, err := routery.InvokeRouteHandler(context.Background(), 2, bounded)
	if err != nil {
		t.Fatal(err)
	}
	consume(second.Payload)
	if err = second.Lifetime.Close(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || second.Payload.stream.Status().State != prompty.StreamCompleted {
		t.Fatal("permit not reusable after cleanup")
	}
}
