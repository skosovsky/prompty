package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
)

func manualBooking(ctx context.Context, c *clinic, phase string) (string, error) {
	if _, err := c.access(ctx); err != nil {
		return "", err
	}
	if phase == "run" {
		m := c.tool.Manifest()
		schema, err := json.Marshal(m.Parameters)
		if err != nil {
			return "", err
		}
		req := p.SimplePrompt("Request d1")
		req.Tools = []p.ToolDefinition{{Name: m.Name, Description: m.Description, Parameters: schema}}
		if _, err = c.first(req); err != nil {
			return "", err
		}
	}
	run, err := c.load(ctx, "fixture")
	if err != nil {
		return "", err
	}
	if phase != "run" {
		if err = c.consent(ctx, phase, run); err != nil {
			return "", err
		}
	}
	calls, err := p.AdmitToolCalls(ctx, run.Request, run.Response, onlyTool("request_booking"))
	if err != nil {
		return "", err
	}
	if len(calls) != 1 || calls[0].ID == "" {
		return "", d.ErrIdentity
	}
	call := calls[0]
	id := c.identity(call.ID, "initial")
	var binding toolsy.OperationBinding
	if phase != "run" {
		if err = c.get("binding-"+id.OperationID, &binding); err != nil {
			return "", err
		}
		if binding.OperationID != id.OperationID || binding.Subject != "user" || binding.Scope != "tenant" || binding.Tool != call.Name {
			return "", d.ErrAccess
		}
	}
	if phase == "run" || phase == "approve" {
		if phase == "approve" {
			id.AttemptID = rand.Text()
			c.attempts.Store(id, binding)
			if err = c.put("attempt", id); err != nil {
				return "", err
			}
		}
		c.current = id
		session, err := c.view.NewSession(toolsy.WithMaxCalls(1))
		if err != nil {
			return "", err
		}
		out, err := session.RunCall(ctx, toolsy.ToolCall{ToolName: call.Name, Input: toolsy.ToolInput{CallID: call.ID, ArgsJSON: []byte(call.Args)}, Env: toolsy.NewRunEnv(session)})
		return "", errors.Join(err, c.record(ctx, id, out, err))
	}
	var attempted d.Identity
	if err = c.get("attempt", &attempted); err != nil || attempted != c.identity(call.ID, attempted.AttemptID) {
		return "", d.ErrIdentity
	}
	receipt, found, err := c.journal.Inspect(ctx, binding)
	if err != nil || !found || receipt.Binding != binding || receipt.AttemptID != attempted.AttemptID || receipt.State != toolsy.OperationCompleted {
		return "", errors.Join(d.ErrUnknown, err)
	}
	chunk, err := (toolsy.JSONResultCodec[string, string]{}).DecodeResult(receipt.Result)
	if err != nil {
		return "", err
	}
	assistant, err := run.Response.AssistantMessage()
	if err != nil {
		return "", err
	}
	result := p.ToolResultPart{ToolCallID: call.ID, Name: call.Name, Content: []p.ContentPart{p.TextPart{Text: string(chunk.Data)}}}
	run.Request.Messages = append(run.Request.Messages, assistant, p.ChatMessage{Role: p.RoleTool, Content: []p.ContentPart{result}})
	return status(run.Request)
}
