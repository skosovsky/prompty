package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	p "github.com/skosovsky/prompty"
	d "github.com/skosovsky/prompty/integration/toolsy"
	"github.com/skosovsky/toolsy"
	"github.com/skosovsky/toolsy/adapters/execution/filejournal"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type clinic struct {
	*recoveryHost
	current d.Identity
	revoked bool
	view    *toolsy.RegistryView
	tool    toolsy.Tool
}
type booking struct {
	Doctor string `json:"doctor"`
}
type crashStore struct{ indexedJournal }

func (s crashStore) Finish(ctx context.Context, f toolsy.OperationFinish) error {
	if err := s.Store.Finish(ctx, f); err != nil {
		return err
	}
	if f.State == toolsy.OperationCompleted && os.Getenv("CLINIC_FIXTURE_PHASE") == "approve" {
		os.Exit(89)
	}
	return nil
}
func event(name string) error {
	f, err := os.OpenFile("events", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(name + "\n")
	return errors.Join(err, f.Sync(), f.Close())
}
func newClinic(t *testing.T) *clinic {
	dir, err := os.Getwd()
	require.NoError(t, err)
	journal, err := filejournal.Open(filepath.Join(dir, "operations"), 0)
	require.NoError(t, err)
	c := &clinic{recoveryHost: &recoveryHost{dir: ".", journal: journal}}
	profile, err := toolsy.NewOperationProfile(toolsy.OperationProfileConfig{
		Store: crashStore{indexedJournal{Store: journal, host: c.recoveryHost}}, Clock: time.Now, Lease: time.Minute, Issuer: "host",
		Codec: toolsy.JSONResultCodec[string, string]{},
		Prepare: func(ctx context.Context, call toolsy.PreparedCall) (toolsy.OperationIntent, error) {
			id, ok := d.IdentityFromContext(ctx)
			if !ok {
				id = c.current
			}
			if id.CallID != call.Input.CallID || id != c.identity(id.CallID, id.AttemptID) {
				return toolsy.OperationIntent{}, d.ErrIdentity
			}
			grant, err := c.issueGrant(ctx, id)
			return toolsy.OperationIntent{Namespace: "fixture", Subject: "user", Scope: "tenant", PolicyFingerprint: "v1", OperationID: id.OperationID, AttemptID: id.AttemptID, DownstreamKey: id.ActivityID, CanonicalDigest: "doctor-1", CanonicalRules: "v1", DisplayJSON: []byte("{}"), GrantID: grant}, err
		}})
	require.NoError(t, err)
	c.tool, err = toolsy.NewTool("request_booking", "Ask doctor", func(ctx context.Context, _ *toolsy.RunEnv, in booking) (string, error) {
		if c.revoked || in.Doctor != "d1" {
			return "", d.ErrAccess
		}
		for _, effect := range []string{"request", "alert"} {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if err := event(effect); err != nil {
				return "", err
			}
			if err := c.put(effect+"-proof", "booking-1"); err != nil {
				return "", err
			}
		}
		return "waiting-for-doctor", nil
	}, toolsy.WithRequiresConfirmation())
	require.NoError(t, err)
	reg, err := toolsy.NewRegistryBuilder(toolsy.WithExecutionProfile(profile), toolsy.WithOnAfterExecute(d.ObserveExecution)).Add(c.tool).Build()
	require.NoError(t, err)
	c.view, err = reg.View(toolsy.RegistryViewSpec{ToolNames: []string{"request_booking"}})
	require.NoError(t, err)
	return c
}
func (c *clinic) identity(call, attempt string) d.Identity {
	return d.Identity{CallID: call, OperationID: "booking-1", ActivityID: "send-booking", AttemptID: attempt}
}
func (c *clinic) access(ctx context.Context) (d.Grant, error) {
	if c.revoked {
		return d.Grant{}, d.ErrAccess
	}
	return d.Grant{ViewID: c.view.Snapshot().ID, Names: []string{"request_booking"}}, ctx.Err()
}
func (c *clinic) record(_ context.Context, id d.Identity, _ toolsy.ToolOutcome, err error) error {
	if pending, ok := errors.AsType[*toolsy.PendingApprovalError](err); ok {
		return c.put("binding-"+id.OperationID, pending.Challenge.Binding)
	}
	return nil
}
func (c *clinic) first(req *p.PromptExecution) (*p.Response, error) {
	if len(req.Tools) != 1 || req.Tools[0].Name != "request_booking" {
		return nil, d.ErrAccess
	}
	if err := event("model"); err != nil {
		return nil, err
	}
	r := p.NewResponse([]p.ContentPart{p.ToolCallPart{ID: "native-booking", Name: "request_booking", Args: `{"doctor":"d1"}`}})
	r.ProviderState = []p.PartState{{PartIndex: 0, Envelope: p.ProviderEnvelope{Scope: destination, Codec: "fixture.signed", Format: p.ProviderStateFormat, Payload: []byte{255, 1, 0}, Required: true}}}
	return r, c.register(req, r)
}
func (c *clinic) removeSignature(t *testing.T) {
	var head fixtureHead
	require.NoError(t, c.get("owner", &head))
	r, err := p.DecodeResponseJSON(head.Response)
	require.NoError(t, err)
	r.ProviderState = nil
	wire, err := p.MarshalResponse(r, p.WirePolicy{State: p.StatePreserve})
	require.NoError(t, err)
	head.Response, err = json.Marshal(wire)
	require.NoError(t, err)
	require.NoError(t, c.put("owner", head))
}
func (c *clinic) proof(effect string) error {
	if err := event("check-" + effect + "-proof"); err != nil {
		return err
	}
	if _, err := os.Stat("missing-" + effect); !errors.Is(err, os.ErrNotExist) {
		return d.ErrUnknown
	}
	var op string
	if err := c.get(effect+"-proof", &op); err != nil || op != "booking-1" {
		return d.ErrUnknown
	}
	return nil
}

// The trusted fixture signs once. Later processes deliver the same decision.
func (c *clinic) consent(ctx context.Context, phase string, run d.StoredRun) error {
	if _, err := c.access(ctx); err != nil {
		return err
	}
	state := run.Response.ProviderState
	if len(state) != 1 || !state[0].Envelope.Required || state[0].Envelope.Scope != destination || string(state[0].Envelope.Payload) != "\xff\x01\x00" {
		return p.ErrStateUnavailable
	}
	key, err := os.ReadFile("secret")
	if err != nil {
		return err
	}
	var owner fixtureHead
	if err = c.get("owner", &owner); err != nil {
		return err
	}
	mac := hmac.New(sha256.New, key)
	if err = json.NewEncoder(mac).Encode([]any{"approve-1", "booking-1", owner.Scope, owner.Request, owner.Response}); err != nil {
		return err
	}
	if phase == "approve" {
		return c.put("consent", mac.Sum(nil))
	}
	var sig []byte
	if c.get("consent", &sig) != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		return d.ErrDecision
	}
	return errors.Join(c.proof("request"), c.proof("alert"))
}
func status(next *p.PromptExecution) (string, error) {
	if len(next.Messages) != 3 || len(next.Messages[1].ProviderState) != 1 || len(next.Messages[2].Content) != 1 {
		return "", d.ErrIncomplete
	}
	result, ok := next.Messages[2].Content[0].(p.ToolResultPart)
	if !ok || result.ToolCallID != "native-booking" || result.Name != "request_booking" || result.IsError || len(result.Content) != 1 {
		return "", d.ErrIdentity
	}
	text, ok := result.Content[0].(p.TextPart)
	if !ok || text.Text != `"waiting-for-doctor"` {
		return "", d.ErrUnknown
	}
	return "waiting-for-doctor", nil
}
