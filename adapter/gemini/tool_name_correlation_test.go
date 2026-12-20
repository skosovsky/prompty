package gemini

import (
	"context"
	"testing"

	"github.com/skosovsky/prompty/localtools"

	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

type nameCorrelationFixture struct {
	*Adapter

	calls     int
	duplicate bool
}

func (f *nameCorrelationFixture) Execute(context.Context, *Request) (*genai.GenerateContentResponse, error) {
	f.calls++
	parts := []*genai.Part{{FunctionCall: &genai.FunctionCall{Name: "lookup"}}}
	if f.duplicate {
		parts = append(parts, &genai.Part{FunctionCall: &genai.FunctionCall{Name: "lookup"}})
	}
	return &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{
		Content: &genai.Content{Parts: parts}, FinishReason: genai.FinishReasonStop,
	}}}, nil
}

func TestCheckedIDlessToolCallsPreserveNameThroughContinuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		wantErr error
		calls   int
	}{
		{"unique", nil, 1},
		{"duplicate", adapter.ErrUnsupportedContentType, 1},
		{"no requirement", prompty.ErrToolScope, 1},
		{"unknown knowledge", adapter.ErrCapabilityRequirement, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange: actual Gemini Translate/Parse and checked client, intercepted SDK execution.
			profile := geminiStateFixtureProfile()
			profile.Capabilities = map[string]prompty.CapabilitySupport{
				prompty.CapabilityTools:               prompty.CapabilitySupported,
				prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported,
			}
			if tc.name == "unknown knowledge" {
				profile.Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilityUnknown
			}
			fixture := &nameCorrelationFixture{
				Adapter:   New(WithModel("fixture"), WithProfiles(profile.Identity.Endpoint, profile)),
				calls:     0,
				duplicate: tc.name == "duplicate",
			}
			execution := prompty.SimplePrompt("fixture")
			execution.Tools = []prompty.ToolDefinition{{Name: "lookup"}}
			if tc.name != "no requirement" {
				execution.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
			}
			invoked := 0
			registry := localtools.NewTypedToolRegistry()
			tool, err := localtools.NewTypedTool(
				"lookup",
				func(_ context.Context, _ struct{}) (string, error) { invoked++; return "fixture", nil },
			)
			require.NoError(t, err)
			require.NoError(t, localtools.RegisterTool(registry, tool))
			// Act.
			updated, err := localtools.ExecuteWithTypedTools(
				context.Background(),
				adapter.NewClient(fixture),
				execution,
				registry,
			)
			// Assert: exact caller policy controls handler admission, no fabricated provider ID.
			require.Equal(t, tc.calls, fixture.calls)
			if tc.wantErr != nil {
				require.Zero(t, invoked)
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 1, invoked)
			request, err := fixture.Translate(updated)
			require.NoError(t, err)
			call := request.Contents[1].Parts[0].FunctionCall
			result := request.Contents[2].Parts[0].FunctionResponse
			require.Equal(t, "lookup", call.Name)
			require.Equal(t, "lookup", result.Name)
			require.Empty(t, call.ID)
			require.Empty(t, result.ID)
		})
	}
}
