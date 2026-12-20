package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/skosovsky/toolsy"

	"github.com/skosovsky/prompty"
)

const CheckpointFormat = "prompty.dispatch.v1"

var (
	ErrCheckpoint = errors.New("dispatch: invalid or stale checkpoint")
	ErrConflict   = errors.New("dispatch: run already claimed")
	ErrDecision   = errors.New("dispatch: missing or invalid decision")
)

// RunScope contains opaque references, never credentials. Expires is Unix seconds.
// Contract identifies application policy and handler revisions beyond the tool view.
type RunScope struct {
	RunID    string
	Subject  string
	Account  string
	Contract string
	Expires  int64
}

type WaitKind string

const (
	WaitApproval WaitKind = "approval"
	WaitReceipt  WaitKind = "receipt"
	WaitDone     WaitKind = "done"
)

// Wait identifies one barrier. Binding fingerprints the toolsy approval binding.
// On WaitDone, ID is the stable key for host-owned model delivery.
type Wait struct {
	Kind    WaitKind
	ID      string
	Binding string
}

// Checkpoint is a versioned set of host references. len(Accepted) is the cursor.
// Source binds the full exchange and contract. Accepted contains result digests.
// IDs retain native call IDs and the latest attempt for each operation.
type Checkpoint struct {
	Format   string
	Scope    RunScope
	Source   string
	IDs      []Identity
	Spent    []string
	Accepted []string
	Wait     Wait
}

// AcceptedResult is private host data, kept separately from the checkpoint.
type AcceptedResult struct {
	CallID  string
	Name    string
	Text    string
	IsError bool
}

// StoredRun is a transient view of authenticated host storage. Scope is the
// live binding. Head must come from an independent trusted record. An empty
// Head is legal only on a registered, unused run. Missing records are errors.
type StoredRun struct {
	Scope      RunScope
	Head       string
	Checkpoint Checkpoint
	Request    *prompty.PromptExecution
	Response   *prompty.Response
	Results    []AcceptedResult
}

// Reply identifies a wait and, for approval, an independent host decision.
type Reply struct {
	RunID      string
	WaitID     string
	Kind       WaitKind
	DecisionID string
}

// Approval is the host's verified decision. Grant material stays with toolsy.
type Approval struct {
	Head       string
	DecisionID string
	AttemptID  string
	Approved   bool
}

// Receipt is an authorized read of a completed operation, never a dispatch.
type Receipt struct {
	Head     string
	Identity Identity
	Outcome  toolsy.ToolOutcome
}

// Recovery contains host capabilities. Load authenticates the current owner,
// checks the source, signatures and authority and returns an isolated snapshot.
// Commit atomically checks ownership, expiry, previous Head and the corresponding
// checkpoint (including its Stamp). It stores next,
// appends any result and advances Head to next.Stamp(). A conflict must fail.
// Authorize verifies a specific pre-effect challenge and issues a fresh attempt.
// Lookup checks current authorization and reads the same committed operation.
type Recovery struct {
	Load      func(context.Context, string) (StoredRun, error)
	Commit    func(context.Context, string, Checkpoint, *AcceptedResult) error
	Authorize func(context.Context, Checkpoint, Reply) (Approval, error)
	Lookup    func(context.Context, Checkpoint) (Receipt, error)
}

// Reply correlates a decision. It does not grant access.
func (p Checkpoint) Reply(decisionID string) Reply {
	return Reply{RunID: p.Scope.RunID, WaitID: p.Wait.ID, Kind: p.Wait.Kind, DecisionID: decisionID}
}

// Stamp returns a deterministic content identifier, or empty for invalid JSON.
// Store it independently. It does not authenticate the checkpoint by itself.
func (p Checkpoint) Stamp() string {
	// Both JSON codecs represent empty checkpoint sequences identically here.
	// Never normalize arguments, manifest fields or the preserved source.
	if len(p.IDs) == 0 {
		p.IDs = nil
	}
	if len(p.Spent) == 0 {
		p.Spent = nil
	}
	if len(p.Accepted) == 0 {
		p.Accepted = nil
	}
	return fingerprint(p)
}

func fingerprint(v any) string {
	raw, err := json.Marshal(
		v,
		jsonv1.DefaultOptionsV1(),
		json.Deterministic(true),
		jsontext.AllowInvalidUTF8(false),
		jsontext.AllowDuplicateNames(false),
	)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (p Checkpoint) clone() Checkpoint {
	p.IDs = slices.Clone(p.IDs)
	p.Spent = slices.Clone(p.Spent)
	p.Accepted = slices.Clone(p.Accepted)
	return p
}

func (p Checkpoint) barrier(kind WaitKind, binding string) Wait {
	if kind == WaitDone {
		return Wait{Kind: kind, ID: fingerprint([]any{p.Scope, p.Source, p.IDs, p.Accepted, kind}), Binding: ""}
	}
	id := p.IDs[len(p.Accepted)]
	return Wait{
		Kind:    kind,
		Binding: binding,
		ID:      fingerprint([]string{p.Scope.RunID, p.Source, id.OperationID, id.AttemptID, string(kind), binding}),
	}
}

func (s RunScope) valid(key string) bool {
	return validID(key) && s.RunID == key && validID(s.Subject) && validID(s.Account) && validID(s.Contract) &&
		s.Expires > time.Now().Unix()
}

func (b *Bridge) source(e *prompty.PromptExecution, r *prompty.Response) (string, error) {
	policy := prompty.WirePolicy{State: prompty.StatePreserve}
	request, err := prompty.MarshalExecution(e, policy)
	if err != nil {
		return "", err
	}
	response, err := prompty.MarshalResponse(r, policy)
	if err != nil {
		return "", err
	}
	manifests := make(map[string]string, len(b.manifests))
	for name, m := range b.manifests {
		manifests[name] = m.wire
	}
	digest := fingerprint(
		[]any{
			b.view.Snapshot().ID,
			manifests,
			b.config.Destination,
			b.config.ForcedTool,
			b.config.Projection,
			request,
			response,
		},
	)
	if digest == "" {
		return "", ErrCheckpoint
	}
	return digest, nil
}

func (h Recovery) read(ctx context.Context, key string) (StoredRun, error) {
	var zero StoredRun
	if err := canceled(ctx); err != nil {
		return zero, err
	}
	if !validID(key) || h.Load == nil || h.Commit == nil {
		return zero, ErrCheckpoint
	}
	run, err := h.Load(ctx, key)
	if err = errors.Join(err, canceled(ctx)); err != nil {
		return zero, errors.Join(ErrCheckpoint, err)
	}
	if !run.Scope.valid(key) || run.Request == nil || run.Response == nil {
		return zero, ErrCheckpoint
	}
	run.Checkpoint = run.Checkpoint.clone()
	run.Results = slices.Clone(run.Results)
	run.Request = run.Request.Clone()
	run.Response = prompty.CloneResponse(run.Response)
	if run.Head == "" {
		if run.Checkpoint.Stamp() != zero.Checkpoint.Stamp() || len(run.Results) != 0 {
			return zero, ErrCheckpoint
		}
	} else if run.Head != run.Checkpoint.Stamp() || run.Scope != run.Checkpoint.Scope || run.Checkpoint.Format != CheckpointFormat {
		return zero, ErrCheckpoint
	}
	return run, nil
}

func (p Checkpoint) verify(b *Bridge, run StoredRun) error {
	source, err := b.source(run.Request, run.Response)
	if err != nil || source != p.Source || p.Scope != run.Scope || len(run.Results) != len(p.Accepted) ||
		len(p.IDs) == 0 ||
		len(p.Accepted) > len(p.IDs) {
		return errors.Join(ErrCheckpoint, err)
	}
	for i, result := range run.Results {
		if !validID(p.Accepted[i]) || fingerprint(result) != p.Accepted[i] || result.CallID != p.IDs[i].CallID {
			return ErrCheckpoint
		}
	}
	return nil
}

// MatchesApproval verifies that the host retrieved the challenge for this wait.
// The host must separately authenticate the decision and confirm no effect.
func (p Checkpoint) MatchesApproval(binding toolsy.OperationBinding) bool {
	pos := len(p.Accepted)
	return p.Wait.Kind == WaitApproval && pos < len(p.IDs) && p.Wait.Binding != "" &&
		binding.OperationID == p.IDs[pos].OperationID &&
		fingerprint(binding) == p.Wait.Binding
}
