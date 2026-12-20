package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

type probe struct {
	name   string
	calls  *[]toolsy.ToolInput
	before func(context.Context, func(toolsy.Chunk) error) error
}

func (p probe) Manifest() toolsy.ToolManifest {
	return toolsy.ToolManifest{Name: p.name, Parameters: map[string]any{
		"$schema":              prompty.SchemaDialect2020,
		"type":                 "object",
		"properties":           map[string]any{"id": map[string]any{"type": "integer"}},
		"required":             []string{"id"},
		"additionalProperties": false,
	}}
}

func (p probe) Execute(
	ctx context.Context,
	_ *toolsy.RunEnv,
	in toolsy.ToolInput,
	yield func(toolsy.Chunk) error,
) error {
	*p.calls = append(*p.calls, in.Clone())
	if p.before != nil {
		if err := p.before(ctx, yield); err != nil {
			return err
		}
	}
	return yield(toolsy.Chunk{Event: toolsy.EventResult, Data: in.ArgsJSON, MimeType: toolsy.MimeTypeJSON})
}

func setup(t *testing.T, opts dispatch.Config, tools ...toolsy.Tool) (*dispatch.Bridge, *prompty.PromptExecution) {
	t.Helper()
	r, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(tools...).
		Build()
	require.NoError(t, err)
	names := r.ToolNames()
	v, err := r.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	if opts.Access == nil {
		opts.Access = func(context.Context) (dispatch.Grant, error) {
			return dispatch.Grant{ViewID: v.Snapshot().ID, Names: slices.Clone(names)}, nil
		}
	}
	if opts.Destination.Provider == "" {
		opts.Destination = destination("anthropic")
	}
	b, err := dispatch.New(t.Context(), v, opts)
	require.NoError(t, err)
	e, err := b.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	return b, e
}
func destination(provider string) prompty.ProfileIdentity {
	return prompty.ProfileIdentity{Provider: provider, Endpoint: "https://fixture.invalid", Model: "test"}
}
func pair() (*prompty.Response, []dispatch.Identity) {
	return prompty.NewResponse([]prompty.ContentPart{
		prompty.ToolCallPart{ID: "first", Name: "lookup", Args: `{"id":9007199254740993}`},
		prompty.ToolCallPart{ID: "second", Name: "lookup", Args: `{"id":9007199254740993}`},
	}), []dispatch.Identity{
		{CallID: "first", OperationID: "op-a", AttemptID: "attempt-a", ActivityID: "activity-a"},
		{CallID: "second", OperationID: "op-b", AttemptID: "attempt-b", ActivityID: "activity-b"},
	}
}
func TestSchemaNumberRoundtrip(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	bridge, e := setup(t, dispatch.Config{}, probe{name: "lookup", calls: &calls})
	r, ids := pair()
	// Act
	b, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	e.Tools[0].Parameters[0] = '!'
	r.Content[0] = nil
	ids[0].CallID = "changed"
	err = b.Run(t.Context())
	// Assert
	require.NoError(t, err)
	require.Len(t, calls, 2)
	require.Equal(t, `{"id":9007199254740993}`, string(calls[0].ArgsJSON))
	history, err := b.Execution()
	require.NoError(t, err)
	require.Equal(t, prompty.SchemaDialect2020, history.Tools[0].Dialect)
	require.True(t, history.Tools[0].Parameters.IsValid())
	require.Len(t, history.Messages, 4)
	require.Equal(t, prompty.RoleAssistant, history.Messages[1].Role)
	for i, id := range []string{"first", "second"} {
		result := history.Messages[i+2].Content[0].(prompty.ToolResultPart)
		require.Equal(t, id, calls[i].CallID)
		require.Equal(t, id, result.ToolCallID)
		require.Equal(t, string(calls[i].ArgsJSON), result.Content[0].(prompty.TextPart).Text)
	}
}

func TestPortLosesCallID(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	var got dispatch.Identity
	b, e := setup(
		t,
		dispatch.Config{},
		probe{name: "lookup", calls: &calls, before: func(ctx context.Context, _ func(toolsy.Chunk) error) error {
			got, _ = dispatch.IdentityFromContext(ctx)
			return nil
		}},
	)
	r, ids := pair()
	r.Content = r.Content[:1]
	// Act
	batch, err := b.Admit(t.Context(), e, r, nil, ids[:1])
	require.NoError(t, err)
	err = batch.Run(t.Context())
	// Assert
	require.NoError(t, err)
	require.Equal(t, ids[0], got)
	require.Equal(t, "first", calls[0].CallID)
	h, err := batch.Execution()
	require.NoError(t, err)
	require.Equal(t, "first", h.Messages[2].Content[0].(prompty.ToolResultPart).ToolCallID)
}

func TestBatchValidationAndCancellation(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"last", "unknown", "duplicate", "idless", "forced", "schema", "id", "operation", "attempt", "activity", "cancel", "dispatch", "state", "refused", "incomplete", "paused", "destination"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			var calls []toolsy.ToolInput
			b, e := setup(
				t,
				dispatch.Config{},
				probe{name: "lookup", calls: &calls},
				probe{name: "other", calls: &calls},
			)
			r, ids := pair()
			c := r.Content[1].(prompty.ToolCallPart)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var failed error
			switch name {
			case "last":
				c.Args = `{"id":"wrong"}`
			case "unknown":
				c.Name = "missing"
			case "duplicate":
				c.ID = "first"
			case "idless":
				c.ID = ""
			case "forced":
				e.ForcedTool = "other"
			case "schema":
				e.Tools[0].Parameters = prompty.JSONDocument(`{}`)
			case "id":
				ids[1].CallID = "first"
			case "operation":
				ids[1].OperationID = ids[0].OperationID
			case "attempt":
				ids[1].AttemptID = ""
			case "activity":
				ids[1].ActivityID = ids[0].ActivityID
			case "cancel":
				cancel()
			case "dispatch":
				failed = errors.New("unknown")
			case "state":
				r.ContinuationUnavailable = true
			case "refused":
				r.Outcome = prompty.OutcomeRefusal
			case "incomplete":
				r.Outcome = prompty.OutcomeIncomplete
			case "paused":
				r.Outcome = prompty.OutcomePaused
			case "destination":
				r.Diagnostics.Profile = destination("gemini")
			}
			r.Content[1] = c
			// Act
			batch, err := b.Admit(ctx, e, r, failed, ids)
			// Assert
			require.Error(t, err)
			require.Nil(t, batch)
			require.Empty(t, calls)
		})
	}
}

type pureValidator struct{}

func (pureValidator) ValidateToolCall(string, string) error { return nil }

func TestCheckedNameCannotAuthorizeAction(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	b, e := setup(t, dispatch.Config{}, probe{name: "lookup", calls: &calls})
	e.Requirements.Capabilities = []string{prompty.CapabilityToolNameCorrelation}
	r := prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{Name: "lookup", Args: `{"id":1}`}})
	r.Diagnostics = prompty.ExecutionDiagnostics{
		Profile:    destination("anthropic"),
		Snapshot:   "checked",
		Provenance: "fixture",
		Checks: []prompty.RequirementCheck{
			{Requirement: prompty.CapabilityTools, Status: prompty.CapabilitySupported},
			{Requirement: prompty.CapabilityToolNameCorrelation, Status: prompty.CapabilitySupported},
		},
	}
	admitted, err := prompty.AdmitToolCalls(t.Context(), e, r, pureValidator{})
	require.NoError(t, err)
	require.Len(t, admitted, 1)
	_, ids := pair()
	// Act
	batch, err := b.Admit(t.Context(), e, r, nil, ids[:1])
	// Assert
	require.ErrorIs(t, err, dispatch.ErrIdentity)
	require.Nil(t, batch)
	require.Empty(t, calls)
}

func TestViewRetainsNullAlternative(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	schema := map[string]any{
		"type":       "object",
		"properties": map[string]any{"id": map[string]any{"enum": []any{1, []string(nil)}}},
		"required":   []string{"id"},
	}
	tool := toolsy.OverrideTool(probe{name: "lookup", calls: &calls}, toolsy.WithNewParameters(schema))
	b, e := setup(t, dispatch.Config{}, tool)
	r, ids := pair()
	r.Content[0] = prompty.ToolCallPart{ID: "first", Name: "lookup", Args: `{"id":1}`}
	r.Content[1] = prompty.ToolCallPart{ID: "second", Name: "lookup", Args: `{"id":[]}`}
	// Act
	rejected, err := b.Admit(t.Context(), e, r, nil, ids)
	// Assert
	require.Contains(t, string(e.Tools[0].Parameters), `"enum":[1,null]`)
	require.Error(t, err)
	require.Nil(t, rejected)
	require.Empty(t, calls)
	r.Content[1] = prompty.ToolCallPart{ID: "second", Name: "lookup", Args: `{"id":null}`}
	admitted, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	require.NotNil(t, admitted)
}

func TestManifestDialectFromWire(t *testing.T) {
	t.Parallel()
	type dialect string
	for _, value := range []any{dialect(prompty.SchemaDialect2020), json.RawMessage(`"` + prompty.SchemaDialect2020 + `"`)} {
		// Arrange
		var calls []toolsy.ToolInput
		tool := probe{name: "lookup", calls: &calls}
		params := tool.Manifest().Parameters
		params["$schema"] = value
		// Act
		_, e := setup(t, dispatch.Config{}, toolsy.OverrideTool(tool, toolsy.WithNewParameters(params)))
		// Assert
		require.Equal(t, prompty.SchemaDialect2020, e.Tools[0].Dialect)
		require.Contains(t, string(e.Tools[0].Parameters), prompty.SchemaDialect2020)
		require.Empty(t, calls)
	}
}

func TestManifestUsesSerializedFields(t *testing.T) {
	t.Parallel()
	type field struct {
		Type  string         `json:"type"`
		Check func(int) bool `json:"-"`
	}
	// Arrange
	var calls []toolsy.ToolInput
	tool := probe{name: "lookup", calls: &calls}
	params := tool.Manifest().Parameters
	params["properties"] = map[string]any{"id": field{Type: "integer", Check: func(v int) bool { return v > 0 }}}
	b, e := setup(t, dispatch.Config{}, toolsy.OverrideTool(tool, toolsy.WithNewParameters(params)))
	r, ids := pair()
	// Act
	batch, err := b.Admit(t.Context(), e, r, nil, ids)
	// Assert
	require.NoError(t, err)
	require.NotNil(t, batch)
	require.NotContains(t, string(e.Tools[0].Parameters), "Check")
}

func TestHistoryIDCollision(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	b, e := setup(t, dispatch.Config{Destination: destination("gemini")}, probe{name: "lookup", calls: &calls})
	e = e.AddMessage(prompty.ChatMessage{Role: prompty.RoleAssistant, Content: []prompty.ContentPart{prompty.ToolCallPart{ID: "second", Name: "lookup", Args: `{"id":1}`}}}).
		AddMessage(prompty.ChatMessage{Role: prompty.RoleTool, Content: []prompty.ContentPart{prompty.ToolResultPart{ToolCallID: "second", Name: "lookup", Content: []prompty.ContentPart{prompty.TextPart{Text: "done"}}}}})
	r, ids := pair()
	// Act
	rejected, err := b.Admit(t.Context(), e, r, nil, ids)
	// Assert
	require.ErrorIs(t, err, dispatch.ErrIdentity)
	require.Nil(t, rejected)
	require.Empty(t, calls)
	ids[1].CallID = "third"
	r.Content[1] = prompty.ToolCallPart{ID: "third", Name: "lookup", Args: `{"id":2}`}
	accepted, err := b.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	require.NoError(t, accepted.Run(t.Context()))
	require.Len(t, calls, 2)
}
