package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	prompttools "github.com/skosovsky/prompty/integration/toolsy"
	toolsy "github.com/skosovsky/toolsy"
	"github.com/stretchr/testify/require"
)

// Local Activity port. Only the joint profile exercises DeliverWait and Resume.
type port struct {
	key     []byte
	revoked bool
}
type input struct {
	Value string `json:"value"`
}
type receipt struct {
	OperationID string `json:"operation_id"`
	Value       string `json:"value"`
	Accepted    bool   `json:"accepted"`
}

func digest(in input) string {
	raw, _ := json.Marshal(in)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (w *workerHost) setup(t *testing.T) {
	key, err := os.ReadFile(filepath.Join(w.dir, "key"))
	require.NoError(t, err)
	w.key = key
}
func (w *workerHost) allowed(ctx context.Context) error {
	if w.revoked {
		return prompttools.ErrAccess
	}
	return ctx.Err()
}
func (w *workerHost) revoke(_ context.Context, _ prompttools.Identity) error {
	w.revoked = true
	return nil
}
func (w *workerHost) start(ctx context.Context, id prompttools.Identity, in input) error {
	err := w.execute(ctx, id, "", "", in, func(toolsy.Chunk) error { return nil })
	if !errors.Is(err, toolsy.ErrPause) {
		return errors.Join(err, prompttools.ErrUnknown)
	}
	return w.put("wait-"+id.OperationID, id)
}
func (w *workerHost) sign(id prompttools.Identity, b toolsy.OperationBinding) []byte {
	mac := hmac.New(sha256.New, w.key)
	raw, _ := json.Marshal([]any{id.CallID, id.OperationID, id.ActivityID, b})
	mac.Write(raw)
	return mac.Sum(nil)
}
func (w *workerHost) deliver(ctx context.Context, id, source prompttools.Identity) error {
	var b toolsy.OperationBinding
	if err := w.get("binding-"+source.OperationID, &b); err != nil {
		return err
	}
	path := "decision-" + source.OperationID
	var signature []byte
	if err := w.get(path, &signature); errors.Is(err, os.ErrNotExist) {
		signature = w.sign(source, b)
		if err = w.put(path, signature); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if !hmac.Equal(signature, w.sign(source, b)) {
		return prompttools.ErrDecision
	}
	if err := w.trace("authenticated-" + source.OperationID + "-for-" + id.OperationID); err != nil {
		return err
	}
	if !hmac.Equal(signature, w.sign(id, b)) || id.OperationID != b.OperationID {
		return prompttools.ErrDecision
	}
	return w.approved(ctx, id, b)
}
func (w *workerHost) approved(ctx context.Context, id prompttools.Identity, b toolsy.OperationBinding) error {
	var wait prompttools.Identity
	var signature []byte
	if w.get("wait-"+id.OperationID, &wait) != nil || wait.CallID != id.CallID || wait.ActivityID != id.ActivityID || wait.OperationID != id.OperationID ||
		w.get("decision-"+id.OperationID, &signature) != nil || !hmac.Equal(signature, w.sign(id, b)) {
		return prompttools.ErrDecision
	}
	return w.allowed(ctx)
}
func (w *workerHost) finish(ctx context.Context, id prompttools.Identity) (toolsy.ToolOutcome, error) {
	expected := receipt{OperationID: id.OperationID, Value: "same", Accepted: true}
	if w.phase != "recover" {
		grant, err := w.issueGrant(ctx, id)
		if err != nil || grant == "" {
			return toolsy.ToolOutcome{}, errors.Join(err, prompttools.ErrAccess)
		}
		err = w.execute(ctx, id, grant, "local/"+id.ActivityID, input{Value: "same"}, func(c toolsy.Chunk) error {
			if c.Event == toolsy.EventResult && c.TypedResult != expected {
				return prompttools.ErrProjection
			}
			return nil
		})
		if err != nil {
			return toolsy.ToolOutcome{}, err
		}
	}
	return w.outcome(ctx, id, expected)
}
func (w *workerHost) write(ctx context.Context, id prompttools.Identity, in input) (receipt, error) {
	return receipt{OperationID: id.OperationID, Value: in.Value, Accepted: true}, w.allowed(ctx)
}
func (w *workerHost) verify(ctx context.Context, link savedLink) error {
	if link.Runtime != "local/"+link.ID.ActivityID {
		return prompttools.ErrIdentity
	}
	return w.allowed(ctx)
}
