package main

import (
	"context"
	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
)

func adaptedBooking(ctx context.Context, c *clinic, phase string) (string, error) {
	bridge, err := d.New(ctx, c.view, d.Config{Destination: destination, Access: c.access, Record: c.record})
	if err != nil {
		return "", err
	}
	if phase == "run" {
		req, err := bridge.Request(ctx, p.SimplePrompt("Request d1"))
		if err != nil {
			return "", err
		}
		resp, err := c.first(req)
		if err != nil {
			return "", err
		}
		if len(resp.Content) != 1 {
			return "", d.ErrIncomplete
		}
		call, ok := resp.Content[0].(p.ToolCallPart)
		if !ok {
			return "", d.ErrIdentity
		}
		batch, err := bridge.Admit(ctx, req, resp, nil, []d.Identity{c.identity(call.ID, "initial")})
		if err != nil {
			return "", err
		}
		return "", batch.RunDurable(ctx, "fixture", c.capabilities())
	}
	run, err := c.load(ctx, "fixture")
	if err != nil {
		return "", err
	}
	if err = c.consent(ctx, phase, run); err != nil {
		return "", err
	}
	c.decision = run.Checkpoint.Reply("")
	if phase == "approve" {
		c.decision = run.Checkpoint.Reply("approve-1")
	}
	batch, err := bridge.Resume(ctx, c.capabilities(), c.decision)
	if err != nil {
		return "", err
	}
	next, err := batch.Execution()
	if err != nil {
		return "", err
	}
	return status(next)
}
