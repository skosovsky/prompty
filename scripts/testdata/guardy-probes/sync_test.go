package compat_test

import (
	"context"
	"testing"

	"github.com/skosovsky/prompty/localtools"

	p "github.com/skosovsky/prompty"
)

// Compilation checks the public function types as well as structural conformance.
var (
	_ p.SyncInvoker                                                                                                       = textModel{}
	_ func(context.Context, p.SyncInvoker, string, ...p.Option) (string, error)                                           = p.GenerateText
	_ func(context.Context, p.SyncInvoker, *p.PromptExecution) (string, error)                                            = p.ExecuteAsText
	_ func(*p.RenderPlan, context.Context, p.SyncInvoker) (string, error)                                                 = (*p.RenderPlan).ExecuteAsText
	_ func(context.Context, p.SyncInvoker, string) (int, error)                                                           = p.GenerateStructured[int]
	_ func(context.Context, p.SyncInvoker, *p.PromptExecution) (*int, error)                                              = p.ExecuteWithStructuredOutput[int]
	_ func(p.SyncInvoker, *p.PromptExecution) func(context.Context) (*int, error)                                         = p.NewStructuredExecutor[int]
	_ func(context.Context, p.SyncInvoker, *p.PromptExecution, *localtools.TypedToolRegistry) (*p.PromptExecution, error) = localtools.ExecuteWithTypedTools
)

func TestSyncOnly(t *testing.T) {
	// Arrange.
	model := textModel{p.OutcomeCompleted}
	// Act.
	text, err := p.ExecuteAsText(t.Context(), model, p.SimplePrompt("q"))
	// Assert.
	if err != nil || text != "part" {
		t.Fatalf("text length %d, err %v", len(text), err)
	}
}
