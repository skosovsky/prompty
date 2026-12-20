package openai

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

func TestResponsesRejectReorderedDeltas(t *testing.T) {
	t.Parallel()
	// Arrange
	events := outputResponseSSEFixture("", "completed", false)[:2]
	for _, point := range []struct {
		index int
		text  string
		start bool
	}{{0, `{"amount":`, true}, {1, "2", true}, {0, "1", false}, {2, "}", true}} {
		if point.start {
			events = append(
				events,
				fmt.Sprintf(
					`{"type":"response.content_part.added","output_index":0,"item_id":"msg_fixture","content_index":%d,"part":{"type":"output_text","text":""}}`,
					point.index,
				),
			)
		}
		events = append(
			events,
			fmt.Sprintf(
				`{"type":"response.output_text.delta","output_index":0,"item_id":"msg_fixture","content_index":%d,"delta":%q}`,
				point.index,
				point.text,
			),
		)
	}
	parts := []string{}
	for i, v := range []string{`{"amount":1`, "2", "}"} {
		events = append(
			events,
			fmt.Sprintf(
				`{"type":"response.output_text.done","output_index":0,"item_id":"msg_fixture","content_index":%d,"text":%q}`,
				i,
				v,
			),
		)
		parts = append(parts, fmt.Sprintf(`{"type":"output_text","text":%q,"annotations":[]}`, v))
	}
	item := `{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[` + strings.Join(
		parts,
		",",
	) + `]}`
	events = append(
		events,
		`{"type":"response.output_item.done","output_index":0,"item":`+item+`}`,
		`{"type":"response.completed","response":{"id":"resp_fixture","model":"fixture","status":"completed","output":[`+item+`]}}`,
	)
	var calls atomic.Int32
	server := httptest.NewTLSServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); writeResponseSSEFixture(w, events) },
		),
	)
	defer server.Close()
	m := responseFixtureAdapter(server)
	m.base.profiles[0].Capabilities[prompty.CapabilityNativeStream] = prompty.CapabilitySupported
	e := prompty.SimplePrompt("fixture")
	// Act
	s := m.CreateStream(t.Context(), prompty.RemoteResponseRequest{Execution: e, Store: new(false)})
	for range s.Events() {
	}
	// Assert
	require.ErrorIs(t, s.Status().Err, prompty.ErrStreamProtocol)
	require.EqualValues(t, 1, calls.Load())
}
