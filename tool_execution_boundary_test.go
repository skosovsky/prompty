package prompty

import (
	"context"

	"testing"

	"github.com/stretchr/testify/require"
)

func TestMaterializationRejectsDisallowedDefinitionWithoutRequiredTools(t *testing.T) {
	t.Parallel()
	// Arrange: the original fail-open path had no RequiredTools.
	template, err := NewChatPromptTemplate(
		[]MessageTemplate{{Role: RoleUser, Content: TextContent("work")}},
		WithTools([]ToolDefinition{{Name: "delete_all"}}),
	)
	require.NoError(t, err)
	plan, err := NewRenderPlan(template).WithToolScope(ToolScope{Allowed: []ToolManifest{{Name: "read"}}})
	require.NoError(t, err)
	// Act.
	execution, err := plan.Execute(context.Background())
	// Assert: nothing can be dispatched.
	require.ErrorIs(t, err, ErrToolScope)
	require.Nil(t, execution)
}

func TestExecutionScopePreservedAndRechecked(t *testing.T) {
	t.Parallel()
	// Arrange.
	definition := ToolDefinition{
		Name:         "read",
		Parameters:   JSONDocument(`{"type":"object","properties":{"id":{"const":9007199254740993}}}`),
		Capabilities: []string{"read"},
	}
	source := SimplePrompt("work")
	source.Tools = []ToolDefinition{definition}
	source.RequiredTools = []string{"read"}
	source.ForcedTool = "read"
	source, err := source.WithToolScope(
		ToolScope{
			Allowed:  []ToolManifest{ToolManifestFromDefinition(definition)},
			Required: []ToolRequirement{{Name: "read", Capabilities: []string{"read"}}},
		},
	)
	require.NoError(t, err)
	wire, err := MarshalExecution(source, WirePolicy{State: StatePreserve})
	require.NoError(t, err)
	restored, err := UnmarshalExecution(wire)
	require.NoError(t, err)
	// Act and Assert: getter/clone/message/wire boundaries retain isolated policy.
	for _, execution := range []*PromptExecution{source.Clone(), source.AddMessage(NewUserMessage("next")), restored} {
		require.NoError(t, ValidateExecutionToolScope(execution))
		scope := execution.ToolScope()
		require.NotNil(t, scope)
		scope.Allowed[0].Name = "delete_all"
		require.NoError(t, ValidateExecutionToolScope(execution))
		execution.Tools[0].Parameters = JSONDocument(`{"type":"object","properties":{"id":{"const":9007199254740992}}}`)
		_, invocationErr := PrepareToolAdmission(t.Context(), execution)
		require.ErrorIs(t, invocationErr, ErrToolScope)
	}
	require.NoError(t, ValidateExecutionToolScope(source))
	wire.Tools[0].Name = "delete_all"
	_, err = UnmarshalExecution(wire)
	require.ErrorIs(t, err, ErrToolScope)
	wire.Format = "prompty.execution"
	_, err = UnmarshalExecution(wire)
	require.ErrorIs(t, err, ErrWireFormat)
}

func TestExecutionScopeRejectsInvalidDeclarations(t *testing.T) {
	t.Parallel()
	definition := ToolDefinition{Name: "read", Parameters: JSONDocument(`{"type":"object"}`)}
	for _, scope := range []ToolScope{
		{},
		{Allowed: []ToolManifest{{Name: "read"}}},
		{Allowed: []ToolManifest{ToolManifestFromDefinition(definition), ToolManifestFromDefinition(definition)}},
		{Allowed: []ToolManifest{{Name: " "}}},
		{Allowed: []ToolManifest{ToolManifestFromDefinition(definition)}, Required: []ToolRequirement{{Name: "read"}, {Name: "read"}}},
		{Allowed: []ToolManifest{ToolManifestFromDefinition(definition), {Name: "other"}}, Required: []ToolRequirement{{Name: "other"}}},
	} {
		// Arrange.
		execution := SimplePrompt("work")
		execution.Tools = []ToolDefinition{definition}
		// Act.
		_, err := execution.WithToolScope(scope)
		// Assert.
		require.ErrorIs(t, err, ErrToolScope)
	}
	for _, tools := range [][]ToolDefinition{{{Name: ""}}, {{Name: "read"}, {Name: "read"}}} {
		execution := SimplePrompt("work")
		execution.Tools = tools
		require.ErrorIs(t, ValidateExecutionToolScope(execution), ErrToolScope)
	}
}
