// Package hostdispatch demonstrates application-owned policy and provider I/O.
package hostdispatch

import (
	"context"
	"errors"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

const lookupName = "lookup"

// ErrProjection marks context content that the host codec cannot represent.
var ErrProjection = errors.New("host dispatch: unsupported context projection")

// The offline principal can only look up records. A real host reads current
// authority from its own policy service on each invocation of Access.
func prepare(
	ctx context.Context,
	destination prompty.ProfileIdentity,
	tool LookupTool,
) (*dispatch.Bridge, *prompty.PromptExecution, error) {
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(tool).
		Build()
	if err != nil {
		return nil, nil, err
	}
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{lookupName}})
	if err != nil {
		return nil, nil, err
	}
	allowedView := view.Snapshot().ID
	validator, err := NewValidator()
	if err != nil {
		return nil, nil, err
	}
	var cfg dispatch.Config
	cfg.Validator = validator
	cfg.Destination = destination
	cfg.Access = func(context.Context) (dispatch.Grant, error) {
		return dispatch.Grant{ViewID: allowedView, Names: []string{lookupName}}, nil
	}
	bridge, err := dispatch.New(ctx, view, cfg)
	if err != nil {
		return nil, nil, err
	}
	execution, err := bridge.Request(ctx, prompty.SimplePrompt("look up the exact integer twice"))
	return bridge, execution, err
}

// The fixture has two known calls. A real host binds received CallIDs to
// independently allocated operation records, even when arguments match.
func fixtureIDs() []dispatch.Identity {
	return []dispatch.Identity{
		{CallID: "native-one", OperationID: "order-a", AttemptID: "attempt-a", ActivityID: "activity-a"},
		{CallID: "native-two", OperationID: "order-b", AttemptID: "attempt-b", ActivityID: "activity-b"},
	}
}
