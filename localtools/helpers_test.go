package localtools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type exampleLookupArgs struct {
	Name string `json:"name"`
}
type scriptedInvoker struct {
	generate func(context.Context, *prompty.PromptExecution) (*prompty.Response, error)
}

func (s *scriptedInvoker) Execute(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
	return s.generate(ctx, exec)
}
func mustTextFromParts(t *testing.T, parts []prompty.ContentPart) string {
	t.Helper()
	s, err := prompty.StrictTextFromParts(parts)
	require.NoError(t, err)
	return s
}
func runRegistered(ctx context.Context, r *TypedToolRegistry, name, raw string) (json.RawMessage, error) {
	run, err := r.prepare(name, raw)
	if err != nil {
		return nil, err
	}
	return run(ctx)
}
