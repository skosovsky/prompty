package main

import (
	"strings"
	"testing"
)

func TestSupportPrompt(t *testing.T) {
	t.Parallel()

	// Arrange
	const query = "Check order #12345"

	// Act
	exec, err := render(t.Context(), "Alice", query)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(exec.Messages) != 2 ||
		!strings.Contains(promptyText(exec.Messages[0]), "SupportBot, a customer support assistant for Alice") ||
		promptyText(exec.Messages[1]) != query {
		t.Fatalf("unexpected rendered messages: %+v", exec.Messages)
	}
	if len(exec.Tools) != 2 || exec.Tools[0].Name != "get_order_status" || exec.Tools[1].Name != "cancel_order" {
		t.Fatalf("unexpected tools: %+v", exec.Tools)
	}
}
