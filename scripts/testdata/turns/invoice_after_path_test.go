package main

import (
	"context"
	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
)

func adaptedInvoice(ctx context.Context, b *billing, limit int) (*Invoice, error) {
	if limit < 1 {
		return nil, errLimit
	}
	bridge, err := d.New(ctx, b.view, d.Config{Destination: destination, Access: func(ctx context.Context) (d.Grant, error) {
		return d.Grant{ViewID: b.view.Snapshot().ID, Names: []string{"catalog"}}, ctx.Err()
	}})
	if err != nil {
		return nil, err
	}
	req, err := bridge.Request(ctx, p.SimplePrompt("Invoice A"))
	if err != nil {
		return nil, err
	}
	resp, err := b.Execute(ctx, req.Clone())
	if err != nil {
		return nil, err
	}
	if len(resp.Content) != 1 {
		return nil, d.ErrIncomplete
	}
	call, ok := resp.Content[0].(p.ToolCallPart)
	if !ok {
		return nil, d.ErrIncomplete
	}
	batch, err := bridge.Admit(ctx, req, resp, nil, []d.Identity{{CallID: call.ID, OperationID: "price", ActivityID: "read", AttemptID: "try-1"}})
	if err != nil {
		return nil, err
	}
	if err = batch.Run(ctx); err != nil {
		return nil, err
	}
	next, err := batch.Execution()
	if err != nil {
		return nil, err
	}
	return b.finish(ctx, next, limit)
}
