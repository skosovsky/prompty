package errclass

import (
	"context"
	"errors"
	"sync/atomic"
)

// Cancellation records the stream decision before capture inspects the cause.
type Cancellation uint8

const (
	NotCanceled Cancellation = iota
	Canceled
	InspectionFailed
)

type captureKey struct{}

// CheckCancellation returns the matched sentinel separately from the host
// error. Callers can preserve that match without re-entering a custom hook.
func CheckCancellation(err error) (Cancellation, error) {
	var target error
	decision := Inspect(InspectionFailed, func() Cancellation {
		for _, candidate := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, candidate) {
				target = candidate
				return Canceled
			}
		}
		return NotCanceled
	})
	return decision, target
}

type captureDecision struct {
	raw    error
	source Cancellation
	failed atomic.Bool
}

// ForCapture associates the source decision only with the terminal callback.
func ForCapture(ctx context.Context, decision Cancellation, raw error) context.Context {
	return context.WithValue(ctx, captureKey{}, &captureDecision{raw: raw, source: decision, failed: atomic.Bool{}})
}

// CaptureDecision returns the source classification without invoking hooks again.
func CaptureDecision(ctx context.Context) Cancellation {
	d, _ := ctx.Value(captureKey{}).(*captureDecision)
	if d == nil {
		return NotCanceled
	}
	if d.failed.Load() {
		return InspectionFailed
	}
	return d.source
}

// FailCaptureInspection signals a failed error hook, not a failed sink write.
func FailCaptureInspection(ctx context.Context) {
	if d, ok := ctx.Value(captureKey{}).(*captureDecision); ok {
		d.failed.Store(true)
	}
}

type failedInspectionError struct{ error }

func (e *failedInspectionError) Unwrap() error { return e.error }

// PreserveFailure keeps the original cause available to callers without
// requiring telemetry to traverse an error that already failed inspection.
func PreserveFailure(err error) error { return &failedInspectionError{err} }

// Failed stops at the first inspection marker, including through middleware
// wrappers. Call inside Inspect because an outer error can itself panic.
func Failed(err error) bool {
	return anyCause(err, IsFailureMarker)
}

// CaptureSource gives the built-in classifier the unguarded tree so that it
// can detect failed hooks. Public observers only receive guarded branches.
func CaptureSource(ctx context.Context, fallback error) error {
	if d, ok := ctx.Value(captureKey{}).(*captureDecision); ok {
		return d.raw
	}
	return fallback
}
