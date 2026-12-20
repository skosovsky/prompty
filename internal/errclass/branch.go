package errclass

import (
	"errors"
	"slices"
)

// BranchError bounds a host hook to one independently reported cause. Do not
// implement Unwrap here: after an unsuccessful Is or As, the standard
// library would enter the same failing hook again. Internal tree walkers
// inspect Cause directly under their own recovery boundary.
type BranchError struct{ cause error }

func (b *BranchError) Cause() error  { return b.cause }
func (b *BranchError) Error() string { return b.cause.Error() }
func (b *BranchError) Is(target error) bool {
	return Inspect(false, func() bool { return errors.Is(b.cause, target) })
}
func (b *BranchError) As(target any) bool {
	return Inspect(false, func() bool { return errors.As(b.cause, target) })
}

// JoinIndependent keeps [errors.Is] and [errors.As] usable across failures
// from different ports even if a single host method panics.
func JoinIndependent(causes ...error) error {
	// An isolated outcome must remain a single traversable cause for
	// strict continuation checks, even when optional recordings are nil.
	count := 0
	for _, cause := range causes {
		if cause != nil {
			count++
		}
	}
	if count < 2 {
		return errors.Join(causes...)
	}
	branches := make([]error, 0, count)
	for _, cause := range causes {
		if cause != nil {
			branches = append(branches, &BranchError{cause: cause})
		}
	}
	return errors.Join(branches...)
}

// A group keeps library-owned causes separate until cancellation and
// diagnostic inspection. Never split arbitrary host errors via Unwrap.
type groupError struct {
	error

	causes []error
}

func (g *groupError) Unwrap() []error { return g.causes }

func IndependentCauses(err error) []error {
	if group, ok := err.(*groupError); ok { //nolint:errorlint // Exact private type only.
		return group.causes
	}
	return nil
}

func Collect(causes ...error) error {
	var parts []error
	for _, cause := range causes {
		if cause == nil {
			continue
		}
		if nested := IndependentCauses(cause); nested != nil {
			parts = append(parts, nested...)
		} else {
			parts = append(parts, cause)
		}
	}
	switch len(parts) {
	case 0:
		return nil
	case 1:
		return parts[0]
	default:
		return &groupError{error: errors.Join(parts...), causes: parts}
	}
}

// Matches checks a comparable diagnostic sentinel inside Inspect. BranchError
// protects public searches, but classification must stop on the first panic.
//
//nolint:errorlint // Check only the current node before traversing its children.
func Matches(err, target error) bool {
	return anyCause(err, func(current error) bool {
		if current == target {
			return true
		}
		matcher, ok := current.(interface{ Is(error) bool })
		return ok && matcher.Is(target)
	})
}

//nolint:errorlint // Visit direct nodes in errors.Is order without per-branch recovery.
func anyCause(err error, match func(error) bool) bool {
	stack := []error{err}
	for len(stack) > 0 {
		n := len(stack) - 1
		current := stack[n]
		stack = stack[:n]
		if branch, ok := current.(*BranchError); ok {
			stack = append(stack, branch.Cause())
			continue
		}
		if match(current) {
			return true
		}
		switch cause := current.(type) {
		case interface{ Unwrap() error }:
			stack = append(stack, cause.Unwrap())
		case interface{ Unwrap() []error }:
			for _, child := range slices.Backward(cause.Unwrap()) {
				stack = append(stack, child)
			}
		}
	}
	return false
}
