package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

// A single ended job. Input and output buffers stand in for host-owned files.
type responseQueue struct {
	client        *Responses
	job           prompty.BatchHandle
	input, output []byte
	prepared      map[string]*preparedResponseCreate
}

const queueLimit = 4096

func (q *responseQueue) Submit(ctx context.Context, req prompty.BatchSubmitRequest) (*prompty.BatchResult, error) {
	if len(q.input) > 0 || len(req.Items) == 0 {
		return nil, prompty.ErrBatch
	}
	identity := q.client.RuntimeDescriptor().Profiles[0].Identity
	job := prompty.BatchHandle{
		Format:         prompty.BatchWireFormat,
		Provider:       identity.Provider,
		Endpoint:       identity.Endpoint,
		AccountBinding: "host-account",
		ProviderID:     "batch_fixture",
		Status:         prompty.BatchEnded,
	}
	var input bytes.Buffer
	prepared := map[string]*preparedResponseCreate{}
	for _, item := range req.Items {
		e := item.Execution
		if e == nil || e.ModelOptions == nil || e.ModelOptions.Model != identity.Model || len(e.Messages) != 1 ||
			e.Messages[0].Role != prompty.RoleUser ||
			len(e.Messages[0].Content) != 1 ||
			e.ResponseFormat == nil ||
			item.ParentAttemptID != "" {
			return nil, prompty.ErrBatch
		}
		if _, ok := e.Messages[0].Content[0].(prompty.TextPart); !ok {
			return nil, prompty.ErrBatch
		}
		create, err := q.client.prepareCreate(prompty.RemoteResponseRequest{Execution: e, Store: new(false)}, "")
		if err != nil {
			return nil, err
		}
		digest, err := prompty.BatchExecutionDigest(e)
		if err != nil {
			return nil, err
		}
		job.Items = append(
			job.Items,
			prompty.BatchItemBinding{
				ID:              item.ID,
				OriginalID:      item.OriginalID,
				AttemptID:       item.AttemptID,
				Identity:        identity,
				ExecutionDigest: digest,
			},
		)
		prepared[item.ID] = create
		line, err := json.Marshal(
			map[string]any{
				"custom_id": item.ID,
				"method":    "POST",
				"url":       "/v1/responses",
				"body":      create.request.params,
			},
		)
		if err != nil || len(line) > queueLimit {
			return nil, prompty.ErrBatch
		}
		input.Write(line)
		input.WriteByte('\n')
	}
	if err := prompty.ValidateBatchHandle(job); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.job = prompty.CloneBatchHandle(job)
	q.prepared = prepared
	q.input = input.Bytes()
	return &prompty.BatchResult{Handle: &job, SubmissionAttempted: true}, nil
}

func (q *responseQueue) Get(
	ctx context.Context,
	h prompty.BatchHandle,
	_ ...prompty.BatchOperationOptions,
) (*prompty.BatchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(q.input) == 0 || !reflect.DeepEqual(q.job, h) {
		return nil, prompty.ErrBatchScope
	}
	copyJob := prompty.CloneBatchHandle(q.job)
	return &prompty.BatchResult{Handle: &copyJob}, nil
}

func (q *responseQueue) Cancel(
	context.Context,
	prompty.BatchHandle,
	...prompty.BatchOperationOptions,
) (*prompty.BatchResult, error) {
	return nil, prompty.ErrBatchUnavailable
}

type queueRow struct {
	ID       string          `json:"custom_id"`
	Error    json.RawMessage `json:"error"`
	Response *struct {
		Status int             `json:"status_code"`
		Body   json.RawMessage `json:"body"`
	} `json:"response"`
}

func (q *responseQueue) parse(row queueRow) prompty.BatchItemResult {
	item := prompty.BatchItemResult{ID: row.ID, Outcome: prompty.BatchItemError}
	create := q.prepared[row.ID]
	if create == nil || row.Response == nil || row.Response.Status != 200 ||
		len(row.Error) > 0 && string(row.Error) != "null" {
		return item
	}
	var raw responses.Response
	if json.Unmarshal(row.Response.Body, &raw) != nil {
		return item
	}
	result, err := parseRemoteResponse(
		&raw,
		create.handle,
		&prompty.RemoteResponseResult{},
		create.request.schema,
		create.request.tools,
	)
	if err == nil && result.Response != nil && result.Response.Outcome == prompty.OutcomeCompleted {
		item.Response = result.Response
		item.Outcome = prompty.BatchItemSuccess
	}
	return item
}

func (q *responseQueue) Results(
	ctx context.Context,
	h prompty.BatchHandle,
	opt prompty.BatchResultsOptions,
) (*prompty.BatchResult, error) {
	result, err := q.Get(ctx, h)
	if err != nil {
		return nil, err
	}
	limit := queueLimit
	if opt.MaxLineBytes > 0 {
		limit = min(limit, opt.MaxLineBytes)
	}
	if opt.MaxBytes > 0 && int64(len(q.output)) > opt.MaxBytes {
		return nil, prompty.ErrBatchResults
	}
	for line := range bytes.Lines(q.output) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var row queueRow
		if len(bytes.TrimSuffix(line, []byte("\n"))) > limit || !json.RawMessage(line).IsValid() ||
			json.Unmarshal(line, &row) != nil ||
			row.ID == "" {
			return nil, prompty.ErrBatchResults
		}
		result.Items = append(result.Items, q.parse(row))
	}
	result.Completeness = prompty.ReconcileBatchResults(h, result.Items, true)
	if !result.Completeness.CorrelationComplete {
		return result, prompty.ErrBatchResults
	}
	return result, nil
}

func queueInput() prompty.BatchSubmitRequest {
	var req prompty.BatchSubmitRequest
	for _, id := range []string{"a", "b", "c", "d"} {
		e := phaseExecution()
		e.Messages = prompty.SimplePrompt("document " + id).Messages
		e.ModelOptions = &prompty.ModelOptions{Model: "fixture"}
		req.Items = append(
			req.Items,
			prompty.BatchItem{ID: id, OriginalID: id, AttemptID: "attempt-" + id, Execution: e},
		)
	}
	return req
}

func successRow(id, text string) string {
	events := phaseEvents(phaseFixture{commentaryPhase, "working"}, phaseFixture{answerPhase, text})
	body := strings.TrimSuffix(strings.SplitN(events[len(events)-1], `"response":`, 2)[1], "}")
	body = strings.Replace(
		body,
		`"model":"fixture"`,
		`"model":"fixture","text":{"format":{"type":"json_schema","name":"answer"}}`,
		1,
	)
	return fmt.Sprintf(`{"custom_id":%q,"response":{"status_code":200,"body":%s},"error":null}`+"\n", id, body)
}

func offlineQueue(t *testing.T) *responseQueue {
	t.Helper()
	server := httptest.NewTLSServer(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected generation") }),
	)
	t.Cleanup(server.Close)
	return &responseQueue{client: responseFixtureAdapter(server)}
}

func TestOfflineQueuePreflight(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"model", "dialog", "duplicate", "limit", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			q := offlineQueue(t)
			var manager prompty.BatchManager = q
			input := queueInput()
			last := input.Items[3].Execution
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch kind {
			case "model":
				last.ModelOptions.Model = "different"
			case "dialog":
				last.Messages = append(last.Messages, prompty.ChatMessage{Role: prompty.RoleAssistant})
			case "duplicate":
				input.Items[3].ID = "a"
			case "limit":
				last.Messages = prompty.SimplePrompt(strings.Repeat("x", queueLimit)).Messages
			case "canceled":
				cancel()
			}
			// Act.
			result, err := manager.Submit(ctx, input)
			// Assert.
			require.Error(t, err)
			require.Nil(t, result)
			require.Empty(t, q.input)
		})
	}
}

func TestOfflineQueue(t *testing.T) {
	t.Parallel()
	// Arrange.
	q := offlineQueue(t)
	var manager prompty.BatchManager = q
	req := queueInput()
	submitted, err := manager.Submit(t.Context(), req)
	require.NoError(t, err)
	h := *submitted.Handle
	require.Len(t, h.Items, 4)
	for i, line := range strings.Split(strings.TrimSpace(string(q.input)), "\n") {
		var parsed struct {
			ID     string `json:"custom_id"`
			Method string `json:"method"`
			URL    string `json:"url"`
			Body   struct {
				Model string `json:"model"`
			} `json:"body"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &parsed))
		require.Equal(t, h.Items[i].ID, parsed.ID)
		require.Equal(t, http.MethodPost, parsed.Method)
		require.Equal(t, "/v1/responses", parsed.URL)
		require.Equal(t, "fixture", parsed.Body.Model)
		require.Contains(t, line, "document "+parsed.ID)
		require.Contains(t, line, "json_schema")
	}
	req.Items[0].Execution.ResponseFormat.Schema = []byte(`{}`)
	a, b, c := successRow("a", phaseAnswer), successRow("b", `{"id":13}`), successRow("c", `{"id":14}`)
	d := `{"custom_id":"d","error":{"code":"invalid_request"},"response":null}` + "\n"
	q.output = []byte(c + d + b + a)
	// Act.
	result, err := manager.Results(t.Context(), h, prompty.BatchResultsOptions{})
	// Assert.
	require.NoError(t, err)
	require.Equal(t, prompty.BatchEnded, result.Handle.Status)
	require.True(t, result.Completeness.CorrelationComplete)
	require.Len(t, result.Items, 4)
	require.Equal(t, prompty.BatchItemError, result.Items[1].Outcome)
	expected := map[string]string{"a": phaseAnswer, "b": `{"id":13}`, "c": `{"id":14}`}
	for _, item := range result.Items {
		if item.ID == "d" {
			continue
		}
		require.Equal(t, prompty.BatchItemSuccess, item.Outcome)
		answer, wireErr := item.Response.CompletedText()
		require.NoError(t, wireErr)
		require.Equal(t, expected[item.ID], answer)
		wire, wireErr := prompty.MarshalResponse(item.Response, prompty.WirePolicy{State: prompty.StatePreserve})
		require.NoError(t, wireErr)
		data, wireErr := json.Marshal(wire)
		require.NoError(t, wireErr)
		require.Contains(t, string(data), commentaryPhase)
		require.Contains(t, string(data), answerPhase)
	}
	measureQueue(t, result)
	// Arrange. One absent, one duplicate, one unexpected.
	q.output = []byte(a + a + c + d + successRow("other", phaseAnswer))
	// Act.
	gaps, err := manager.Results(t.Context(), h, prompty.BatchResultsOptions{})
	// Assert.
	require.ErrorIs(t, err, prompty.ErrBatchResults)
	require.False(t, gaps.Completeness.CorrelationComplete)
	require.Equal(t, []string{"b"}, gaps.Completeness.MissingIDs)
	require.Equal(t, []string{"a"}, gaps.Completeness.DuplicateIDs)
	require.Equal(t, []string{"other"}, gaps.Completeness.UnexpectedIDs)
	// Arrange. The original schema is immutable, commentary cannot become an answer.
	for _, invalid := range []string{successRow("a", `{"id":"wrong"}`), strings.Replace(a, answerPhase, commentaryPhase, 1)} {
		q.output = []byte(invalid + b + c + d)
		// Act.
		bad, rowErr := manager.Results(t.Context(), h, prompty.BatchResultsOptions{})
		// Assert.
		require.NoError(t, rowErr)
		require.Equal(t, prompty.BatchItemError, bad.Items[0].Outcome)
		require.Nil(t, bad.Items[0].Response)
	}
	for _, broken := range []string{a[:len(a)-2], a + strings.Repeat(" ", queueLimit) + b} {
		q.output = []byte(broken)
		_, err = manager.Results(t.Context(), h, prompty.BatchResultsOptions{})
		require.ErrorIs(t, err, prompty.ErrBatchResults)
	}
}

func measureQueue(t *testing.T, result *prompty.BatchResult) {
	t.Helper()
	// Arrange. Synthetic metering includes work on the failed document.
	meter := map[string]struct{ hour, in, out int }{
		"a": {1, 80, 10},
		"b": {24, 100, 10},
		"c": {25, 90, 20},
		"d": {2, 10, 0},
	}
	cost, within := 0, 0
	// Act.
	for _, item := range result.Items {
		row, ok := meter[item.ID]
		require.True(t, ok)
		cost += row.in*2 + row.out*8
		if row.hour <= 24 && item.Outcome == prompty.BatchItemSuccess {
			within++
		}
	}
	// Assert.
	percent := 100 * within / len(result.Handle.Items)
	require.Equal(t, 880, cost)
	require.Equal(t, 50, percent)
	require.False(t, cost <= 1000 && percent >= 95)
	t.Logf("queue synthetic microUSD=%d on time=%d of %d (%d%%)", cost, within, len(meter), percent)
}
