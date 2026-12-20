// Package streamtest provides local protocol harnesses for adapter conformance
// tests. It does not implement a provider, runtime, retry loop or live probe.
package streamtest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

type isolationResult struct {
	label     string
	status    prompty.StreamStatus
	terminals int
	eventErr  error
}

const (
	leftLabel        = "left"
	rightLabel       = "right"
	isolationTimeout = 5 * time.Second
)

// CancellationIsolation overlaps two streams from one client with equal native
// call IDs/indices and distinct arguments. Canceling one must not stop the other.
// emit publishes early text/tools, then terminal protocol/late usage when final.
func CancellationIsolation(t *testing.T, build func(*httptest.Server) prompty.Invoker,
	emit func(http.ResponseWriter, string, bool), total int,
) {
	t.Helper()
	// Arrange: both sources stay live after publishing their distinct calls.
	ctx, cancelAll := context.WithTimeout(t.Context(), isolationTimeout)
	defer cancelAll()
	release := make(chan struct{})
	releaseRight := sync.OnceFunc(func() { close(release) })
	closed := make(chan string, 2)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		label := rightLabel
		if strings.Contains(string(body), `"left"`) {
			label = leftLabel
		}
		defer func() { closed <- label }()
		emit(w, label, false)
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-release:
			emit(w, label, true)
		}
	}))
	defer func() { cancelAll(); releaseRight(); server.Close() }()
	client := build(server)
	assertNativeIntentGates(ctx, t, client, &calls)
	ready := make(chan string, 2)
	finished := make(chan isolationResult, 2)
	leftCtx, cancelLeft := context.WithCancel(ctx)
	defer cancelLeft()
	go consumeIsolationStream(leftCtx, client, leftLabel, ready, finished)
	go consumeIsolationStream(ctx, client, rightLabel, ready, finished)

	// Act: wait for both sources before canceling just one.
	first := awaitSignal(ctx, t, ready, "first native call")
	if second := awaitSignal(ctx, t, ready, "second native call"); first == second {
		t.Fatal("expected two independent streams")
	}
	cancelLeft()
	left := awaitSignal(ctx, t, finished, "canceled stream")
	if left.label != leftLabel {
		t.Fatal("right stream finished before cancellation")
	}
	if awaitSignal(ctx, t, closed, "canceled HTTP request") != leftLabel {
		t.Fatal("unexpected HTTP request closed")
	}
	releaseRight()
	right := awaitSignal(ctx, t, finished, "completed stream")
	// Assert: one request/terminal per stream; no shared identities or replay.
	if right.label != rightLabel || calls.Load() != 2 {
		t.Fatalf("unexpected final stream %q or request count %d", right.label, calls.Load())
	}
	assertIsolationResults(t, left, right, total)
	if err := ctx.Err(); err != nil {
		t.Fatal(err)
	}
}

func awaitSignal[T any](ctx context.Context, t *testing.T, signals <-chan T, name string) T {
	t.Helper()
	select {
	case result := <-signals:
		return result
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", name, ctx.Err())
		var zero T
		return zero
	}
}

func consumeIsolationStream(ctx context.Context, client prompty.Invoker, label string,
	ready chan<- string, finished chan<- isolationResult,
) {
	stream := client.ExecuteStream(ctx, prompty.SimplePrompt(label), prompty.StreamNative)
	published, terminals := false, 0
	var eventErr error
	for frame, err := range stream.Events() {
		if err != nil {
			eventErr = err
		}
		if frame == nil {
			continue
		}
		if frame.Kind == prompty.StreamTerminal {
			terminals++
		}
		for _, part := range frame.Content {
			call, ok := part.(prompty.ToolCallPart)
			if ok && !published && strings.Contains(call.Args+call.ArgsChunk, label) {
				published = true
				ready <- label
			}
		}
	}
	finished <- isolationResult{label: label, status: stream.Status(), terminals: terminals, eventErr: eventErr}
}

func assertIsolationResults(t *testing.T, left, right isolationResult, total int) {
	t.Helper()
	if left.terminals != 1 || right.terminals != 1 ||
		left.status.Identity.MessageID == right.status.Identity.MessageID {
		t.Fatal("expected distinct stream identities and one terminal per stream")
	}
	if left.status.State != prompty.StreamCanceled || !errors.Is(left.status.Err, context.Canceled) ||
		!errors.Is(left.eventErr, context.Canceled) || left.status.Result.Outcome != "" {
		t.Fatalf(
			"unexpected canceled stream state %v, status %v, event %v",
			left.status.State,
			left.status.Err,
			left.eventErr,
		)
	}
	if right.status.State != prompty.StreamCompleted || right.status.Err != nil || right.eventErr != nil ||
		right.status.Result.Outcome != prompty.OutcomeToolCalls {
		t.Fatalf(
			"unexpected completed stream state %v, status %v, event %v",
			right.status.State,
			right.status.Err,
			right.eventErr,
		)
	}
	usage := right.status.Result.Usage
	if usage.TotalTokens != total || !slices.Contains(usage.Known, prompty.UsageTotal) {
		t.Fatalf("unexpected completed usage %v", usage)
	}
	assertContent(t, left, rightLabel)
	assertContent(t, right, leftLabel)
}

func assertContent(t *testing.T, result isolationResult, opposite string) {
	t.Helper()
	var text strings.Builder
	var calls []prompty.ToolCallPart
	for _, part := range result.status.Result.Content {
		switch value := part.(type) {
		case prompty.TextPart:
			text.WriteString(value.Text)
		case prompty.ToolCallPart:
			if value.ID != "shared-call" || strings.Contains(value.Args+value.ArgsChunk, opposite) {
				t.Fatalf("unexpected tool correlation on %s", result.label)
			}
			calls = append(calls, value)
		}
	}
	if text.String() != result.label || len(calls) == 0 {
		t.Fatalf("missing tool or incorrect text on %s", result.label)
	}
	if result.label == rightLabel {
		assertCompletedCall(t, calls)
	}
}

func assertCompletedCall(t *testing.T, calls []prompty.ToolCallPart) {
	t.Helper()
	var args map[string]string
	if len(calls) != 1 || json.Unmarshal([]byte(calls[0].Args), &args) != nil || len(args) != 1 ||
		args["tag"] != rightLabel {
		t.Fatal("completed stream must contain exactly one right-hand call")
	}
}

func assertNativeIntentGates(ctx context.Context, t *testing.T, client prompty.Invoker, calls *atomic.Int32) {
	t.Helper()
	// Native transport availability does not invent model/tool capability knowledge.
	unknownModel := prompty.SimplePrompt("unsupported")
	unknownModel.ModelOptions = &prompty.ModelOptions{
		Temperature:      nil,
		MaxTokens:        nil,
		TopP:             nil,
		Stop:             nil,
		ProviderSettings: nil,
		Model:            "unknown-fixture",
	}
	unknownTools := prompty.SimplePrompt("unsupported")
	unknownTools.Tools = []prompty.ToolDefinition{{
		Name:         "lookup",
		Description:  "",
		Parameters:   []byte(`{"type":"object"}`),
		Dialect:      "",
		Capabilities: nil,
	}}
	for _, exec := range []*prompty.PromptExecution{unknownModel, unknownTools} {
		stream := client.ExecuteStream(ctx, exec, prompty.StreamNative)
		for _, err := range stream.Events() {
			if !errors.Is(err, adapter.ErrUnknownProfile) {
				t.Fatalf("unexpected profile event: %v", err)
			}
		}
		status := stream.Status()
		if status.State != prompty.StreamFailed || !errors.Is(status.Err, adapter.ErrUnknownProfile) ||
			calls.Load() != 0 {
			t.Fatalf("unknown profile reached transport or failed incorrectly: %v, calls %d", status.Err, calls.Load())
		}
	}
}
