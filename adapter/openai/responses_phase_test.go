package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

const phaseAnswer = `{"id":12}`
const commentaryPhase = "commentary"
const answerPhase = "final_answer"

type phaseFixture struct{ phase, text string }

func phaseEvents(items ...phaseFixture) []string {
	var events, output []string
	for i, item := range items {
		parts := outputResponseSSEFixture(item.text, "completed", item.phase == "refusal")
		if i == 0 {
			events = append(events, parts[0])
		}
		for j := 1; j <= 5; j++ {
			value := strings.NewReplacer(`"output_index":0`, `"output_index":`+strconv.Itoa(i), "msg_fixture", "msg_"+strconv.Itoa(i)).
				Replace(parts[j])
			if item.phase != "" && item.phase != "refusal" {
				value = strings.Replace(value, `"role":"assistant"`, `"role":"assistant","phase":"`+item.phase+`"`, 1)
			}
			events = append(events, value)
		}
		output = append(output, strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"item":`, 2)[1], "}"))
	}
	return append(
		events,
		`{"type":"response.completed","response":{"id":"resp_fixture","model":"fixture","status":"completed","output":[`+strings.Join(
			output,
			",",
		)+`]}}`,
	)
}

func phaseExecution() *prompty.PromptExecution {
	e := prompty.SimplePrompt("fixture")
	e.ResponseFormat = &prompty.SchemaDefinition{
		Name: "answer",
		Schema: []byte(
			`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`,
		),
	}
	return e
}

func TestAuditAssistantPhase(t *testing.T) {
	t.Parallel()
	intro := phaseFixture{commentaryPhase, "Checking..."}
	final := phaseFixture{answerPhase, phaseAnswer}
	plain := phaseFixture{"", phaseAnswer}
	for _, tc := range []struct {
		name  string
		items []phaseFixture
		valid bool
	}{
		{"mixed", []phaseFixture{intro, final}, true},
		{"single", []phaseFixture{plain}, true},
		{"final", []phaseFixture{final}, true},
		{"commentary", []phaseFixture{{commentaryPhase, phaseAnswer}}, false},
		{"bad_then_refusal", []phaseFixture{{"other", "Checking..."}, {"refusal", "denied"}}, false},
		{"unknown", []phaseFixture{{"other", phaseAnswer}}, false},
		{"twice", []phaseFixture{final, final}, false},
		{"ambiguous", []phaseFixture{plain, final}, false},
		{"refusal", []phaseFixture{intro, {"refusal", "denied"}}, false},
		{"switch", []phaseFixture{final}, false},
		{"eof", []phaseFixture{intro, final}, false},
	} {
		for _, op := range []string{"sync", "stream", "get"} {
			if op != "stream" && (tc.name == "switch" || tc.name == "eof") {
				continue
			}
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				runPhaseFixture(t, tc.name, op, tc.items, tc.valid)
			})
		}
	}
}

func runPhaseFixture(t *testing.T, name, op string, items []phaseFixture, valid bool) {
	t.Helper()
	// Arrange
	events := phaseEvents(items...)
	for _, i := range []int{0, len(events) - 1} {
		events[i] = strings.Replace(
			events[i],
			`"model":"fixture"`,
			`"model":"fixture","text":{"format":{"type":"json_schema","name":"answer"}}`,
			1,
		)
	}
	fixture := strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"response":`, 2)[1], "}")
	if name == "switch" {
		events[1] = strings.ReplaceAll(events[1], answerPhase, commentaryPhase)
	}
	if name == "eof" {
		events = events[:len(events)-1]
	}
	var count atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		if op == "stream" {
			writeResponseSSEFixture(w, events)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()
	m := responseFixtureAdapter(server)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	req := prompty.RemoteResponseRequest{Execution: phaseExecution(), Store: new(true)}
	prepared, err := m.prepareCreate(req, "")
	require.NoError(t, err)
	h := remoteFixtureHandle(m)
	h.OutputSchemaDigest = prepared.handle.OutputSchemaDigest
	var result *prompty.RemoteResponseResult
	// Act
	result, err = invokePhaseOperation(t, op, m, req, h)
	// Assert
	require.EqualValues(t, 1, count.Load())
	if !valid {
		if name == "bad_then_refusal" && op != "stream" {
			require.Equal(t, prompty.OutcomeRefusal, result.Response.Outcome)
		}
		require.Error(t, err)
		if result != nil && result.Response != nil {
			require.NotEqual(t, prompty.OutcomeCompleted, result.Response.Outcome)
		}
		return
	}
	require.NoError(t, err)
	text, err := result.Response.CompletedText()
	require.NoError(t, err)
	require.Equal(t, phaseAnswer, text)
	wire, err := prompty.MarshalResponse(result.Response, prompty.WirePolicy{State: prompty.StatePreserve})
	require.NoError(t, err)
	data, err := json.Marshal(wire)
	require.NoError(t, err)
	require.Contains(t, string(data), "openai.responses.output_order.v2")
	if name == "mixed" {
		require.Contains(t, string(data), commentaryPhase)
		require.Contains(t, string(data), answerPhase)
	}
}

func invokePhaseOperation(
	t *testing.T,
	op string,
	m *Responses,
	req prompty.RemoteResponseRequest,
	h prompty.RemoteResponseHandle,
) (*prompty.RemoteResponseResult, error) {
	t.Helper()
	var result *prompty.RemoteResponseResult
	var err error
	switch op {
	case "stream":
		st := m.CreateStream(t.Context(), req)
		for chunk, streamErr := range st.Events() {
			if streamErr != nil {
				err = streamErr
			}
			if chunk != nil {
				for _, part := range chunk.Content {
					if text, ok := part.(prompty.TextPart); ok {
						require.NotContains(t, text.Text, "Checking...")
					}
				}
			}
		}
		result = st.RemoteResult()
	case "get":
		result, err = m.Get(
			t.Context(),
			h,
			prompty.RemoteResponseOperationOptions{OutputSchema: req.Execution.ResponseFormat},
		)
	default:
		result, err = m.Create(t.Context(), req)
	}

	return result, err
}

func TestPhaseReplayAndPreviousTLS(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{commentaryPhase, "Checking..."}, phaseFixture{answerPhase, phaseAnswer})
	fixture := strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"response":`, 2)[1], "}")
	requests := make(chan string, 8)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		requests <- string(data)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fixture)
	}))
	defer server.Close()
	m := hostedFixtureAdapter(server)
	created, err := m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: phaseExecution(), Store: new(true)})
	require.NoError(t, err)
	<-requests
	preserved := phaseHistory(t, created.Response, prompty.StatePreserve)
	next := prompty.SimplePrompt("continue")
	next.Messages = append([]prompty.ChatMessage{preserved}, next.Messages...)

	// Act
	_, err = m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: next, Store: new(false)})
	require.NoError(t, err)
	_, err = m.Create(
		t.Context(),
		prompty.RemoteResponseRequest{
			Execution: prompty.SimplePrompt("next"),
			Previous:  created.Handle,
			Store:     new(true),
		},
	)
	require.NoError(t, err)

	// Assert
	require.Len(t, requests, 2)
	local, remote := <-requests, <-requests
	require.Contains(t, local, commentaryPhase)
	require.Greater(t, strings.Index(local, answerPhase), strings.Index(local, commentaryPhase))
	require.NotContains(t, local, "previous_response_id")
	require.Contains(t, remote, `"previous_response_id":"resp_fixture"`)
	require.NotContains(t, remote, "Checking...")
	require.NotContains(t, remote, answerPhase)
	_, err = m.Create(
		t.Context(),
		prompty.RemoteResponseRequest{Execution: next, Previous: created.Handle, Store: new(true)},
	)
	require.ErrorIs(t, err, prompty.ErrProviderState)
	_, err = m.Get(t.Context(), *created.Handle)
	require.ErrorIs(t, err, prompty.ErrSchemaValidatorRequired)
	rejectBrokenHistory(t, m, created.Response)
	require.Empty(t, requests)
}

func phaseHistory(t *testing.T, response *prompty.Response, state prompty.StateProjection) prompty.ChatMessage {
	t.Helper()
	wire, err := prompty.MarshalResponse(response, prompty.WirePolicy{State: state})
	require.NoError(t, err)
	data, err := json.Marshal(wire)
	require.NoError(t, err)
	restored, err := prompty.DecodeResponseJSON(data)
	require.NoError(t, err)
	msg, err := restored.AssistantMessage()
	require.NoError(t, err)
	return msg
}

func rejectBrokenHistory(t *testing.T, m *Responses, response *prompty.Response) {
	t.Helper()
	for _, kind := range []string{"omit", "flat", "phase", "scope", "account", "index"} {
		history := phaseHistory(t, response, prompty.StatePreserve)
		other := *m
		switch kind {
		case "omit":
			history = phaseHistory(t, response, prompty.StateOmit)
		case "flat":
			history.MessageAnnotations = nil
		case "scope":
			history.MessageAnnotations[0].Scope.Model = "foreign"
		case "account":
			other.accountBinding = "foreign"
		case "phase", "index":
			a := &history.MessageAnnotations[0]
			var manifest responseHistoryManifest
			require.NoError(t, json.Unmarshal(a.Value, &manifest))
			if kind == "phase" {
				manifest.Items[0].Source = []byte(
					strings.Replace(string(manifest.Items[0].Source), commentaryPhase, answerPhase, 1),
				)
			} else {
				manifest.Items[0].Part = new(100)
			}
			data, err := json.Marshal(manifest)
			require.NoError(t, err)
			a.Value = data
		}
		_, err := other.Create(
			t.Context(),
			prompty.RemoteResponseRequest{
				Execution: prompty.NewExecution([]prompty.ChatMessage{history}),
				Store:     new(false),
			},
		)
		require.Error(t, err, kind)
	}
}

func TestResponsesStrictPhaseSource(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{answerPhase, phaseAnswer})
	good := strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"response":`, 2)[1], "}")
	for _, body := range []string{
		strings.Replace(good, `"output":`, `"error":{"code":"error"},"output":`, 1),
		strings.Replace(good, `"output":`, `"incomplete_details":{"reason":"max_output_tokens"},"output":`, 1),
		strings.Replace(good, `"annotations":[]`, `"annotations":"broken"`, 1),
		strings.Replace(good, `"annotations":[]`, `"annotations":[{"type":"url_citation","url":"https://example.org","title":"source","start_index":"bad","end_index":1}]`, 1),
		strings.Replace(good, `"phase":"final_answer"`, `"Phase":"commentary"`, 1),
		strings.Replace(good, `"id":"msg_0"`, `"id":123`, 1),
		strings.Replace(good, `"id":"msg_0"`, `"id":"msg_0","ID":"other"`, 1),
		strings.Replace(good, `"id":"msg_0"`, `"id":" msg_0 "`, 1),
		strings.Replace(good, `"text":"{\"id\":12}"`, `"text":"{\"id\":"},{"type":"output_text","text":12},{"type":"output_text","text":"}"`, 1),
		strings.Replace(good, `"text":"{\"id\":12}"`, `"text":"wrong"`, 1),
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(server.Close)
		m := responseFixtureAdapter(server)
		exec := phaseExecution()

		// Act
		result, err := m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: exec, Store: new(true)})
		require.Error(t, err)
		require.NotNil(t, result.Handle)
		got, getErr := m.Get(
			t.Context(),
			*result.Handle,
			prompty.RemoteResponseOperationOptions{OutputSchema: exec.ResponseFormat},
		)

		// Assert
		require.Error(t, getErr)
		for _, observed := range []*prompty.RemoteResponseResult{result, got} {
			require.Equal(t, prompty.RemoteResponseUnknown, observed.Handle.Status)
			require.True(t, observed.Response.ContinuationUnavailable)
			text, textErr := observed.Response.CompletedText()
			require.Error(t, textErr)
			require.Empty(t, text)
		}
	}
}

func TestResponsesRejectConflictingItemEvidence(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"late_status", "late_private", "order", "added", "hosted", "summary", "search_failed", "bad_index"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange
			events := conflictingEvidence(kind)
			server := httptest.NewTLSServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeResponseSSEFixture(w, events) }),
			)
			defer server.Close()
			m := localToolsFixtureAdapter(server)
			m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
			e := prompty.SimplePrompt("fixture")
			e.Tools = responseToolDefinitions()
			e.Requirements.Capabilities = []string{prompty.CapabilityProviderState}
			e = withResponseHostedTools(e, []prompty.HostedToolRequest{{Kind: HostedWebSearch}})
			// Act
			stream := m.CreateStream(t.Context(), prompty.RemoteResponseRequest{Execution: e, Store: new(false)})
			for range stream.Events() {
			}
			// Assert
			require.Error(t, stream.Status().Err)
		})
	}
}

func conflictingEvidence(kind string) []string {
	events := mixedResponseSSEFixture(true)
	events[6] = strings.Replace(events[6], `,"encrypted_content":"opaque"`, "", 1)
	switch kind {
	case "summary":
		for _, i := range []int{4, 5} {
			events[i] = strings.Replace(events[i], "plan", `pl\n\nan`, 1)
		}
		for _, i := range []int{6, 22} {
			events[i] = strings.Replace(
				events[i],
				`"text":"plan"}`,
				`"text":"pl"},{"type":"summary_text","text":"an"}`,
				1,
			)
		}
	case "search_failed":
		for _, i := range []int{21, 22} {
			events[i] = strings.Replace(
				events[i],
				`"web_search_call","status":"completed"`,
				`"web_search_call","status":"failed"`,
				1,
			)
		}
	case "bad_index":
		for _, i := range []int{14, 16, 22} {
			events[i] = strings.Replace(events[i], `"start_index":0`, `"start_index":"bad"`, 1)
		}
	case "late_status":
		events[6] = strings.Replace(events[6], "completed", "incomplete", 1)
	case "late_private":
		events[6] = strings.Replace(
			events[6],
			`"summary":`,
			`"content":[{"type":"reasoning_text","text":"other"}],"summary":`,
			1,
		)
	case "order":
		events[8], events[9], events[10] = events[10], events[8], events[9]
	case "added":
		events[7] = strings.Replace(events[7], "in_progress", "invalid", 1)
	case "hosted":
		for _, i := range []int{21, 22} {
			events[i] = strings.Replace(
				events[i],
				`"web_search_call","status":"completed"`,
				`"web_search_call","status":"searching"`,
				1,
			)
		}
	}
	return events
}

func TestResponsesParallelSearchReplay(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{commentaryPhase, "Checking..."}, phaseFixture{answerPhase, phaseAnswer})
	last := events[len(events)-1]
	events = events[:len(events)-1]
	var items []string
	for _, index := range []string{"2", "3"} {
		item := strings.Replace(streamHostedItem, "ws_fixture", "ws_"+index, 1)
		items = append(items, item)
		events = append(
			events,
			`{"type":"response.output_item.added","output_index":`+index+`,"item":`+strings.Replace(
				item,
				"completed",
				"in_progress",
				1,
			)+`}`,
		)
	}
	for i := range slices.Backward(items) {
		index := strconv.Itoa(i + 2)
		events = append(
			events,
			`{"type":"response.web_search_call.completed","item_id":"ws_`+index+`","output_index":`+index+`}`,
			`{"type":"response.output_item.done","output_index":`+index+`,"item":`+items[i]+`}`,
		)
	}
	events = append(events, strings.TrimSuffix(last, "]}}")+","+strings.Join(items, ",")+"]}}")
	var hits atomic.Int32
	nextBody := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			writeResponseSSEFixture(w, events)
			return
		}
		data, _ := io.ReadAll(r.Body)
		nextBody <- string(data)
		writeResponseFixture(w, "completed", "next")
	}))
	defer server.Close()
	m := hostedFixtureAdapter(server)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	e := withResponseHostedTools(phaseExecution(), []prompty.HostedToolRequest{{Kind: HostedWebSearch}})
	// Act
	stream := m.CreateStream(t.Context(), prompty.RemoteResponseRequest{Execution: e, Store: new(false)})
	for range stream.Events() {
	}
	require.NoError(t, stream.Status().Err)
	response := stream.RemoteResult().Response
	history := phaseHistory(t, response, prompty.StatePreserve)
	next := prompty.SimplePrompt("next")
	next.Messages = append([]prompty.ChatMessage{history}, next.Messages...)
	_, err := m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: next, Store: new(false)})
	// Assert
	require.NoError(t, err)
	require.EqualValues(t, 2, hits.Load())
	records, err := HostedSearchItems(response)
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, 2, records[0].OutputIndex)
	body := <-nextBody
	require.Contains(t, body, "ws_2")
	require.Greater(t, strings.Index(body, "ws_3"), strings.Index(body, "ws_2"))
}

func TestResponsesContradictionBlocksPrevious(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{answerPhase, phaseAnswer})
	last := strings.Replace(
		events[len(events)-1],
		`"status":"completed"`,
		`"status":"c\u006fmpleted","error":{"code":"bad"}`,
		1,
	)
	body := strings.TrimSuffix(strings.SplitN(last, `"response":`, 2)[1], "}")
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	m := responseFixtureAdapter(server)
	// Act
	result, err := m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: phaseExecution(), Store: new(true)})
	require.NotNil(t, result.Handle)
	_, nextErr := m.Create(
		t.Context(),
		prompty.RemoteResponseRequest{
			Previous:  result.Handle,
			Execution: prompty.SimplePrompt("next"),
			Store:     new(true),
		},
	)
	// Assert
	require.Error(t, err)
	require.Equal(t, prompty.RemoteResponseUnknown, result.Handle.Status)
	require.Empty(t, result.Handle.ToolCalls)
	require.Error(t, nextErr)
	require.EqualValues(t, 1, calls.Load())
}

func TestCitationCharacterBounds(t *testing.T) {
	t.Parallel()
	// Arrange
	for source, want := range map[string]bool{
		`{"type":"url_citation","title":"source","url":"https://example.org/?q=%zz","start_index":0,"end_index":1}`: false,
		`{"type":"url_citation","title":"source","url":"https://example.org","start_index":0,"end_index":2}`:        true,
		`{"type":"url_citation","title":"source","url":"https://example.org","start_index":3,"end_index":4}`:        false,
		`{"type":"url_citation","title":"source","url":"not a URI","start_index":0,"end_index":1}`:                  false,
		`{"type":"file_citation","filename":"f","file_id":"file_42","index":3}`:                                     false,
	} {
		fields := map[string]json.RawMessage{
			wireText:      json.RawMessage(`"яя"`),
			"annotations": json.RawMessage("[" + source + "]"),
		}
		// Act
		valid := validResponseAnnotations(fields)
		// Assert
		require.Equal(t, want, valid, source)
	}
}

func TestRefusalSurvivesMalformedSiblingAndHiddenEOF(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{"refusal", "denied"})
	for i, event := range events {
		events[i] = strings.Replace(event, `"role":"assistant"`, `"role":"assistant","phase":"commentary"`, 1)
	}
	last := events[len(events)-1]
	raw := strings.TrimSuffix(strings.SplitN(last, `"response":`, 2)[1], "}")
	damaged := strings.Replace(raw, `"annotations":[]`, `"annotations":[]},{"type":"output_text","text":12`, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, damaged)
			return
		}
		writeResponseSSEFixture(w, events[:len(events)-1])
	}))
	defer srv.Close()
	m := responseFixtureAdapter(srv)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	req := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
	// Act
	got, getErr := m.Get(t.Context(), remoteFixtureHandle(m))
	stream := m.CreateStream(t.Context(), req)
	for range stream.Events() {
	}
	// Assert
	require.Error(t, getErr)
	require.Equal(t, prompty.OutcomeRefusal, got.Response.Outcome)
	require.ErrorIs(t, stream.Status().Err, prompty.ErrStreamProtocol)
	require.Equal(t, prompty.OutcomeRefusal, stream.Status().Result.Outcome)
	require.Empty(t, stream.Status().Result.Content)
}

func TestUnverifiedTerminalCannotAuthorizePrevious(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{answerPhase, "answer"})
	last := len(events) - 1
	events[last] = strings.Replace(events[last], `"text":"answer"`, `"text":"other"`, 1)
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			writeResponseSSEFixture(w, events)
			return
		}
		writeResponseFixture(w, "completed", "answer")
	}))
	defer srv.Close()
	m := responseFixtureAdapter(srv)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	req := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
	// Act
	stream := m.CreateStream(t.Context(), req)
	for range stream.Events() {
	}
	req.Previous = stream.RemoteResult().Handle
	_, prevErr := m.Create(t.Context(), req)
	// Assert
	require.ErrorIs(t, stream.Status().Err, prompty.ErrStreamProtocol)
	require.Error(t, prevErr)
	require.EqualValues(t, 1, calls.Load())
	require.Equal(t, prompty.RemoteResponseUnknown, req.Previous.Status)
	require.Equal(t, "resp_fixture", req.Previous.ProviderID)
}

func TestProgressSnapshotAfterDone(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{answerPhase, commentaryPhase} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			// Arrange
			events := phaseEvents(phaseFixture{answerPhase, phaseAnswer})
			terminal := events[len(events)-1]
			progress := strings.NewReplacer("response.completed", "response.in_progress", answerPhase, phase).
				Replace(terminal)
			progress = strings.Replace(progress, `"status":"completed"`, `"status":"in_progress"`, 1)
			events = append(events[:len(events)-1], progress, terminal)
			server := httptest.NewTLSServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeResponseSSEFixture(w, events) }),
			)
			defer server.Close()
			m := responseFixtureAdapter(server)
			m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
			// Act
			stream := m.CreateStream(
				t.Context(),
				prompty.RemoteResponseRequest{Execution: phaseExecution(), Store: new(true)},
			)
			for range stream.Events() {
			}
			// Assert
			if phase == answerPhase {
				require.NoError(t, stream.Status().Err)
				return
			}
			require.ErrorIs(t, stream.Status().Err, prompty.ErrStreamProtocol)
			require.NotEqual(t, prompty.RemoteResponseCompleted, stream.RemoteResult().Handle.Status)
		})
	}
}

func TestStreamRefusalOverridesConflictingEvidence(t *testing.T) {
	t.Parallel()
	for _, eventIndex := range []int{5, 6, 7} {
		t.Run(strconv.Itoa(eventIndex), func(t *testing.T) {
			t.Parallel()
			// Arrange
			events := phaseEvents(phaseFixture{answerPhase, "answer"})
			refusal := phaseEvents(phaseFixture{"refusal", "denied"})
			if eventIndex == len(events) {
				events = append(events, refusal[len(refusal)-1])
				refusal = append(refusal, refusal[len(refusal)-1])
			}
			events[eventIndex] = strings.Replace(
				refusal[eventIndex],
				`"role":"assistant"`,
				`"role":"assistant","phase":"final_answer"`,
				1,
			)
			srv := httptest.NewTLSServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeResponseSSEFixture(w, events) }),
			)
			defer srv.Close()
			m := responseFixtureAdapter(srv)
			m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
			// Act
			stream := m.CreateStream(
				t.Context(),
				prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)},
			)
			for range stream.Events() {
			}
			// Assert
			require.ErrorIs(t, stream.Status().Err, prompty.ErrStreamProtocol)
			require.Equal(t, prompty.OutcomeRefusal, stream.Status().Result.Outcome)
			require.NotEqual(t, prompty.RemoteResponseCompleted, stream.RemoteResult().Handle.Status)
			text, err := stream.Status().Result.CompletedText()
			require.Error(t, err)
			require.Empty(t, text)
		})
	}
}

func TestCancelBeforeStreamFinishBlocksPrevious(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{answerPhase, phaseAnswer})
	var count atomic.Int32
	srv := httptest.NewTLSServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { count.Add(1); writeResponseSSEFixture(w, events) },
		),
	)
	defer srv.Close()
	m := hostedFixtureAdapter(srv)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Act
	stream := m.CreateStream(ctx, prompty.RemoteResponseRequest{Execution: phaseExecution(), Store: new(true)})
	var snapshot *prompty.Response
	for frame := range stream.Events() {
		if frame != nil && len(frame.MessageAnnotations) > 0 {
			snapshot = stream.RemoteResult().Response
			require.True(t, stream.Status().Result.ContinuationUnavailable)
			cancel()
		}
	}
	result := stream.RemoteResult()
	_, err := m.Create(
		t.Context(),
		prompty.RemoteResponseRequest{
			Execution: prompty.SimplePrompt("next"),
			Previous:  result.Handle,
			Store:     new(true),
		},
	)
	// Assert
	require.ErrorIs(t, stream.Status().Err, context.Canceled)
	require.NotNil(t, snapshot)
	history, historyErr := snapshot.AssistantMessage()
	require.NoError(t, historyErr)
	refused := prompty.NewExecution([]prompty.ChatMessage{history, prompty.NewUserMessage("next")})
	_, replayErr := m.Create(t.Context(), prompty.RemoteResponseRequest{Execution: refused, Store: new(false)})
	require.ErrorIs(t, replayErr, prompty.ErrStateUnavailable)
	require.Equal(t, prompty.RemoteResponseUnknown, result.Handle.Status)
	require.Error(t, err)
	require.EqualValues(t, 1, count.Load())
	text, textErr := result.Response.CompletedText()
	require.Error(t, textErr)
	require.Empty(t, text)
}

func TestGetForeignIDRevokesReturnedHandle(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"id":"resp_foreign","status":"completed","model":"fixture","output":[]}`)
			return
		}
		writeResponseFixture(w, "completed", "ok")
	}))
	defer srv.Close()
	m := responseFixtureAdapter(srv)
	request := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
	first, err := m.Create(t.Context(), request)
	require.NoError(t, err)
	// Act
	got, getErr := m.Get(t.Context(), *first.Handle)
	request.Previous = got.Handle
	_, nextErr := m.Create(t.Context(), request)
	// Assert
	require.ErrorIs(t, getErr, prompty.ErrRemoteResponseUnknown)
	require.Error(t, nextErr)
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, prompty.RemoteResponseCompleted, first.Handle.Status)
	require.Equal(t, prompty.RemoteResponseUnknown, got.Handle.Status)
	require.Equal(t, first.Handle.ProviderID, got.Handle.ProviderID)
}

func TestRefusalWithDuplicateSiblingField(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{"refusal", "denied"})
	last := len(events) - 1
	events[last] = strings.Replace(
		events[last],
		`"content":[`,
		`"content":[{"type":"output_text","text":"x","text":"y"},`,
		1,
	)
	body := strings.TrimSuffix(strings.SplitN(events[last], `"response":`, 2)[1], "}")
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 3 {
			writeResponseSSEFixture(w, events)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	m := responseFixtureAdapter(server)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	req := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
	for _, op := range []string{"sync", "get", "stream"} {
		// Act
		result, err := invokePhaseOperation(t, op, m, req, remoteFixtureHandle(m))
		// Assert
		require.Error(t, err)
		require.NotNil(t, result.Response)
		require.Equal(t, prompty.OutcomeRefusal, result.Response.Outcome)
		require.True(t, result.Response.ContinuationUnavailable)
		require.NotEqual(t, prompty.RemoteResponseCompleted, result.Handle.Status)
		text, textErr := result.Response.CompletedText()
		require.Error(t, textErr)
		require.Empty(t, text)
	}
	require.EqualValues(t, 3, calls.Load())
}

func TestAmbiguousRefusalPath(t *testing.T) {
	t.Parallel()
	// Arrange
	for _, pair := range [][2]string{
		{`"type":"response.refusal.delta","delta":"denied"`, `"type":"response.output_text.delta"`},
		{`"type":"response.content_part.added","part":{"type":"refusal","refusal":"denied"}`, `"part":{"type":"output_text","text":"ok"}`},
		{`"type":"response.output_item.done","item":{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"denied"}]}`, `"item":{"type":"message","role":"assistant","content":[]}`},
	} {
		for _, raw := range []string{pair[0], pair[0] + "," + pair[1], pair[1] + "," + pair[0]} {
			var event responses.ResponseStreamEventUnion
			require.NoError(t, event.UnmarshalJSON([]byte("{"+raw+"}")))
			// Act
			observed := eventRefusal(event)
			// Assert
			require.Equal(t, raw == pair[0], observed, raw)
		}
	}
}

func TestRefusalAfterFinalBlocksPrevious(t *testing.T) {
	t.Parallel()
	// Arrange
	events := phaseEvents(phaseFixture{answerPhase, "answer"}, phaseFixture{"refusal", "denied"})
	body := strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"response":`, 2)[1], "}")
	body = strings.Replace(body, `"role":"assistant","status"`, `"role":"assistant","phase":"final_answer","status"`, 1)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	m := responseFixtureAdapter(server)
	req := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
	// Act
	got, err := m.Create(t.Context(), req)
	req.Previous = got.Handle
	_, nextErr := m.Create(t.Context(), req)
	// Assert
	require.Error(t, err)
	require.Equal(t, prompty.OutcomeRefusal, got.Response.Outcome)
	require.Equal(t, prompty.RemoteResponseUnknown, got.Handle.Status)
	require.ErrorIs(t, nextErr, prompty.ErrRemoteResponseUnavailable)
	require.EqualValues(t, 1, calls.Load())
}

func TestRefusalPreservesReasoningCompletionBoundary(t *testing.T) {
	t.Parallel()
	for _, status := range []string{wireInProgress, wireIncomplete, wireCompleted} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			// Arrange
			reasoning := strings.Replace(responseReasoningFixture, wireCompleted, status, 1)
			events := phaseEvents(phaseFixture{"refusal", "denied"})
			output := strings.TrimSuffix(strings.SplitN(events[5], `"item":`, 2)[1], "}")
			var hits atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if hits.Add(1) == 1 {
					toolResponseFixture(w, reasoning+","+output)
					return
				}
				writeResponseFixture(w, "completed", "next")
			}))
			defer srv.Close()
			m := reasoningFixtureAdapter(srv)
			req := prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture"), Store: new(true)}
			// Act
			result, err := m.Create(t.Context(), req)
			req.Previous = result.Handle
			_, nextErr := m.Create(t.Context(), req)
			// Assert
			require.Error(t, err)
			require.Equal(t, prompty.OutcomeRefusal, result.Response.Outcome)
			if status == wireCompleted {
				require.NoError(t, nextErr)
				require.EqualValues(t, 2, hits.Load())
				return
			}
			require.ErrorIs(t, nextErr, prompty.ErrRemoteResponseUnavailable)
			require.EqualValues(t, 1, hits.Load())
		})
	}
}
