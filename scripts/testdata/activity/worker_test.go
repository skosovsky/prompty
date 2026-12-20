package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/prompty"
	prompttools "github.com/skosovsky/prompty/integration/toolsy"
	toolsy "github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/stretchr/testify/require"
)

// All methods belong to one serial worker. A second process opens the same
// checkpoint and operation store only after the first process has exited.
type workerHost struct {
	*recoveryHost
	port
	phase, scenario string
	view            *toolsy.RegistryView
	current         prompttools.Identity
	pending         *toolsy.PendingApprovalError
	grant           string
}
type savedLink struct {
	ID      prompttools.Identity
	Runtime string
}
type observedStore struct {
	*filejournal.Store
	worker *workerHost
}

func (w *workerHost) trace(label string) error {
	f, e := os.OpenFile(filepath.Join(w.dir, "trace"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if e != nil {
		return e
	}
	_, err := f.WriteString(label + "\n")
	return errors.Join(err, f.Sync(), f.Close())
}

func (s *observedStore) Claim(ctx context.Context, c toolsy.OperationClaim) (toolsy.ClaimResult, error) {
	kind := "claim-"
	if c.GrantID == "" {
		kind = "prepare-"
	}
	if err := s.worker.trace(kind + c.Binding.OperationID); err != nil {
		return toolsy.ClaimResult{}, err
	}
	if err := s.worker.put("binding-"+c.Binding.OperationID, c.Binding); err != nil {
		return toolsy.ClaimResult{}, err
	}
	return s.Store.Claim(ctx, c)
}

func (s *observedStore) Finish(ctx context.Context, f toolsy.OperationFinish) error {
	if err := s.Store.Finish(ctx, f); err != nil {
		return err
	}
	if f.State == toolsy.OperationCompleted && s.worker.phase == "resume-a" && s.worker.scenario != "pair" {
		os.Exit(86) // Delivery lost after the committed toolsy receipt.
	}
	return nil
}

func (s *observedStore) Inspect(ctx context.Context, b toolsy.OperationBinding) (toolsy.OperationRecord, bool, error) {
	if s.worker.phase == "recover" {
		if err := s.worker.trace("inspect-" + b.OperationID); err != nil {
			return toolsy.OperationRecord{}, false, err
		}
		if s.worker.scenario == "unknown" {
			return toolsy.OperationRecord{}, false, nil
		}
	}
	return s.Store.Inspect(ctx, b)
}

func (w *workerHost) bridge(t *testing.T) *prompttools.Bridge {
	t.Helper()
	profile, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store: &observedStore{w.journal, w}, Clock: time.Now, Lease: time.Minute, Issuer: "host",
		Codec: toolsy.JSONResultCodec[receipt, string]{},
		Prepare: func(ctx context.Context, c toolsy.PreparedCall) (toolsy.OperationIntent, error) {
			id := w.current
			if c.Input.CallID != id.CallID {
				return toolsy.OperationIntent{}, prompttools.ErrIdentity
			}
			return toolsy.OperationIntent{Namespace: "approval-recovery", Scope: "tenant", Subject: "operator", PolicyFingerprint: "current",
				OperationID: id.OperationID, AttemptID: id.AttemptID, DownstreamKey: id.OperationID, GrantID: w.grant,
				CanonicalDigest: digest(input{Value: "same"}), CanonicalRules: "host-json", DisplayJSON: c.Input.ArgsJSON}, nil
		},
	})
	require.NoError(t, err)
	action, err := toolsy.NewTool("write", "Write an approved value", func(ctx context.Context, _ *toolsy.RunEnv, in input) (receipt, error) {
		if w.grant == "" || in.Value != "same" {
			return receipt{}, prompttools.ErrAccess
		}
		if err := w.trace("effect-" + w.current.OperationID); err != nil {
			return receipt{}, err
		}
		return w.write(ctx, w.current, in)
	}, toolsy.WithRequiresConfirmation())
	require.NoError(t, err)
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile)).Add(action).Build()
	require.NoError(t, err)
	names := []string{"write"}
	w.view, err = registry.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	grant := prompttools.Grant{ViewID: w.view.Snapshot().ID, Names: names}
	bridge, err := prompttools.New(t.Context(), w.view, prompttools.Config{
		Destination: prompty.ProfileIdentity{Provider: "openai", Endpoint: "https://fixture.invalid", Model: "fixture"},
		Access:      func(ctx context.Context) (prompttools.Grant, error) { return grant, w.allowed(ctx) },
		Activity: func(ctx context.Context, a prompttools.Action) (toolsy.ToolOutcome, error) {
			var in input
			if a.Call.ToolName != "write" || a.Call.Input.CallID != a.Identity.CallID || json.Unmarshal(a.Call.Input.ArgsJSON, &in) != nil || in.Value != "same" {
				return toolsy.ToolOutcome{}, prompttools.ErrIdentity
			}
			w.current = a.Identity
			if a.Identity.AttemptID == "prepare-a" || a.Identity.AttemptID == "prepare-b" {
				w.pending = nil
				if err := w.start(ctx, a.Identity, in); err != nil {
					return toolsy.ToolOutcome{}, err
				}
				if w.pending == nil {
					return toolsy.ToolOutcome{}, prompttools.ErrUnknown
				}
				return toolsy.ToolOutcome{}, w.pending
			}
			return w.finish(ctx, a.Identity)
		},
	})
	require.NoError(t, err)
	return bridge
}

func (w *workerHost) execute(ctx context.Context, id prompttools.Identity, grant, runtime string, in input, yield func(toolsy.Chunk) error) error {
	if id != w.current || in.Value != "same" {
		return prompttools.ErrIdentity
	}
	if grant != "" {
		distinct := map[string]bool{id.CallID: true, id.OperationID: true, runtime: true, id.AttemptID: true}
		if len(distinct) != 4 || runtime == "" {
			return prompttools.ErrIdentity
		}
		if err := w.put("link-"+id.OperationID, savedLink{ID: id, Runtime: runtime}); err != nil {
			return err
		}
		if err := w.trace("dispatch-" + id.OperationID); err != nil {
			return err
		}
	}
	w.grant = grant
	defer func() { w.grant = "" }()
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	err = w.view.Execute(ctx, toolsy.ToolCall{ToolName: "write", Input: toolsy.ToolInput{CallID: id.CallID, ArgsJSON: raw}}, yield)
	if p, ok := errors.AsType[*toolsy.PendingApprovalError](err); ok {
		w.pending = p
		return p
	}
	return err
}

func (w *workerHost) approve(ctx context.Context, p prompttools.Checkpoint, r prompttools.Reply) (prompttools.Approval, error) {
	id := p.IDs[len(p.Accepted)]
	var binding toolsy.OperationBinding
	if r.DecisionID != id.OperationID || w.get("binding-"+id.OperationID, &binding) != nil || !p.MatchesApproval(binding) {
		return prompttools.Approval{}, prompttools.ErrDecision
	}
	if err := w.approved(ctx, id, binding); err != nil {
		return prompttools.Approval{}, err
	}
	w.decision = r
	return w.authorize(ctx, p, r)
}

func (w *workerHost) inspect(ctx context.Context, p prompttools.Checkpoint) (prompttools.Receipt, error) {
	id := p.IDs[len(p.Accepted)]
	w.current = id
	var link savedLink
	if w.get("link-"+id.OperationID, &link) != nil || link.ID != id {
		return prompttools.Receipt{}, prompttools.ErrIdentity
	}
	out, err := w.finish(ctx, id)
	return prompttools.Receipt{Head: p.Stamp(), Identity: id, Outcome: out}, err
}

func (w *workerHost) outcome(ctx context.Context, id prompttools.Identity, expected receipt) (toolsy.ToolOutcome, error) {
	var empty toolsy.ToolOutcome
	if err := w.allowed(ctx); err != nil {
		return empty, err
	}
	var b toolsy.OperationBinding
	if err := w.get("binding-"+id.OperationID, &b); err != nil {
		return empty, err
	}
	rec, ok, err := (&observedStore{w.journal, w}).Inspect(ctx, b)
	if err != nil || !ok || rec.Binding != b || b.OperationID != id.OperationID || rec.AttemptID != id.AttemptID || rec.State != toolsy.OperationCompleted {
		return empty, prompttools.ErrUnknown
	}
	chunk, err := (toolsy.JSONResultCodec[receipt, string]{}).DecodeResult(rec.Result)
	if err != nil || chunk.TypedResult != expected || !expected.Accepted || expected.OperationID != id.OperationID {
		return empty, prompttools.ErrUnknown
	}
	return toolsy.ToolOutcome{ToolName: b.Tool, Status: toolsy.OutcomeSuccess, Envelope: chunk.ToolEnvelope(), Result: chunk.Data, ResultMimeType: chunk.MimeType, TypedResult: chunk.TypedResult}, nil
}
