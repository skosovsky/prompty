// Example support_agent demonstrates loading a prompt template from the filesystem,
// rendering it with a typed payload, and printing the resulting PromptExecution.
// No LLM API call is made.
package main

import (
	"context"
	"fmt"
	"log"
	"unicode/utf8"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/fileregistry"
	"github.com/skosovsky/prompty/parser/yaml"
)

// previewRunes is how many runes of each message body to print in the demo output.
const previewRunes = 60

func render(ctx context.Context, name, query string) (*prompty.PromptExecution, error) {
	reg, err := fileregistry.New("prompts", fileregistry.WithParser(yaml.New()))
	if err != nil {
		return nil, fmt.Errorf("open prompts: %w", err)
	}
	planInput, err := prompty.PlanInputFrom(struct {
		UserName  string `prompt:"user_name"`
		UserQuery string `prompt:"user_query"`
	}{UserName: name, UserQuery: query})
	if err != nil {
		return nil, fmt.Errorf("prepare input: %w", err)
	}
	plan, err := reg.Plan(ctx, "support_agent", planInput)
	if err != nil {
		return nil, fmt.Errorf("plan support prompt: %w", err)
	}
	return plan.Execute(ctx)
}

func main() {
	exec, err := render(context.Background(), "Alice", "What is the status of order #12345?")
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Template: %s (version %s)\n", exec.Metadata.ID, exec.Metadata.Version)
	fmt.Printf("Messages: %d\n", len(exec.Messages))
	for i, msg := range exec.Messages {
		text := promptyText(msg)
		fmt.Printf("  [%d] %s: %s\n", i, msg.Role, trunc(text, previewRunes))
	}
	fmt.Printf("Tools: %d\n", len(exec.Tools))
}

func promptyText(msg prompty.ChatMessage) string {
	for _, p := range msg.Content {
		if t, ok := p.(prompty.TextPart); ok {
			return t.Text
		}
	}
	return ""
}

func trunc(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "..."
}
