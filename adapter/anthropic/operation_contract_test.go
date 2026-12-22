package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/skosovsky/prompty/adapter"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func checkMessagesVersion(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Values("Anthropic-Version"); len(got) != 1 || got[0] != "2026-10-21" {
		t.Errorf("unexpected API versions %q", got)
	}
}
func TestNativeRunningCannotComplete(t *testing.T) {
	t.Parallel()
	// Arrange
	client, calls := nativeFixture(t, []string{
		messageStartFixture,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"x","name":"lookup","input":{},"status":"running"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`,
		`{"type":"message_stop"}`,
	})
	// Act
	stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	// Assert
	require.Error(t, status.Err)
	require.NotEqual(t, prompty.OutcomeToolCalls, status.Result.Outcome)
	require.EqualValues(t, 1, calls.Load())
}

func TestSchemaEnforcementFailureRejectsToolCall(t *testing.T) {
	t.Parallel()
	// Arrange.
	var message sdk.Message
	require.NoError(t, message.UnmarshalJSON([]byte(`{"id":"fixture","role":"assistant","type":"message",
		"content":[{"type":"tool_use","id":"x","name":"lookup","input":{}}],
		"stop_reason":"schema_enforcement_failed","usage":{"input_tokens":1,"output_tokens":2}}`)))
	// Act.
	response, err := New().ParseResponse(&message)
	// Assert.
	require.ErrorIs(t, err, adapter.ErrInvalidResponse)
	require.Empty(t, response.Content)
	require.True(t, response.ContinuationUnavailable)
	require.Equal(t, 2, response.Usage.CompletionTokens)
}

func TestMessagesStopBoundary(t *testing.T) {
	t.Parallel()
	const stop = `{"type":"message_stop"}`
	const done = `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`
	for name, events := range map[string][]string{
		"error":   {`{"type":"error","error":{"type":"api_error","message":"fixture"}}`, done, stop},
		"unknown": {`{"type":"future_semantic_event"}`, done, stop},
		"schema":  {`{"type":"message_delta","delta":{"stop_reason":"schema_enforcement_failed"},"usage":{"output_tokens":2}}`, stop},
		"window":  {`{"type":"message_delta","delta":{"stop_reason":"model_context_window_exceeded"},"usage":{"output_tokens":2}}`, stop},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			frames := []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}`,
				`{"type":"content_block_stop","index":0}`,
			}
			client, calls := nativeFixture(t, append(frames, events...))
			// Act
			stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
			for range stream.Events() {
			}
			status := stream.Status()
			// Assert
			require.EqualValues(t, 1, calls.Load())
			require.Equal(t, "prefix", status.Result.Content[0].(prompty.TextPart).Text)
			if name == "window" {
				require.NoError(t, status.Err)
				require.Equal(t, prompty.OutcomeIncomplete, status.Result.Outcome)
			} else {
				require.Error(t, status.Err)
				require.True(t, status.Result.ContinuationUnavailable)
			}
		})
	}
}

func TestContradictoryStop(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"refusal", "future"} {
		// Arrange
		start := strings.Replace(messageStartFixture, `"content":[]`, `"content":[],"stop_reason":"`+kind+`"`, 1)
		details := `"stop_reason":"end_turn","stop_details":{"type":"` + kind + `"}`
		var raw sdk.Message
		data := strings.Replace(modelMessageFixture(`"fixture"`), `"stop_reason":"end_turn"`, details, 1)
		require.NoError(t, json.Unmarshal([]byte(data), &raw))
		// Act
		result, err := New().ParseResponse(&raw)
		// Assert
		require.ErrorIs(t, err, adapter.ErrInvalidResponse)
		require.True(t, result.ContinuationUnavailable)
		require.Equal(t, 5, result.Usage.TotalTokens)
		for _, event := range []string{start, `{"type":"message_delta","delta":{` + details + `},"usage":{"output_tokens":2}}`} {
			var frame sdk.MessageStreamEventUnion
			require.NoError(t, json.Unmarshal([]byte(event), &frame))
			require.ErrorIs(t, validateNativeEventSource(frame), adapter.ErrInvalidResponse)
		}
	}
}

func TestTypedToolsetAndUnknownBlock(t *testing.T) {
	t.Parallel()
	// Arrange
	var block sdk.ContentBlockUnion
	block.Type, block.ID, block.Name, block.Input, block.ToolsetName = wireToolUse, "one", "lookup", json.RawMessage(
		"{}",
	), "foreign"
	var msg sdk.Message
	msg.Content, msg.StopReason = []sdk.ContentBlockUnion{block}, sdk.StopReasonToolUse
	// Act
	_, toolErr := New().ParseResponse(&msg)
	msg.Content[0].Type = "unexpected-fixture-value"
	_, unknownErr := New().ParseResponse(&msg)
	// Assert
	require.ErrorIs(t, toolErr, adapter.ErrUnsupportedContentType)
	require.ErrorIs(t, unknownErr, adapter.ErrUnsupportedContentType)
	require.NotContains(t, unknownErr.Error(), msg.Content[0].Type)
}

func TestSyntheticHTTPErrorIsolation(t *testing.T) {
	t.Parallel()
	// Arrange
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		checkMessagesVersion(t, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"fixture-marker"}}`)
	}))
	defer server.Close()
	sc := sdk.NewClient(option.WithBaseURL(server.URL), option.WithAPIKey("fixture"), option.WithMaxRetries(2))
	client := adapter.NewClient(
		NewSyntheticOutput(
			WithClient(&sc),
			WithModel("fixture"),
			WithProfiles(server.URL, syntheticProfile(server.URL)),
		),
	)
	// Act
	_, syncErr := client.Execute(t.Context(), syntheticExecution())
	stream := client.ExecuteStream(t.Context(), syntheticExecution(), prompty.StreamBuffered)
	for range stream.Events() {
	}
	// Assert
	require.EqualValues(t, 2, calls.Load())
	for _, err := range []error{syncErr, stream.Status().Err} {
		require.ErrorIs(t, err, adapter.ErrInvalidResponse)
		require.NotContains(t, err.Error(), "fixture-marker")
		var api *sdk.Error
		require.NotErrorAs(t, err, &api)
	}
}

func TestInvalidMessageCannotAuthorizeTool(t *testing.T) {
	t.Parallel()
	for _, replace := range [][2]string{
		{`"type":"message"`, `"type":"error"`},
		{`"type":"message"`, `"type":"message","error":{}`},
		{`"role":"assistant"`, `"role":"user"`},
		{`"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`},
		{`"stop_reason":"tool_use"`, `"stop_reason":"tool_use","stop_sequence":[]`},
		{`"stop_reason":"tool_use"`, `"stop_reason":"unrecognized"`},
	} {
		// Arrange
		data := `{"id":"m","type":"message","role":"assistant","content":[{"type":"tool_use","id":"c","name":"lookup","input":{}}],"stop_reason":"tool_use"}`
		var raw sdk.Message
		require.NoError(t, json.Unmarshal([]byte(strings.Replace(data, replace[0], replace[1], 1)), &raw))
		// Act
		result, err := New().ParseResponse(&raw)
		// Assert
		require.ErrorIs(t, err, adapter.ErrInvalidResponse)
		require.Empty(t, result.Content)
		require.Empty(t, result.FinishReason)
		require.True(t, result.ContinuationUnavailable)
	}
}
func TestNativeConflictingDeltaFields(t *testing.T) {
	t.Parallel()
	for _, event := range []string{
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","type":"unknown"},"usage":{}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","status":"running"},"usage":{}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":["bad"]},"usage":{}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a","stop_reason":"refusal"}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a","stop_details":{"type":"refusal"}}}`,
	} {
		// Arrange
		var raw sdk.MessageStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(event), &raw))
		// Act
		err := validateNativeEventSource(raw)
		// Assert
		require.ErrorIs(t, err, adapter.ErrInvalidResponse)
	}
}
