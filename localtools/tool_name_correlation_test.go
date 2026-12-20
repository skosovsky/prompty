package localtools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestIDlessToolCorrelationRequiresCheckedUniqueNames(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		mutate  func(*prompty.PromptExecution, *prompty.Response)
		allowed bool
	}{
		{"unique names", nil, true},
		{"valid explicit override", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "caller fixture",
				Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported}}
		}, true},
		{"foreign override", func(e *prompty.PromptExecution, _ *prompty.Response) {
			e.Requirements.Override = &prompty.CapabilityProfile{}
		}, false},
		{"unsupported override", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "caller fixture",
				Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilityUnsupported}}
		}, false},
		{"forbidden pair", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "fixture", Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported}, ForbiddenCombinations: [][]string{{prompty.CapabilityTools, prompty.CapabilityToolNameCorrelation}}}
		}, false},
		{"negative check", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Diagnostics.Checks = append(r.Diagnostics.Checks, prompty.RequirementCheck{Requirement: "tool_name_correlation+tools", Status: prompty.CapabilityUnsupported})
		}, false},
		{"omitted model options", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "fixture", Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported}, ModelOptionsSchema: prompty.JSONDocument("false")}
		}, false},
		{"shadowed required default", func(e *prompty.PromptExecution, r *prompty.Response) {
			setShadowedPolicy(e, r)
		}, true},
		{"inherited required default", func(e *prompty.PromptExecution, r *prompty.Response) {
			setShadowedPolicy(e, r)
			e.Messages[0].Content = append(e.Messages[0].Content, prompty.TextPart{Text: "inherits"})
		}, false},
		{"accepted cache", func(e *prompty.PromptExecution, r *prompty.Response) { setCorrelationCache(e, r) }, true},
		{"forbidden cache", func(e *prompty.PromptExecution, r *prompty.Response) {
			setCorrelationCache(e, r)
			e.Requirements.Override.ForbiddenCombinations = [][]string{{prompty.CapabilityCacheImplicit, prompty.CapabilityToolNameCorrelation}}
		}, false},
		{"omitted requirement", func(e *prompty.PromptExecution, _ *prompty.Response) {
			e.Requirements.Capabilities = append(e.Requirements.Capabilities, prompty.CapabilityUsage)
		}, false},
		{"omitted forced tool check", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.ForcedTool = "lookup"
			r.Content = r.Content[:1]
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "fixture", Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported, prompty.CapabilityForcedToolSelection: prompty.CapabilitySupported}, ForbiddenCombinations: [][]string{{prompty.CapabilityForcedToolSelection, prompty.CapabilityToolNameCorrelation}}}
		}, false},
		{"no requirement", func(e *prompty.PromptExecution, _ *prompty.Response) { e.Requirements.Capabilities = nil }, false},
		{"no provenance", func(_ *prompty.PromptExecution, r *prompty.Response) { r.Diagnostics.Provenance = "" }, false},
		{"no snapshot", func(_ *prompty.PromptExecution, r *prompty.Response) { r.Diagnostics.Snapshot = "" }, false},
		{"no destination", func(_ *prompty.PromptExecution, r *prompty.Response) { r.Diagnostics.Profile.Endpoint = "" }, false},
		{"unknown correlation", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Diagnostics.Checks[1].Status = prompty.CapabilityUnknown
		}, false},
		{"unsupported correlation", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Diagnostics.Checks[1].Status = prompty.CapabilityUnsupported
		}, false},
		{"missing tools check", func(_ *prompty.PromptExecution, r *prompty.Response) { r.Diagnostics.Checks = r.Diagnostics.Checks[1:] }, false},
		{"missing output MIME", func(e *prompty.PromptExecution, _ *prompty.Response) {
			e.Requirements.OutputMIME = []string{"text/plain"}
		}, false},
		{"conflicting output MIME", func(e *prompty.PromptExecution, r *prompty.Response) {
			e.Requirements.OutputMIME = []string{"text/plain"}
			e.Requirements.Override = &prompty.CapabilityProfile{Identity: r.Diagnostics.Profile, Provenance: "fixture", Capabilities: map[string]prompty.CapabilitySupport{prompty.CapabilityTools: prompty.CapabilitySupported, prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported}, OutputMIME: []string{"audio/wav"}}
			r.Diagnostics.Checks = append(r.Diagnostics.Checks, prompty.RequirementCheck{Kind: prompty.CheckMIME, Requirement: "output_mime:text/plain", Status: prompty.CapabilitySupported})
		}, false},
		{"missing input MIME", func(e *prompty.PromptExecution, _ *prompty.Response) {
			e.Messages[0].Content = []prompty.ContentPart{prompty.MediaPart{MediaType: "image", MIMEType: "image/png"}}
		}, false},
		{"same MIME twice", func(e *prompty.PromptExecution, r *prompty.Response) {
			media := prompty.MediaPart{MediaType: "image", MIMEType: "image/png"}
			e.Messages[0].Content = []prompty.ContentPart{media, &media}
			mime := prompty.RequirementCheck{Kind: prompty.CheckMIME, Requirement: "input_mime:image/png", Status: prompty.CapabilitySupported}
			r.Diagnostics.Checks = append(r.Diagnostics.Checks, mime, mime)
		}, true},
		{"duplicate check", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Diagnostics.Checks = append(r.Diagnostics.Checks, r.Diagnostics.Checks[1])
		}, false},
		{"foreign model", func(e *prompty.PromptExecution, _ *prompty.Response) {
			e.ModelOptions = &prompty.ModelOptions{Model: "foreign"}
		}, false},
		{"repeated IDless name", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Content[1] = prompty.ToolCallPart{Name: "lookup", Args: "{}"}
		}, false},
		{"mixed duplicate name", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Content[1] = prompty.ToolCallPart{ID: "native", Name: "lookup", Args: "{}"}
		}, false},
		{"IDless delta", func(_ *prompty.PromptExecution, r *prompty.Response) {
			r.Content[1] = prompty.ToolCallPart{Name: "weather", ArgsChunk: "{}"}
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// Arrange: caller invoker supplies checked profile evidence, not fabricated IDs.
			invoked := 0
			registry := NewTypedToolRegistry()
			for _, name := range []string{"lookup", "weather"} {
				tool, err := NewTypedTool(
					name,
					func(_ context.Context, _ struct{}) (string, error) { invoked++; return "fixture", nil },
				)
				require.NoError(t, err)
				require.NoError(t, RegisterTool(registry, tool))
			}
			execution := prompty.SimplePrompt("fixture")
			execution.Tools = []prompty.ToolDefinition{{Name: "lookup"}, {Name: "weather"}}
			execution.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
			response := prompty.NewResponse(
				[]prompty.ContentPart{
					prompty.ToolCallPart{Name: "lookup", Args: "{}"},
					prompty.ToolCallPart{Name: "weather", Args: "{}"},
				},
			)
			response.Diagnostics = prompty.ExecutionDiagnostics{
				Profile: prompty.ProfileIdentity{
					Provider: "fixture",
					Endpoint: "https://fixture.invalid",
					Model:    "known",
				},
				Snapshot:   "host-checked-fixture",
				Provenance: "local checked-name fixture",
				Checks: []prompty.RequirementCheck{
					{Requirement: prompty.CapabilityTools, Status: prompty.CapabilitySupported},
					{Requirement: prompty.CapabilityToolNameCorrelation, Status: prompty.CapabilitySupported},
				},
			}
			if test.mutate != nil {
				test.mutate(execution, response)
			}
			invoker := &scriptedInvoker{
				generate: func(context.Context, *prompty.PromptExecution) (*prompty.Response, error) { return response, nil },
			}
			// Act.
			updated, err := ExecuteWithTypedTools(context.Background(), invoker, execution, registry)
			// Assert: the whole batch is admitted/rejected before any local side effect.
			if !test.allowed {
				require.ErrorIs(t, err, prompty.ErrToolScope)
				require.Zero(t, invoked)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 2, invoked)
			for i, name := range []string{"lookup", "weather"} {
				call := updated.Messages[1].Content[i].(prompty.ToolCallPart)
				result := updated.Messages[i+2].Content[0].(prompty.ToolResultPart)
				require.Empty(t, call.ID)
				require.Empty(t, result.ToolCallID)
				require.Equal(t, name, result.Name)
			}
		})
	}
}

func setCorrelationCache(e *prompty.PromptExecution, r *prompty.Response) {
	e.RequestCache = &prompty.CachePolicy{Mechanism: prompty.CacheImplicitPrefix, Mode: prompty.CacheRequired}
	e.Requirements.Override = &prompty.CapabilityProfile{
		Identity:   r.Diagnostics.Profile,
		Provenance: "fixture",
		Capabilities: map[string]prompty.CapabilitySupport{
			prompty.CapabilityTools:               prompty.CapabilitySupported,
			prompty.CapabilityToolNameCorrelation: prompty.CapabilitySupported,
			prompty.CapabilityCacheImplicit:       prompty.CapabilitySupported,
		},
	}
	r.Diagnostics.Cache = []prompty.CacheDecision{
		{Path: "/request_cache", Mechanism: prompty.CacheImplicitPrefix, Disposition: prompty.CacheAccepted},
	}
}

func setShadowedPolicy(e *prompty.PromptExecution, r *prompty.Response) {
	e.Messages[0].CachePolicy = &prompty.CachePolicy{Mode: prompty.CacheRequired, Mechanism: prompty.CacheBlockMarker}
	e.Messages[0].Content = []prompty.ContentPart{
		prompty.TextPart{Text: "fixture", CachePolicy: &prompty.CachePolicy{Mechanism: prompty.CacheOmit}},
	}
	r.Diagnostics.Cache = []prompty.CacheDecision{
		{
			Path:        "/messages/0/cache_policy",
			Mechanism:   prompty.CacheBlockMarker,
			Disposition: prompty.CacheNotApplicable,
		},
		{
			Path:        "/messages/0/content/0/cache_policy",
			Mechanism:   prompty.CacheOmit,
			Disposition: prompty.CacheNotApplicable,
		},
	}
}
