package consumer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/skosovsky/prompty"
)

const valid = `{"row":"wages:oct:r3","payroll_impact":-2000,"profit_delta":3000}`

type script struct {
	name         string
	args, answer string
	outcome      prompty.Outcome
	wantErr      error
	reads, turns int
}

type fake struct {
	spec   script
	turns  int
	cancel context.CancelFunc
}

func (*fake) ExecuteStream(context.Context, *prompty.PromptExecution, prompty.StreamMode) *prompty.Stream {
	panic("unexpected stream")
}

func (f *fake) Execute(ctx context.Context, req *prompty.PromptExecution) (*prompty.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.turns++
	switch f.turns {
	case 1:
		if len(req.Tools) != 1 || req.Tools[0].Name != "payroll" || !strings.Contains(string(req.Tools[0].Parameters), "month") {
			return nil, errors.New("bad schema")
		}
		call := prompty.ToolCallPart{ID: "req-42", Name: "payroll", Args: `{"month":"2026-10"}`}
		if f.spec.args != "" {
			call.Args = f.spec.args
		}
		if f.spec.name == "outside_view" {
			call.Name = "payroll_write"
		}
		resp := &prompty.Response{Outcome: prompty.OutcomeToolCalls, Content: []prompty.ContentPart{call}}
		if f.spec.name == "second_call" {
			call.ID = "req-43"
			resp.Content = append(resp.Content, call)
		}
		if f.spec.name == "cancel_before_dispatch" {
			f.cancel()
		}
		return resp, nil
	case 2:
		if req.ResponseFormat == nil || len(req.ResponseFormat.Schema) == 0 || len(req.Tools) != 0 || len(req.Messages) != 4 {
			return nil, errors.New("missing schema or unsafe second turn")
		}
		m := req.Messages
		call := m[1].Content[0].(prompty.ToolCallPart)
		result := m[2].Content[0].(prompty.ToolResultPart)
		text := result.Content[0].(prompty.TextPart).Text
		question := m[3].Content[0].(prompty.TextPart).Text
		if m[1].Role != prompty.RoleAssistant || m[2].Role != prompty.RoleTool || call.ID != "req-42" || result.ToolCallID != call.ID || result.Name != call.Name || text != `{"row":"wages:oct:r3","actual":22000}` || !strings.Contains(question, "-2000") || !strings.Contains(question, "3000") {
			return nil, errors.New("bad continuation")
		}
		if f.spec.name == "cancel_before_release" {
			f.cancel()
		}
		return &prompty.Response{Outcome: f.spec.outcome, Content: []prompty.ContentPart{prompty.TextPart{Text: f.spec.answer}}}, nil
	default:
		return nil, errors.New("unbounded loop")
	}
}

func TestReport(t *testing.T) {
	missing := errors.New("row not found")
	for _, tc := range []script{
		{"ok", "", valid, prompty.OutcomeCompleted, nil, 1, 2},
		{"missing_row", "", "", "", missing, 1, 1},
		{"outside_view", "", "", "", prompty.ErrToolScope, 0, 1},
		{"outside_period", `{"month":"2025-09"}`, "", "", errPeriod, 0, 1},
		{"second_call", "", "", "", errBatch, 0, 1},
		{"cancel_before_dispatch", "", "", "", context.Canceled, 0, 1},
		{"incomplete", "", valid, prompty.OutcomeIncomplete, prompty.ErrResponseOutcome, 1, 2},
		{"refusal", "", valid, prompty.OutcomeRefusal, prompty.ErrResponseOutcome, 1, 2},
		{"false_source", "", strings.Replace(valid, "oct", "nov", 1), prompty.OutcomeCompleted, errMismatch, 1, 2},
		{"wrong_sign", "", strings.Replace(valid, "-2000", "2000", 1), prompty.OutcomeCompleted, errMismatch, 1, 2},
		{"truncated", "", valid[:len(valid)-1], prompty.OutcomeCompleted, prompty.ErrSchemaJSONDecode, 1, 2},
		{"cancel_before_release", "", valid, prompty.OutcomeCompleted, context.Canceled, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange: +5000 sales, -2000 extra payroll, +3000 net.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			inv := &fake{spec: tc, cancel: cancel}
			l := ledger{Month: "2026-10", PlanSales: 100000, Sales: 105000, PlanPayroll: 20000}
			reads := 0
			read := func(_ context.Context, month string) (payroll, error) {
				reads++
				if tc.name == "missing_row" {
					return payroll{}, missing
				}
				if month != "2026-10" {
					return payroll{}, errors.New("wrong month read")
				}
				return payroll{"wages:oct:r3", 22000}, nil
			}

			// Act.
			got, err := runReport(ctx, l, inv, read)

			// Assert.
			if tc.wantErr == context.Canceled && !hasSaveFailure(err) {
				t.Fatal("missing save failure", err)
			}
			want := explanation{}
			if tc.wantErr == nil {
				want = explanation{"wages:oct:r3", -2000, 3000}
			}
			if !errors.Is(err, tc.wantErr) || got != want || reads != tc.reads || inv.turns != tc.turns {
				t.Fatalf("got %+v err %v reads %d turns %d; want %+v err %v reads %d turns %d", got, err, reads, inv.turns, want, tc.wantErr, tc.reads, tc.turns)
			}
			t.Logf("turns=%d reads=%d result=%+v error=%v", inv.turns, reads, got, err)
		})
	}
}
