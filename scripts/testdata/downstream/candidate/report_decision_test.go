package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/skosovsky/flowy"
	"github.com/skosovsky/flowy/testutil"
	"github.com/skosovsky/prompty"
	"github.com/stretchr/testify/require"
)

type financeModel struct {
	calls   int
	outcome prompty.Outcome
	body    string
}

func (m *financeModel) Execute(ctx context.Context, r *prompty.PromptExecution) (*prompty.Response, error) {
	m.calls++
	if len(r.Tools) > 0 || r.ResponseFormat == nil {
		return nil, errMismatch
	}
	return &prompty.Response{Outcome: m.outcome, Content: []prompty.ContentPart{prompty.TextPart{Text: m.body}}}, ctx.Err()
}

func TestDecisionRestart(t *testing.T) {
	ctx := t.Context()
	const thread = "october-revision-2" // This single-owner fixture never reuses thread IDs.
	cp := testutil.NewMemoryCheckpointer[accounts, explanation]()
	model := &financeModel{outcome: prompty.OutcomeCompleted, body: `{"row":"wages:oct:r3","payroll_impact":-2000,"profit_delta":3000}`}
	host := &finance{model: model, cp: cp, authorized: "2026-10"}
	if file := os.Getenv("PROMPTY_MISSING_PAYROLL"); file != "" {
		// Arrange. The source is known, but the payroll entry is absent.
		start := accounts{Month: "2026-10", Version: 2, Sales: 105000, Forecast: 120000}
		decision, err := host.begin(ctx, thread, start)
		require.NoError(t, err)
		require.NotNil(t, decision.Question)
		require.Nil(t, decision.Report)
		require.Zero(t, model.calls)
		snapshot, _, err := cp.Load(ctx, thread)
		require.NoError(t, err)
		data, err := json.Marshal(snapshot)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(file, data, 0600))
		return
	}
	// Arrange a real restart with only the flowy snapshot transferred.
	file := filepath.Join(t.TempDir(), "waiting")
	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestDecisionRestart$")
	cmd.Env = append(os.Environ(), "PROMPTY_MISSING_PAYROLL="+file)
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", data)
	data, err = os.ReadFile(file)
	require.NoError(t, err)
	var snapshot flowy.Snapshot[accounts, explanation]
	require.NoError(t, json.Unmarshal(data, &snapshot))
	revision, err := cp.Save(ctx, 0, snapshot)
	require.NoError(t, err)
	require.Equal(t, snapshot.Revision, revision)
	token := flowy.ResumeToken{ThreadID: thread, SnapshotRevision: revision}
	answer := clarification{Month: "2026-10", Version: 2, Token: token, Actual: 22000}
	// Act. Invalid replies leave the original wait intact.
	for _, bad := range []clarification{
		{Month: "2026-09", Version: 2, Token: token, Actual: 22000},
		{Month: answer.Month, Version: 1, Token: token, Actual: 22000},
		{Month: answer.Month, Version: 2, Token: flowy.ResumeToken{ThreadID: thread, SnapshotRevision: revision + 1}},
	} {
		_, err = host.answer(ctx, bad)
		require.Error(t, err)
	}
	require.Zero(t, model.calls)
	got, err := host.answer(ctx, answer)
	require.NoError(t, err)
	repeated, err := host.answer(ctx, answer)
	// Assert.
	require.ErrorIs(t, err, flowy.ErrThreadNotFound)
	require.Nil(t, repeated.Report)
	require.Nil(t, got.Question)
	require.Equal(t, &explanation{"wages:oct:r3", -2000, 3000}, got.Report)
	require.Equal(t, 1, host.calculations)
	require.Equal(t, 1, model.calls)
}

func TestDecisionZeroAndPause(t *testing.T) {
	// Arrange.
	ctx := t.Context()
	zero := int64(0)
	s := accounts{Month: "2026-10", Version: 3, Sales: 105000, Payroll: &zero}
	before := s.actualProfit()
	s.Forecast = 999999
	require.Equal(t, before, s.actualProfit())
	require.Equal(t, int64(105000), before)
	for _, mode := range []prompty.Outcome{prompty.OutcomePaused, prompty.OutcomeCompleted} {
		model := &financeModel{outcome: mode, body: `{"row":"wages:oct:r3","payroll_impact":20000,"profit_delta":25000}`}
		host := finance{model: model, cp: testutil.NewMemoryCheckpointer[accounts, explanation](), authorized: s.Month}
		// Act.
		got, err := host.begin(ctx, "zero", s)
		// Assert. Provider pause cannot manufacture a host question.
		require.Equal(t, 1, model.calls)
		require.Nil(t, got.Question)
		if mode == prompty.OutcomePaused {
			require.Error(t, err)
			require.Nil(t, got.Report)
		} else {
			require.NoError(t, err)
			require.NotNil(t, got.Report)
		}
	}
	require.Error(t, (Decision{}).Validate())
	require.Error(t, (Decision{Question: &question{}, Report: &explanation{}}).Validate())
}

// One serialized fixture owner. flowy owns suspension and the resume token.
type finance struct {
	model        prompty.SyncInvoker
	cp           flowy.Checkpointer[accounts, explanation]
	authorized   string
	calculations int
}
type accounts struct {
	Month           string
	Version         int
	Sales, Forecast int64
	Payroll         *int64
}

func (s accounts) actualProfit() int64 { return s.Sales - *s.Payroll }

type question struct {
	Month   string
	Version int
	Token   flowy.ResumeToken
}
type clarification struct {
	Month   string
	Version int
	Token   flowy.ResumeToken
	Actual  int64
}
type Decision struct {
	Question *question    `json:"question,omitempty"`
	Report   *explanation `json:"report,omitempty"`
}

func (d Decision) Validate() error {
	if (d.Question == nil) == (d.Report == nil) {
		return errors.New("expected exactly one question or report")
	}
	return nil
}

func (f *finance) node(ctx context.Context, s accounts) (accounts, flowy.Directive, error) {
	if s.Month != f.authorized || s.Month != "2026-10" {
		return s, flowy.End(), errPeriod
	}
	if s.Payroll == nil {
		return s, flowy.Suspend("missing payroll"), nil
	}
	f.calculations++
	want := explanation{Row: fmt.Sprintf("wages:oct:r%d", s.Version), PayrollImpact: 20000 - *s.Payroll, ProfitDelta: s.actualProfit() - 80000}
	req := prompty.SimplePrompt(fmt.Sprintf("Explain verified figures %s %d %d", want.Row, want.PayrollImpact, want.ProfitDelta))
	got, err := prompty.ExecuteWithStructuredOutput[explanation](ctx, f.model, req)
	if err != nil {
		return s, flowy.End(), err
	}
	if _, err = verify(ctx, want, *got); err != nil {
		return s, flowy.End(), err
	}
	return s, flowy.Effect(flowy.End(), want), nil
}
func (f *finance) runner() (flowy.Runner[accounts, explanation], error) {
	g, err := flowy.NewGraph[accounts, explanation](func(_, update accounts) accounts { return update }).
		AddNode("payroll", f.node).AllowNoOutgoingRoute("payroll").SetEntryPoint("payroll").Compile(flowy.WithDeleteOnSuccess(true))
	if err != nil {
		return nil, err
	}
	return g.NewRunner(f.cp), nil
}
func decide(r *flowy.RunResult[accounts, explanation], err error) (Decision, error) {
	if err != nil {
		return Decision{}, err
	}
	var d Decision
	switch {
	case r.Status == flowy.RunStatusSuspended && r.State.Payroll == nil && len(r.Effects) == 0:
		d.Question = &question{r.State.Month, r.State.Version, r.ResumeToken}
	case r.Status == flowy.RunStatusCompleted && len(r.Effects) == 1:
		d.Report = &r.Effects[0]
	}
	return d, d.Validate()
}
func (f *finance) begin(ctx context.Context, thread string, s accounts) (Decision, error) {
	runner, err := f.runner()
	if err != nil {
		return Decision{}, err
	}
	return decide(runner.Start(ctx, thread, s))
}
func (f *finance) answer(ctx context.Context, a clarification) (Decision, error) {
	snapshot, revision, err := f.cp.Load(ctx, a.Token.ThreadID)
	if err != nil {
		return Decision{}, err
	}
	s := snapshot.State
	if a.Month != f.authorized || a.Month != s.Month || a.Version != s.Version || revision != a.Token.SnapshotRevision || s.Payroll != nil {
		return Decision{}, errPeriod
	}
	runner, err := f.runner()
	if err != nil {
		return Decision{}, err
	}
	overlay := flowy.WithStateOverlay[accounts, explanation](accounts{Payroll: &a.Actual}, func(base, reply accounts) accounts {
		base.Payroll = reply.Payroll
		base.Version++
		return base
	})
	return decide(runner.Resume(ctx, a.Token, overlay))
}
