package lifecycleprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/skosovsky/flowy"
	"github.com/skosovsky/flowy/checkpoint"
	"github.com/skosovsky/flowy/testutil"
	"github.com/skosovsky/prompty"
	"github.com/skosovsky/toolsy"
	"testing"
	"time"
)

type state struct {
	CallID      string
	Name        string
	Args        string
	OperationID string
	Result      []byte
}
type recordingStore struct {
	toolsy.OperationStore
	binding toolsy.OperationBinding
}

func (s *recordingStore) Claim(ctx context.Context, c toolsy.OperationClaim) (toolsy.ClaimResult, error) {
	s.binding = c.Binding
	return s.OperationStore.Claim(ctx, c)
}

func TestFlowyReconcilesCommittedToolsyOutcomeAfterLostDelivery(t *testing.T) {
	// Arrange: host stores provider identity separately from logical operation identity.
	ctx := context.Background()
	calls := 0
	var activityID string
	opstore := &recordingStore{OperationStore: toolsy.NewMemoryOperationStore()}
	lost := errors.New("lost delivery after confirmed tool result")
	b := flowy.NewGraph[state, flowy.NoEffect](func(_, u state) state { return u })
	b.AddNode("write", func(ctx context.Context, s state) (state, flowy.Directive, error) {
		out, err := flowy.CallActivity(ctx, flowy.ActivityRequest{Key: s.CallID, Implementation: "write-v1", Input: []byte(s.Args), Dispatch: func(ctx context.Context, inv flowy.ActivityInvocation) ([]byte, error) {
			activityID = inv.Identity
			p, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{Store: opstore, Prepare: func(context.Context, toolsy.PreparedCall) (toolsy.OperationIntent, error) {
				return toolsy.OperationIntent{Namespace: "test", Scope: "tenant", Subject: "user", OperationID: "trusted-op-17", PolicyFingerprint: "p1", CanonicalDigest: "host", CanonicalRules: "v1", DownstreamKey: "service-17", AttemptID: fmt.Sprint(inv.Attempt), DisplayJSON: json.RawMessage(`{}`)}, nil
			}, Codec: toolsy.JSONResultCodec[string, string]{}, Issuer: "host", Clock: time.Now, Lease: time.Minute})
			if err != nil {
				return nil, err
			}
			err = p.ExecutePrepared(ctx, toolsy.PreparedCall{Manifest: toolsy.ToolManifest{Name: s.Name}, Input: toolsy.ToolInput{CallID: s.CallID, ArgsJSON: []byte(s.Args)}}, func(yield func(toolsy.Chunk) error) error {
				calls++
				return yield(toolsy.Chunk{Event: toolsy.EventResult, Data: []byte(`"confirmed"`), MimeType: toolsy.MimeTypeJSON, TypedResult: "confirmed"})
			}, func(toolsy.Chunk) error { return lost })
			return nil, err
		}, Reconcile: func(ctx context.Context, r flowy.ActivityRecord) ([]byte, error) {
			if r.Identity != activityID || r.Identity == opstore.binding.OperationID {
				return nil, errors.New("lost identity")
			}
			record, ok, err := opstore.Inspect(ctx, opstore.binding)
			if err != nil {
				return nil, err
			}
			if !ok || record.State != toolsy.OperationCompleted {
				return nil, flowy.ErrActivityUnknown
			}
			return record.Result, nil
		}})
		if err != nil {
			return s, flowy.Fail("tool"), err
		}
		s.OperationID = opstore.binding.OperationID
		s.Result = out.Payload
		return s, flowy.End(), nil
	}).AllowNoOutgoingRoute("write").SetEntryPoint("write")
	graph, err := b.Compile()
	if err != nil {
		t.Fatal(err)
	}
	runner, err := flowy.NewDurableRunner(graph, testutil.NewMemoryExecutionStore(nil), flowy.ExecutionDescriptor{GraphID: "probe", GraphRevision: "v1", StateCodec: "json-v1", EffectsCodec: "json-v1", ExecutionContract: "sync", ReplayPolicy: flowy.StepReplayPolicy{Label: "safe-activities", Mode: flowy.StepReplaySafe}}, checkpoint.JSONSerializer[state]{}, checkpoint.JSONSerializer[[]flowy.NoEffect]{}, flowy.DurableOptions{Owner: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	// Act: the tool commits, but outer activity gets no result; resume reconciles.
	first, err := runner.Start(ctx, "run", state{CallID: "provider-call-17", Name: "write", Args: `{}`})
	if !errors.Is(err, lost) || first == nil {
		t.Fatalf("first: %v %+v", err, first)
	}
	second, err := runner.Resume(ctx, first.ResumeToken)
	// Assert: no second effect and both identity layers remain independently available.
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || second.State.CallID != "provider-call-17" || second.State.OperationID == "" || len(second.State.Result) == 0 {
		t.Fatalf("calls=%d state=%+v", calls, second.State)
	}
	t.Logf("effects=%d provider_call=%s operation=%s result_bytes=%d", calls, second.State.CallID, second.State.OperationID, len(second.State.Result))
}

type model struct{}

func (model) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	return prompty.NewResponse([]prompty.ContentPart{prompty.ToolCallPart{ID: "provider-A", Name: "write", Args: `{}`}, prompty.ToolCallPart{ID: "provider-B", Name: "write", Args: `{}`}}), nil
}
func (model) ExecuteStream(context.Context, *prompty.PromptExecution, prompty.StreamMode) *prompty.Stream {
	return nil
}

type tools struct{ calls int }

func (*tools) ValidateToolCall(string, string) error { return nil }
func (p *tools) InvokeTool(context.Context, string, string) (json.RawMessage, error) {
	p.calls++
	if p.calls == 1 {
		return nil, &toolsy.PendingApprovalError{Challenge: toolsy.ApprovalChallenge{Binding: toolsy.OperationBinding{OperationID: "host-operation"}, DisplayJSON: json.RawMessage(`{}`)}}
	}
	return json.RawMessage(`"second admitted call"`), nil
}
func TestHostStopsOnFirstPendingApproval(t *testing.T) {
	// Arrange: identical args but distinct provider calls, first requires approval.
	exec := prompty.SimplePrompt("probe")
	exec.Tools = []prompty.ToolDefinition{{Name: "write", Parameters: prompty.JSONDocument(`{"type":"object"}`)}}
	port := &tools{}
	// Act.
	response, err := (model{}).Execute(t.Context(), exec)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := prompty.AdmitToolCalls(t.Context(), exec, response, port)
	if err != nil || len(calls) != 2 {
		t.Fatal(err)
	}
	for _, call := range calls {
		if _, err = port.InvokeTool(t.Context(), call.Name, call.Args); err != nil {
			break
		}
	}
	// Assert
	var pending *toolsy.PendingApprovalError
	if port.calls != 1 || !errors.As(err, &pending) || !errors.Is(err, toolsy.ErrPause) {
		t.Fatalf("calls=%d cause=%v", port.calls, err)
	}
}
