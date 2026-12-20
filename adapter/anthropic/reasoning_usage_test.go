package anthropic

import (
	"slices"
	"strings"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestAnthropicReasoning(t *testing.T) {
	for _, mode := range []string{"sync", "native", "failed"} {
		t.Run(mode, func(t *testing.T) {
			// Arrange
			const detail = `"output_tokens":2,"output_tokens_details":{"thinking_tokens":1}`
			var raw sdk.Message
			require.NoError(
				t,
				raw.UnmarshalJSON(
					[]byte(strings.Replace(modelMessageFixture(`"fixture"`), `"output_tokens":2`, detail, 1)),
				),
			)
			require.True(t, raw.Usage.OutputTokensDetails.JSON.ThinkingTokens.Valid())
			require.EqualValues(t, 1, raw.Usage.OutputTokensDetails.ThinkingTokens)
			frames := []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"plan","signature":"signed"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{` + detail + `}}`,
				`{"type":"message_stop"}`,
			}
			if mode == "failed" {
				frames = frames[:len(frames)-1]
			}
			// Act
			var response *prompty.Response
			var err error
			if mode == "sync" {
				response, err = New().ParseResponse(&raw)
			} else {
				client, calls := nativeFixture(t, frames)
				stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
				for range stream.Events() {
				}
				response, err = stream.Status().Result, stream.Status().Err
				require.EqualValues(t, 1, calls.Load())
			}
			// Assert
			if mode == "failed" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 5, response.Usage.TotalTokens)
			require.Equal(t, 2, response.Usage.CompletionTokens)
			require.Equal(t, 1, response.Usage.CompletionTokensReasoning)
			require.Contains(t, response.Usage.Known, prompty.UsageReasoning)
		})
	}
}
func TestAnthropicNativeOverflowUsage(t *testing.T) {
	// Arrange
	events := []string{
		messageStartFixture,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"known"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9223372036854775807}}`,
		`{"type":"message_stop"}`,
	}
	client, calls := nativeFixture(t, events)
	// Act
	stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
	for range stream.Events() {
	}
	state := stream.Status()
	// Assert
	t.Logf("calls=%d usage=%+v result=%s err=%v", calls.Load(), state.Result.Usage, state.Result.Outcome, state.Err)
	if calls.Load() != 1 || state.Err == nil || state.Result.Usage.CompletionTokens != 9223372036854775807 ||
		slices.Contains(state.Result.Usage.Known, prompty.UsageTotal) {
		t.Error("expected error w/o known overflowed total")
	}
}
func TestAnthropicReasoningPresenceInFailure(t *testing.T) {
	for _, d := range []string{"0", "1", "missing"} {
		t.Run(d, func(t *testing.T) {
			// Arrange
			fragment := `,"output_tokens_details":{"thinking_tokens":` + d + `}`
			if d == "missing" {
				fragment = ""
			}
			delta := `{"type":"message_delta","delta":{"stop_reason":"unknown"},"usage":{"output_tokens":2` + fragment + `}}`
			var e sdk.MessageStreamEventUnion
			if err := e.UnmarshalJSON([]byte(delta)); err != nil {
				t.Fatal(err)
			}
			if e.Usage.OutputTokensDetails.JSON.ThinkingTokens.Valid() != (d != "missing") {
				t.Fatal("SDK presence check")
			}
			frames := []string{
				messageStartFixture,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"plan","signature":"signed"}}`,
				`{"type":"content_block_stop","index":0}`,
				delta,
				`{"type":"message_stop"}`,
			}
			c, calls := nativeFixture(t, frames)
			// Act
			st := c.ExecuteStream(t.Context(), prompty.SimplePrompt("fixture"), prompty.StreamNative)
			for range st.Events() {
			}
			u := st.Status().Result.Usage
			// Assert
			t.Logf(
				"SDK=%d present=%t usage=%+v calls=%d err=%v",
				e.Usage.OutputTokensDetails.ThinkingTokens,
				e.Usage.OutputTokensDetails.JSON.ThinkingTokens.Valid(),
				u,
				calls.Load(),
				st.Status().Err,
			)
			if st.Status().Err == nil || calls.Load() != 1 ||
				int64(u.CompletionTokensReasoning) != e.Usage.OutputTokensDetails.ThinkingTokens ||
				slices.Contains(u.Known, prompty.UsageReasoning) != (d != "missing") {
				t.Fail()
			}
		})
	}
}

func TestAnthropicCumulativeCounterConsistency(t *testing.T) {
	t.Parallel()
	for name, delta := range map[string]string{
		"overflow": `"output_tokens":8,"cache_read_input_tokens":9223372036854775807`,
		"conflict": `"output_tokens":2`,
		"sparse":   `"output_tokens":8`,
		"negative": `"output_tokens":8,"output_tokens_details":{"thinking_tokens":-1}`,
		"excess":   `"output_tokens":8,"output_tokens_details":{"thinking_tokens":100}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			start := strings.Replace(
				messageStartFixture,
				`"output_tokens":0`,
				`"output_tokens":7,"output_tokens_details":{"thinking_tokens":4}`,
				1,
			)
			client, n := nativeFixture(t, []string{start,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"fixture"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{` + delta + `}}`,
				`{"type":"message_stop"}`})
			// Act
			stream := client.ExecuteStream(t.Context(), prompty.SimplePrompt("test"), prompty.StreamNative)
			for range stream.Events() {
			}
			status := stream.Status()
			// Assert
			require.EqualValues(t, 1, n.Load())
			u := status.Result.Usage
			if name == "sparse" {
				require.NoError(t, status.Err)
				require.Equal(t, 4, u.CompletionTokensReasoning)
				require.Equal(t, 11, u.TotalTokens)
				return
			}
			require.ErrorIs(t, status.Err, prompty.ErrUsage)
			if name == "overflow" {
				require.NotContains(t, u.Known, prompty.UsagePrompt)
				require.NotContains(t, u.Known, prompty.UsageTotal)
			} else {
				require.NotContains(t, u.Known, prompty.UsageReasoning)
			}
		})
	}
}
