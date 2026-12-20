package main

import (
	"context"
	"errors"
	"io"
	"iter"
	"testing"

	p "github.com/skosovsky/prompty"
)

type supportModel struct {
	mode   string
	turns  int
	cancel context.CancelFunc
}

func (m *supportModel) ExecuteStream(ctx context.Context, req *p.PromptExecution, mode p.StreamMode) *p.Stream {
	m.turns++
	return p.NewStream(ctx, mode, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(yield func(*p.ResponseChunk, error) bool) {
			if m.turns != 1 || len(req.Tools) != 1 || req.Tools[0].Name != "status" {
				yield(nil, errors.New("unexpected tool scope"))
				return
			}
			call := p.ToolCallPart{ID: "lookup-17", Name: "status", Args: `{"order_id":"order-17"}`}
			if m.mode == "other" {
				call.Args = `{"order_id":"order-18"}`
			}
			delta := &p.ResponseChunk{Kind: p.StreamDelta, Content: []p.ContentPart{call}}
			delta.Identity.PartIDs = []string{"lookup"}
			if !yield(delta, nil) {
				return
			}
			if m.mode == "early-eof" {
				yield(nil, io.ErrUnexpectedEOF)
				return
			}
			if m.mode == "cancel" {
				m.cancel()
				return
			}
			yield(&p.ResponseChunk{Kind: p.StreamFinish, Outcome: p.OutcomeToolCalls}, nil)
		}
	})
}

func (m *supportModel) Execute(_ context.Context, req *p.PromptExecution) (*p.Response, error) {
	m.turns++
	if m.turns != 2 || len(req.Tools) != 0 || req.ResponseFormat == nil || len(req.Messages) != 3 {
		return nil, errors.New("unsafe continuation")
	}
	result := req.Messages[2]
	if result.Role != p.RoleTool || len(result.Content) != 1 {
		return nil, errors.New("unexpected result count")
	}
	part := result.Content[0].(p.ToolResultPart)
	if part.ToolCallID != "lookup-17" || part.Name != "status" || part.IsError || len(part.Content) != 1 || part.Content[0].(p.TextPart).Text != `"shipped"` {
		return nil, errors.New("unbound result")
	}
	body := `{"order_id":"order-17","status":"shipped"}`
	if m.mode == "mismatch" {
		body = `{"order_id":"order-18","status":"shipped"}`
	}
	response := p.NewResponse([]p.ContentPart{p.TextPart{Text: body}})
	switch m.mode {
	case "refusal":
		response.Outcome = p.OutcomeRefusal
	case "eof":
		return response, io.ErrUnexpectedEOF
	}
	return response, nil
}

func TestDispatchSupport(t *testing.T) {
	for _, tc := range []struct {
		mode                string
		limit, turns, reads int
	}{
		{"success", 2, 2, 1}, {"limit", 1, 1, 1}, {"cancel", 2, 1, 0}, {"early-eof", 2, 1, 0},
		{"other", 2, 1, 0}, {"refusal", 2, 2, 1}, {"eof", 2, 2, 1}, {"mismatch", 2, 2, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			// Arrange.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			model := &supportModel{mode: tc.mode, cancel: cancel}
			reads, observed := 0, 0
			read := func(ctx context.Context, id string) (string, error) {
				reads++
				if id != "order-17" {
					return "", errors.New("wrong order")
				}
				return "shipped", ctx.Err()
			}
			// Act. Mutating an observer's proposed action cannot authorize it or change its arguments.
			got, err := support(ctx, model, tc.limit, read, func(call p.ToolCallPart) {
				observed++
				if reads != 0 {
					t.Fatal("acted on a provisional event")
				}
				call.ID = "forged"
				call.Args = `{"order_id":"order-17"}`
			})
			// Assert.
			if reads != tc.reads || model.turns != tc.turns || observed != 1 {
				t.Fatalf("reads=%d turns=%d observed=%d err=%v", reads, model.turns, observed, err)
			}
			if tc.mode == "success" {
				if err != nil || got == nil || *got != (orderStatus{"order-17", "shipped"}) {
					t.Fatalf("bad result %v %v", got, err)
				}
			} else if got != nil || err == nil {
				t.Fatal("released an unverified result")
			}
			if tc.mode == "limit" && !errors.Is(err, errTurnLimit) {
				t.Fatal(err)
			}
			if tc.mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if tc.mode == "refusal" && !errors.Is(err, p.ErrResponseOutcome) {
				t.Fatal(err)
			}
			if tc.mode == "eof" && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(err)
			}
		})
	}
}
