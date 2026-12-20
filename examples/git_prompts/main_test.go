package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalDemoIsolation(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	index := filepath.Join(dir, "external-index")
	t.Setenv("TMPDIR", dir)
	t.Setenv("GIT_INDEX_FILE", index)
	t.Setenv("GIT_OBJECT_DIRECTORY", t.TempDir())
	t.Setenv("GIT_REPO_URL", "")
	t.Setenv("GEMINI_API_KEY", "")

	// Act
	err := run()

	// Assert
	if err == nil || err.Error() != "GEMINI_API_KEY is not set" {
		t.Fatalf("expected local plan to reach missing key check, got %v", err)
	}
	if _, statErr := os.Stat(index); !os.IsNotExist(statErr) {
		t.Errorf("external index touched: %v", statErr)
	}
	dirs, err := filepath.Glob(filepath.Join(dir, "prompty-git-prompts-*"))
	if err != nil || len(dirs) != 0 {
		t.Errorf("demo cleanup: %v, %v", dirs, err)
	}
}
