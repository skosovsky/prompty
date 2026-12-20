package hostdispatch

import (
	"testing"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func sessionFor(t *testing.T, tools ...toolsy.Tool) *toolsy.Session {
	t.Helper()
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(tools...).
		Build()
	require.NoError(t, err)
	session, err := toolsy.NewSession(registry)
	require.NoError(t, err)
	return session
}

func TestFullSDKDispatchAndContinuation(t *testing.T) {
	t.Parallel()
	// Arrange: actual SDK HTTP, real Session/Extractor and registered context codec.
	fixture := NewFixture()
	t.Cleanup(fixture.Server.Close)
	var effects []toolsy.ToolInput
	bridge, execution, err := prepare(
		t.Context(),
		fixture.Destination,
		LookupTool{Name: "lookup", Effect: func(input toolsy.ToolInput) { effects = append(effects, input) }},
	)
	require.NoError(t, err)
	// Act.
	response, dispatchErr := fixture.Client.Execute(t.Context(), execution)
	require.NoError(t, dispatchErr)
	checkpoint, err := SaveResponse(response, fixture.Destination)
	require.NoError(t, err)
	restored, err := RestoreResponse(checkpoint, fixture.Destination)
	require.NoError(t, err)
	batch, err := bridge.Admit(t.Context(), execution, restored, dispatchErr, fixtureIDs())
	require.NoError(t, err)
	require.NoError(t, batch.Run(t.Context()))
	continuation, err := batch.Execution()
	require.NoError(t, err)
	final, err := fixture.Client.Execute(t.Context(), continuation)
	// Assert: correlation inside execution and on actual next provider request.
	require.NoError(t, err)
	require.Equal(t, prompty.OutcomeCompleted, final.Outcome)
	require.Len(t, effects, 2)
	require.Equal(t, "native-one", effects[0].CallID)
	require.Equal(t, "native-two", effects[1].CallID)
	for _, effect := range effects {
		require.JSONEq(t, `{"id":9007199254740993}`, string(effect.ArgsJSON))
		require.Contains(t, string(effect.ArgsJSON), "9007199254740993")
	}
	requests := fixture.Requests()
	require.Len(t, requests, 2)
	wire, err := DecodeRequests(requests[1])
	require.NoError(t, err)
	messages := wire["messages"].([]any)
	calls := messages[1].(map[string]any)["tool_calls"].([]any)
	require.Equal(t, "native-one", calls[0].(map[string]any)["id"])
	require.Equal(t, "native-two", calls[1].(map[string]any)["id"])
	for i, id := range []string{"native-one", "native-two"} {
		message := messages[i+2].(map[string]any)
		require.Equal(t, id, message["tool_call_id"])
		require.Equal(t, `{"id":9007199254740993}`, message["content"])
	}
	require.Len(t, execution.Messages, 1)
}

func TestBusinessFailureAndUnsupportedProvider(t *testing.T) {
	t.Parallel()
	// Arrange / Act: real RunCall returns business error with nil Go error.
	call := prompty.ToolCallPart{ID: "failure", Name: "lookup", Args: `{"id":1}`}
	session := sessionFor(t, LookupTool{Name: "lookup", BusinessFailure: true})
	outcome, err := session.RunCall(
		t.Context(),
		toolsy.ToolCall{ToolName: call.Name, Input: toolsy.ToolInput{CallID: call.ID, ArgsJSON: []byte(call.Args)}},
	)
	// Assert.
	require.NoError(t, err)
	require.NotNil(t, outcome.ExecutionError)
	result, err := (dispatch.Projection{AllowBusinessError: true}).Project("anthropic", call, outcome)
	require.NoError(t, err)
	require.True(t, result.IsError)
	require.Equal(t, "Tool rejected the request.", result.Content[0].(prompty.TextPart).Text)
	fixture := NewFixture()
	t.Cleanup(fixture.Server.Close)
	_, execution, err := prepare(t.Context(), fixture.Destination, LookupTool{Name: "lookup"})
	require.NoError(t, err)
	execution = execution.AddMessage(prompty.ChatMessage{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{call}}).
		AddMessage(prompty.ChatMessage{Role: prompty.RoleTool, Content: []prompty.ContentPart{result}})
	_, err = fixture.Client.Execute(t.Context(), execution)
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
	require.Empty(t, fixture.Requests())
}

func TestOriginalSchemasAfterProviderLowering(t *testing.T) {
	t.Parallel()
	// Arrange: transport lowering admits nullable id, original schema does not.
	bridge, execution, err := prepare(
		t.Context(),
		prompty.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"},
		LookupTool{Name: "lookup"},
	)
	require.NoError(t, err)
	source := execution.Tools[0].Parameters
	compiled, err := prompty.CompileProviderSchema(
		prompty.SchemaCompileRequest{
			Source:  source,
			Role:    prompty.SchemaToolInput,
			Profile: prompty.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"},
			Policy: prompty.SchemaPolicy{
				Mode:              prompty.SchemaLowering,
				AllowedTransforms: []string{"fixture.nullable"},
			},
			Validator: prompty.NewJSONSchemaValidator(nil),
		},
		nullableToolMapper{},
	)
	require.NoError(t, err)
	require.Contains(t, string(compiled.Translated()), "null")
	require.Equal(t, source, compiled.Source())
	// Act.
	batch, err := bridge.Admit(
		t.Context(),
		execution,
		prompty.NewResponse(
			[]prompty.ContentPart{prompty.ToolCallPart{ID: "one", Name: "lookup", Args: `{"id":null}`}},
		),
		nil,
		[]dispatch.Identity{{CallID: "one", OperationID: "op", AttemptID: "attempt", ActivityID: "activity"}},
	)
	// Assert.
	var invalid *prompty.ToolCallError
	require.ErrorAs(t, err, &invalid)
	require.Nil(t, batch)
	valid, err := bridge.Admit(
		t.Context(),
		execution,
		prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{ID: "one", Name: "lookup", Args: `{"id":1}`}}),
		nil,
		[]dispatch.Identity{{CallID: "one", OperationID: "op", AttemptID: "attempt", ActivityID: "activity"}},
	)
	require.NoError(t, err)
	require.NotNil(t, valid)
	require.Equal(t, string(source), string(execution.Tools[0].Parameters))
}

// nullableToolMapper models an explicitly permitted tool transport transformation.
// Current SDK tool mappers preserve schemas; this regression protects future ports.
type nullableToolMapper struct{}

func (nullableToolMapper) MapSchema(_ prompty.SchemaMappingRequest) (prompty.SchemaMapping, error) {
	return prompty.SchemaMapping{
		Schema: prompty.JSONDocument(
			`{"type":"object","properties":{"id":{"type":["integer","null"]}},"required":["id"],"additionalProperties":false}`,
		),
		Transformations: []prompty.SchemaTransformation{
			{ID: "fixture.nullable", Pointer: "/properties/id", Reason: "fixture transport accepts null"},
		},
	}, nil
}
