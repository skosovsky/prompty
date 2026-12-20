package errclass

import (
	"net"
	"net/url"
	"strings"
)

// HasTransportCause detects a concrete network operation.
// A local parser or filesystem error can implement [net.Error]. Visit each
// branch without a depth cutoff that would change under middleware wrapping.
//
//nolint:errorlint // Match direct nodes, including distinct URL operations in a join.
func HasTransportCause(err error) bool {
	stack := []error{err}
	for len(stack) > 0 {
		n := len(stack) - 1
		current := stack[n]
		stack = stack[:n]
		switch cause := current.(type) {
		case *BranchError:
			stack = append(stack, cause.Cause())
		case *net.DNSError:
			if cause != nil {
				return true
			}
		case *net.OpError:
			if cause != nil {
				return true
			}
		case *url.Error:
			if cause != nil {
				op := strings.TrimSpace(cause.Op)
				if op != "" && !strings.EqualFold(op, "parse") {
					return true
				}
				stack = append(stack, cause.Err)
			}
		case interface{ Unwrap() []error }:
			stack = append(stack, cause.Unwrap()...)
		case interface{ Unwrap() error }:
			stack = append(stack, cause.Unwrap())
		}
	}
	return false
}
