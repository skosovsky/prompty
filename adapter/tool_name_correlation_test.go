package adapter

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestNameCorrelationOverrideCannotInventMapper(t *testing.T) {
	t.Parallel()
	for _, override := range []bool{false, true} {
		// Arrange: profile knowledge supports the requirement, but the adapter lacks the port.
		fixture := &checkedFixture{descriptor: fixtureDescriptor()}
		fixture.descriptor.Profiles[0].Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilitySupported
		execution := prompty.SimplePrompt("fixture")
		execution.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
		if override {
			profile := prompty.CloneCapabilityProfile(fixture.descriptor.Profiles[0])
			execution.Requirements.Override = &profile
		}
		// Act.
		_, err := NewClient(fixture).Execute(context.Background(), execution)
		// Assert: no Translate or provider call, regardless of the knowledge source.
		require.ErrorIs(t, err, ErrUnsupportedCapability)
		require.Zero(t, fixture.translations)
		require.Zero(t, fixture.calls)
	}
}

func TestHistoryRequiresToolsWithoutDeclarations(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"c1", ""} {
		for _, part := range []prompty.ContentPart{prompty.ToolCallPart{ID: id, Name: "lookup", Args: "{}"}, &prompty.ToolResultPart{ToolCallID: id, Name: "lookup"}} {
			desc := fixtureDescriptor()
			desc.Profiles[0].Capabilities[prompty.CapabilityTools] = prompty.CapabilityUnsupported
			desc.Profiles[0].Capabilities[prompty.CapabilityToolNameCorrelation] = prompty.CapabilitySupported
			exec := prompty.SimplePrompt("fixture")
			role := prompty.RoleAssistant
			if _, ok := part.(*prompty.ToolResultPart); ok {
				role = prompty.RoleTool
			}
			exec = exec.AddMessage(prompty.ChatMessage{Role: role, Content: []prompty.ContentPart{part}})

			_, generationErr := Preflight(desc, exec, "", false)
			_, cacheErr := PreflightInputOperation(desc, exec)

			require.ErrorIs(t, generationErr, ErrUnsupportedCapability)
			require.ErrorIs(t, cacheErr, ErrUnsupportedCapability)
		}
	}
}
