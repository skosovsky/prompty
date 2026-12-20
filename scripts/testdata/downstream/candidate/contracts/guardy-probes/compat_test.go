package compat_test

import (
	"bytes"
	"context"
	"errors"
	g "github.com/skosovsky/guardy"
	js "github.com/skosovsky/guardy/ext/jsonschema"
	ds "github.com/skosovsky/guardy/integration/downstream"
	p "github.com/skosovsky/prompty"
	t "github.com/skosovsky/toolsy"
	"iter"
	"strings"
	"testing"
	"time"
)

type Args struct {
	Value string `json:"value"`
}

func TestCanonicalGuardToToolsy(tst *testing.T) {
	// Arrange.
	guard, _ := g.CompileArgs[Args](g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) {
		return strings.ReplaceAll(s, "secret", "safe"), &g.Report{Action: g.ActionRedact}, nil
	}))))
	calls := 0
	tool, err := t.NewTypedTool(t.TypedToolSpec[t.NoSubject, t.NoScope, Args, string, struct{}]{Name: "check", Description: "check", ArgsBinder: func(ctx context.Context, r t.ArgsBindRequest) (t.ValidatedArgs[Args], error) {
		a, e := guard.Validate(ctx, nil, string(r.Input.ArgsJSON))
		if e != nil {
			return t.ValidatedArgs[Args]{}, ds.MapArgsError(e)
		}
		return t.ValidatedArgs[Args]{Value: a.Value, Raw: []byte(a.SanitizedRaw)}, nil
	}, Handler: func(_ context.Context, _ t.TypedCallContext[t.NoSubject, t.NoScope], _ *t.RunEnv, a t.ValidatedArgs[Args]) (t.ToolResult[string, struct{}], error) {
		calls++
		if a.Value.Value != "safe" || strings.Contains(string(a.Raw), "secret") {
			tst.Fatal("unsanitized arguments")
		}
		return t.NewToolResult[string, struct{}](a.Value.Value), nil
	}})
	if err != nil {
		tst.Fatal(err)
	}
	// Act.
	err = tool.Execute(context.Background(), nil, t.ToolInput{CallID: "c", ArgsJSON: []byte(`{"value":"secret"}`)}, func(t.Chunk) error { return nil })
	// Assert.
	if err != nil || calls != 1 {
		tst.Fatalf("err=%v calls=%d", err, calls)
	}
}
func TestDownstreamBinderPreservesDeadline(tst *testing.T) {
	// Arrange
	cause := context.DeadlineExceeded
	raw := g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) { return s, nil, cause })))
	binder, err := ds.NewArgsBinder[Args](raw, raw, nil)
	if err != nil {
		tst.Fatal(err)
	}
	calls := 0
	tool, err := t.NewTypedTool(t.TypedToolSpec[t.NoSubject, t.NoScope, Args, string, struct{}]{Name: "check", Description: "check", ArgsBinder: binder, Handler: func(context.Context, t.TypedCallContext[t.NoSubject, t.NoScope], *t.RunEnv, t.ValidatedArgs[Args]) (t.ToolResult[string, struct{}], error) {
		calls++
		return t.NewToolResult[string, struct{}]("bad"), nil
	}})
	if err != nil {
		tst.Fatal(err)
	}
	// Act
	err = tool.Execute(tst.Context(), nil, t.ToolInput{CallID: "c", ArgsJSON: []byte("{\"value\":\"x\"}")}, func(t.Chunk) error { return nil })
	// Assert
	te, ok := t.AsToolError(err)
	if calls != 0 || !ok || te.Code != t.CodeTimeout || !errors.Is(err, cause) {
		tst.Fatalf("calls=%d cause=%v", calls, err)
	}
}
func TestPromptyWholeResponseRelease(tst *testing.T) {
	for _, outcome := range []p.Outcome{p.OutcomeCompleted, p.OutcomeIncomplete} {
		tst.Run(string(outcome), func(tst *testing.T) {
			// Arrange.
			var sink bytes.Buffer
			guard, err := g.CompileStream(&sink, g.StreamConfig{Identity: "response", Profile: g.ReleaseWholeResponse, Pipeline: g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) {
				return strings.ReplaceAll(s, "secret", "safe"), &g.Report{Action: g.ActionRedact}, nil
			}))), Delivery: g.NewUserTextPolicy("user"), MaxInputBytes: 4096, MaxPendingBytes: 4096, MaxUnitBytes: 4096, MaxOutputBytes: 4096, ValidationTimeout: time.Second})
			if err != nil {
				tst.Fatal(err)
			}
			stream := p.NewStream(context.Background(), p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
				return func(yield func(*p.ResponseChunk, error) bool) {
					for _, c := range []*p.ResponseChunk{{Kind: p.StreamStart}, {Kind: p.StreamDelta, Identity: p.StreamIdentity{PartIDs: []string{"text-1"}}, Content: []p.ContentPart{p.TextPart{Text: "secret"}}}, {Kind: p.StreamFinish, Outcome: outcome}} {
						if !yield(c, nil) {
							return
						}
					}
				}
			})
			// Act: host does not interpret StreamFinish as delivery success.
			for frame, e := range stream.Events() {
				if e != nil {
					tst.Fatal(e)
				}
				if frame.Kind == p.StreamDelta {
					for _, part := range frame.Content {
						if txt, ok := part.(p.TextPart); ok {
							if _, e = guard.Write([]byte(txt.Text)); e != nil {
								tst.Fatal(e)
							}
						}
					}
				}
				if sink.Len() != 0 {
					tst.Fatal("provisional leaked")
				}
				if frame.Kind == p.StreamTerminal && frame.Result.Outcome == p.OutcomeCompleted {
					_, err = guard.Complete(context.Background())
				}
			}
			if outcome != p.OutcomeCompleted {
				_ = guard.Close()
			}
			// Assert.
			if err != nil {
				tst.Fatal(err)
			}
			want := ""
			if outcome == p.OutcomeCompleted {
				want = "safe"
			}
			if sink.String() != want {
				tst.Fatalf("sink=%q", sink.String())
			}
		})
	}
}
func TestMappedFaultRetainsCauseAndBlocks(tst *testing.T) {
	// Arrange.
	cause := context.DeadlineExceeded
	guard, _ := g.CompileArgs[Args](g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) { return s, nil, cause }))))
	calls := 0
	tool, err := t.NewTypedTool(t.TypedToolSpec[t.NoSubject, t.NoScope, Args, string, struct{}]{Name: "check", Description: "check", ArgsBinder: func(ctx context.Context, r t.ArgsBindRequest) (t.ValidatedArgs[Args], error) {
		_, e := guard.Validate(ctx, nil, string(r.Input.ArgsJSON))
		return t.ValidatedArgs[Args]{}, ds.MapArgsError(e)
	}, Handler: func(context.Context, t.TypedCallContext[t.NoSubject, t.NoScope], *t.RunEnv, t.ValidatedArgs[Args]) (t.ToolResult[string, struct{}], error) {
		calls++
		return t.NewToolResult[string, struct{}]("bad"), nil
	}})
	if err != nil {
		tst.Fatal(err)
	}
	// Act.
	err = tool.Execute(context.Background(), nil, t.ToolInput{CallID: "c", ArgsJSON: []byte(`{"value":"x"}`)}, func(t.Chunk) error { return nil })
	// Assert.
	te, ok := t.AsToolError(err)
	if calls != 0 || !ok || te.Code != t.CodeTimeout || !errors.Is(err, cause) {
		tst.Fatalf("err=%v calls=%d", err, calls)
	}
}
func TestFinalSchemaAfterMutation(tst *testing.T) {
	// Arrange.
	checker, err := js.NewJSONSchemaValidator(`{"type":"object","properties":{"value":{"type":"string","enum":["secret"]}},"required":["value"],"additionalProperties":false}`)
	if err != nil {
		tst.Fatal(err)
	}
	binder, err := ds.NewArgsBinder[Args](g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) {
		return strings.ReplaceAll(s, "secret", "safe"), &g.Report{Action: g.ActionRedact}, nil
	}))), g.MustNewPipeline(g.WithSequential(checker)), nil)
	if err != nil {
		tst.Fatal(err)
	}
	calls := 0
	tool, err := t.NewTypedTool(t.TypedToolSpec[t.NoSubject, t.NoScope, Args, string, struct{}]{Name: "check", Description: "check", ArgsBinder: binder, Handler: func(context.Context, t.TypedCallContext[t.NoSubject, t.NoScope], *t.RunEnv, t.ValidatedArgs[Args]) (t.ToolResult[string, struct{}], error) {
		calls++
		return t.NewToolResult[string, struct{}]("bad"), nil
	}})
	if err != nil {
		tst.Fatal(err)
	}
	// Act.
	err = tool.Execute(context.Background(), nil, t.ToolInput{CallID: "c", ArgsJSON: []byte(`{"value":"secret"}`)}, func(t.Chunk) error { return nil })
	// Assert.
	if err == nil || calls != 0 {
		tst.Fatalf("err=%v calls=%d", err, calls)
	}
}
