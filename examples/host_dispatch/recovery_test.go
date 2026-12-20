package hostdispatch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

func (h *recoveryHost) prepareOperation(ctx context.Context, call toolsy.PreparedCall) (toolsy.OperationIntent, error) {
	id, ok := dispatch.IdentityFromContext(ctx)
	if !ok || id.CallID != call.Input.CallID {
		return toolsy.OperationIntent{}, dispatch.ErrIdentity
	}
	intent := toolsy.OperationIntent{
		Namespace:         "fixture",
		Subject:           "user",
		Scope:             "tenant",
		PolicyFingerprint: "v1",
		OperationID:       id.OperationID,
		AttemptID:         id.AttemptID,
		DownstreamKey:     id.ActivityID,
		CanonicalDigest:   "fixture",
		CanonicalRules:    "v1",
		DisplayJSON:       []byte("{}"),
	}
	if call.Manifest.RequiresConfirmation {
		grant, err := h.issueGrant(ctx, id)
		if err != nil {
			return toolsy.OperationIntent{}, err
		}
		intent.GrantID = grant
	}
	if id.OperationID == "order-b" {
		run, err := h.load(ctx, "fixture")
		if err != nil || len(run.Results) != 1 || run.Results[0].CallID != "native-one" {
			return toolsy.OperationIntent{}, dispatch.ErrAccess
		}
		if err = h.put("authorized-b", id.CallID); err != nil {
			return toolsy.OperationIntent{}, err
		}
	}
	return intent, nil
}

func (h *recoveryHost) tool(name string, approval bool) (toolsy.Tool, error) {
	var opts []toolsy.ToolOption
	if approval {
		opts = append(opts, toolsy.WithRequiresConfirmation())
	}
	return toolsy.NewTool(
		name,
		"fixture",
		dispatch.BusinessHandler(name, func(ctx context.Context, _ *toolsy.RunEnv, args LookupArgs) (string, error) {
			id, ok := dispatch.IdentityFromContext(ctx)
			if !ok || args.ID != 9007199254740993 {
				return "", dispatch.ErrIdentity
			}
			if name == "beta" {
				var authorized string
				if err := h.get("authorized-b", &authorized); err != nil || authorized != id.CallID {
					return "", dispatch.ErrAccess
				}
			}
			f, err := os.OpenFile(filepath.Join(h.dir, "effects"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err != nil {
				return "", err
			}
			_, writeErr := f.WriteString(id.CallID + "\n")
			return name, errors.Join(writeErr, f.Sync(), f.Close())
		}),
		opts...)
}

func (h *recoveryHost) record(_ context.Context, id dispatch.Identity, _ toolsy.ToolOutcome, err error) error {
	if pending, ok := errors.AsType[*toolsy.PendingApprovalError](err); ok {
		return h.put("binding-"+id.OperationID, pending.Challenge.Binding)
	}
	return nil
}

func (h *recoveryHost) bridge(t *testing.T) *dispatch.Bridge {
	t.Helper()
	journal, err := filejournal.Open(filepath.Join(h.dir, "operations"), 0)
	require.NoError(t, err)
	h.journal = journal
	profile, err := toolsy.NewOperationProfile(
		toolsy.OperationProfileConfig{
			Store:   indexedJournal{Store: journal, host: h},
			Prepare: h.prepareOperation,
			Clock:   time.Now,
			Lease:   time.Minute,
			Issuer:  "host",
			Codec:   toolsy.JSONResultCodec[string, string]{},
		},
	)
	require.NoError(t, err)
	a, err := h.tool("alpha", true)
	require.NoError(t, err)
	b, err := h.tool("beta", h.secondApproval)
	require.NoError(t, err)
	registry, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile), toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
		Use(dispatch.MapBusinessErrors).
		Add(a, b).
		Build()
	require.NoError(t, err)
	names := []string{"alpha", "beta"}
	view, err := registry.View(toolsy.RegistryViewSpec{ToolNames: names})
	require.NoError(t, err)
	grant := dispatch.Grant{ViewID: view.Snapshot().ID, Names: names}
	bridge, err := dispatch.New(t.Context(), view, dispatch.Config{
		Destination: prompty.ProfileIdentity{Provider: "openai", Endpoint: h.endpoint, Model: "fixture"},
		Access:      func(context.Context) (dispatch.Grant, error) { return grant, nil },
		Record:      h.record,
	})
	require.NoError(t, err)
	return bridge
}

func beginFixture(t *testing.T, dir string, both bool) {
	t.Helper()
	h := &recoveryHost{dir: dir, secondApproval: both, endpoint: os.Getenv("PROMPTY_FIXTURE_URL")}
	source, err := h.load(t.Context(), "fixture")
	require.NoError(t, err)
	bridge := h.bridge(t)
	batch, err := bridge.Admit(t.Context(), source.Request, source.Response, nil, fixtureIDs())
	require.NoError(t, err)
	err = batch.RunDurable(t.Context(), "fixture", h.capabilities())
	var pending *toolsy.PendingApprovalError
	require.ErrorAs(t, err, &pending)
	require.Equal(t, "order-a", pending.Challenge.Binding.OperationID)
	require.ErrorAs(t, batch.Run(t.Context()), &pending)
	run, err := h.load(t.Context(), "fixture")
	require.NoError(t, err)
	require.Equal(t, dispatch.WaitApproval, run.Checkpoint.Wait.Kind)
	_, err = os.Stat(filepath.Join(dir, "effects"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestRecoveryAcrossProcesses(t *testing.T) {
	if mode := os.Getenv("PROMPTY_APPROVAL_CHILD"); mode != "" {
		dir, err := os.Getwd()
		require.NoError(t, err)
		beginFixture(t, dir, mode == "both")
		return
	}
	for _, mode := range []string{"one", "shared", "both", "lost", "lost-b", "done-ack"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange. A separate process creates the original pending operation and exits.
			dir := t.TempDir()
			model := recoveryModel(t)
			h := &recoveryHost{
				dir:            dir,
				endpoint:       model.Destination.Endpoint,
				secondApproval: mode == "both",
				lose:           map[string]string{"lost": "native-one", "lost-b": "native-two", "done-ack": "done"}[mode],
			}
			bridge := h.bridge(t)
			request, err := bridge.Request(t.Context(), prompty.SimplePrompt("fixture"))
			require.NoError(t, err)
			response, err := model.Client.Execute(t.Context(), request)
			require.NoError(t, err)
			require.NoError(t, h.register(request, response))
			executable, err := os.Executable()
			require.NoError(t, err)
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestRecoveryAcrossProcesses$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PROMPTY_APPROVAL_CHILD="+mode, "PROMPTY_FIXTURE_URL="+h.endpoint)
			output, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", output)
			require.Len(t, model.Requests(), 1)
			state, err := h.load(t.Context(), "fixture")
			require.NoError(t, err)
			h.decision = state.Checkpoint.Reply("approve-a")
			// Act
			batch := resumeFixture(t, h, mode, model)
			// Assert
			next, err := batch.Execution()
			require.NoError(t, err)
			state, err = h.load(t.Context(), "fixture")
			require.NoError(t, err)
			completed := state.Checkpoint.Reply("")
			require.NoError(t, h.reserveDelivery(t.Context(), completed))
			verifyNextRequest(t, model, next)
			replay, err := bridge.Resume(t.Context(), h.capabilities(), completed)
			require.NoError(t, err)
			restored, err := replay.Execution()
			require.NoError(t, err)
			require.Equal(t, next, restored)
			require.ErrorIs(t, h.reserveDelivery(t.Context(), completed), dispatch.ErrConflict)
			require.Len(t, model.Requests(), 2)
			require.Len(t, next.Messages, 4)
			require.Equal(t, prompty.RoleAssistant, next.Messages[1].Role)
			for i, id := range fixtureIDs() {
				call := next.Messages[1].Content[i].(prompty.ToolCallPart)
				result := next.Messages[2+i].Content[0].(prompty.ToolResultPart)
				require.Equal(t, id.CallID, call.ID)
				require.Equal(t, id.CallID, result.ToolCallID)
				require.Equal(t, call.Name, result.Name)
				require.Equal(t, "\""+call.Name+"\"", result.Content[0].(prompty.TextPart).Text)
			}
			requireEffects(t, dir, "native-one", "native-two")
			state, err = h.load(t.Context(), "fixture")
			require.NoError(t, err)
			require.Equal(t, dispatch.WaitDone, state.Checkpoint.Wait.Kind)
			require.NotEqual(t, fixtureIDs()[0].AttemptID, state.Checkpoint.IDs[0].AttemptID)
		})
	}
}

func requireEffects(t *testing.T, dir string, want ...string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "effects"))
	require.NoError(t, err)
	require.Equal(t, want, strings.Fields(string(raw)))
}

func resumeFixture(t *testing.T, h *recoveryHost, mode string, model *Fixture) *dispatch.Batch {
	t.Helper()
	reply := h.decision
	b := h.bridge(t)
	if mode == "one" || mode == "shared" {
		return simultaneous(t, h, reply, mode == "shared")
	}
	first, err := b.Resume(t.Context(), h.capabilities(), reply)
	var pending *toolsy.PendingApprovalError
	if mode == "both" {
		require.ErrorAs(t, err, &pending)
		require.Equal(t, "order-b", pending.Challenge.Binding.OperationID)
	} else {
		require.ErrorIs(t, err, errDelivery)
	}
	require.NotNil(t, first)
	effects := []string{"native-one"}
	if mode == "lost-b" || mode == "done-ack" {
		effects = append(effects, "native-two")
	}
	history, historyErr := first.Execution()
	require.Error(t, historyErr)
	require.Nil(t, history)
	requireEffects(t, h.dir, effects...)
	require.Len(t, model.Requests(), 1)
	next := &recoveryHost{endpoint: h.endpoint, dir: h.dir, secondApproval: h.secondApproval}
	bridge := next.bridge(t)
	_, err = bridge.Resume(t.Context(), next.capabilities(), reply)
	require.Error(t, err)
	state, err := next.load(t.Context(), "fixture")
	require.NoError(t, err)
	if mode == "both" {
		require.Equal(t, dispatch.WaitApproval, state.Checkpoint.Wait.Kind)
		next.decision = state.Checkpoint.Reply("approve-b")
		return simultaneous(t, next, next.decision, false)
	}
	if mode == "done-ack" {
		require.Equal(t, dispatch.WaitDone, state.Checkpoint.Wait.Kind)
	} else {
		require.Equal(t, dispatch.WaitReceipt, state.Checkpoint.Wait.Kind)
	}
	next.decision = state.Checkpoint.Reply("")
	requireEffects(t, h.dir, effects...)
	batch, err := bridge.Resume(t.Context(), next.capabilities(), next.decision)
	require.NoError(t, err)
	return batch
}

func simultaneous(t *testing.T, h *recoveryHost, reply dispatch.Reply, shared bool) *dispatch.Batch {
	t.Helper()
	const workers = 2
	var group sync.WaitGroup
	var batches [workers]*dispatch.Batch
	var failures [workers]error
	start := make(chan struct{})
	ready := make(chan struct{}, workers)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	common := h.bridge(t)
	for i := range workers {
		worker, bridge := h, common
		if !shared {
			worker = &recoveryHost{endpoint: h.endpoint, dir: h.dir, decision: reply, secondApproval: h.secondApproval}
			bridge = worker.bridge(t)
		}
		group.Go(func() {
			<-start
			host := worker.capabilities()
			host.Authorize = func(ctx context.Context, p dispatch.Checkpoint, r dispatch.Reply) (dispatch.Approval, error) {
				decision, err := worker.authorize(ctx, p, r)
				ready <- struct{}{}
				select {
				case <-release:
					return decision, err
				case <-ctx.Done():
					return dispatch.Approval{}, ctx.Err()
				}
			}
			batches[i], failures[i] = bridge.Resume(ctx, host, reply)
		})
	}
	close(start)
	for range workers {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(release)
	group.Wait()
	var snapshot toolsy.OperationSnapshot
	require.NoError(t, h.get("operations", &snapshot))
	want := 1
	if h.secondApproval {
		want++
	}
	require.Len(t, snapshot.Grants, want)
	require.Len(t, snapshot.Consumed, want)
	var winner *dispatch.Batch
	for i, err := range failures {
		if err == nil {
			require.Nil(t, winner)
			winner = batches[i]
		}
	}
	require.NotNil(t, winner, "%v", failures)
	duplicate, err := h.bridge(t).Resume(t.Context(), h.capabilities(), reply)
	require.Error(t, err)
	require.Nil(t, duplicate)
	return winner
}

func TestOwnerRechecksCheckpoint(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"missing", "changed"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange
			model := recoveryModel(t)
			h := &recoveryHost{dir: t.TempDir(), endpoint: model.Destination.Endpoint}
			b := h.bridge(t)
			e, err := b.Request(t.Context(), prompty.SimplePrompt("fixture"))
			require.NoError(t, err)
			response, err := model.Client.Execute(t.Context(), e)
			require.NoError(t, err)
			require.NoError(t, h.register(e, response))
			batch, err := b.Admit(t.Context(), e, response, nil, fixtureIDs())
			require.NoError(t, err)
			var pending *toolsy.PendingApprovalError
			require.ErrorAs(t, batch.RunDurable(t.Context(), "fixture", h.capabilities()), &pending)
			run, err := h.load(t.Context(), "fixture")
			require.NoError(t, err)
			h.decision = run.Checkpoint.Reply("approve-a")
			host := h.capabilities()
			host.Commit = func(ctx context.Context, previous string, p dispatch.Checkpoint, r *dispatch.AcceptedResult) error {
				name := "checkpoint-" + previous
				if mode == "missing" {
					require.NoError(t, os.Remove(filepath.Join(h.dir, name)))
				} else {
					require.NoError(t, h.put(name, dispatch.Checkpoint{}))
				}
				return h.commit(ctx, previous, p, r)
			}
			// Act
			resumed, err := b.Resume(t.Context(), host, h.decision)
			// Assert
			require.ErrorIs(t, err, dispatch.ErrCheckpoint)
			require.Nil(t, resumed)
			_, err = os.Stat(filepath.Join(h.dir, "effects"))
			require.ErrorIs(t, err, os.ErrNotExist)
			require.Len(t, model.Requests(), 1)
		})
	}
}

func TestCheckpointStorageFormat(t *testing.T) {
	t.Parallel()
	// Arrange
	h := &recoveryHost{dir: t.TempDir()}
	for _, raw := range []string{`{}`, `{"Scope":{},"Scope":{}}`, `{"Format":"","extra":null}`, `null`} {
		require.NoError(t, os.WriteFile(filepath.Join(h.dir, "point"), []byte(raw), 0600))
		var point dispatch.Checkpoint
		// Act
		err := h.get("point", &point)
		// Assert
		require.ErrorIs(t, err, dispatch.ErrCheckpoint)
	}
}
