package openai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type fileRecord struct {
	id, account, endpoint, mime string
	expires                     time.Time
	allowed, deleted            bool
}

// The caller supplies only an opaque ID. The host owns the current record.
func (r fileRecord) reference(id string, now time.Time) (responses.ResponseInputContentUnionParam, error) {
	if id != "file-fixture" || r.id != id || r.account != "host" || r.endpoint != "https://fixture.invalid/v1" ||
		r.mime != "application/pdf" ||
		!r.allowed ||
		r.deleted ||
		!now.Before(r.expires) {
		return responses.ResponseInputContentUnionParam{}, prompty.ErrRemoteResponseUnavailable
	}
	return responses.ResponseInputContentUnionParam{
		OfInputFile: &responses.ResponseInputFileParam{FileID: sdk.String(id)},
	}, nil
}

func TestOfflinePDF(t *testing.T) {
	t.Parallel()
	// Arrange.
	now := time.Unix(1, 0)
	record := fileRecord{
		"file-fixture",
		"host",
		"https://fixture.invalid/v1",
		"application/pdf",
		now.Add(time.Hour),
		true,
		false,
	}
	media := prompty.MediaPart{
		MediaType: "document",
		MIMEType:  "application/pdf",
		Data:      []byte("%PDF-1.7\n" + strings.Repeat("a", 1024) + "\n%%EOF"),
	}
	var inline, url, refs int
	// Act.
	for _, instant := range []time.Time{now, now.Add(time.Minute)} {
		part, err := responseInputMedia(prompty.RoleUser, media)
		require.NoError(t, err)
		body, err := json.Marshal(part)
		require.NoError(t, err)
		require.Contains(t, string(body), `"file_data"`)
		inline += len(body)
		link := media
		link.Data = nil
		link.URL = "https://fixture.invalid/invoice.pdf"
		part, err = responseInputMedia(prompty.RoleUser, link)
		require.NoError(t, err)
		body, err = json.Marshal(part)
		require.NoError(t, err)
		require.Contains(t, string(body), `"file_url"`)
		url += len(body)
		part, err = record.reference("file-fixture", instant)
		require.NoError(t, err)
		body, err = json.Marshal(part)
		require.NoError(t, err)
		require.JSONEq(t, `{"type":"input_file","file_id":"file-fixture"}`, string(body))
		refs += len(body)
	}
	// Assert. The only output of both reference reads is the existing ID.
	require.Less(t, refs, inline)
	t.Logf("two PDF reads inline=%d url=%d id=%d upload bytes=0", inline, url, refs)
	for name, change := range map[string]func(*fileRecord){
		"account":  func(r *fileRecord) { r.account = "other" },
		"endpoint": func(r *fileRecord) { r.endpoint += "/foreign" },
		"MIME":     func(r *fileRecord) { r.mime = "text/plain" },
		"deleted":  func(r *fileRecord) { r.deleted = true },
		"expired":  func(r *fileRecord) { r.expires = now },
		"access":   func(r *fileRecord) { r.allowed = false },
		"id":       func(r *fileRecord) { r.id = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			current := record
			change(&current)
			// Act.
			got, err := current.reference(record.id, now)
			// Assert.
			require.ErrorIs(t, err, prompty.ErrRemoteResponseUnavailable)
			require.Zero(t, got)
		})
	}
}

type citationEvent struct {
	Kind      string `json:"type"`
	Container string `json:"container_id"`
	File      string `json:"file_id"`
}

func (c citationEvent) inspect(now, expires time.Time, allowed bool) error {
	if c.Kind != "container_file_citation" || c.Container != "cntr_fixture" || c.File != "file_fixture" || !allowed ||
		!now.Before(expires) {
		return prompty.ErrRemoteResponseUnavailable
	}
	return nil
}

func TestOfflineCitation(t *testing.T) {
	t.Parallel()
	// Arrange.
	var citation citationEvent
	require.NoError(
		t,
		json.Unmarshal(
			[]byte(`{"type":"container_file_citation","container_id":"cntr_fixture","file_id":"file_fixture"}`),
			&citation,
		),
	)
	start := time.Unix(1, 0)
	expiry := start.Add(20 * time.Minute)
	var invoked []string
	handle := func(kind string) { invoked = append(invoked, kind) }
	// Act.
	for _, kind := range []string{"code_interpreter", "code_interpreter_call", citation.Kind, "other", HostedWebSearch, HostedFileSearch} {
		if _, err := hostedCapability(kind); err == nil {
			handle(kind)
		}
	}
	// Assert.
	require.Equal(t, []string{HostedWebSearch, HostedFileSearch}, invoked)
	require.NoError(t, citation.inspect(expiry.Add(-time.Second), expiry, true))
	require.ErrorIs(t, citation.inspect(expiry, expiry, true), prompty.ErrRemoteResponseUnavailable)
	require.ErrorIs(t, citation.inspect(start, expiry, false), prompty.ErrRemoteResponseUnavailable)
	citation.Container = "foreign"
	require.ErrorIs(t, citation.inspect(start, expiry, true), prompty.ErrRemoteResponseUnavailable)
}

func TestOfflineRemoteCancel(t *testing.T) {
	t.Parallel()
	// Arrange. Compare TestResponseStreamHandleCloseIsLocalAndLazy.
	calls := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_fixture","model":"fixture","status":"cancelled","output":[]}`)
	}))
	defer server.Close()
	m := responseFixtureAdapter(server)
	h := remoteFixtureHandle(m)
	stream := m.CreateStream(t.Context(), prompty.RemoteResponseRequest{Execution: prompty.SimplePrompt("fixture")})
	// Act.
	require.NoError(t, stream.Close())
	require.Empty(t, calls)
	result, err := m.Cancel(t.Context(), h)
	// Assert. Canceled output is incomplete, yet the remote state is known.
	var outcome *prompty.OutcomeError
	require.ErrorAs(t, err, &outcome)
	require.NotNil(t, result.Handle)
	require.Equal(t, prompty.RemoteResponseCanceled, result.Handle.Status)
	require.Len(t, calls, 1)
	require.Equal(t, "POST /v1/responses/resp_fixture/cancel", <-calls)
}
