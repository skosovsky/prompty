// Package structuredsteps illustrates one host budget for format and application checks.
package structuredsteps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/skosovsky/prompty"
)

// CorrectionError is the application's explicit permission to forward Text.
// Cause stays private to the caller.
type CorrectionError struct {
	Cause error
	Text  string
}

func (*CorrectionError) Error() string { return "application rejected the result" }
func (e *CorrectionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Run spends at most budget Execute calls, including automatic corrections.
// Configure physical retry limits separately on the transport.
func Run[T any](
	ctx context.Context,
	inv prompty.SyncInvoker,
	exec *prompty.PromptExecution,
	budget int,
	validate func(context.Context, []byte) error,
) (*T, error) {
	if budget < 1 {
		return nil, errors.New("no attempts available")
	}
	steps := prompty.NewStructuredSteps[T](inv, exec)
	var last error
	for i := range budget {
		out, _, err := steps.Step(ctx)
		if err != nil {
			if !steps.Ready() {
				return nil, err
			}
			last = err
			continue
		}
		last = check(ctx, out, validate)
		if last == nil {
			return out, nil
		}
		correction, ok := last.(*CorrectionError) //nolint:errorlint // Only a direct host decision authorizes a message.
		if !ok || correction == nil || strings.TrimSpace(correction.Text) == "" || i+1 == budget {
			return nil, last
		}
		blocked := prompty.StopsStructuredCorrection(last)
		if ctx.Err() != nil {
			return nil, joinFailures(ctx.Err(), context.Cause(ctx), last)
		}
		if blocked {
			return nil, last
		}
		if err = steps.Feedback(correction.Text); err != nil {
			return nil, joinFailures(err, last)
		}
	}
	return nil, last
}

func check[T any](ctx context.Context, out *T, validate func(context.Context, []byte) error) error {
	if validate == nil {
		return nil
	}
	raw, err := json.Marshal(out)
	if err != nil {
		err = fmt.Errorf("marshal DTO: %w", err)
	} else if ctx.Err() == nil {
		err = validate(ctx, raw)
	}
	if ctx.Err() != nil {
		return joinFailures(ctx.Err(), context.Cause(ctx), err)
	}
	return err
}

// An application error hook can fail while inspecting an unrelated cause.
type guardedError struct{ error }

func (e guardedError) Is(target error) bool {
	defer func() { _ = recover() }()
	return errors.Is(e.error, target)
}

func (e guardedError) As(target any) bool {
	defer func() { _ = recover() }()
	return errors.As(e.error, target)
}

func joinFailures(causes ...error) error {
	for i, cause := range causes {
		if cause != nil {
			causes[i] = guardedError{cause}
		}
	}
	return errors.Join(causes...)
}
