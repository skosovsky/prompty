package compat_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	g "github.com/skosovsky/guardy"
	p "github.com/skosovsky/prompty"
	r "github.com/skosovsky/routery"
)

type textModel struct{ status p.Outcome }

func (m textModel) Execute(context.Context, *p.PromptExecution) (*p.Response, error) {
	return &p.Response{Outcome: m.status, Content: []p.ContentPart{p.TextPart{Text: "part"}}}, nil
}
func (m textModel) ExecuteStream(ctx context.Context, _ *p.PromptExecution, mode p.StreamMode) *p.Stream {
	return p.ErrorStream(ctx, mode, errors.New("unused"))
}

func TestRoutedTextReleaseRequiresOutcome(t *testing.T) {
	for _, status := range []p.Outcome{p.OutcomeCompleted, p.OutcomeIncomplete, p.OutcomeRefusal} {
		for _, strict := range []bool{false, true} {
			t.Run(string(status)+map[bool]string{true: "_checked", false: "_text_only"}[strict], func(t *testing.T) {
				// Arrange. Only the host has access to the provider outcome.
				model := textModel{status}
				var sink bytes.Buffer
				guard, err := g.CompileStream(&sink, g.StreamConfig{
					Identity: "text", Profile: g.ReleaseWholeResponse,
					Pipeline: g.MustNewPipeline(g.WithSequential(g.ValidatorFunc[string](func(_ context.Context, s string) (string, *g.Report, error) {
						return s, &g.Report{Action: g.ActionPass}, nil
					}))),
					Delivery: g.NewUserTextPolicy("user"), MaxInputBytes: 4096, MaxPendingBytes: 4096, MaxUnitBytes: 4096, MaxOutputBytes: 4096, ValidationTimeout: time.Second,
				})
				if err != nil {
					t.Fatal(err)
				}
				defer guard.Close()
				handler := func(call r.RouteCall[string]) (r.BasicRouteResult[string], error) {
					if !strict {
						text, err := p.GenerateText(call.Context, model, call.Request)
						return r.BasicHandled(text), err
					}
					resp, err := model.Execute(call.Context, p.SimplePrompt(call.Request))
					if err != nil {
						return r.BasicRouteResult[string]{}, err
					}
					if resp.Outcome != p.OutcomeCompleted {
						return r.BasicRouteResult[string]{}, &p.OutcomeError{Outcome: resp.Outcome}
					}
					text, err := resp.StrictText()
					return r.BasicHandled(text), err
				}
				// Act.
				result, err := r.InvokeRouteHandler(t.Context(), "q", handler)
				if err == nil {
					if _, err = guard.Write([]byte(result.Payload)); err != nil {
						t.Fatal(err)
					}
					_, err = guard.Complete(t.Context())
				}
				// Assert. Neither route may release unusable text.
				t.Logf("delivered=%q err=%v", sink.String(), err)
				if status != p.OutcomeCompleted {
					if !errors.Is(err, p.ErrResponseOutcome) || sink.Len() != 0 {
						t.Fatal("unusable response accepted")
					}
				} else if err != nil || sink.String() != "part" {
					t.Fatal("unexpected delivery")
				}
			})
		}
	}
}
