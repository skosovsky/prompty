package dispatch_test

import (
	"context"
	"testing"
	"time"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func TestOperationApprovalBeforeHandler(t *testing.T) {
	t.Parallel()
	// Arrange
	type arguments struct {
		ID int64 `json:"id"`
	}
	effects := 0
	action, err := toolsy.NewTypedTool(
		toolsy.TypedToolSpec[toolsy.NoSubject, toolsy.NoScope, arguments, string, string]{
			Name:        "lookup",
			Description: "fixture",
			Options:     []toolsy.ToolOption{toolsy.WithRequiresConfirmation()},
			Handler: dispatch.TypedBusinessHandler(
				"lookup",
				func(context.Context, toolsy.TypedCallContext[toolsy.NoSubject, toolsy.NoScope], *toolsy.RunEnv, toolsy.ValidatedArgs[arguments]) (toolsy.ToolResult[string, string], error) {
					effects++
					return toolsy.NewToolResult[string, string]("done"), nil
				},
			),
		},
	)
	require.NoError(t, err)
	var prepared []dispatch.Identity
	profile, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store:  toolsy.NewMemoryOperationStore(),
		Codec:  toolsy.JSONResultCodec[string, string]{},
		Issuer: "fixture",
		Clock:  time.Now,
		Lease:  time.Minute,
		Prepare: func(ctx context.Context, call toolsy.PreparedCall) (toolsy.OperationIntent, error) {
			id, ok := dispatch.IdentityFromContext(ctx)
			if !ok || id.CallID != call.Input.CallID {
				return toolsy.OperationIntent{}, dispatch.ErrIdentity
			}
			prepared = append(prepared, id)
			return toolsy.OperationIntent{
				Namespace:         "writes",
				Scope:             "tenant",
				Subject:           "fixture",
				OperationID:       id.OperationID,
				AttemptID:         id.AttemptID,
				PolicyFingerprint: "policy",
				CanonicalDigest:   "fixture",
				CanonicalRules:    "v1",
				DisplayJSON:       []byte("{}"),
			}, nil
		},
	})
	require.NoError(t, err)
	reg, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile), toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(action).
		Build()
	require.NoError(t, err)
	names := []string{"lookup"}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	grant := dispatch.Grant{ViewID: view.Snapshot().ID, Names: names}
	bridge, err := dispatch.New(
		t.Context(),
		view,
		dispatch.Config{
			Destination: destination("gemini"),
			Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
		},
	)
	require.NoError(t, err)
	request, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	response, ids := pair()
	registered, ok := reg.GetTool("lookup")
	require.True(t, ok)
	var caller toolsy.CallContext
	input := toolsy.ToolInput{CallID: ids[0].CallID, ArgsJSON: []byte(`{"id":9007199254740993}`)}
	expected, err := toolsy.AdmitInput(t.Context(), action, caller, input)
	require.NoError(t, err)
	// Act
	canonical, err := toolsy.AdmitInput(t.Context(), registered, caller, input)
	require.NoError(t, err)
	batch, err := bridge.Admit(t.Context(), request, response, nil, ids)
	require.NoError(t, err)
	require.Empty(t, prepared)
	err = batch.Run(t.Context())
	id, reason := batch.Pending()
	history, historyErr := batch.Execution()
	// Assert
	require.Equal(t, expected, canonical)
	require.Equal(t, []dispatch.Identity{ids[0]}, prepared)
	require.Equal(t, ids[0], id)
	require.Zero(t, effects)
	require.Nil(t, history)
	require.Error(t, historyErr)
	require.Len(t, batch.Outcomes(), 1)
	for _, failure := range []error{err, reason, batch.Outcomes()[0].Cause} {
		var approval *toolsy.PendingApprovalError
		require.ErrorAs(t, failure, &approval)
		require.Equal(t, id.OperationID, approval.Challenge.Binding.OperationID)
	}
}

func TestOpaqueToolRetainsUnsupportedBoundaries(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls []toolsy.ToolInput
	wrapped := dispatch.MapBusinessErrors(probe{name: "lookup", calls: &calls})
	var caller toolsy.CallContext
	// Act
	supported := wrapped.(toolsy.PreparedExecutionTool).SupportsPreparedExecution()
	_, err := toolsy.AdmitInput(t.Context(), wrapped, caller, toolsy.ToolInput{CallID: "a", ArgsJSON: []byte("{}")})
	// Assert
	require.False(t, supported)
	require.ErrorIs(t, err, toolsy.ErrInputAdmissionUnsupported)
	require.Empty(t, calls)
}
