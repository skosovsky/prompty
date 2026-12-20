package dispatch_test

import (
	"context"
	"errors"
	"testing"

	"github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func TestJoinedNestedRejection(t *testing.T) {
	t.Parallel()
	// Arrange
	type args struct {
		ID int64 `json:"id"`
	}
	count := 0
	lost := errors.New("storage unavailable")
	inner, err := toolsy.NewTool(
		"nested",
		"nested",
		dispatch.BusinessHandler("nested", func(context.Context, *toolsy.RunEnv, args) (args, error) {
			return args{}, dispatch.NewBusinessError("private")
		}),
	)
	require.NoError(t, err)
	tool, err := toolsy.NewTool(
		"lookup",
		"lookup",
		dispatch.BusinessHandler("lookup", func(ctx context.Context, _ *toolsy.RunEnv, _ args) (args, error) {
			count++
			failure := inner.Execute(
				ctx,
				toolsy.NewRunEnv(nil),
				toolsy.ToolInput{CallID: "internal", ArgsJSON: []byte(`{"id":1}`)},
				func(toolsy.Chunk) error { return nil },
			)
			return args{}, errors.Join(failure, lost)
		}),
	)
	require.NoError(t, err)
	bridge, e := setup(t, dispatch.Config{Projection: dispatch.Projection{AllowBusinessError: true}}, tool)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	history, historyErr := batch.Execution()
	// Assert
	require.ErrorIs(t, err, lost)
	require.Equal(t, 1, count)
	require.Error(t, historyErr)
	require.Nil(t, history)
}

func TestHandledNestedFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	type args struct {
		ID int64 `json:"id"`
	}
	count := 0
	miss := errors.New("cache miss")
	inner, err := toolsy.NewTool(
		"nested",
		"nested",
		dispatch.BusinessHandler("nested", func(context.Context, *toolsy.RunEnv, args) (args, error) {
			return args{}, miss
		}),
	)
	require.NoError(t, err)
	tool, err := toolsy.NewTool(
		"lookup",
		"lookup",
		dispatch.BusinessHandler("lookup", func(ctx context.Context, _ *toolsy.RunEnv, _ args) (args, error) {
			count++
			failure := inner.Execute(
				ctx,
				toolsy.NewRunEnv(nil),
				toolsy.ToolInput{CallID: "internal", ArgsJSON: []byte(`{"id":1}`)},
				func(toolsy.Chunk) error { return nil },
			)
			if !errors.Is(failure, miss) {
				return args{}, errors.New("unexpected lookup result")
			}
			return args{ID: 1}, nil
		}),
	)
	require.NoError(t, err)
	bridge, e := setup(t, dispatch.Config{Projection: dispatch.Projection{AllowBusinessError: true}}, tool)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	history, historyErr := batch.Execution()
	// Assert
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.NoError(t, historyErr)
	require.NotNil(t, history)
}

func TestActivityPreservesHandlerCauses(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"internal", "validation"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			count := 0
			lost := errors.New("storage unavailable")
			tool := businessFixture(t, mode, &count, lost)
			reg, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
				Use(dispatch.MapBusinessErrors).
				Add(tool).
				Build()
			require.NoError(t, err)
			names := []string{"lookup"}
			view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: names})
			require.NoError(t, err)
			session, err := view.NewSession()
			require.NoError(t, err)
			grant := dispatch.Grant{ViewID: view.Snapshot().ID, Names: names}
			bridge, err := dispatch.New(t.Context(), view, dispatch.Config{
				Destination: destination("gemini"),
				Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
				Projection:  dispatch.Projection{AllowBusinessError: true},
				Activity: func(ctx context.Context, a dispatch.Action) (toolsy.ToolOutcome, error) {
					a.Call.Env = toolsy.NewRunEnv(session)
					return session.RunCall(ctx, a.Call)
				},
			})
			require.NoError(t, err)
			e, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
			require.NoError(t, err)
			r, ids := pair()
			batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
			require.NoError(t, err)
			// Act
			err = batch.Run(t.Context())
			_, pending := batch.Pending()
			// Assert
			require.ErrorIs(t, err, lost)
			require.ErrorIs(t, pending, lost)
			require.Equal(t, 1, count)
			require.ErrorIs(t, batch.Outcomes()[0].Cause, lost)
		})
	}
}

func TestMiddlewarePreservesUnknownOutcome(t *testing.T) {
	t.Parallel()
	// Arrange
	type args struct {
		ID int64 `json:"id"`
	}
	count := 0
	lost := errors.New("storage offline")
	handler := dispatch.BusinessHandler("lookup", func(context.Context, *toolsy.RunEnv, args) (args, error) {
		count++
		return args{}, errors.Join(toolsy.NewValidationError("fixture"), lost)
	})
	tool, err := toolsy.NewTool("lookup", "fixture", handler)
	require.NoError(t, err)
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Use(func(next toolsy.Tool) toolsy.Tool { return joinedFailure{next} }).
		Add(tool).Build()
	require.NoError(t, err)
	names := []string{"lookup"}
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	grant := dispatch.Grant{ViewID: view.Snapshot().ID, Names: names}
	var recorded error
	bridge, err := dispatch.New(t.Context(), view, dispatch.Config{
		Destination: destination("anthropic"),
		Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
		Record: func(_ context.Context, _ dispatch.Identity, _ toolsy.ToolOutcome, err error) error {
			recorded = err
			return nil
		},
	})
	require.NoError(t, err)
	e, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	r, ids := pair()
	batch, err := bridge.Admit(t.Context(), e, r, nil, ids)
	require.NoError(t, err)
	// Act
	err = batch.Run(t.Context())
	_, pending := batch.Pending()
	history, historyErr := batch.Execution()
	// Assert
	require.Equal(t, 1, count)
	require.Error(t, historyErr)
	require.Nil(t, history)
	require.Len(t, batch.Outcomes(), 1)
	for _, cause := range []error{err, pending, recorded, batch.Outcomes()[0].Cause} {
		require.ErrorIs(t, cause, lost)
		var unknown *toolsy.OperationOutcomeError
		require.ErrorAs(t, cause, &unknown)
		require.True(t, unknown.DispatchInvoked)
	}
}
