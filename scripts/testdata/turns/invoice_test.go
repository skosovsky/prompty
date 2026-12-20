package main

import (
	"context"
	"errors"
	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"
	"io"
	"testing"
)

// The app, not the catalog or provider, owns the final type.
type Invoice struct {
	SKU   string `json:"sku"`
	Cents int    `json:"cents"`
}
type product struct {
	SKU string `json:"sku"`
}
type billing struct {
	mode         string
	cancel       context.CancelFunc
	turns, reads int
	price        int
	tool         toolsy.Tool
	view         *toolsy.RegistryView
}

func (b *billing) Execute(ctx context.Context, r *p.PromptExecution) (*p.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.turns++
	if b.turns == 1 {
		if len(r.Tools) != 1 || r.Tools[0].Name != "catalog" {
			return nil, errors.New("scope")
		}
		if b.mode == "cancel" {
			b.cancel()
		}
		return p.NewResponse([]p.ContentPart{p.ToolCallPart{ID: "item-4", Name: "catalog", Args: `{"sku":"A"}`}}), nil
	}
	if b.turns != 2 || len(r.Tools) != 0 || len(r.Messages) != 3 || r.ResponseFormat == nil {
		return nil, errors.New("unsafe second turn")
	}
	m := r.Messages[2]
	if m.Role != p.RoleTool || len(m.Content) != 1 {
		return nil, errors.New("missing tool result")
	}
	result := m.Content[0].(p.ToolResultPart)
	if result.ToolCallID != "item-4" || result.Name != "catalog" || result.IsError || len(result.Content) != 1 || result.Content[0].(p.TextPart).Text != "150" {
		return nil, errors.New("wrong catalog response")
	}
	text := `{"sku":"A","cents":150}`
	if b.mode == "wrong" {
		text = `{"sku":"A","cents":151}`
	}
	response := p.NewResponse([]p.ContentPart{p.TextPart{Text: text}})
	switch b.mode {
	case "refusal":
		response.Outcome = p.OutcomeRefusal
	case "cut":
		return response, io.ErrUnexpectedEOF
	}
	return response, nil
}

func TestInvoice(t *testing.T) {
	for name, run := range map[string]func(context.Context, *billing, int) (*Invoice, error){"before": manualInvoice, "after": adaptedInvoice} {
		for _, tc := range []struct {
			mode                string
			limit, turns, reads int
			want                error
		}{
			{"final", 2, 2, 1, nil}, {"limit", 1, 1, 1, errLimit}, {"cancel", 2, 1, 0, context.Canceled},
			{"refusal", 2, 2, 1, p.ErrResponseOutcome}, {"cut", 2, 2, 1, io.ErrUnexpectedEOF}, {"wrong", 2, 2, 1, errAmount},
		} {
			t.Run(name+"/"+tc.mode, func(t *testing.T) {
				// Arrange.
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				b := &billing{mode: tc.mode, cancel: cancel}
				var err error
				b.tool, err = toolsy.NewTool("catalog", "Read unit price", func(ctx context.Context, _ *toolsy.RunEnv, in product) (int, error) {
					if in.SKU != "A" {
						return 0, errAmount
					}
					b.reads++
					b.price = 150
					return b.price, ctx.Err()
				})
				require.NoError(t, err)
				reg, err := toolsy.NewRegistryBuilder().Add(b.tool).Build()
				require.NoError(t, err)
				b.view, err = reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"catalog"}})
				require.NoError(t, err)
				// Act.
				got, err := run(ctx, b, tc.limit)
				// Assert.
				require.ErrorIs(t, err, tc.want)
				if tc.want == nil {
					require.Equal(t, &Invoice{"A", 150}, got)
				} else {
					require.Nil(t, got)
				}
				require.Equal(t, tc.turns, b.turns)
				require.Equal(t, tc.reads, b.reads)
				t.Logf("Invoice %s Run limit=%d calls=%d reads=%d stop=%s", name, tc.limit, b.turns, b.reads, tc.mode)
			})
		}
	}
}

var errLimit = errors.New("turn limit")
var errAmount = errors.New("unverified invoice")
var destination = p.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"}

func (b *billing) finish(ctx context.Context, next *p.PromptExecution, limit int) (*Invoice, error) {
	if limit < 2 {
		return nil, errLimit
	}
	next.Tools = nil
	got, err := p.ExecuteWithStructuredOutput[Invoice](ctx, b, next)
	if err != nil {
		return nil, err
	}
	if got == nil || got.SKU != "A" || got.Cents != b.price || b.reads != 1 {
		return nil, errAmount
	}
	return got, nil
}
