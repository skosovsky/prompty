package main

import (
	"context"
	"encoding/json"
	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
)

type onlyTool string

func (name onlyTool) ValidateToolCall(actual, _ string) error {
	if actual != string(name) {
		return d.ErrAccess
	}
	return nil
}
func manualInvoice(ctx context.Context, b *billing, limit int) (*Invoice, error) {
	if limit < 1 {
		return nil, errLimit
	}
	m := b.tool.Manifest()
	schema, err := json.Marshal(m.Parameters)
	if err != nil {
		return nil, err
	}
	req := p.SimplePrompt("Invoice A")
	req.Tools = []p.ToolDefinition{{Name: m.Name, Description: m.Description, Parameters: schema}}
	resp, err := b.Execute(ctx, req.Clone())
	if err != nil {
		return nil, err
	}
	calls, err := p.AdmitToolCalls(ctx, req, resp, onlyTool("catalog"))
	if err != nil {
		return nil, err
	}
	if len(calls) != 1 || calls[0].ID == "" {
		return nil, d.ErrIdentity
	}
	call := calls[0]
	assistant, err := resp.AssistantMessage()
	if err != nil {
		return nil, err
	}
	session, err := b.view.NewSession(toolsy.WithMaxCalls(1))
	if err != nil {
		return nil, err
	}
	out, err := session.RunCall(ctx, toolsy.ToolCall{ToolName: call.Name, Input: toolsy.ToolInput{CallID: call.ID, ArgsJSON: []byte(call.Args)}, Env: toolsy.NewRunEnv(session)})
	if err != nil {
		return nil, err
	}
	if out.ExecutionError != nil {
		return nil, out.ExecutionError
	}
	result := p.ToolResultPart{ToolCallID: call.ID, Name: call.Name, Content: []p.ContentPart{p.TextPart{Text: string(out.Result)}}}
	req.Messages = append(req.Messages, assistant, p.ChatMessage{Role: p.RoleTool, Content: []p.ContentPart{result}})
	return b.finish(ctx, req, limit)
}
