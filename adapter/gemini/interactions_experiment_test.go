package gemini

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdk "google.golang.org/genai/interactions"
	gi "google.golang.org/genai/interactions/models/interactions"
	"google.golang.org/genai/interactions/models/operations"

	"github.com/skosovsky/prompty"
)

const interactionURL = "https://fixture.invalid"

// The host survives a client restart. It never learns authority from a handle.
type interactionHost struct {
	now       time.Time
	expires   map[string]time.Time
	completed map[string]bool
	allowed   bool
}

type interactionReplay struct {
	paths, bodies []string
	reply         string
}

func (r *interactionReplay) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	var body []byte
	if req.Body != nil {
		defer req.Body.Close()
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	r.paths = append(r.paths, req.Method+" "+req.URL.String())
	r.bodies = append(r.bodies, string(body))
	return &http.Response{
		Request:    req,
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(r.reply)),
	}, nil
}

type interactionTrial struct {
	service *sdk.Interactions
	host    *interactionHost
	profile prompty.ProfileIdentity
	closed  bool
}

func newTrial(host *interactionHost, r *interactionReplay) *interactionTrial {
	client := sdk.New(
		sdk.WithClient(&http.Client{Transport: r}),
		sdk.WithServerURL(interactionURL),
		sdk.WithAPIVersion("v1beta"),
	)
	return &interactionTrial{
		service: client.Interactions,
		host:    host,
		profile: prompty.ProfileIdentity{
			Provider: "gemini.interactions",
			Endpoint: interactionURL + "/v1beta",
			Model:    string(gi.ModelGemini25Pro),
		},
	}
}

func (m *interactionTrial) Close() error { m.closed = true; return nil }

func (m *interactionTrial) check(ctx context.Context, h prompty.RemoteResponseHandle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if prompty.ValidateRemoteResponseHandle(h) != nil || h.Identity != m.profile || h.AccountBinding != "host" ||
		!h.Background ||
		!h.Store {
		return prompty.ErrRemoteResponseScope
	}
	if m.closed || !m.host.allowed || !m.host.now.Before(m.host.expires[h.ProviderID]) {
		return prompty.ErrRemoteResponseUnavailable
	}
	return nil
}

func (m *interactionTrial) Create(
	ctx context.Context,
	req prompty.RemoteResponseRequest,
) (*prompty.RemoteResponseResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e := req.Execution
	if m.closed || !m.host.allowed || !req.Background || req.Store == nil || !*req.Store || e == nil ||
		len(e.Messages) != 1 ||
		e.Messages[0].Role != prompty.RoleUser ||
		len(e.Messages[0].Content) != 1 {
		return nil, prompty.ErrRemoteResponse
	}
	text, ok := e.Messages[0].Content[0].(prompty.TextPart)
	if !ok || e.ModelOptions != nil && e.ModelOptions.Model != m.profile.Model {
		return nil, prompty.ErrRemoteResponseScope
	}
	input := gi.NewInteractionsInput(text.Text)
	body := gi.CreateModelInteraction{
		Input:      &input,
		Model:      gi.ModelGemini25Pro,
		Background: new(true),
		Store:      new(true),
	}
	if prev := req.Previous; prev != nil {
		if err := m.check(ctx, *prev); err != nil {
			return nil, err
		}
		if prev.Status != prompty.RemoteResponseCompleted || !m.host.completed[prev.ProviderID] {
			return nil, prompty.ErrRemoteResponseUnavailable
		}
		body.PreviousInteractionID = &prev.ProviderID
	}
	res, err := m.service.Create(
		ctx,
		operations.CreateInteractionRequest{Body: operations.NewCreateInteractionRequestBody(body)},
	)
	if err != nil {
		return nil, err
	}
	got := res.GetInteraction()
	if got == nil || got.ID == nil || *got.ID == "" || got.Model == nil || string(*got.Model) != m.profile.Model ||
		got.Status != gi.InteractionStatusInProgress {
		return nil, prompty.ErrRemoteResponseUnknown
	}
	h := prompty.RemoteResponseHandle{
		Identity:       m.profile,
		Format:         prompty.RemoteResponseWireFormat,
		AccountBinding: "host",
		ProviderID:     *got.ID,
		Background:     true,
		Store:          true,
		Status:         prompty.RemoteResponseRunning,
	}
	if prompty.ValidateRemoteResponseHandle(h) != nil || !m.host.expires[h.ProviderID].IsZero() {
		return nil, prompty.ErrRemoteResponseUnknown
	}
	m.host.expires[h.ProviderID] = m.host.now.Add(time.Hour)
	return &prompty.RemoteResponseResult{Handle: &h}, nil
}

func (m *interactionTrial) Get(
	ctx context.Context,
	h prompty.RemoteResponseHandle,
	_ ...prompty.RemoteResponseOperationOptions,
) (*prompty.RemoteResponseResult, error) {
	if err := m.check(ctx, h); err != nil {
		return nil, err
	}
	res, err := m.service.Get(ctx, operations.GetInteractionByIDRequest{ID: h.ProviderID})
	if err != nil {
		return nil, err
	}
	got := res.GetInteraction()
	if !m.matches(got, h) || got.Status != gi.InteractionStatusCompleted || got.OutputText == nil ||
		*got.OutputText == "" {
		return nil, prompty.ErrRemoteResponseUnknown
	}
	h.Status = prompty.RemoteResponseCompleted
	m.host.completed[h.ProviderID] = true
	response := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: *got.OutputText}})
	response.Model = h.Identity.Model
	return &prompty.RemoteResponseResult{Handle: &h, Response: response}, nil
}

func (m *interactionTrial) matches(got *gi.Interaction, h prompty.RemoteResponseHandle) bool {
	return got != nil && got.ID != nil && *got.ID == h.ProviderID && got.Model != nil &&
		string(*got.Model) == m.profile.Model
}

func (m *interactionTrial) Cancel(
	ctx context.Context,
	h prompty.RemoteResponseHandle,
	_ ...prompty.RemoteResponseOperationOptions,
) (*prompty.RemoteResponseResult, error) {
	if err := m.check(ctx, h); err != nil {
		return nil, err
	}
	res, err := m.service.Cancel(ctx, operations.CancelInteractionByIDRequest{ID: h.ProviderID})
	if err != nil || !m.matches(res.GetInteraction(), h) || res.Interaction.Status != gi.InteractionStatusCancelled {
		return &prompty.RemoteResponseResult{Handle: &h}, prompty.ErrRemoteResponseUnknown
	}
	h.Status = prompty.RemoteResponseCanceled
	delete(m.host.completed, h.ProviderID)
	return &prompty.RemoteResponseResult{Handle: &h}, nil
}

func (m *interactionTrial) remove(ctx context.Context, h prompty.RemoteResponseHandle) error {
	if err := m.check(ctx, h); err != nil {
		return err
	}
	if _, err := m.service.Delete(ctx, operations.DeleteInteractionRequest{ID: h.ProviderID}); err != nil {
		return err
	}
	delete(m.host.expires, h.ProviderID)
	delete(m.host.completed, h.ProviderID)
	return nil
}

func TestOfflineInteractions(t *testing.T) {
	// Arrange.
	host := &interactionHost{
		now:       time.Unix(1, 0),
		expires:   map[string]time.Time{},
		completed: map[string]bool{},
		allowed:   true,
	}
	r := &interactionReplay{reply: `{"id":"i1","model":"gemini-2.5-pro","status":"in_progress"}`}
	trial := newTrial(host, r)
	var manager prompty.RemoteResponseManager = trial
	ctx := t.Context()
	req := prompty.RemoteResponseRequest{
		Execution:  prompty.SimplePrompt("document"),
		Background: true,
		Store:      new(false),
	}
	// Act.
	_, err := manager.Create(ctx, req)
	// Assert.
	require.Error(t, err)
	require.Empty(t, r.paths)
	req.Store = new(true)
	created, err := manager.Create(ctx, req)
	require.NoError(t, err)
	require.JSONEq(t, `{"background":true,"input":"document","model":"gemini-2.5-pro","store":true}`, r.bodies[0])
	h := *created.Handle
	deniedInteraction(t, manager, host, r, h)
	// Arrange. Serialize before closing the local reader.
	wire, err := prompty.EncodeRemoteResponseHandle(h)
	require.NoError(t, err)
	r.reply = `{"id":"i1","model":"gemini-2.5-pro","status":"completed","output_text":"answer","steps":[{"type":"model_output","content":[{"type":"text","text":"answer"}]}]}`
	original, err := manager.Get(ctx, h)
	require.NoError(t, err)
	// Act.
	require.NoError(t, trial.Close())
	_, err = manager.Get(ctx, h)
	// Assert.
	require.ErrorIs(t, err, prompty.ErrRemoteResponseUnavailable)
	require.Len(t, r.paths, 2)
	// Arrange.
	restored, err := prompty.DecodeRemoteResponseHandle(wire)
	require.NoError(t, err)
	restarted := newTrial(host, r)
	manager = restarted
	// Act.
	for range 2 {
		result, readErr := manager.Get(ctx, restored)
		// Assert.
		require.NoError(t, readErr)
		require.Equal(t, original, result)
		text, readErr := result.Response.CompletedText()
		require.NoError(t, readErr)
		require.Equal(t, "answer", text)
		req.Previous = result.Handle
	}
	// Arrange.
	req.Execution = prompty.SimplePrompt("next")
	r.reply = `{"id":"i2","model":"gemini-2.5-pro","status":"in_progress"}`
	// Act.
	next, err := manager.Create(ctx, req)
	// Assert.
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.bodies[4]), &body))
	require.Equal(t, "i1", body["previous_interaction_id"])
	require.Equal(t, "next", body["input"])
	// Act. A successful HTTP response still reports work in progress.
	unknown, err := manager.Cancel(ctx, *next.Handle)
	// Assert.
	require.ErrorIs(t, err, prompty.ErrRemoteResponseUnknown)
	require.Equal(t, prompty.RemoteResponseRunning, unknown.Handle.Status)
	require.Len(t, r.paths, 6)
	r.reply = `{"id":"i2","model":"gemini-2.5-pro","status":"cancelled"}`
	canceled, err := manager.Cancel(ctx, *next.Handle)
	require.NoError(t, err)
	require.Equal(t, prompty.RemoteResponseCanceled, canceled.Handle.Status)
	require.Contains(t, host.expires, "i2")
	r.reply = `{}`
	require.NoError(t, restarted.remove(ctx, *canceled.Handle))
	_, err = manager.Get(ctx, *next.Handle)
	require.ErrorIs(t, err, prompty.ErrRemoteResponseUnavailable)
	host.now = host.now.Add(time.Hour)
	_, err = manager.Get(ctx, restored)
	require.ErrorIs(t, err, prompty.ErrRemoteResponseUnavailable)
	_, err = manager.Create(ctx, req)
	require.ErrorIs(t, err, prompty.ErrRemoteResponseUnavailable)
	const path = interactionURL + "/v1beta/interactions"
	require.Equal(
		t,
		[]string{
			"POST " + path,
			"GET " + path + "/i1",
			"GET " + path + "/i1",
			"GET " + path + "/i1",
			"POST " + path,
			"POST " + path + "/i2/cancel",
			"POST " + path + "/i2/cancel",
			"DELETE " + path + "/i2",
		},
		r.paths,
	)
}

func deniedInteraction(
	t *testing.T,
	manager prompty.RemoteResponseManager,
	host *interactionHost,
	r *interactionReplay,
	h prompty.RemoteResponseHandle,
) {
	t.Helper()
	for _, name := range []string{"endpoint", "provider", "account", "model", "id", "access", "canceled"} {
		t.Run(name, func(t *testing.T) {
			// Arrange.
			wrong := h
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "endpoint":
				wrong.Identity.Endpoint += "/wrong"
			case "provider":
				wrong.Identity.Provider = "other"
			case "account":
				wrong.AccountBinding = "other"
			case "model":
				wrong.Identity.Model = "other"
			case "id":
				wrong.ProviderID = "i3"
			case "access":
				host.allowed = false
				defer func() { host.allowed = true }()
			case "canceled":
				cancel()
			}
			// Act.
			_, getErr := manager.Get(ctx, wrong)
			_, cancelErr := manager.Cancel(ctx, wrong)
			// Assert.
			require.Error(t, getErr)
			require.Error(t, cancelErr)
			require.Len(t, r.paths, 1)
		})
	}
}
