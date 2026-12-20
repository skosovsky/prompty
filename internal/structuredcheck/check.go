// Package structuredcheck distinguishes a sync adapter's local output rejection
// from transport failures that can carry the same schema error.
package structuredcheck

import (
	"context"
	"reflect"
	"slices"

	"github.com/skosovsky/prompty/internal/errclass"
)

// Kind is the result of a single output error inspection.
type Kind uint8

const (
	Unknown Kind = iota
	Decode
	Invalid
	Stopped
	Canceled
)

// Classify does not authorize correction if an error method panics.
func Classify(err, decode error, stop ...error) Kind {
	if err == nil {
		return Unknown
	}
	return errclass.Inspect(Unknown, func() Kind {
		for _, target := range []error{context.Canceled, context.DeadlineExceeded} {
			if kind := matchKind(err, target, Canceled); kind != Invalid {
				return kind
			}
		}
		for _, target := range stop {
			if kind := matchKind(err, target, Stopped); kind != Invalid {
				return kind
			}
		}
		if errclass.HasTransportCause(err) {
			return Stopped
		}
		if decode != nil {
			return matchKind(err, decode, Decode)
		}
		return Invalid
	})
}

// Public [errors.Is] skips a broken branch to allow matching another cause.
// Retry authorization must instead stop on a broken hook, even if the host
// wrapped the admission error. All targets here are comparable sentinels.
//
//nolint:errorlint // Inspect each exact node, including private guards.
func matchKind(err, target error, match Kind) Kind {
	stack := []error{err}
	for len(stack) > 0 {
		n := len(stack) - 1
		current := stack[n]
		stack = stack[:n]
		if errclass.IsFailureMarker(current) {
			return Unknown
		}
		if current == target {
			return match
		}
		if branch, ok := current.(*errclass.BranchError); ok {
			stack = append(stack, branch.Cause())
			continue
		}
		if matcher, ok := current.(interface{ Is(error) bool }); ok && matcher.Is(target) {
			return match
		}
		switch cause := current.(type) {
		case interface{ Unwrap() error }:
			stack = append(stack, cause.Unwrap())
		case interface{ Unwrap() []error }:
			children := cause.Unwrap()
			for _, child := range slices.Backward(children) {
				stack = append(stack, child)
			}
		}
	}
	return Invalid
}

type key struct{}

type rejection[T any] struct {
	error

	kind     Kind
	attempt  *byte
	response *T
	snapshot *T
}

func (r *rejection[T]) Unwrap() error { return r.error }

// Begin scopes one validation receipt to a single Execute.
func Begin(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, new(byte))
}

// Active reports whether a structured helper owns this call.
func Active(ctx context.Context) bool {
	id, _ := ctx.Value(key{}).(*byte)
	return id != nil
}

// Output records a pure output error for the returned response.
func Output[T any](ctx context.Context, response *T, err error, kind Kind, clone func(*T) *T) error {
	id, _ := ctx.Value(key{}).(*byte)
	if id == nil || err == nil || (kind != Invalid && kind != Decode) {
		return err
	}
	return &rejection[T]{error: err, kind: kind, attempt: id, response: response, snapshot: clone(response)}
}

// Match rejects wrapped, joined, substituted and stale results.
func Match[T any](ctx context.Context, response *T, err error) Kind {
	r, ok := err.(*rejection[T]) //nolint:errorlint // Only the exact adapter error authorizes repair.
	if ok && r.response == response && r.attempt == ctx.Value(key{}) && reflect.DeepEqual(r.snapshot, response) {
		return r.kind
	}
	return Unknown
}
