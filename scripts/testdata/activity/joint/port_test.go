package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/skosovsky/flowy"
	pg "github.com/skosovsky/flowy/adapters/checkpointer/postgres"
	activitytools "github.com/skosovsky/flowy/integration/toolsy"
	prompttools "github.com/skosovsky/prompty/integration/toolsy"
	toolsy "github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"
)

type port struct {
	workflow *host
	runner   *approvalRunner
	store    flowy.ExecutionStore
	evidence *postgresEvidence
}

func (w *workerHost) setup(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("ACTIVITY_TEST_DSN")
	require.NotEmpty(t, dsn)
	schema := "activity_" + w.scenario
	pool, err := openPool(ctx, dsn, schema)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	if w.phase == "begin" {
		_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
		require.NoError(t, err)
		for _, query := range []string{pg.ExecutionSchemaSQL(), evidenceSchema} {
			_, err = pool.Exec(ctx, query)
			require.NoError(t, err)
		}
	}
	secret, err := os.ReadFile(filepath.Join(w.dir, "key"))
	require.NoError(t, err)
	w.evidence = &postgresEvidence{pool: pool}
	w.workflow = &host{evidence: w.evidence, operations: &observedStore{w.journal, w}, secret: secret, now: time.Now}
	store, err := pg.NewWaitExecutionStore(pool, profile())
	require.NoError(t, err)
	w.store = &faultExecutionStore{ExecutionStore: store}
	w.runner, err = w.workflow.runner(w.store)
	require.NoError(t, err)
}

func (w *workerHost) allowed(ctx context.Context) error {
	for _, id := range identities() {
		if err := w.evidence.Allowed(ctx, id.OperationID); err != nil {
			return err
		}
	}
	return nil
}
func (w *workerHost) revoke(ctx context.Context, id prompttools.Identity) error {
	return w.evidence.Revoke(ctx, id.OperationID)
}
func (w *workerHost) start(ctx context.Context, id prompttools.Identity, in input) error {
	_, err := w.runner.Start(ctx, id.ActivityID, initial(id.CallID, id.OperationID, in))
	if err != nil {
		return err
	}
	s, _, head, err := inspectApproval(ctx, w.store, id.ActivityID)
	if err != nil {
		return err
	}
	wait, err := latestApproval(head, s)
	if err != nil || wait.State != flowy.WaitArmed || s.CallID != id.CallID || s.OperationID != id.OperationID || w.pending == nil || s.Binding != w.pending.Challenge.Binding {
		return errors.Join(err, errEvidence)
	}
	return w.put("wait-"+id.OperationID, wait.Generation)
}

func (w *workerHost) deliver(ctx context.Context, id, source prompttools.Identity) error {
	h := w.workflow
	h.decisionDir = filepath.Join(w.dir, source.OperationID)
	if err := os.MkdirAll(h.decisionDir, 0700); err != nil {
		return err
	}
	var d signedDecision
	var err error
	if w.phase == "wrong" || w.phase == "recover" {
		d, err = h.readDecision(h.decisionPath(0, allowDecision))
	} else {
		d, err = h.savedDecision(ctx, w.store, source.ActivityID, allowDecision)
	}
	if err != nil {
		return err
	}
	if err = h.authenticate(d); err != nil {
		return err
	}
	if d.Decision.OperationID != source.OperationID || d.Decision.CallID != source.CallID {
		return errEvidence
	}
	if err = w.trace("authenticated-" + source.OperationID + "-for-" + id.OperationID); err != nil {
		return err
	}
	_, err = h.deliver(ctx, w.runner, w.store, id.ActivityID, d)
	return err
}
func (w *workerHost) approved(ctx context.Context, id prompttools.Identity, b toolsy.OperationBinding) error {
	s, _, head, err := inspectApproval(ctx, w.store, id.ActivityID)
	if err != nil {
		return err
	}
	wait, err := latestApproval(head, s)
	var generation string
	if err != nil || w.get("wait-"+id.OperationID, &generation) != nil || wait.Generation != generation ||
		wait.State != flowy.WaitResolved || wait.WinnerID != generation+"/"+allowDecision ||
		s.Binding != b || s.CallID != id.CallID || s.OperationID != id.OperationID {
		return errors.Join(err, errDenied)
	}
	return w.allowed(ctx)
}

// This is the backend of the workflow's preparation and Activity ports.
// The Activity maps the runtime identity before Execute is entered.
func (h *host) execute(ctx context.Context, s state, attempt int, yield func(toolsy.Chunk) error) error {
	w := h.operations.(*observedStore).worker
	id := w.current
	if id.CallID != s.CallID || id.OperationID != s.OperationID || attempt != 1 {
		return errEvidence
	}
	var runtime string
	if s.GrantID != "" {
		var mapping activitytools.Mapping
		mapping, err := h.evidence.Lookup(ctx, id.OperationID)
		if err != nil || mapping.CallID != id.CallID || mapping.Binding != s.Binding || mapping.Digest != s.Digest {
			return errors.Join(errEvidence, err)
		}
		runtime = mapping.ActivityIdentity
	}
	return w.execute(ctx, id, s.GrantID, runtime, s.Input, yield)
}
func (w *workerHost) write(ctx context.Context, id prompttools.Identity, in input) (receipt, error) {
	return w.evidence.Write(ctx, id.OperationID, in, 1)
}
func (w *workerHost) finish(ctx context.Context, id prompttools.Identity) (toolsy.ToolOutcome, error) {
	var empty toolsy.ToolOutcome
	if err := w.allowed(ctx); err != nil {
		return empty, err
	}
	s, token, err := inspectState(ctx, w.store, id.ActivityID)
	if err != nil || s.CallID != id.CallID || s.OperationID != id.OperationID {
		return empty, errors.Join(err, errEvidence)
	}
	result, err := w.runner.Resume(ctx, token)
	if err != nil {
		return empty, err
	}
	if result.State.Result == nil {
		return empty, errEvidence
	}
	if err = w.workflow.authorizeOutput(ctx, w.store, id.ActivityID, result.State); err != nil {
		return empty, err
	}
	return w.outcome(ctx, id, *result.State.Result)
}
func (w *workerHost) verify(ctx context.Context, link savedLink) error {
	m, err := w.evidence.Lookup(ctx, link.ID.OperationID)
	if err != nil || m.CallID != link.ID.CallID || m.ActivityIdentity != link.Runtime {
		return errors.Join(err, errEvidence)
	}
	var calls, writes int
	err = w.evidence.pool.QueryRow(ctx, "SELECT calls,writes FROM approval_host_intents WHERE operation_id=$1", link.ID.OperationID).Scan(&calls, &writes)
	if err != nil || calls != 1 || writes != 1 {
		return errors.Join(err, errEvidence)
	}
	return nil
}
