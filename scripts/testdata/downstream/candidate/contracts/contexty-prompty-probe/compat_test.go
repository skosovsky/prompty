package compat_test

import (
	"context"
	"encoding/json"
	"errors"
	c "github.com/skosovsky/contexty"
	"github.com/skosovsky/contexty/integration/chat"
	p "github.com/skosovsky/prompty"
	"iter"
	"reflect"
	"testing"
	"time"
)

func bridge(ms []c.Message) ([]p.ChatMessage, error) {
	mapper := chat.NewMapper(p.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"})
	records, err := mapper.Export(ms, nil, time.Now())
	if err != nil {
		return nil, err
	}
	out := make([]p.ChatMessage, len(records))
	for i, record := range records {
		out[i] = record.Message
	}
	return out, nil
}
func TestCompileBridgeToolRoundOwnershipCancel(t *testing.T) {
	// Arrange.
	arg := json.RawMessage(`{"n":9007199254740993}`)
	input := []c.Message{{ID: "u", Role: c.RoleUser, Parts: []c.ContentPart{c.TextPart{Text: "question"}}}, {ID: "a", Role: c.RoleAssistant, Parts: []c.ContentPart{c.ToolCallPart{ID: "call", Name: "lookup", Arguments: c.ToolPayload{Data: arg}}}}, {ID: "r", Role: c.RoleTool, Parts: []c.ContentPart{c.ToolResultPart{ToolCallID: "call", Name: "lookup", Payload: c.JSONPayload(`{"ok":true}`)}}}}
	e := c.NewEngine()
	// Act.
	got, err := e.CompileSnapshot(context.Background(), c.CompileRequest{History: input})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bridge(got.Payload.History); !errors.Is(err, chat.ErrUnsupported) {
		t.Fatalf("structured payload silently flattened: %v", err)
	}
	// Only this host can choose a text representation for the validated result.
	result := input[2].Parts[0].(c.ToolResultPart)
	if !json.Valid(result.Payload.Data) {
		t.Fatal("invalid tool data")
	}
	result.Payload = c.ToolPayload{Text: string(result.Payload.Data)}
	input[2].Parts[0] = result
	got, err = e.CompileSnapshot(t.Context(), c.CompileRequest{History: input})
	if err != nil {
		t.Fatal(err)
	}
	messages, err := bridge(got.Payload.History)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := p.MarshalExecution(&p.PromptExecution{Messages: messages}, p.WirePolicy{State: p.StatePreserve})
	if err != nil {
		t.Fatal(err)
	}
	back, err := p.UnmarshalExecution(wire)
	if err != nil {
		t.Fatal(err)
	}
	// Assert order, linkage, exact JSON numbers and owned snapshots.
	if len(back.Messages) != 3 || back.Messages[1].Content[0].(p.ToolCallPart).Args != string(arg) || back.Messages[2].Content[0].(p.ToolResultPart).ToolCallID != "call" || back.Messages[2].Content[0].(p.ToolResultPart).Content[0].(p.TextPart).Text != `{"ok":true}` {
		t.Fatal(back.Messages)
	}
	arg[0] = 'x'
	if got.Payload.History[1].Parts[0].(c.ToolCallPart).Arguments.Data[0] != '{' {
		t.Fatal("alias")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = e.CompileSnapshot(ctx, c.CompileRequest{History: input})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
}
func TestDeveloperRoleCompile(t *testing.T) {
	m := c.TextMessage(c.Role(p.RoleDeveloper), "developer rule")
	m.ID = "dev"
	got, err := c.NewEngine().CompileSnapshot(context.Background(), c.CompileRequest{System: []c.Message{m}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Payload.System[0].Role != c.Role(p.RoleDeveloper) {
		t.Fatal("role changed")
	}
}
func TestStreamFinalToHistory(t *testing.T) {
	stream := p.NewStream(context.Background(), p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(y func(*p.ResponseChunk, error) bool) {
			if !y(&p.ResponseChunk{Kind: p.StreamDelta, Identity: p.StreamIdentity{PartIDs: []string{"answer"}}, Content: []p.ContentPart{p.TextPart{Text: "answer"}}}, nil) {
				return
			}
			y(&p.ResponseChunk{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted}, nil)
		}
	})
	var terminal *p.Response
	for event, err := range stream.Events() {
		if err != nil {
			t.Fatal(err)
		}
		if event.Result != nil {
			terminal = event.Result
		}
	}
	if terminal == nil {
		t.Fatal("no final")
	}
	m, err := terminal.AssistantMessage()
	if err != nil {
		t.Fatal(err)
	}
	cm := c.TextMessage(c.Role(m.Role), m.Content[0].(p.TextPart).Text)
	cm.ID = "answer"
	got, err := c.NewEngine().CompileSnapshot(context.Background(), c.CompileRequest{History: []c.Message{cm}})
	if err != nil {
		t.Fatal(err)
	}
	mapped, err := bridge(got.Payload.History)
	if err != nil || !reflect.DeepEqual(mapped[0].Content, m.Content) {
		t.Fatalf("%v %v", mapped, err)
	}
}
func TestReasoningHasNoDirectSemanticPart(t *testing.T) {
	response := p.NewResponse([]p.ContentPart{p.ReasoningPart{Text: "summary"}, p.TextPart{Text: "answer"}})
	message, err := response.AssistantMessage()
	if err != nil {
		t.Fatal(err)
	}
	// The provider wire retains distinct kinds. Mapping both to TextPart would lose them.
	wire, err := p.MarshalExecution(&p.PromptExecution{Messages: []p.ChatMessage{message}}, p.WirePolicy{State: p.StatePreserve})
	if err != nil {
		t.Fatal(err)
	}
	if wire.Messages[0].Content[0].Type != p.ContentPartWireReasoning {
		t.Fatal("reasoning lost")
	}
}

type opaqueExecution struct {
	Wire p.PromptExecutionWire `json:"wire"`
}

func (opaqueExecution) ExtensionType() string { return "host.prompty-wire" }
func (v opaqueExecution) CloneExtension() c.Extension {
	b, _ := json.Marshal(v)
	var out opaqueExecution
	_ = json.Unmarshal(b, &out)
	return out
}
func TestOpaqueProviderWireCheckpoint(t *testing.T) {
	// Arrange a signed reasoning + text response; host stores full canonical envelope, not text-only.
	response := p.NewResponse([]p.ContentPart{p.ReasoningPart{Text: "summary"}, p.TextPart{Text: "answer"}})
	response.ProviderState = []p.PartState{{PartIndex: 0, Envelope: p.ProviderEnvelope{Format: p.ProviderStateFormat, Scope: p.ProfileIdentity{Provider: "fixture", Endpoint: "https://fixture.invalid", Model: "m"}, Codec: "fixture/v1", Payload: []byte{0, 255, 7}, Required: true}}}
	message, err := response.AssistantMessage()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := p.MarshalExecution(&p.PromptExecution{Messages: []p.ChatMessage{message}}, p.WirePolicy{State: p.StatePreserve})
	if err != nil {
		t.Fatal(err)
	}
	codecID := c.Descriptor{ID: "host.prompty-wire", Revision: "v1"}
	profile := c.Descriptor{ID: "fixture/model", Revision: "1"}
	reg := c.NewExtensionRegistry()
	reg.RegisterOpaquePayload("host.prompty-wire", codecID, func(raw []byte) (c.Extension, error) {
		var v opaqueExecution
		err := json.Unmarshal(raw, &v)
		return v, err
	})
	cm := c.TextMessage(c.RoleAssistant, "answer")
	cm.ID = "a"
	cm.Extensions = []c.Extension{c.OpaqueState{ID: "state", Codec: codecID, Payload: opaqueExecution{Wire: wire}, Placement: c.OpaquePlacement{AfterPart: 0}, Binding: c.OpaqueBinding{Profile: profile}}}
	// Act: persist/restore through public polymorphic codec.
	codec := c.MessageCodec{Provenance: c.DefaultProvenanceRegistry(), Extensions: reg}
	raw, err := c.MarshalMessageJSON(cm, codec)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := c.UnmarshalMessageJSON(raw, codec)
	if err != nil {
		t.Fatal(err)
	}
	state := restored.Extensions[0].(c.OpaqueState)
	exec, err := p.UnmarshalExecution(state.Payload.(opaqueExecution).Wire)
	if err != nil {
		t.Fatal(err)
	}
	// Assert full distinct-part order and opaque bytes survive. Host must revalidate binding before dispatch.
	if !reflect.DeepEqual(exec.Messages[0].ProviderState, message.ProviderState) || !reflect.DeepEqual(exec.Messages[0].Content, message.Content) {
		t.Fatal("lossy bridge")
	}
	if err = c.ValidateOpaqueState([]c.Message{restored}, c.JSONSerializer{Provenance: codec.Provenance, Extensions: reg}, profile); err != nil {
		t.Fatal(err)
	}
	_, err = c.NewEngine().CompileSnapshot(context.Background(), c.CompileRequest{History: []c.Message{restored}})
	if !errors.Is(err, c.ErrMissingOpaqueStatePolicy) {
		t.Fatalf("missing policy must fail closed: %v", err)
	}
}

func TestBYOTRequiresExplicitHistoryBridge(t *testing.T) {
	// Different semantic AST types are intentionally not interchangeable.
	_, err := p.PlanInputFrom(struct{ History []c.Message }{History: []c.Message{c.TextMessage(c.RoleUser, "hello")}})
	if !errors.Is(err, p.ErrInvalidPayload) {
		t.Fatalf("unmapped history should fail: %v", err)
	}
	user := c.TextMessage(c.RoleUser, "hello")
	user.ID = "u"
	messages, err := bridge([]c.Message{user})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.PlanInputFrom(struct{ History []p.ChatMessage }{History: messages})
	if err != nil {
		t.Fatal(err)
	}
}
func TestDeveloperRoleOutputPolicyBoundary(t *testing.T) {
	m := c.TextMessage(c.Role(p.RoleDeveloper), "developer rule")
	m.ID = "dev"
	e := c.NewEngine(c.WithOutputPolicy(c.OutputPolicy{Identity: c.Descriptor{ID: "host/identity", Revision: "1"}, Project: func(_ context.Context, in c.OutputPolicyInput) (c.AbstractPayload, error) { return in.Payload, nil }}))
	// Act.
	got, err := e.CompileSnapshot(t.Context(), c.CompileRequest{System: []c.Message{m}})
	// Assert.
	if err != nil {
		t.Fatal(err)
	}
	messages, err := bridge(got.Payload.System)
	if err != nil || len(messages) != 1 || messages[0].Role != p.RoleDeveloper {
		t.Fatalf("developer role lost: %+v %v", messages, err)
	}
	m.Role = c.Role("unknown")
	if _, err = bridge([]c.Message{m}); err == nil {
		t.Fatal("mapper projected unknown role")
	}
	_, err = e.CompileSnapshot(t.Context(), c.CompileRequest{System: []c.Message{m}})
	if !errors.Is(err, c.ErrInvalidRole) {
		t.Fatalf("unknown role accepted: %v", err)
	}
}
