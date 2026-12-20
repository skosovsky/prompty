package main

import (
	"context"
	"errors"

	p "github.com/skosovsky/prompty"
	prompttools "github.com/skosovsky/prompty/integration/toolsy"
	toolsy "github.com/skosovsky/toolsy"
)

type orderQuery struct {
	OrderID string `json:"order_id"`
}
type orderStatus struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

var errTurnLimit = errors.New("model turn limit reached")

// The host owns the limit and the authorized order. Observers receive values only.
func support(ctx context.Context, model p.Invoker, limit int, read func(context.Context, string) (string, error), observe func(p.ToolCallPart)) (*orderStatus, error) {
	if limit < 1 {
		return nil, errTurnLimit
	}
	const order = "order-17"
	var confirmed string
	tool, err := toolsy.NewTool("status", "Read one authorized order", func(ctx context.Context, _ *toolsy.RunEnv, q orderQuery) (string, error) {
		if q.OrderID != order {
			return "", prompttools.ErrAccess
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		status, err := read(ctx, q.OrderID)
		if err == nil {
			confirmed = status
		}
		return status, err
	})
	if err != nil {
		return nil, err
	}
	registry, err := toolsy.NewRegistryBuilder().Add(tool).Build()
	if err != nil {
		return nil, err
	}
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: []string{"status"}})
	if err != nil {
		return nil, err
	}
	bridge, err := prompttools.New(ctx, view, prompttools.Config{
		Destination: p.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"},
		Access: func(ctx context.Context) (prompttools.Grant, error) {
			return prompttools.Grant{ViewID: view.Snapshot().ID, Names: []string{"status"}}, ctx.Err()
		},
	})
	if err != nil {
		return nil, err
	}
	req, err := bridge.Request(ctx, p.SimplePrompt("Status of "+order))
	if err != nil {
		return nil, err
	}
	stream := model.ExecuteStream(ctx, req.Clone(), p.StreamNative)
	defer stream.Close()
	for event, e := range stream.Events() {
		if e != nil {
			return nil, e
		}
		for _, part := range event.Content {
			if call, ok := part.(p.ToolCallPart); ok && observe != nil {
				observe(call)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	terminal := stream.Status()
	if terminal.Err != nil {
		return nil, terminal.Err
	}
	if terminal.Result == nil || len(terminal.Result.Content) != 1 {
		return nil, prompttools.ErrIncomplete
	}
	call, ok := terminal.Result.Content[0].(p.ToolCallPart)
	if !ok {
		return nil, prompttools.ErrIncomplete
	}
	batch, err := bridge.AdmitStream(ctx, req, stream, []prompttools.Identity{{
		CallID: call.ID, OperationID: "order-read", ActivityID: "status-lookup", AttemptID: "read-1",
	}})
	if err != nil {
		return nil, err
	}
	if err = batch.Run(ctx); err != nil {
		return nil, err
	}
	if limit < 2 {
		return nil, errTurnLimit
	}
	next, err := batch.Execution()
	if err != nil {
		return nil, err
	}
	next.Tools = nil
	got, err := p.ExecuteWithStructuredOutput[orderStatus](ctx, model, next)
	if err != nil {
		return nil, err
	}
	if got.OrderID != order || confirmed == "" || got.Status != confirmed {
		return nil, prompttools.ErrProjection
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return got, nil
}
