package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/skosovsky/prompty/localtools"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

func TestLocalCallRejectsForeignFields(t *testing.T) {
	for name, extra := range map[string]string{
		"valid":    "",
		"error":    `,"error":{"type":"api_error"}`,
		"refusal":  `,"stop_reason":"refusal"`,
		"result":   `,"tool_use_id":"other","content":[{"type":"text","text":"result"}]`,
		"conflict": `,"text":"other"`,
		"status":   `,"status":"running"`,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var calls, handlers atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				checkMessagesVersion(t, r)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(
					w,
					`{"id":"msg","type":"message","role":"assistant","model":"fixture","content":[{"type":"tool_use","name":"lookup","id":"x","input":{"q":3}%s}],"stop_reason":"tool_use","usage":{"output_tokens":2}}`,
					extra,
				)
			}))
			defer server.Close()
			sc := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(server.URL))
			client := adapter.NewClient(
				New(WithClient(&sc), WithModel("fixture"), WithProfiles(server.URL, syntheticProfile(server.URL))),
			)
			type args struct {
				Q int64 `json:"q"`
			}
			tool, err := localtools.NewTypedTool(
				"lookup",
				func(context.Context, args) (string, error) { handlers.Add(1); return "ok", nil },
			)
			require.NoError(t, err)
			registry := localtools.NewTypedToolRegistry()
			require.NoError(t, localtools.RegisterTool(registry, tool))
			ex := prompty.SimplePrompt("fixture")
			ex.Tools = registry.Definitions()
			// Act
			_, err = localtools.ExecuteWithTypedTools(t.Context(), client, ex, registry)
			// Assert
			require.EqualValues(t, 1, calls.Load())
			if name == "valid" {
				require.NoError(t, err)
				require.EqualValues(t, 1, handlers.Load())
			} else {
				require.Error(t, err)
				require.Zero(t, handlers.Load())
			}
		})
	}
}
func TestBatchMixedResult(t *testing.T) {
	// Arrange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkMessagesVersion(t, r)
		if strings.HasSuffix(r.URL.Path, "/results") {
			_, _ = fmt.Fprintln(
				w,
				strings.Replace(
					batchSuccessLine,
					`"succeeded"`,
					`"succeeded","error":{"type":"error","error":{"type":"api_error","message":"fixture"}}`,
					1,
				),
			)
			return
		}
		writeBatchFixture(w, "ended")
	}))
	defer server.Close()
	manager, input := batchFixtureManager(server), batchFixtureInput()
	input.Items = input.Items[:1]
	submitted, err := manager.Submit(t.Context(), input)
	require.NoError(t, err)
	// Act
	result, _ := manager.Results(t.Context(), *submitted.Handle, batchFixtureBindings(input))
	// Assert
	require.Len(t, result.Items, 1)
	require.NotNil(t, result.Items[0].Binding)
	require.Equal(t, "invalid_result", result.Items[0].ErrorKind)
	require.NotEqual(t, prompty.BatchItemSuccess, result.Items[0].Outcome)
}
func TestSyntheticBlockRefusal(t *testing.T) {
	// Arrange
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkMessagesVersion(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(
			w,
			`{"id":"msg","type":"message","role":"assistant","model":"fixture","content":[{"type":"tool_use","name":"extract_record","id":"x","input":{"kind":"ok","n":9007199254740993},"stop_reason":"refusal"}],"stop_reason":"tool_use","usage":{"output_tokens":2}}`,
		)
	}))
	defer server.Close()
	sc := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(server.URL))
	client := adapter.NewClient(
		NewSyntheticOutput(
			WithClient(&sc),
			WithModel("fixture"),
			WithProfiles(server.URL, syntheticProfile(server.URL)),
		),
	)
	// Act
	resp, err := client.Execute(t.Context(), syntheticExecution())
	// Assert
	require.True(t, resp.ContinuationUnavailable)
	require.NotEqual(t, prompty.OutcomeCompleted, resp.Outcome)
	require.Error(t, err)
}
func TestNativeMixedCallResult(t *testing.T) {
	// Arrange
	client, calls := nativeFixture(t, []string{
		messageStartFixture,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"lookup","id":"x","input":{"q":3},"tool_use_id":"other","content":[{"type":"text","text":"result"}]}}`,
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
	require.EqualValues(t, 1, calls.Load())
	require.Error(t, status.Err)
}
func TestNativeFinishWithOpenCalls(t *testing.T) {
	for _, test := range []struct{ name, block, reason string }{
		{"max", `{"type":"server_tool_use","name":"web_search","id":"srv","input":{"query":"fixture"}}`, "max_tokens"},
		{"window", `{"type":"server_tool_use","name":"web_search","id":"srv","input":{"query":"fixture"}}`, "model_context_window_exceeded"},
		{"missing", `{"type":"text","text":"answer"}`, "tool_use"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			client, calls := nativeFixture(t, []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":` + test.block + `}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"` + test.reason + `"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			})
			// Act
			stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
			for range stream.Events() {
			}
			status := stream.Status()
			// Assert
			require.EqualValues(t, 1, calls.Load())
			if test.name == "missing" {
				require.Error(t, status.Err)
			} else {
				require.NoError(t, status.Err)
				require.Equal(t, prompty.OutcomeIncomplete, status.Result.Outcome)
			}
		})
	}
}
func TestSyntheticPauseUnavailable(t *testing.T) {
	// Arrange
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		checkMessagesVersion(t, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(
			w,
			`{"id":"m","model":"fixture","type":"message","role":"assistant","content":[{"type":"text","text":"fixture"},{"type":"server_tool_use","id":"held","name":"web_search","input":{"query":"fixture"}}],"stop_reason":"pause_turn","usage":{"input_tokens":1,"output_tokens":2}}`,
		)
	}))
	defer srv.Close()
	sc := sdk.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("fixture"))
	client := adapter.NewClient(
		NewSyntheticOutput(WithClient(&sc), WithModel("fixture"), WithProfiles(srv.URL, syntheticProfile(srv.URL))),
	)
	e := syntheticExecution()
	// Act
	resp, err := client.Execute(t.Context(), e)
	// Assert
	require.Error(t, err)
	require.NotNil(t, resp)
	require.True(t, resp.ContinuationUnavailable)
	msg, err := resp.AssistantMessage()
	require.NoError(t, err)
	e.Messages = append(e.Messages, msg)
	_, err = client.Execute(t.Context(), e)
	require.Error(t, err)
	require.EqualValues(t, 1, requests.Load())
}

func TestTextUnionConflicts(t *testing.T) {
	t.Parallel()
	for _, extra := range []string{`"name":"lookup","input":{}`, `"status":"running"`, `"citations":[{"type":"future"}]`,
		`"citations":[{"type":"char_location","cited_text":"s","document_index":0,"document_title":"Doc","start_char_index":0,"end_char_index":1,"start_page_number":1,"end_page_number":2}]`} {
		// Arrange
		var msg sdk.Message
		fixture := `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"fixture",` + extra + `}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2,"cache_creation_input_tokens":0,"cache_read_input_tokens":0}}`
		require.NoError(t, msg.UnmarshalJSON([]byte(fixture)))
		// Act
		response, err := New().ParseResponse(&msg)
		// Assert
		require.Error(t, err)
		require.True(t, response.ContinuationUnavailable)
		require.Empty(t, response.Content)
		require.Equal(t, 5, response.Usage.TotalTokens)
	}
}

func TestStreamEventsBufferedCancellation(t *testing.T) {
	// Arrange
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		checkMessagesVersion(t, r)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message_start\ndata: %s\n\n", messageStartFixture)
		_, _ = fmt.Fprint(w, `event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`)
	}))
	defer srv.Close()
	sc := sdk.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("fixture"))
	provider := New(WithClient(&sc), WithModel("fixture"), WithProfiles(srv.URL))
	req, err := provider.Translate(prompty.SimplePrompt("fixture"))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := false
	// Act
	for chunk, e := range provider.StreamEvents(ctx, req) {
		if e != nil {
			err = e
			break
		}
		if len(chunk.Content) > 0 {
			cancel()
		}
		if chunk.Kind == prompty.StreamFinish {
			finished = true
		}
	}
	// Assert

	require.EqualValues(t, 1, calls.Load())
	require.False(t, finished)
	require.ErrorIs(t, err, context.Canceled)
}

func TestSignatureClosesThinking(t *testing.T) {
	const signature = `{"type":"content_block_delta","index":1,"delta":{"type":"signature_delta","signature":"opaque"}}`
	const text = `{"type":"content_block_delta","index":1,"delta":{"type":"thinking_delta","thinking":"late"}}`
	for name, ds := range map[string][]string{"control": {text, signature}, "late": {signature, text}, "repeated": {text, signature, signature}, "blank": {text, strings.Replace(signature, "opaque", " ", 1)}} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			seq := []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}`,
				`{"type":"content_block_stop","index":0}`,

				`{"type":"content_block_start","index":1,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			}
			seq = append(seq, ds...)
			seq = append(
				seq,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"pause_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`,
			)
			c, n := nativeFixture(t, seq)
			// Act
			stream := c.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
			for range stream.Events() {
			}
			s := stream.Status()
			// Assert
			require.EqualValues(t, 1, n.Load())
			if name == "control" {
				require.NoError(t, s.Err)
				require.Len(t, s.Result.ProviderState, 1)
			} else {
				require.Error(t, s.Err)
				require.True(t, s.Result.ContinuationUnavailable)
				require.Empty(t, s.Result.ProviderState)
				require.Len(t, s.Result.Content, 1)
			}
		})
	}
}
func TestBatchHandleConflictingJob(t *testing.T) {
	t.Parallel()
	// Arrange
	var job sdk.MessageBatch
	require.NoError(
		t,
		job.UnmarshalJSON(
			[]byte(
				`{"id":"msgbatch_fixture","type":"message_batch","processing_status":"ended","error":{"type":"error"}}`,
			),
		),
	)
	var handle prompty.BatchHandle
	handle.Status, handle.ProviderStatus = prompty.BatchEnded, "ended"
	// Act
	err := parseBatchHandle(&job, &handle)
	// Assert
	require.ErrorIs(t, err, prompty.ErrBatchUnknown)
	require.Equal(t, prompty.BatchUnknown, handle.Status)
	require.Empty(t, handle.ProviderStatus)
	require.Equal(t, "msgbatch_fixture", handle.ProviderID)
}

func TestFetchErrorPreservesPause(t *testing.T) {
	for _, code := range []sdk.WebFetchToolResultErrorCode{sdk.WebFetchToolResultErrorCodeUnavailable, sdk.WebFetchToolResultErrorCodeContentTooLarge} {
		t.Run(string(code), func(t *testing.T) {
			// Arrange
			call := `{"type":"server_tool_use","id":"srv","name":"web_fetch","input":{"url":"https://example.com/"}}`
			result := fmt.Sprintf(
				`{"type":"web_fetch_tool_result","tool_use_id":"srv","content":{"type":"web_fetch_tool_result_error","error_code":"%s"}}`,
				code,
			)
			events := []string{messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":` + call + `}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":` + result + `}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"pause_turn"},"usage":{"output_tokens":2}}`,
				`{"type":"message_stop"}`}
			client, calls, _ := hostedStreamingFixture(t, events)
			exec := prompty.SimplePrompt("fixture")
			var tool prompty.HostedToolRequest
			tool.Kind = HostedWebFetch
			exec.HostedTools = []prompty.HostedToolRequest{tool}
			// Act
			stream := client.ExecuteStream(t.Context(), exec, prompty.StreamNative)
			for range stream.Events() {
			}
			status := stream.Status()
			items, ie := HostedItems(status.Result)
			// Assert
			require.NoError(t, ie)
			require.EqualValues(t, 1, calls.Load())
			require.NoError(t, status.Err)
			require.Equal(t, prompty.OutcomePaused, status.Result.Outcome)
			require.Len(t, items, 2)
		})
	}
}
func TestEmptyPauseCannotResume(t *testing.T) {
	// Arrange
	client, calls, _ := hostedStreamingFixture(
		t,
		[]string{
			messageStartFixture,
			`{"type":"message_delta","delta":{"stop_reason":"pause_turn"},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		},
	)
	exec := prompty.SimplePrompt("fixture")
	// Act
	stream := client.ExecuteStream(t.Context(), exec, prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	require.NoError(t, status.Err)
	require.Equal(t, prompty.OutcomePaused, status.Result.Outcome)
	msg, err := status.Result.AssistantMessage()
	if err == nil {
		exec.Messages = append(exec.Messages, msg)
		_, err = client.Execute(t.Context(), exec)
	}
	// Assert
	require.ErrorIs(t, err, prompty.ErrStateUnavailable)
	require.EqualValues(t, 1, calls.Load())
	require.True(t, status.Result.ContinuationUnavailable)
}

func TestUnknownStopUsageEvidence(t *testing.T) {
	t.Parallel()
	// Arrange
	client, calls := nativeFixture(t, []string{
		messageStartFixture,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"unknown"},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	})
	// Act
	stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	// Assert
	require.Error(t, status.Err)
	require.True(t, status.Result.ContinuationUnavailable)
	require.Equal(t, 12, status.Result.Usage.TotalTokens)
	require.Equal(t, 9, status.Result.Usage.CompletionTokens)
	require.EqualValues(t, 1, calls.Load())
}

func TestBatchErrorEnvelope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`{}`, false},
		{`{"type":"error","error":{"type":"api_error","message":"\ud800"}}`, false},
		{`{"type":"error","error":{"type":"running","message":"fixture"}}`, false},
		{`{"type":"error","error":{"type":"succeeded","message":"fixture"}}`, false},
		{`{"type":"succeeded","message":{}}`, false},
		{`{"type":"error","error":{"type":"api_error","message":"fixture"}}`, true},
	} {
		// Arrange
		raw := json.RawMessage(tc.raw)
		// Act
		ok := validBatchError(raw)
		// Assert
		require.Equal(t, tc.valid, ok)
	}
}

func TestHostedNullableReplay(t *testing.T) {
	t.Parallel()
	// Arrange
	fixture := strings.NewReplacer(
		`{"type":"tool_use","id":"local_1","caller":{"type":"direct"},"toolset_name":null,"name":"lookup","input":{"q": 9007199254740993}},`,
		"",
		`"stop_reason":"pause_turn"`,
		`"stop_reason":"stop_sequence","stop_sequence":"\n\n"`,
		`"title":"Source"`,
		`"title":"Source","page_age":null`,
		`"text":"first"`,
		`"text":"first","citations":null`,
		`"type":"web_fetch_result"`,
		`"type":"web_fetch_result","retrieved_at":null`,
		`"citations":{"enabled":true}`,
		`"citations":null`,
	).Replace(hostedHistoryFixture)
	var msg sdk.Message
	require.NoError(t, msg.UnmarshalJSON([]byte(fixture)))
	var profile prompty.ProfileIdentity
	profile.Model, profile.Provider, profile.Endpoint = "fixture", wireAnthropic, "https://fixture.invalid"
	provider := New()
	// Act
	parsed, err := provider.ParseResponseForProfile(&msg, profile)
	require.NoError(t, err)
	history, err := parsed.AssistantMessage()
	require.NoError(t, err)
	restored, err := provider.hostedHistoryMessage(history, profile)
	// Assert
	require.NoError(t, err)
	require.Equal(t, prompty.OutcomeCompleted, parsed.Outcome)
	manifest, err := decodeHostedHistory(history)
	require.NoError(t, err)
	require.Equal(t, "\n\n", manifest.StopSequence)
	require.Len(t, restored.OfAssistant.Content, len(msg.Content))
	for index, block := range restored.OfAssistant.Content {
		raw, marshalErr := json.Marshal(block)
		require.NoError(t, marshalErr)
		require.JSONEq(t, msg.Content[index].RawJSON(), string(raw))
	}
}

func TestMatchedStopSequence(t *testing.T) {
	t.Parallel()
	for name, value := range map[string]string{"newline": `,"stop_sequence":"\n\n"`, "null": `,"stop_sequence":null`, "missing": "", "empty": `,"stop_sequence":""`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			stop := `"stop_reason":"stop_sequence"` + value
			var msg sdk.Message
			require.NoError(
				t,
				msg.UnmarshalJSON(
					[]byte(
						`{"type":"message","role":"assistant","id":"m","content":[{"type":"text","text":"ok"}],`+stop+`}`,
					),
				),
			)
			var event sdk.MessageStreamEventUnion
			require.NoError(
				t,
				event.UnmarshalJSON([]byte(`{"type":"message_delta","delta":{`+stop+`},"usage":{"output_tokens":1}}`)),
			)
			// Act
			result, err := New().ParseResponse(&msg)
			nativeErr := validateNativeEventSource(event)
			// Assert
			if name == "newline" {
				require.NoError(t, err)
				require.NoError(t, nativeErr)
				require.Equal(t, prompty.OutcomeCompleted, result.Outcome)
			} else {
				require.Error(t, err)
				require.Error(t, nativeErr)
				require.Empty(t, result.Content)
			}
		})
	}
}
func TestInvalidInputRetainsOutput(t *testing.T) {
	t.Parallel()
	// Arrange
	client, calls := nativeFixture(t, []string{
		messageStartFixture,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9,"input_tokens":-1}}`,
		`{"type":"message_stop"}`,
	})
	// Act
	stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	// Assert
	require.Error(t, status.Err)
	require.True(t, status.Result.ContinuationUnavailable)
	require.Equal(t, 12, status.Result.Usage.TotalTokens)
	require.Equal(t, 9, status.Result.Usage.CompletionTokens)
	require.EqualValues(t, 1, calls.Load())
}

func TestUnclosedBlockUsage(t *testing.T) {
	for name, stop := range map[string]string{
		"known":   `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}`,
		"unknown": `{"type":"message_delta","delta":{"stop_reason":"other"},"usage":{"output_tokens":9}}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c, n := nativeFixture(t, []string{messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"prefix"}}`,
				stop, `{"type":"message_stop"}`,
			})
			// Act
			stream := c.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
			for range stream.Events() {
			}
			s := stream.Status()
			// Assert
			require.Error(t, s.Err)
			require.EqualValues(t, 1, n.Load())
			require.True(t, s.Result.ContinuationUnavailable)
			require.Equal(t, 12, s.Result.Usage.TotalTokens)
			require.Equal(t, 9, s.Result.Usage.CompletionTokens)
		})
	}
}

func TestInterleavedCitationContinuation(t *testing.T) {
	for _, order := range []string{"23", "32"} {
		t.Run(order, func(t *testing.T) {
			// Arrange
			events := []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srv","name":"web_search","input":{"query":"fixture"}}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srv","content":[{"type":"web_search_result","url":"https://example.com","title":"Source","encrypted_content":"opaque=="}]}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":"a"}}`,
				`{"type":"content_block_start","index":3,"content_block":{"type":"text","text":"b"}}`,
			}
			for _, i := range order {
				events = append(
					events,
					fmt.Sprintf(
						`{"type":"content_block_delta","index":%c,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","cited_text":"source %c","url":"https://example.com","title":null,"encrypted_index":"index=="}}}`,
						i,
						i,
					),
				)
			}
			events = append(
				events,
				`{"type":"content_block_stop","index":3}`,
				`{"type":"content_block_stop","index":2}`,
				`{"type":"message_delta","delta":{"stop_reason":"pause_turn"},"usage":{"output_tokens":3}}`,
				`{"type":"message_stop"}`,
			)
			client, n, _ := hostedStreamingFixture(t, events)
			e := prompty.SimplePrompt("fixture")
			e.HostedTools = []prompty.HostedToolRequest{{Kind: HostedWebSearch}}
			// Act
			stream := client.ExecuteStream(t.Context(), e, prompty.StreamNative)
			for _, err := range stream.Events() {
				require.NoError(t, err)
			}
			s := stream.Status()
			require.NoError(t, s.Err)
			require.Equal(t, prompty.OutcomePaused, s.Result.Outcome)
			require.Len(t, s.Result.Annotations, 2)
			require.Equal(t, int(order[0]-'2'), s.Result.Annotations[0].PartIndex)
			wire, err := prompty.MarshalResponse(s.Result, prompty.WirePolicy{State: prompty.StatePreserve})
			require.NoError(t, err)
			encoded, err := json.Marshal(wire)
			require.NoError(t, err)
			restored, err := prompty.DecodeResponseJSON(encoded)
			require.NoError(t, err)
			msg, err := restored.AssistantMessage()
			require.NoError(t, err)
			e.Messages = append(e.Messages, msg)
			_, err = client.Execute(t.Context(), e)
			// Assert

			require.NoError(t, err)
			require.EqualValues(t, 2, n.Load())
		})
	}
}

func TestTypedCallRejectsMixedOrInvalidValues(t *testing.T) {
	t.Parallel()
	for _, change := range []func(*sdk.ContentBlockUnion){
		func(b *sdk.ContentBlockUnion) { b.ToolUseID = "other" },
		func(b *sdk.ContentBlockUnion) { b.Text = "other" },
		func(b *sdk.ContentBlockUnion) { b.Name = " " },
		func(b *sdk.ContentBlockUnion) { b.ID = "" },
		func(b *sdk.ContentBlockUnion) { b.Input = json.RawMessage(`null`) },
		func(b *sdk.ContentBlockUnion) { b.Input = json.RawMessage(`[]`) },
		func(b *sdk.ContentBlockUnion) { b.Input = json.RawMessage(`{"q":1,"q":2}`) },
	} {
		// Arrange
		var block sdk.ContentBlockUnion
		block.Type, block.Name, block.ID, block.Input = wireToolUse, "lookup", "call", json.RawMessage("{}")
		change(&block)
		var msg sdk.Message
		msg.Content, msg.StopReason = []sdk.ContentBlockUnion{block}, sdk.StopReasonToolUse
		// Act
		result, err := New().ParseResponse(&msg)
		// Assert
		require.Error(t, err)
		require.Empty(t, result.Content)
		require.True(t, result.ContinuationUnavailable)
	}
}

func TestPrivateBlockBytesOwnedByStream(t *testing.T) {
	t.Parallel()
	// Arrange
	var stream messageStreamState
	var block messageStreamBlock
	block.kind, block.signature, block.thinking = wireThinking, "signed", "summary"
	chunk, err := stream.closeBlock(0, &block)
	require.NoError(t, err)
	// Act
	clear(chunk.ProviderState[0].Envelope.Payload)
	payload, err := decodeThinking(block.privateSource)
	// Assert
	require.NoError(t, err)
	require.Equal(t, "signed", *payload.Signature)
}

func TestPrivateBlockUnicode(t *testing.T) {
	t.Parallel()
	// Arrange
	var block sdk.ContentBlockUnion
	block.Type, block.Signature, block.Thinking = wireThinking, "\xff", "summary"
	invalid := []byte(`{"type":"thinking","signature":"\ud800","thinking":"summary"}`)
	var profile prompty.ProfileIdentity
	// Act
	_, _, typedErr := thinkingState(block, 0, profile)
	_, wireErr := decodeThinking(invalid)
	// Assert
	require.ErrorIs(t, typedErr, prompty.ErrProviderState)
	require.ErrorIs(t, wireErr, prompty.ErrProviderState)
}

func TestTypedCitationSelectedFields(t *testing.T) {
	t.Parallel()
	// Arrange
	var citation sdk.TextCitationUnion
	citation.Type, citation.CitedText, citation.Title = "web_search_result_location", "source", "Title"
	citation.URL, citation.EncryptedIndex = "https://example.com", "opaque"
	// Act
	data, err := citationDocument(citation)
	citation.EndCharIndex = 1
	_, mixedErr := citationDocument(citation)
	// Assert
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"type":"web_search_result_location","cited_text":"source","title":"Title","url":"https://example.com","encrypted_index":"opaque"}`,
		string(data),
	)
	require.Error(t, mixedErr)
}

func TestHostedMissingReasonPreflight(t *testing.T) {
	t.Parallel()
	// Arrange
	a, calls, _ := hostedRequestFixture(t)
	a.profiles[0].Capabilities[prompty.CapabilityProviderState] = prompty.CapabilitySupported
	response := parseHostedFixture(t, a, a.profiles[0].Identity)
	message, err := response.AssistantMessage()
	require.NoError(t, err)
	mutateHostedManifest(t, &message, func(manifest *hostedHistoryManifest) { manifest.StopReason = "" })
	ex := prompty.SimplePrompt("fixture")
	ex.Messages = append(ex.Messages, message)
	// Act
	_, err = adapter.NewClient(a).Execute(t.Context(), ex)
	// Assert
	require.ErrorIs(t, err, prompty.ErrProviderState)
	require.Zero(t, calls.Load())
}

func TestTypedModelInvalidUTF8(t *testing.T) {
	t.Parallel()
	// Arrange
	var msg sdk.Message
	msg.Model, msg.StopReason = "model-\xff", sdk.StopReasonPauseTurn
	var signed sdk.ContentBlockUnion
	signed.Type, signed.Thinking, signed.Signature = wireThinking, "summary", "opaque"
	msg.Content = []sdk.ContentBlockUnion{signed}
	var profile prompty.ProfileIdentity
	profile.Provider, profile.Model, profile.Endpoint = wireAnthropic, "fixture", "https://fixture.invalid"
	// Act
	result, err := New().ParseResponseForProfile(&msg, profile)
	// Assert
	require.ErrorIs(t, err, adapter.ErrInvalidResponse)
	require.Empty(t, result.Model)
	require.True(t, result.ContinuationUnavailable)
}
