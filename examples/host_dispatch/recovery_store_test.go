package hostdispatch

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"

	"github.com/skosovsky/prompty"
	dispatch "github.com/skosovsky/prompty/integration/toolsy"
)

// Only the fixture owner can write this private directory. The protected
// head and the versioned checkpoint are separate. A missing file is fatal.
type fixtureHead struct {
	Scope    dispatch.RunScope
	Head     string
	Request  json.RawMessage
	Response json.RawMessage
	Results  []dispatch.AcceptedResult
}

type recoveryHost struct {
	endpoint       string
	dir            string
	journal        *filejournal.Store
	attempts       sync.Map // dispatch.Identity to binding, scoped to this delivery group
	decision       dispatch.Reply
	secondApproval bool
	lose           string
}

func (h *recoveryHost) capabilities() dispatch.Recovery {
	return dispatch.Recovery{Load: h.load, Commit: h.commit, Authorize: h.authorize, Lookup: h.lookup}
}

func (h *recoveryHost) put(name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(h.dir, "pending-*")
	if err != nil {
		return err
	}
	_, writeErr := f.Write(raw)
	if err = errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(h.dir, name)); err != nil {
		return err
	}
	dir, err := os.Open(h.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (h *recoveryHost) get(name string, value any) error {
	raw, err := os.ReadFile(filepath.Join(h.dir, name))
	if err != nil {
		return err
	}
	// Require exactly the form written by this fixture. In particular, missing
	// zero-valued fields must not silently appear during decoding.
	if err = jsonv2.Unmarshal(raw, value, jsonv2.RejectUnknownMembers(true)); err != nil {
		return errors.Join(dispatch.ErrCheckpoint, err)
	}
	canonical, err := json.Marshal(value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return errors.Join(dispatch.ErrCheckpoint, err)
	}
	return nil
}

func (h *recoveryHost) register(e *prompty.PromptExecution, r *prompty.Response) error {
	policy := prompty.WirePolicy{State: prompty.StatePreserve}
	request, err := prompty.MarshalExecution(e, policy)
	if err != nil {
		return err
	}
	response, err := prompty.MarshalResponse(r, policy)
	if err != nil {
		return err
	}
	var state fixtureHead
	state.Scope = dispatch.RunScope{
		RunID:    "fixture",
		Subject:  "user",
		Account:  "tenant",
		Contract: "fixture-v1",
		Expires:  time.Now().Add(time.Hour).Unix(),
	}
	state.Request, err = json.Marshal(request)
	if err != nil {
		return err
	}
	state.Response, err = json.Marshal(response)
	if err != nil {
		return err
	}
	return h.put("owner", state)
}

func (h *recoveryHost) load(ctx context.Context, key string) (dispatch.StoredRun, error) {
	var state fixtureHead
	var run dispatch.StoredRun
	if err := h.get("owner", &state); err != nil {
		return run, err
	}
	if key != "fixture" || state.Scope.RunID != key || state.Scope.Account != "tenant" ||
		state.Scope.Subject != "user" ||
		state.Scope.Contract != "fixture-v1" {
		return run, dispatch.ErrAccess
	}
	run.Scope, run.Head, run.Results = state.Scope, state.Head, state.Results
	if run.Head != "" {
		if err := h.get("checkpoint-"+run.Head, &run.Checkpoint); err != nil {
			return run, err
		}
	}
	var err error
	run.Request, err = prompty.DecodeExecutionJSON(state.Request)
	if err != nil {
		return run, err
	}
	run.Response, err = prompty.DecodeResponseJSON(state.Response)
	return run, errors.Join(err, ctx.Err())
}

// mkdir arbitrates concurrent processes on the local filesystem. A crash
// holding the lock requires host intervention. No worker steals the lock.
func (h *recoveryHost) commit(
	ctx context.Context,
	previous string,
	p dispatch.Checkpoint,
	result *dispatch.AcceptedResult,
) error {
	lock := filepath.Join(h.dir, "owner.lock")
	if err := acquireOwner(ctx, lock); err != nil {
		return err
	}
	defer func() { _ = os.Remove(lock) }()
	var state fixtureHead
	if err := h.get("owner", &state); err != nil {
		return err
	}
	if previous != state.Head || state.Scope != p.Scope || state.Scope.Expires <= time.Now().Unix() {
		return dispatch.ErrConflict
	}
	if previous != "" {
		var prior dispatch.Checkpoint
		err := h.get("checkpoint-"+previous, &prior)
		if err != nil || prior.Stamp() != previous || prior.Scope != state.Scope {
			return errors.Join(dispatch.ErrCheckpoint, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if result != nil {
		if result.CallID == h.lose {
			return errDelivery
		}
		state.Results = append(state.Results, *result)
	}
	state.Head = p.Stamp()
	if err := h.put("checkpoint-"+state.Head, p); err != nil {
		return err
	}
	if err := h.put("owner", state); err != nil {
		return err
	}
	if h.lose == "done" && p.Wait.Kind == dispatch.WaitDone {
		return errDelivery
	}
	return nil
}

// The fixture has one immutable owner. Once reserved, a send of unknown
// status requires external reconciliation. No automatic resends.
func (h *recoveryHost) reserveDelivery(ctx context.Context, reply dispatch.Reply) error {
	run, err := h.load(ctx, reply.RunID)
	if err != nil {
		return err
	}
	if run.Head == "" || run.Head != run.Checkpoint.Stamp() || reply.Kind != dispatch.WaitDone ||
		reply != run.Checkpoint.Reply("") || run.Scope.Expires <= time.Now().Unix() {
		return dispatch.ErrAccess
	}
	if err = os.Mkdir(filepath.Join(h.dir, "delivery-"+reply.WaitID), 0700); err != nil {
		return errors.Join(dispatch.ErrConflict, err)
	}
	dir, err := os.Open(h.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close(), ctx.Err())
}

var errDelivery = errors.New("fixture: lost delivery after operation commit")

func (h *recoveryHost) authorize(
	ctx context.Context,
	p dispatch.Checkpoint,
	reply dispatch.Reply,
) (dispatch.Approval, error) {
	var denied dispatch.Approval
	if reply != h.decision || reply.DecisionID == "" {
		return denied, dispatch.ErrDecision
	}
	id := p.IDs[len(p.Accepted)]
	var binding toolsy.OperationBinding
	if err := h.get("binding-"+id.OperationID, &binding); err != nil {
		return denied, err
	}
	if !p.MatchesApproval(binding) {
		return denied, dispatch.ErrDecision
	}
	_, found, err := h.journal.Inspect(ctx, binding)
	if err != nil || found {
		return denied, errors.Join(dispatch.ErrConflict, err)
	}
	id.AttemptID = rand.Text()
	h.attempts.Store(id, binding)
	return dispatch.Approval{
		Approved:   true,
		Head:       p.Stamp(),
		DecisionID: reply.DecisionID,
		AttemptID:  id.AttemptID,
	}, nil
}

func (h *recoveryHost) lookup(ctx context.Context, p dispatch.Checkpoint) (dispatch.Receipt, error) {
	var none dispatch.Receipt
	id := p.IDs[len(p.Accepted)]
	var binding toolsy.OperationBinding
	if err := h.get("binding-"+id.OperationID, &binding); err != nil {
		return none, err
	}
	if binding.OperationID != id.OperationID || binding.Subject != p.Scope.Subject || binding.Scope != p.Scope.Account {
		return none, dispatch.ErrAccess
	}
	record, found, err := h.journal.Inspect(ctx, binding)
	if err != nil || !found || record.Binding != binding || record.AttemptID != id.AttemptID ||
		record.State != toolsy.OperationCompleted {
		return none, errors.Join(dispatch.ErrUnknown, err)
	}
	chunk, err := (toolsy.JSONResultCodec[string, string]{}).DecodeResult(record.Result)
	if err != nil {
		return none, err
	}
	out := toolsy.ToolOutcome{
		ToolName:       binding.Tool,
		Status:         toolsy.OutcomeSuccess,
		Envelope:       chunk.ToolEnvelope(),
		Result:         chunk.Data,
		ResultMimeType: chunk.MimeType,
		Controls:       chunk.Controls,
		Effects:        chunk.Effects,
		TypedResult:    chunk.TypedResult,
	}
	return dispatch.Receipt{Head: p.Stamp(), Identity: id, Outcome: out}, nil
}

func acquireOwner(ctx context.Context, lock string) error {
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if err := wait.Err(); err != nil {
			return errors.Join(dispatch.ErrConflict, err)
		}
		err := os.Mkdir(lock, 0700)
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		select {
		case <-wait.Done():
			return errors.Join(dispatch.ErrConflict, wait.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Index every actual toolsy binding before the corresponding effect can start,
// including operations that never requested an approval.
type indexedJournal struct {
	*filejournal.Store

	host *recoveryHost
}

func (j indexedJournal) Claim(ctx context.Context, c toolsy.OperationClaim) (toolsy.ClaimResult, error) {
	if err := j.host.put("binding-"+c.Binding.OperationID, c.Binding); err != nil {
		return toolsy.ClaimResult{}, err
	}
	return j.Store.Claim(ctx, c)
}

// Only Prepare on the winning attempt can issue a grant. A losing decision
// leaves no usable grant when its short-lived recovery host is discarded.
func (h *recoveryHost) issueGrant(ctx context.Context, id dispatch.Identity) (string, error) {
	value, ok := h.attempts.LoadAndDelete(id)
	if !ok {
		return "", nil
	}
	now := time.Now()
	binding, ok := value.(toolsy.OperationBinding)
	if !ok || binding.OperationID != id.OperationID {
		return "", dispatch.ErrDecision
	}
	grant := toolsy.ApprovalGrant{
		ID:        rand.Text(),
		Issuer:    "host",
		Binding:   binding,
		IssuedAt:  now,
		ExpiresAt: now.Add(time.Minute),
	}
	return grant.ID, h.journal.PutGrant(ctx, grant)
}
