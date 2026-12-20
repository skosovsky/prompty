// Basic chat example: load a prompt from a local YAML file (fileregistry) and call OpenAI.
// Run from this directory: go run .  (requires OPENAI_MODEL and OPENAI_API_KEY in the environment).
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

func main() {
	reg, err := fileregistry.New(".", fileregistry.WithParser(yaml.New()))
	if err != nil {
		log.Fatalf("fileregistry.New: %v", err)
	}
	type supportInput struct {
		UserName string `prompt:"user_name"`
		Query    string `prompt:"query"`
	}

	ctx := context.Background()
	planInput, err := prompty.PlanInputFrom(&supportInput{
		UserName: "Alice",
		Query:    "What is 2+2?",
	})
	if err != nil {
		log.Fatalf("PlanInputFrom: %v", err)
	}
	plan, err := reg.Plan(ctx, "support_agent", planInput)
	if err != nil {
		log.Fatalf("Plan: %v", err)
	}
	exec, err := plan.Execute(ctx)
	if err != nil {
		log.Fatalf("Execute: %v", err)
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY is not set")
	}
	const endpoint = "https://api.openai.com/v1"
	openaiClient := openaisdk.NewClient(option.WithAPIKey(apiKey), option.WithBaseURL(endpoint))
	adp := openaiadapter.New(
		openaiadapter.WithModel(os.Getenv("OPENAI_MODEL")),
		openaiadapter.WithClient(&openaiClient),
		openaiadapter.WithProfiles(endpoint),
	)
	client := adapter.NewClient(adp)
	text, err := prompty.ExecuteAsText(ctx, client, exec)
	if err != nil {
		log.Fatalf("ExecuteAsText: %v", err)
	}
	fmt.Println(text)
}
