// Funcmap and tool-calling example: template with render_tools_as_json and OpenAI tool calling.
// Run from this directory: go run .
// Set OPENAI_API_KEY and OPENAI_TOOLS_MODEL to a model verified for function calling.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	openaisdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	openaiadapter "github.com/skosovsky/prompty/adapter/openai"
	"github.com/skosovsky/prompty/fileregistry"
	"github.com/skosovsky/prompty/parser/yaml"
)

func run(ctx context.Context, client prompty.SyncInvoker) (string, error) {
	reg, err := fileregistry.New(".", fileregistry.WithParser(yaml.New()))
	if err != nil {
		return "", fmt.Errorf("fileregistry.New: %w", err)
	}
	planInput, err := prompty.PlanInputFrom(struct {
		Query string `prompt:"query"`
	}{Query: "What is the weather in Paris? (hint: use a tool)"})
	if err != nil {
		return "", fmt.Errorf("input: %w", err)
	}
	plan, err := reg.Plan(ctx, "tools_prompt", planInput)
	if err != nil {
		return "", fmt.Errorf("plan: %w", err)
	}
	exec, err := plan.Execute(ctx)
	if err != nil {
		return "", fmt.Errorf("execute: %w", err)
	}

	response, err := client.Execute(ctx, exec)
	if err != nil {
		return "", err
	}
	// Tool requests are separate outcomes. Never deliver their partial text.
	return response.CompletedText()
}

func toolClient(sdk *openaisdk.Client, endpoint, model string) prompty.SyncInvoker {
	profile := prompty.CapabilityProfile{
		Identity:     prompty.ProfileIdentity{Provider: "openai", Endpoint: endpoint, Model: model},
		Provenance:   "host-selected function calling model",
		Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported},
	}
	return adapter.NewClient(
		openaiadapter.New(
			openaiadapter.WithClient(sdk),
			openaiadapter.WithModel(model),
			openaiadapter.WithProfiles(endpoint, profile),
		),
	)
}

func main() {
	key, model := os.Getenv("OPENAI_API_KEY"), os.Getenv("OPENAI_TOOLS_MODEL")
	if key == "" || model == "" {
		log.Fatal("set OPENAI_API_KEY and OPENAI_TOOLS_MODEL for a verified function calling model")
	}
	const endpoint = "https://api.openai.com/v1"
	sdk := openaisdk.NewClient(option.WithAPIKey(key), option.WithBaseURL(endpoint))
	text, err := run(context.Background(), toolClient(&sdk, endpoint, model))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(text)
}
