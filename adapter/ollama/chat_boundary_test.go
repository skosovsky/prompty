package ollama

import (
	"context"
	"io"
	"math"
	"sync/atomic"
	"testing"

	"github.com/ollama/ollama/api"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

type interruptedCapture struct{ chunks atomic.Int32 }

func (*interruptedCapture) Capabilities() prompty.CaptureSinkCapabilities {
	return prompty.CaptureSinkCapabilities{}
}
func (s *interruptedCapture) WriteCapture(_ context.Context, record prompty.CaptureRecord) (prompty.CaptureAck, error) {
	if record.Stage == prompty.CaptureProviderChunk && s.chunks.Add(1) == 2 {
		return prompty.CaptureAck{}, io.ErrUnexpectedEOF
	}
	return prompty.CaptureAck{}, nil
}
func TestCaptureEOFIsNotChatEOF(t *testing.T) {
	t.Parallel()
	// Arrange
	sink := new(interruptedCapture)
	client, calls := nativeFixture(t, []string{qwenText, qwenStop})
	exec := prompty.SimplePrompt("fixture")
	exec.Requirements.Capture = prompty.CaptureRequirement{
		Accuracy: prompty.CaptureMetadata,
		Stages:   []prompty.CaptureStage{prompty.CaptureProviderChunk},
	}
	exec.Capture = &prompty.CaptureBinding{Sink: sink}
	// Act
	stream := client.ExecuteStream(t.Context(), exec, prompty.StreamNative)
	for frame, err := range stream.Events() {
		if err != nil {
			break
		}
		if frame.Kind == prompty.StreamUsage {
			break
		}
	}
	status := stream.Status()
	// Assert
	var capture *prompty.CaptureError
	require.ErrorAs(t, status.Err, &capture)
	require.True(t, capture.AfterDispatch)
	require.ErrorIs(t, status.Err, prompty.ErrCapture)
	require.ErrorIs(t, status.Err, io.ErrUnexpectedEOF)
	require.NotErrorIs(t, status.Err, prompty.ErrStreamProtocol)
	require.Equal(t, int32(2), sink.chunks.Load())
	require.Equal(t, int32(1), calls.Load())
}

func TestChatExplicitRoute(t *testing.T) {
	t.Parallel()
	for _, endpoint := range []string{"ollama.com", "ollama.com:443", "ollama.com/api", "api.ollama.com:443", "https://ollama.com"} {
		t.Run(endpoint, func(t *testing.T) {
			t.Parallel()
			// Arrange
			chat, calls := qwenServer(t, []string{qwenStop})
			a := New(WithModel("fixture"), WithClient(chat), WithProfiles(endpoint, task43Profile(endpoint)))
			exec := prompty.SimplePrompt("fixture")
			exec.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(formatFixtureSchema)}
			// Act
			_, err := adapter.NewClient(a).Execute(t.Context(), exec)
			// Assert
			require.ErrorIs(t, err, adapter.ErrUnsupportedCapability)
			require.Empty(t, calls)
		})
	}
}

func TestUnknownThinkLevel(t *testing.T) {
	t.Parallel()
	// Arrange
	const endpoint = "http://localhost:11434"
	chat, calls := qwenServer(t, []string{qwenStop})
	profile := task43Profile(endpoint)
	profile.ModelOptionsSchema = prompty.JSONDocument(
		`{"type":"object","properties":{"provider_settings":{"type":"object","properties":{"think":{"enum":["low","unknown"]}}}}}`,
	)
	a := New(WithModel("fixture"), WithClient(chat), WithProfiles(endpoint, profile))
	exec := prompty.SimplePrompt("fixture")
	exec.ModelOptions = &prompty.ModelOptions{ProviderSettings: prompty.JSONDocument(`{"think":"unknown"}`)}
	// Act
	req, translateErr := a.Translate(exec)
	_, checkedErr := adapter.NewClient(a).Execute(t.Context(), exec)
	// Assert
	require.Error(t, translateErr)
	require.Nil(t, req)
	require.Error(t, checkedErr)
	require.Empty(t, calls)
}

func TestChatNestedMedia(t *testing.T) {
	t.Parallel()
	// Arrange
	image := &prompty.MediaPart{MIMEType: "image/png", Data: []byte{1}}
	result := &prompty.ToolResultPart{Name: "lookup", ToolCallID: "id_7", Content: []prompty.ContentPart{image}}
	exec := prompty.SimplePrompt("fixture").
		AddMessage(prompty.ChatMessage{Role: prompty.RoleTool, Content: []prompty.ContentPart{result}})
	// Act
	req, err := New(WithModel(qwenModel)).Translate(exec)
	// Assert
	require.ErrorIs(t, err, adapter.ErrUnsupportedContentType)
	require.Nil(t, req)
}

func TestChatStopsAreIsolated(t *testing.T) {
	t.Parallel()
	// Arrange
	exec := prompty.SimplePrompt("fixture")
	exec.ModelOptions = &prompty.ModelOptions{Stop: []string{"end"}}
	// Act
	req, err := New(WithModel(qwenModel)).Translate(exec)
	require.NoError(t, err)
	req.Options["stop"].([]string)[0] = "changed"
	// Assert
	require.Equal(t, []string{"end"}, exec.ModelOptions.Stop)
}

type invalidCaptureSource struct{}

func (invalidCaptureSource) Chat(_ context.Context, _ *api.ChatRequest, send api.ChatResponseFunc) error {
	if err := send(api.ChatResponse{Message: api.Message{Content: "first"}}); err != nil {
		return err
	}
	args := api.NewToolCallFunctionArguments()
	args.Set("private", math.Inf(1))
	call := api.ToolCall{ID: "call", Function: api.ToolCallFunction{Name: "lookup", Arguments: args}}
	return send(api.ChatResponse{Message: api.Message{ToolCalls: []api.ToolCall{call}}, Done: true, DoneReason: "stop"})
}

func (*interruptedCapture) MaxAccuracy() prompty.CaptureAccuracy { return prompty.CaptureSemantic }

func (*interruptedCapture) ProjectCapture(
	_ context.Context,
	record prompty.CaptureRecord,
) (prompty.CaptureProjection, error) {
	return record.Projection, nil
}

func TestCaptureUnencodableChunk(t *testing.T) {
	t.Parallel()
	// Arrange
	const endpoint = "https://fixture.invalid"
	a := New(WithClient(invalidCaptureSource{}), WithModel("fixture"), WithProfiles(endpoint, task43Profile(endpoint)))
	exec := prompty.SimplePrompt("fixture")
	sink := new(interruptedCapture)
	exec.Capture = &prompty.CaptureBinding{Sink: sink, Projector: sink}
	exec.Requirements.Capture = prompty.CaptureRequirement{
		Accuracy: prompty.CaptureSemantic,
		Stages:   []prompty.CaptureStage{prompty.CaptureProviderChunk},
	}
	// Act
	stream := adapter.NewClient(a).ExecuteStream(t.Context(), exec, prompty.StreamNative)
	for range stream.Events() {
	}
	status := stream.Status()
	// Assert
	require.ErrorIs(t, status.Err, adapter.ErrMalformedArgs)
	require.ErrorIs(t, status.Err, prompty.ErrCapture)
	require.NotContains(t, status.Err.Error(), "private")
	require.Equal(t, int32(1), sink.chunks.Load())
	require.NotNil(t, status.Result)
	report := status.Result.Diagnostics.Capture
	require.NotNil(t, report)
	require.True(t, report.Closed)
	require.False(t, report.Complete)
	require.Contains(
		t,
		report.Failures,
		prompty.CaptureFailure{Stage: prompty.CaptureProviderChunk, AfterDispatch: true, Kind: "encoding"},
	)
}
