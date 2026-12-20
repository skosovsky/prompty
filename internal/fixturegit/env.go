// Package fixturegit isolates temporary repositories used by examples and tests.
package fixturegit

import (
	"os"
	"strings"
)

// Env retains Git's numbered configuration while dropping repository and index
// overrides inherited from hooks, worktrees and the invoking shell.
func Env() []string {
	env := os.Environ()
	result := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "GIT_") || key == "GIT_CONFIG_COUNT" ||
			strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			result = append(result, entry)
		}
	}
	return append(result, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https:file")
}
