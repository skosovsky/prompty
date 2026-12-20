package localtools_test

import (
	"context"
	"fmt"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/localtools"
)

type model struct{}

func (model) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	return prompty.NewResponse(
		[]prompty.ContentPart{prompty.ToolCallPart{ID: "call-1", Name: "greet", Args: `{"name":"Ada"}`}},
	), nil
}

func ExampleExecuteWithTypedTools() {
	type args struct {
		Name string `json:"name"`
	}
	greet, err := localtools.NewTypedTool(
		"greet",
		func(_ context.Context, input args) (string, error) { return "Hi " + input.Name, nil },
	)
	if err != nil {
		panic(err)
	}
	registry := localtools.NewTypedToolRegistry()
	if err = localtools.RegisterTool(registry, greet); err != nil {
		panic(err)
	}
	exec := prompty.SimplePrompt("fixture")
	exec.Tools = registry.Definitions()
	history, err := localtools.ExecuteWithTypedTools(context.Background(), model{}, exec, registry)
	if err != nil {
		panic(err)
	}
	result := history.Messages[2].Content[0].(prompty.ToolResultPart)
	fmt.Println(result.ToolCallID, result.Content[0].(prompty.TextPart).Text)
	// Output: call-1 Hi Ada
}
