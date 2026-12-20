package compat_test

import (
	"context"
	"errors"
	"github.com/skosovsky/evaly"
	"github.com/skosovsky/flowy"
	otelf "github.com/skosovsky/flowy/ext/otel"
	"github.com/skosovsky/metry"
	"github.com/skosovsky/metry/genai"
	"github.com/skosovsky/prompty"
	otelp "github.com/skosovsky/prompty/ext/otelprompty"
	"github.com/skosovsky/routery"
	otelr "github.com/skosovsky/routery/ext/otel"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"slices"
	"strings"
	"testing"
)

type fake struct{ usage prompty.Usage }

func (f fake) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	return &prompty.Response{Outcome: prompty.OutcomeCompleted, Usage: f.usage, Content: []prompty.ContentPart{prompty.TextPart{Text: "RAW_SECRET"}}}, nil
}
func (f fake) ExecuteStream(ctx context.Context, _ *prompty.PromptExecution, m prompty.StreamMode) *prompty.Stream {
	return prompty.ErrorStream(ctx, m, errors.New("unused"))
}
func mapped(u prompty.Usage) genai.Usage {
	v := genai.Usage{}
	if slices.Contains(u.Known, prompty.UsagePrompt) {
		v.InputTokens = genai.Observe(u.PromptTokens, genai.UnitTokens, genai.SourceProvider)
	}
	if slices.Contains(u.Known, prompty.UsageCompletion) {
		v.OutputTokens = genai.Observe(u.CompletionTokens, genai.UnitTokens, genai.SourceProvider)
	}
	return v
}
func TestPresenceMappingAndOutcomePolicy(t *testing.T) {
	// Arrange.
	u := prompty.Usage{PromptTokens: 0, CompletionTokens: 12, Known: []prompty.UsageCounter{prompty.UsagePrompt}}
	// Act.
	v := mapped(u)
	// Assert.
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	if !v.InputTokens.Present || v.InputTokens.Value != 0 || v.OutputTokens.Present {
		t.Fatal(v)
	}
	err := genai.NoopRecorder().RecordOperation(context.Background(), genai.Operation{Name: "chat"}, genai.OperationResult{Status: genai.Outcome(prompty.OutcomeCompleted), Usage: v})
	if !errors.Is(err, genai.ErrInvalidObservation) {
		t.Fatalf("raw outcome cast unexpectedly accepted: %v", err)
	}
	if err = genai.NoopRecorder().RecordOperation(context.Background(), genai.Operation{Name: "chat"}, genai.OperationResult{Status: genai.OperationStatusOK, Usage: v}); err != nil {
		t.Fatal(err)
	}
}
func TestSharedSDKTraceComposition(t *testing.T) {
	// Arrange.
	ex := tracetest.NewInMemoryExporter()
	tp := sdk.NewTracerProvider(sdk.WithSyncer(ex))
	defer tp.Shutdown(context.Background())
	provider, err := metry.FromSDK(metry.SDKDependencies{TracerProvider: tp, MeterProvider: noop.NewMeterProvider(), Propagator: propagation.TraceContext{}})
	if err != nil {
		t.Fatal(err)
	}
	tracer := provider.SDK().TracerProvider.Tracer("compat")
	inv := otelp.WithTracing(otelp.WithTracerProvider(provider.SDK().TracerProvider))(fake{usage: prompty.Usage{Known: []prompty.UsageCounter{prompty.UsagePrompt}}})
	route := otelr.Tracing[int, routery.BasicKind, routery.BasicReason, int](tracer, "route", nil)(func(call routery.RouteCall[int]) (routery.BasicRouteResult[int], error) {
		_, e := inv.Execute(call.Context, &prompty.PromptExecution{})
		return routery.BasicHandled(1), e
	})
	node := otelf.TracingMiddleware[int, struct{}](tracer)(func(ctx context.Context, x int) (int, flowy.Directive, error) {
		_, e := routery.InvokeRouteHandler(ctx, x, route)
		return x, flowy.End(), e
	})
	// Act.
	_, _, err = node(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// Assert.
	spans := ex.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("spans=%d", len(spans))
	}
	if spans[0].Parent.SpanID() != spans[1].SpanContext.SpanID() || spans[1].Parent.SpanID() != spans[2].SpanContext.SpanID() {
		t.Fatal("broken trace ancestry")
	}
	found := false
	for _, a := range spans[0].Attributes {
		if string(a.Key) == "gen_ai.usage.input_tokens" {
			found = true
		}
		if string(a.Key) == "gen_ai.usage.output_tokens" {
			t.Fatal("unknown promoted")
		}
		if strings.Contains(a.Value.Emit(), "RAW_SECRET") {
			t.Fatal("payload leaked")
		}
	}
	if !found {
		t.Fatal("known zero absent")
	}
	if err = provider.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, s := tracer.Start(context.Background(), "still-host-owned")
	s.End()
	if len(ex.GetSpans()) != 4 {
		t.Fatal("borrowed SDK stopped")
	}
}
func TestEvalBudgetUnknownRetention(t *testing.T) {
	// Arrange.
	b, e := evaly.NewMemoryBudget(20)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	a, _ := b.Reserve(ctx, "unknown", 10)
	z, _ := b.Reserve(ctx, "zero", 10)
	if e = b.Claim(ctx, a); e != nil {
		t.Fatal(e)
	}
	if e = b.Claim(ctx, z); e != nil {
		t.Fatal(e)
	}
	// Act.
	if e = b.Reconcile(ctx, a, evaly.Usage{}); e != nil {
		t.Fatal(e)
	}
	if e = b.Reconcile(ctx, z, evaly.Usage{Known: true}); e != nil {
		t.Fatal(e)
	}
	// Assert.
	if b.Used() != 10 {
		t.Fatalf("unknown liability lost: %v", b.Used())
	}
}
func TestJudgePortSeparatesTrustedInstructions(t *testing.T) {
	// Arrange: an explicit host bridge; no model inference or scoring policy in prompty.
	called := false
	judge := evaly.ScriptedJudge[string, string, string]{Evaluate: func(ctx context.Context, r evaly.JudgeRequest[string, string, string]) (evaly.Grade, error) {
		called = true
		if r.Instructions != "trusted-rubric" || r.Data.Output != "untrusted-output" {
			t.Fatal("trust boundary lost")
		}
		_, err := (fake{}).Execute(ctx, &prompty.PromptExecution{})
		return evaly.Grade{Status: evaly.Scored, Usage: evaly.Usage{Known: true}, Assertions: []evaly.Assertion{{Name: "fake", Pass: true}}}, err
	}}
	grader := evaly.LLMGrader[string, string, string]{Identity: evaly.GraderRevision{ID: "fake-judge", Implementation: "1", Rubric: "1"}, Instructions: "trusted-rubric", Port: judge}
	// Act.
	if err := grader.Validate(); err != nil {
		t.Fatal(err)
	}
	result, err := grader.Grade(context.Background(), evaly.View[string, string, string]{Output: "untrusted-output"})
	// Assert.
	if err != nil || !called || result.Status != evaly.Scored {
		t.Fatalf("%+v %v", result, err)
	}
}
