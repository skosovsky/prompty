package compat_test

import (
	"bytes"
	"encoding/json"
	"testing"

	c "github.com/skosovsky/contexty"
	p "github.com/skosovsky/prompty"
)

func TestSecondTurnExecutionPersistence(t *testing.T) {
	for _, safe := range []bool{false, true} {
		// Arrange
		store := c.NewMemoryConversationStateStore()
		e := c.NewEngine(c.WithStateStore(store), c.WithConversationID("chat"))
		turn := c.NewCurrentTurn(c.TextMessage(c.RoleUser, "RAW-MARKER")).WithPromptSafe(c.TextMessage(c.RoleUser, "clean"))
		if safe {
			turn = turn.WithPersistence(c.CurrentTurnPersistPromptSafe)
		}
		first, err := e.Compile(t.Context(), c.CompileRequest{TurnID: "t1", CurrentTurn: &turn, IdentityPolicy: c.NewStableMessageIdentityPolicy("chat"), RequireDurableIdentity: true})
		if err != nil || first.Payload.History[0].TextContent() != "clean" {
			t.Fatal(err)
		}
		state, err := first.DerivePersistenceState(c.DefaultJSONSerializer(), c.Descriptor{})
		if err != nil {
			t.Fatal(err)
		}
		if err = store.CommitState(t.Context(), "chat", first.NormalizedSnapshot.Version(), c.ConversationDelta{Operation: c.DeltaReplaceSegment, Segment: c.SegmentHistory, Messages: state.Segment(c.SegmentHistory)}); err != nil {
			t.Fatal(err)
		}
		// Act
		next := c.NewCurrentTurn(c.TextMessage(c.RoleUser, "next"))
		second, err := e.Compile(t.Context(), c.CompileRequest{TurnID: "t2", CurrentTurn: &next, IdentityPolicy: c.NewStableMessageIdentityPolicy("chat"), RequireDurableIdentity: true})
		// Assert: application wants every provider-facing turn redacted.
		if err != nil {
			t.Fatal(err)
		}
		history := second.Payload.History
		if !safe {
			if len(history) == 0 || history[0].TextContent() != "RAW-MARKER" {
				t.Fatal("read policy not exercised")
			}
			history[0].Parts = []c.ContentPart{c.TextPart{Text: "clean"}}
		}
		messages, err := bridge(history)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := p.MarshalExecution(&p.PromptExecution{Messages: messages}, p.WirePolicy{State: p.StatePreserve})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		exposed := bytes.Contains(raw, []byte("RAW-MARKER"))
		t.Logf("persist safe=%v synthetic marker in execution=%v", safe, exposed)
		if exposed || !bytes.Contains(raw, []byte("clean")) {
			t.Fatal("unexpected second turn")
		}
	}
}
