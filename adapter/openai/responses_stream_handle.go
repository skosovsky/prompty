package openai

import (
	"iter"
	"sync"

	"github.com/openai/openai-go/v4/responses"

	"github.com/skosovsky/prompty"
)

// responseStreamHandle keeps remote identity separate from local consumption.
// Close cancels the transport; it does not cancel the provider resource.
type responseStreamHandle struct {
	stream *prompty.Stream
	mu     sync.Mutex
	handle prompty.RemoteResponseHandle
	known  bool
	report prompty.ExecutionDiagnostics
}

var _ prompty.RemoteResponseStream = (*responseStreamHandle)(nil)

func (h *responseStreamHandle) Events() iter.Seq2[*prompty.ResponseChunk, error] {
	return h.stream.Events()
}

func (h *responseStreamHandle) ObserveLifecycle(observer prompty.StreamLifecycleObserver) error {
	return h.stream.ObserveLifecycle(observer)
}

func (h *responseStreamHandle) Close() error { return h.stream.Close() }

func (h *responseStreamHandle) Status() prompty.StreamStatus {
	status := h.stream.Status()
	// A retained copy cannot be revoked after cancellation or a late error.
	// Only the successful terminal snapshot may become assistant history.
	if status.Result != nil && status.State != prompty.StreamCompleted {
		status.Result.ContinuationUnavailable = true
	}
	return status
}

func (h *responseStreamHandle) RemoteResult() *prompty.RemoteResponseResult {
	status := h.Status()
	h.mu.Lock()
	defer h.mu.Unlock()
	result := &prompty.RemoteResponseResult{Handle: nil,
		Response:    status.Result,
		Diagnostics: prompty.CloneExecutionDiagnostics(h.report),
	}
	if h.known {
		owned := prompty.CloneRemoteResponseHandle(h.handle)
		if owned.Status == prompty.RemoteResponseCompleted &&
			(status.State == prompty.StreamRunning || status.State == prompty.StreamCanceled) {
			owned.Status = prompty.RemoteResponseUnknown
			owned.ToolCalls = nil
		}
		result.Handle = &owned
	}
	if status.Result != nil {
		observed := prompty.CloneExecutionDiagnostics(status.Result.Diagnostics)
		if observed.Snapshot != "" {
			if observed.Capture == nil {
				observed.Capture = result.Diagnostics.Capture
			}
			result.Diagnostics = observed
		} else if observed.Capture != nil {
			result.Diagnostics.Capture = observed.Capture
		}
		result.Response.Diagnostics = prompty.CloneExecutionDiagnostics(result.Diagnostics)
	}
	return result
}

// observeResponse retains an independently safe resource ID even when the rest
// of a received response is malformed. It never overwrites a known identity or
// claims a remote cancellation merely because the local stream was closed.
func (h *responseStreamHandle) observeResponse(raw *responses.Response) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if raw == nil {
		return prompty.ErrRemoteResponseUnknown
	}
	identity := ""
	if raw.JSON.ID.Valid() && verifiedID(raw.RawJSON(), "id", raw.ID) && responseResourceID.MatchString(raw.ID) &&
		uniqueResponseJSON([]byte(raw.RawJSON())) {
		identity = raw.ID
	}
	if identity != "" && (!h.known || h.handle.ProviderID == identity) {
		h.handle.ProviderID = identity
		h.known = true
	}
	model, modelErr := observedModel(raw.RawJSON(), raw.Model)
	if modelErr != nil || model != h.handle.Identity.Model || identity == "" || identity != h.handle.ProviderID ||
		!raw.JSON.Model.Valid() || !raw.JSON.Status.Valid() {
		return prompty.ErrRemoteResponseUnknown
	}
	status := prompty.RemoteResponseStatus(raw.Status)
	if raw.Status == responses.ResponseStatusCancelled {
		status = prompty.RemoteResponseCanceled
	}
	switch status {
	case prompty.RemoteResponseQueued, prompty.RemoteResponseRunning,
		prompty.RemoteResponseCompleted, prompty.RemoteResponseFailed,
		prompty.RemoteResponseIncomplete, prompty.RemoteResponseCanceled:
	case prompty.RemoteResponseUnknown:
		fallthrough
	default:
		return prompty.ErrRemoteResponseUnknown
	}
	if h.handle.Status != prompty.RemoteResponseUnknown && h.handle.Status != status &&
		h.handle.Status != prompty.RemoteResponseQueued && h.handle.Status != prompty.RemoteResponseRunning {
		return prompty.ErrStreamProtocol
	}
	if h.handle.Status == prompty.RemoteResponseRunning && status == prompty.RemoteResponseQueued {
		return prompty.ErrStreamProtocol
	}
	// Terminal output and its tool bindings are still pending reconciliation.
	// Never expose a transient completed handle to concurrent RemoteResult calls.
	if status == prompty.RemoteResponseCompleted {
		status = prompty.RemoteResponseUnknown
	}
	h.handle.Status = status
	return nil
}
