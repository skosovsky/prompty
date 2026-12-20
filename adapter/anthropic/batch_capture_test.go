package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type batchFixtureSink struct {
	write func(prompty.CaptureRecord) error
}

func (batchFixtureSink) Capabilities() prompty.CaptureSinkCapabilities {
	return prompty.CaptureSinkCapabilities{}
}
func (s batchFixtureSink) WriteCapture(_ context.Context, record prompty.CaptureRecord) (prompty.CaptureAck, error) {
	return prompty.CaptureAck{}, s.write(record)
}

func TestMessageBatchesCaptureFailureRetainsAcceptedHandle(t *testing.T) {
	t.Parallel()
	for _, stage := range []prompty.CaptureStage{prompty.CaptureExecution, prompty.CaptureTranslatedRequest,
		prompty.CaptureProviderResponse, prompty.CaptureCanonicalParts, prompty.CaptureTerminal} {
		t.Run(string(stage), func(t *testing.T) {
			t.Parallel()
			// Arrange.
			var calls atomic.Int32
			server := httptest.NewServer(
				http.HandlerFunc(
					func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); writeBatchFixture(w, "in_progress") },
				),
			)
			defer server.Close()
			manager, input := batchFixtureManager(server), batchFixtureInput()
			terminals := 0
			input.Options.Capture = prompty.CaptureRequirement{
				Stages:   []prompty.CaptureStage{stage},
				Accuracy: prompty.CaptureMetadata,
			}
			input.Options.Binding = &prompty.CaptureBinding{
				Sink: batchFixtureSink{write: func(record prompty.CaptureRecord) error {
					if record.Stage == prompty.CaptureTerminal {
						terminals++
					}
					require.Empty(t, record.Projection.Payload)
					if record.Stage == stage {
						return errors.New("sink-private-secret")
					}
					return nil
				}},
			}
			// Act.
			result, err := manager.Submit(t.Context(), input)
			// Assert.
			require.ErrorIs(t, err, prompty.ErrCapture)
			require.NotContains(t, err.Error(), "sink-private-secret")
			require.Equal(t, 1, terminals)
			require.NotNil(t, result.Capture)
			if stage == prompty.CaptureExecution || stage == prompty.CaptureTranslatedRequest {
				require.Zero(t, calls.Load())
				require.Nil(t, result.Handle)
			} else {
				require.Equal(t, int32(1), calls.Load())
				require.Equal(t, prompty.BatchRunning, result.Handle.Status)
				require.Equal(t, "msgbatch_fixture", result.Handle.ProviderID)
			}
		})
	}
}

func TestBatchCaptureOnlyReportsSharedModel(t *testing.T) {
	t.Parallel()
	for _, mixed := range []bool{false, true} {
		t.Run(map[bool]string{false: "same", true: "mixed"}[mixed], func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/results") {
					_, _ = fmt.Fprintln(w, batchExpiredLine)
					_, _ = fmt.Fprintln(w, batchErrorLine)
					_, _ = fmt.Fprintln(w, batchSuccessLine)
					return
				}
				writeBatchFixture(w, "ended")
			}))
			defer server.Close()
			manager, input := batchFixtureManager(server), batchFixtureInput()
			manager.base.profiles[0].Identity.ModelFamily = "first"
			other := prompty.CloneCapabilityProfile(manager.base.profiles[0])
			other.Identity.Model = "second"
			other.Identity.ModelFamily = "other"
			manager.base.profiles = append(manager.base.profiles, other)
			want := manager.base.profiles[0].Identity
			want.Endpoint = ""
			if mixed {
				input.Items[1].Execution.ModelOptions = &prompty.ModelOptions{Model: "second"}
				want.Model, want.ModelFamily = "", ""
			}
			stages := []prompty.CaptureStage{
				prompty.CaptureExecution,
				prompty.CaptureTranslatedRequest,
				prompty.CaptureProviderResponse,
				prompty.CaptureCanonicalParts,
				prompty.CaptureTerminal,
			}
			var records []prompty.ProfileIdentity
			input.Options.Capture = prompty.CaptureRequirement{Stages: stages, Accuracy: prompty.CaptureMetadata}
			input.Options.Binding = &prompty.CaptureBinding{
				Sink: batchFixtureSink{
					write: func(record prompty.CaptureRecord) error { records = append(records, record.Profile); return nil },
				},
			}

			result, err := manager.Submit(t.Context(), input)
			require.NoError(t, err)
			inspected, err := manager.Get(t.Context(), *result.Handle, input.Options)
			require.NoError(t, err)
			canceled, err := manager.Cancel(t.Context(), *inspected.Handle, input.Options)
			require.NoError(t, err)
			bindings := batchFixtureBindings(input)
			bindings.Options = input.Options
			_, err = manager.Results(t.Context(), *canceled.Handle, bindings)

			require.NoError(t, err)
			if mixed {
				require.Equal(t, other.Identity, inspected.Handle.Items[1].Identity)
			}
			require.Len(t, records, 4*len(stages))
			for _, record := range records {
				require.Equal(t, want, record)
			}
		})
	}
}
