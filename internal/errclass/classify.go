// Package errclass isolates optional classification of caller-owned errors.
package errclass

// Inspect falls back if a custom Is, As or Unwrap method panics. Callers
// retain the original error separately and must not run the operation here.
func Inspect[T any](fallback T, inspect func() T) T {
	result := fallback
	func() {
		defer func() { _ = recover() }()
		result = inspect()
	}()
	return result
}

// IsFailureMarker checks a single node without inspecting any host cause.
func IsFailureMarker(err error) bool {
	_, ok := err.(*failedInspectionError) //nolint:errorlint // Only this node, never its children.
	return ok
}
