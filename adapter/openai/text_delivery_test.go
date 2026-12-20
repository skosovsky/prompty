package openai_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"

	p "github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
	oa "github.com/skosovsky/prompty/adapter/openai"
)

type textTransport struct {
	body  string
	calls atomic.Int32
}

func (f *textTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(f.body)),
		Request:    req,
	}, nil
}

func textClient(f *textTransport) p.Invoker {
	const endpoint = "https://example.invalid/v1"
	client := sdk.NewClient(
		option.WithAPIKey("fixture"),
		option.WithBaseURL(endpoint),
		option.WithHTTPClient(&http.Client{Transport: f}),
		option.WithMaxRetries(0),
	)
	return adapter.NewClient(oa.New(oa.WithClient(&client), oa.WithModel("mock"), oa.WithProfiles(endpoint)))
}

func TestOutcomes(t *testing.T) {
	t.Parallel()
	tpl, err := p.NewChatPromptTemplate([]p.MessageTemplate{{Role: p.RoleUser, Content: p.TextContent("q")}})
	require.NoError(t, err)
	plan := p.NewRenderPlan(tpl)
	for _, tc := range []struct {
		finish, field string
		outcome       p.Outcome
	}{
		{"length", "content", p.OutcomeIncomplete}, {"stop", "refusal", p.OutcomeRefusal}, {"stop", "content", p.OutcomeCompleted},
	} {
		for name, run := range map[string]func(p.SyncInvoker) (string, error){
			"generate": func(i p.SyncInvoker) (string, error) { return p.GenerateText(t.Context(), i, "q") },
			"prepared": func(i p.SyncInvoker) (string, error) { return p.ExecuteAsText(t.Context(), i, p.SimplePrompt("q")) },
			"plan":     func(i p.SyncInvoker) (string, error) { return plan.ExecuteAsText(t.Context(), i) },
		} {
			t.Run(string(tc.outcome)+"/"+name, func(t *testing.T) {
				t.Parallel()
				// Arrange.
				f := &textTransport{
					body: fmt.Sprintf(
						`{"id":"chatcmpl-1","model":"mock","object":"chat.completion","created":1,"choices":[{"index":0,"finish_reason":"%s","message":{"role":"assistant","%s":"part"}}]}`,
						tc.finish,
						tc.field,
					),
				}
				client := textClient(f)

				// Act.
				text, callErr := run(client)

				// Assert.
				require.EqualValues(t, 1, f.calls.Load())
				if tc.outcome == p.OutcomeCompleted {
					require.NoError(t, callErr)
					require.Equal(t, "part", text)
					return
				}
				require.Empty(t, text)
				require.ErrorIs(t, callErr, p.ErrResponseOutcome)
				var outcome *p.OutcomeError
				require.ErrorAs(t, callErr, &outcome)
				require.Equal(t, tc.outcome, outcome.Outcome)
				require.Equal(t, tc.finish, outcome.FinishReason)
			})
		}
	}
}

func TestUnknown(t *testing.T) {
	t.Parallel()
	type price struct{ Amount int }
	for _, mode := range []p.StreamMode{"", p.StreamNative, p.StreamBuffered} {
		t.Run("schema/"+string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			f := new(textTransport)
			client := textClient(f)
			var err error

			// Act.
			if mode == "" {
				_, err = p.GenerateStructured[price](t.Context(), client, "q")
			} else {
				for _, streamErr := range p.StreamStructuredOutput[price](t.Context(), client, p.SimplePrompt("q"), mode) {
					err = streamErr
					break
				}
			}
			// Assert.
			require.ErrorIs(t, err, adapter.ErrCapabilityRequirement)
			require.Zero(t, f.calls.Load())
		})
	}
}
