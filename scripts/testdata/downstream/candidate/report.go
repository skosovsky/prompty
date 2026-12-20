package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/guardy"
	"github.com/skosovsky/prompty"
	"github.com/skosovsky/toolsy"
)

// Synthetic two-line P&L. Every amount is in kopecks.
type period struct {
	Month string `json:"month"`
}
type ledger struct {
	Month                         string
	PlanSales, Sales, PlanPayroll int64
}
type payroll struct {
	Row    string `json:"row"`
	Actual int64  `json:"actual"`
}
type explanation struct {
	Row           string `json:"row"`
	PayrollImpact int64  `json:"payroll_impact"`
	ProfitDelta   int64  `json:"profit_delta"`
}

var (
	errPeriod   = errors.New("outside authorized period")
	errBatch    = errors.New("expected one identified call")
	errMismatch = errors.New("unverified contribution or source")
)

// prompty checks JSON Schema before invoking this pure host policy.
func (l ledger) ValidateToolCall(name, args string) error {
	var input period
	if err := json.Unmarshal([]byte(args), &input); err != nil {
		return err
	}
	if name != "payroll" || input.Month != l.Month {
		return errPeriod
	}
	return nil
}

type readPayroll func(context.Context, string) (payroll, error)

func lookup(ctx context.Context, l ledger, inv prompty.Invoker, read readPayroll) (*prompty.PromptExecution, payroll, error) {
	var zero payroll
	tool, err := toolsy.NewTypedTool(toolsy.TypedToolSpec[string, period, period, payroll, struct{}]{
		Name: "payroll", Description: "Read actual payroll in kopecks for a month",
		Handler: func(ctx context.Context, cc toolsy.TypedCallContext[string, period], _ *toolsy.RunEnv, args toolsy.ValidatedArgs[period]) (toolsy.ToolResult[payroll, struct{}], error) {
			if cc.Subject != "finance" || cc.Scope != args.Value {
				return toolsy.ToolResult[payroll, struct{}]{}, errPeriod
			}
			row, err := read(ctx, cc.Scope.Month)
			return toolsy.NewToolResult[payroll, struct{}](row), err
		},
	})
	if err != nil {
		return nil, zero, err
	}
	reg, err := toolsy.NewRegistryBuilder().Add(tool).Build()
	if err != nil {
		return nil, zero, err
	}
	view, err := reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"payroll"}, RequiredToolNames: []string{"payroll"}, Owner: "finance", Reason: "monthly P&L"})
	if err != nil {
		return nil, zero, err
	}
	session, err := view.NewSession(toolsy.WithMaxCalls(1))
	if err != nil {
		return nil, zero, err
	}

	m := tool.Manifest()
	schema, err := json.Marshal(m.Parameters)
	if err != nil {
		return nil, zero, err
	}
	req := prompty.SimplePrompt("Запроси ФОТ за " + l.Month + " одним вызовом payroll.")
	req.Tools = []prompty.ToolDefinition{{Name: m.Name, Description: m.Description, Parameters: schema}}
	resp, err := inv.Execute(ctx, req.Clone())
	if err != nil {
		return nil, zero, err
	}
	calls, err := prompty.AdmitToolCalls(ctx, req, resp, l)
	if err != nil {
		return nil, zero, err
	}
	if len(calls) != 1 || calls[0].ID == "" {
		return nil, zero, errBatch
	}
	call := calls[0]
	assistant, err := resp.AssistantMessage()
	if err != nil {
		return nil, zero, err
	}
	out, err := session.RunCall(ctx, toolsy.ToolCall{
		ToolName: call.Name, Input: toolsy.ToolInput{CallID: call.ID, ArgsJSON: []byte(call.Args)},
		Env: toolsy.NewRunEnv(session), CallContext: toolsy.NewCallContext("finance", period{l.Month}),
	})
	if err != nil {
		return nil, zero, err
	}
	if out.ExecutionError != nil {
		return nil, zero, out.ExecutionError
	}
	row, err := toolsy.DecodeOutcomeAs[payroll](out)
	if err != nil {
		return nil, zero, err
	}
	if row == nil || row.Row == "" {
		return nil, zero, errors.New("missing row id")
	}
	body, err := json.Marshal(row)
	if err != nil {
		return nil, zero, err
	}
	result := prompty.ToolResultPart{ToolCallID: call.ID, Name: call.Name, Content: []prompty.ContentPart{prompty.TextPart{Text: string(body)}}}
	continuation := prompty.NewExecution([]prompty.ChatMessage{req.Messages[0], assistant, {Role: prompty.RoleTool, Content: []prompty.ContentPart{result}}})
	return continuation, *row, nil
}

func verify(ctx context.Context, want, got explanation) (explanation, error) {
	reconcile := guardy.ValidatorFunc[explanation](func(_ context.Context, v explanation) (explanation, *guardy.Report, error) {
		if v != want {
			return v, &guardy.Report{Action: guardy.ActionBlock}, nil
		}
		return v, &guardy.Report{Action: guardy.ActionPass}, nil
	})
	result, err := guardy.MustNewPipeline(guardy.WithSequential(reconcile)).Run(ctx, nil, got)
	if err != nil {
		return explanation{}, err
	}
	d := result.PolicyDecision()
	if d.IsSystemFault() || d.IsTerminal() || d.IsRetryable() {
		return explanation{}, errMismatch
	}
	return result.Output, nil
}

func report(ctx context.Context, l ledger, inv prompty.Invoker, read readPayroll) (explanation, error) {
	type state struct {
		Next *prompty.PromptExecution
		Row  payroll
	}
	graph := flowy.NewGraph[state, explanation](func(_, next state) state { return next })
	graph.AddNode("read", func(ctx context.Context, s state) (state, flowy.Directive, error) {
		next, row, err := lookup(ctx, l, inv, read)
		return state{next, row}, flowy.Completed(), err
	}).AddNode("explain", func(ctx context.Context, s state) (state, flowy.Directive, error) {
		impact := l.PlanPayroll - s.Row.Actual
		delta := (l.Sales - s.Row.Actual) - (l.PlanSales - l.PlanPayroll)
		want := explanation{s.Row.Row, impact, delta}
		req := s.Next.Clone()
		prompt := fmt.Sprintf("Укажи источник ФОТ, вклад ФОТ %d и отклонение прибыли %d в копейках.", impact, delta)
		req.Messages = append(req.Messages, prompty.NewUserMessage(prompt))
		got, err := prompty.ExecuteWithStructuredOutput[explanation](ctx, inv, req)
		if err != nil {
			return s, flowy.End(), err
		}
		approved, err := verify(ctx, want, *got)
		if err != nil {
			return s, flowy.End(), err
		}
		if err := ctx.Err(); err != nil {
			return s, flowy.End(), err
		}
		return s, flowy.Effect(flowy.End(), approved), nil
	}).AddEdge("read", "explain").AllowNoOutgoingRoute("explain").SetEntryPoint("read")
	compiled, err := graph.Compile()
	if err != nil {
		return explanation{}, err
	}
	r, err := compiled.NewRunner(nil).Start(ctx, l.Month, state{})
	if err != nil {
		return explanation{}, err
	}
	if r.Status != flowy.RunStatusCompleted || len(r.Effects) != 1 {
		return explanation{}, fmt.Errorf("status %s, effects %d", r.Status, len(r.Effects))
	}
	return r.Effects[0], nil
}
