package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skosovsky/prompty"
	prompttools "github.com/skosovsky/prompty/integration/toolsy"
	toolsy "github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/stretchr/testify/require"
)

func identities() []prompttools.Identity {
	return []prompttools.Identity{
		{CallID: "provider-call-17", OperationID: "op-a", ActivityID: "workflow-a", AttemptID: "prepare-a"},
		{CallID: "provider-call-18", OperationID: "op-b", ActivityID: "workflow-b", AttemptID: "prepare-b"},
	}
}

func TestActivity(t *testing.T) {
	if phase := os.Getenv("PROMPTY_ACTIVITY_PHASE"); phase != "" {
		worker(t, phase)
		return
	}
	for _, scenario := range []string{"invalid", "lost", "revoked", "unknown", "pair"} {
		t.Run(scenario, func(t *testing.T) {
			// Arrange. Private, sequential child processes share only persisted state.
			dir := t.TempDir()
			secret := make([]byte, 32)
			_, err := rand.Read(secret)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "key"), secret, 0600))
			executable, err := os.Executable()
			require.NoError(t, err)
			run := func(phase string, exit int) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestActivity$")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "PROMPTY_ACTIVITY_PHASE="+phase, "PROMPTY_SCENARIO="+scenario)
				data, e := cmd.CombinedOutput()
				if exit == 0 {
					require.NoError(t, e, "%s", data)
				} else {
					var failed *exec.ExitError
					require.ErrorAs(t, e, &failed, "%s", data)
					require.Equal(t, exit, failed.ExitCode(), "%s", data)
				}
			}
			count := func(label string) int {
				raw, e := os.ReadFile(filepath.Join(dir, "trace"))
				if errors.Is(e, os.ErrNotExist) {
					return 0
				}
				require.NoError(t, e)
				total := 0
				for _, line := range strings.Fields(string(raw)) {
					if line == label {
						total++
					}
				}
				return total
			}
			// Act. Delivery never resumes a workflow by itself.
			run("begin", 0)
			require.Zero(t, count("dispatch-op-a"))
			if scenario == "invalid" {
				require.Zero(t, count("prepare-op-a")+count("prepare-op-b"))
				return
			}
			run("allow-a", 0)
			require.Zero(t, count("dispatch-op-a"))
			if scenario == "pair" {
				run("resume-a", 0)
				run("wrong", 0)
				require.Equal(t, 1, count("authenticated-op-a-for-op-b"))
				require.Equal(t, 1, count("effect-op-a"))
				require.Zero(t, count("dispatch-op-b")+count("model"))
				run("allow-b", 0)
				require.Zero(t, count("dispatch-op-b"))
				run("resume-b", 0)
			} else {
				run("resume-a", 86)
				time.Sleep(2500 * time.Millisecond) // Wait for the terminated worker’s two-second lease.
				before := count("authenticated-op-a-for-op-a")
				run("recover", 0)
				require.Equal(t, 2, count("authenticated-op-a-for-op-a")-before)
			}
			// Assert. Even a duplicate delivery after restart must never re-claim.
			want := 1
			if scenario == "revoked" || scenario == "unknown" {
				want = 0
			}
			require.Equal(t, want, count("model"))
			for i, id := range identities() {
				n := 1
				if i == 1 && scenario != "pair" {
					n = 0
				}
				for _, what := range []string{"prepare", "dispatch", "claim", "effect"} {
					require.Equal(t, n, count(what+"-"+id.OperationID), what+" "+id.OperationID)
				}
			}
			if scenario == "lost" || scenario == "unknown" {
				require.Positive(t, count("inspect-op-a"))
			}
		})
	}
}

func worker(t *testing.T, phase string) {
	ctx := t.Context()
	scenario := os.Getenv("PROMPTY_SCENARIO")
	dir, err := os.Getwd()
	require.NoError(t, err)
	journal, err := filejournal.Open(filepath.Join(dir, "operations"), 0)
	require.NoError(t, err)
	w := &workerHost{recoveryHost: &recoveryHost{dir: dir, journal: journal}, phase: phase, scenario: scenario}
	w.setup(t)
	bridge := w.bridge(t)
	h := prompttools.Recovery{Load: w.load, Commit: w.commit, Authorize: w.approve, Lookup: w.inspect}
	ids := identities()
	if scenario != "pair" && scenario != "invalid" {
		ids = ids[:1]
	}
	if phase == "begin" {
		request, e := bridge.Request(ctx, prompty.SimplePrompt("write"))
		require.NoError(t, e)
		parts := make([]prompty.ContentPart, len(ids))
		for i, id := range ids {
			args := "{\"value\":\"same\"}"
			if scenario == "invalid" && i == 1 {
				args = "{\"value\":false}"
			}
			parts[i] = prompty.ToolCallPart{ID: id.CallID, Name: "write", Args: args}
		}
		response := prompty.NewResponse(parts)
		batch, e := bridge.Admit(ctx, request, response, nil, ids)
		if scenario == "invalid" {
			require.Error(t, e)
			require.Nil(t, batch)
			return
		}
		require.NoError(t, e)
		require.NoError(t, w.register(request, response))
		require.ErrorIs(t, batch.RunDurable(ctx, "fixture", h), toolsy.ErrPause)
		return
	}
	run, err := w.load(ctx, "fixture")
	require.NoError(t, err)
	p := run.Checkpoint
	i := len(p.Accepted)
	id := p.IDs[i]
	require.Equal(t, ids[i].CallID, id.CallID)
	require.Equal(t, ids[i].OperationID, id.OperationID)
	require.Equal(t, ids[i].ActivityID, id.ActivityID)
	if phase == "wrong" {
		require.Equal(t, 1, i)
		require.Error(t, w.deliver(ctx, id, ids[0]))
		_, err = bridge.Resume(ctx, h, p.Reply(ids[0].OperationID))
		require.Error(t, err)
		return
	}
	if strings.HasPrefix(phase, "allow-") {
		require.Equal(t, prompttools.WaitApproval, p.Wait.Kind)
		require.Equal(t, "allow-"+strings.TrimPrefix(id.OperationID, "op-"), phase)
		require.NoError(t, w.deliver(ctx, id, id))
		require.NoError(t, w.deliver(ctx, id, id))
		return
	}
	var batch *prompttools.Batch
	if phase == "recover" {
		require.Equal(t, prompttools.WaitReceipt, p.Wait.Kind)
		for range 2 {
			require.NoError(t, w.deliver(ctx, id, id))
		}
		if scenario == "revoked" {
			require.NoError(t, w.revoke(ctx, id))
		}
		batch, err = bridge.Resume(ctx, h, p.Reply(""))
		if scenario == "revoked" || scenario == "unknown" {
			if scenario == "unknown" {
				require.ErrorIs(t, err, prompttools.ErrUnknown)
			} else {
				require.ErrorIs(t, err, prompttools.ErrAccess)
			}
			require.Nil(t, batch)
			return
		}
	} else {
		batch, err = bridge.Resume(ctx, h, p.Reply(id.OperationID))
		if phase == "resume-a" && scenario == "pair" {
			require.ErrorIs(t, err, toolsy.ErrPause)
			after, e := w.load(ctx, "fixture")
			require.NoError(t, e)
			require.Len(t, after.Results, 1)
			require.Equal(t, ids[0].CallID, after.Results[0].CallID)
			require.Equal(t, prompttools.WaitApproval, after.Checkpoint.Wait.Kind)
			return
		}
	}
	require.NoError(t, err)
	next, err := batch.Execution()
	require.NoError(t, err)
	done, err := w.load(ctx, "fixture")
	require.NoError(t, err)
	require.Len(t, done.Results, len(ids))
	require.Equal(t, prompttools.WaitDone, done.Checkpoint.Wait.Kind)
	require.NoError(t, w.reserveDelivery(ctx, done.Checkpoint.Reply("")))
	require.NoError(t, w.model(ctx, next, ids, done.Checkpoint))
}

func (w *workerHost) model(ctx context.Context, next *prompty.PromptExecution, ids []prompttools.Identity, p prompttools.Checkpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var seen int
	for _, m := range next.Messages {
		if m.Role != prompty.RoleTool {
			continue
		}
		if seen >= len(ids) || len(m.Content) != 1 {
			return prompttools.ErrProjection
		}
		part, ok := m.Content[0].(prompty.ToolResultPart)
		if !ok || part.ToolCallID != ids[seen].CallID || part.Name != "write" || part.IsError || len(part.Content) != 1 {
			return prompttools.ErrIdentity
		}
		text, ok := part.Content[0].(prompty.TextPart)
		var got receipt
		if !ok || json.Unmarshal([]byte(text.Text), &got) != nil || got != (receipt{OperationID: ids[seen].OperationID, Value: "same", Accepted: true}) {
			return prompttools.ErrProjection
		}
		var link savedLink
		if err := w.get("link-"+got.OperationID, &link); err != nil {
			return err
		}
		id := p.IDs[seen]
		original := ids[seen]
		if original.AttemptID == id.AttemptID || id != link.ID || link.Runtime == "" {
			return prompttools.ErrIdentity
		}
		original.AttemptID = id.AttemptID
		if original != id {
			return prompttools.ErrIdentity
		}
		if err := w.verify(ctx, link); err != nil {
			return err
		}
		seen++
	}
	if seen != len(ids) {
		return prompttools.ErrIncomplete
	}
	return w.trace("model")
}
