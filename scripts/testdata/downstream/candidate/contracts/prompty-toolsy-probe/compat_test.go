package compat

import (
	"context"
	"errors"
	"fmt"
	p "github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
	t "github.com/skosovsky/toolsy"
	"testing"
)

type fakeModel struct {
	calls   []p.ContentPart
	invoked *int
}

func (m fakeModel) Execute(context.Context, *p.PromptExecution) (*p.Response, error) {
	if m.invoked != nil {
		*m.invoked++
	}
	return p.NewResponse(m.calls), nil
}
func (m fakeModel) ExecuteStream(context.Context, *p.PromptExecution, p.StreamMode) *p.Stream {
	panic("unused")
}

type args struct {
	ID int64 `json:"id"`
}
type toolPort struct {
	*dispatch.Bridge
	ext      *t.Extractor[args]
	outcomes []t.ToolOutcome
}

func (b *toolPort) ValidateToolCall(name, raw string) error {
	_, err := b.ext.ParseAndValidate([]byte(raw))
	return err
}

func run(ctx context.Context, model fakeModel, req *p.PromptExecution, b *toolPort) (*p.PromptExecution, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	resp, err := model.Execute(ctx, req)
	if err != nil {
		return nil, err
	}
	var ids []dispatch.Identity
	for i, part := range resp.Content {
		call := part.(p.ToolCallPart)
		ids = append(ids, dispatch.Identity{CallID: call.ID, OperationID: fmt.Sprintf("op-%d", i), AttemptID: fmt.Sprintf("try-%d", i), ActivityID: fmt.Sprintf("activity-%d", i)})
	}
	batch, err := b.Admit(ctx, req, resp, nil, ids)
	if err != nil {
		return nil, err
	}
	if err = batch.Run(ctx); err != nil {
		return nil, err
	}
	return batch.Execution()
}

type rawTool struct {
	name  string
	calls *[]string
	mode  string
}

func (x rawTool) Manifest() t.ToolManifest {
	return t.ToolManifest{Name: x.name, Parameters: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}}, "required": []string{"id"}}}
}
func (x rawTool) Execute(ctx context.Context, env *t.RunEnv, in t.ToolInput, yield func(t.Chunk) error) error {
	*x.calls = append(*x.calls, in.CallID)
	if x.mode == "pause" {
		return t.YieldControl(yield, &t.PauseSignal{Reason: "approve"})
	}
	if x.mode == "business" {
		return t.NewValidationError("rejected")
	}
	return yield(t.Chunk{Event: t.EventResult, Data: in.ArgsJSON, MimeType: t.MimeTypeJSON})
}
func setup(tst *testing.T, tools ...t.Tool) (*toolPort, *p.PromptExecution) {
	tst.Helper()
	reg, err := t.NewRegistryBuilder(t.WithOnAfterExecute(dispatch.ObserveExecution)).Use(dispatch.MapBusinessErrors).Add(tools...).Build()
	if err != nil {
		tst.Fatal(err)
	}
	var allowed []string
	for _, tool := range tools {
		allowed = append(allowed, tool.Manifest().Name)
	}
	view, err := reg.View(t.RegistryViewSpec{ToolNames: allowed})
	if err != nil {
		tst.Fatal(err)
	}
	ext, err := t.NewExtractor[args](false)
	if err != nil {
		tst.Fatal(err)
	}
	host := &toolPort{ext: ext}
	id := view.Snapshot().ID
	host.Bridge, err = dispatch.New(tst.Context(), view, dispatch.Config{
		Destination: p.ProfileIdentity{Provider: "fixture", Endpoint: "https://fixture.invalid", Model: "model"},
		Access:      func(context.Context) (dispatch.Grant, error) { return dispatch.Grant{Names: allowed, ViewID: id}, nil },
		Validator:   host,
		Record: func(_ context.Context, _ dispatch.Identity, out t.ToolOutcome, _ error) error {
			host.outcomes = append(host.outcomes, out)
			return nil
		},
	})
	if err != nil {
		tst.Fatal(err)
	}
	req, err := host.Request(tst.Context(), p.SimplePrompt("fixture"))
	if err != nil {
		tst.Fatal(err)
	}
	return host, req
}
func TestSchemaNumberRoundtrip(tst *testing.T) {
	var got int64
	tool, err := t.NewTool[args, args]("lookup", "lookup", func(_ context.Context, _ *t.RunEnv, a args) (args, error) { got = a.ID; return a, nil })
	if err != nil {
		tst.Fatal(err)
	}
	bridge, exec := setup(tst, tool)
	out, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "native-1", Name: "lookup", Args: `{"id":9007199254740993}`}}}, exec, bridge)
	if err != nil {
		tst.Fatal(err)
	}
	if got != 9007199254740993 {
		tst.Fatal(got)
	}
	part := out.Messages[len(out.Messages)-1].Content[0].(p.ToolResultPart)
	tst.Logf("result: %+v", part)
	if part.IsError {
		tst.Fatal(part)
	}
}
func TestBatchValidationAndCancellation(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"lookup", &calls, ""})
	_, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "1", Name: "lookup", Args: `{"id":1}`}, p.ToolCallPart{ID: "2", Name: "lookup", Args: `{"id":"bad"}`}}}, exec, bridge)
	if err == nil || len(calls) != 0 {
		tst.Fatalf("error=%v effects=%v", err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	models := 0
	_, err = run(ctx, fakeModel{invoked: &models}, exec, bridge)
	if !errors.Is(err, context.Canceled) || models != 0 {
		tst.Fatalf("error=%v calls=%d", err, models)
	}
}
func TestPortPreservesCallID(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"lookup", &calls, ""})
	_, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "native-1", Name: "lookup", Args: `{"id":1}`}}}, exec, bridge)
	if err != nil {
		tst.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != "native-1" {
		tst.Fatal(calls)
	}

}
func TestPauseStopsNextTool(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"pause", &calls, "pause"}, rawTool{"write", &calls, ""})
	out, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "p", Name: "pause", Args: `{"id":1}`}, p.ToolCallPart{ID: "w", Name: "write", Args: `{"id":2}`}}}, exec, bridge)
	if !errors.Is(err, t.ErrPause) || len(calls) != 1 || out != nil {
		tst.Fatalf("error=%v calls=%v", err, calls)
	}
	if len(bridge.outcomes[0].Controls) != 1 {
		tst.Fatal("control lost at toolsy boundary")
	}

}
func TestUnmappedBusinessFailureStops(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"lookup", &calls, "business"})
	out, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "b", Name: "lookup", Args: `{"id":1}`}}}, exec, bridge)
	if err == nil || out != nil {
		tst.Fatalf("error=%v", err)
	}
	if bridge.outcomes[0].ExecutionError == nil {
		tst.Fatal("missing business error")
	}
}
func TestUnknownToolScopeFailsBeforeEffects(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"lookup", &calls, ""})
	_, err := run(context.Background(), fakeModel{calls: []p.ContentPart{p.ToolCallPart{ID: "u", Name: "admin", Args: `{"id":1}`}}}, exec, bridge)
	if !errors.Is(err, p.ErrToolScope) || len(calls) != 0 {
		tst.Fatalf("error=%v effects=%v", err, calls)
	}
}
func TestHostOwnedDispatchPreservesIdentityAndStopsControl(tst *testing.T) {
	calls := []string{}
	bridge, exec := setup(tst, rawTool{"pause", &calls, "pause"}, rawTool{"write", &calls, ""})
	response := p.NewResponse([]p.ContentPart{p.ToolCallPart{ID: "native-p", Name: "pause", Args: `{"id":1}`}, p.ToolCallPart{ID: "native-w", Name: "write", Args: `{"id":2}`}})
	// Act
	_, err := run(tst.Context(), fakeModel{calls: response.Content}, exec, bridge)
	// Assert
	if !errors.Is(err, t.ErrPause) || len(calls) != 1 || calls[0] != "native-p" || len(bridge.outcomes) != 1 || len(bridge.outcomes[0].Controls) != 1 {
		tst.Fatalf("calls=%v cause=%v", calls, err)
	}
}
