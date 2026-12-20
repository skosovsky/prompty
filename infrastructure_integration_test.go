//go:build integration

package prompty_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/skosovsky/prompty/internal/fixturegit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type releaseFixture struct {
	repo   string
	remote string
	source string
	base   string
}

func fixtureCommand(t *testing.T, dir, program string, args ...string) string {
	t.Helper()
	if program == "git" {
		args = append(
			[]string{"-c", "commit.gpgSign=false", "-c", "tag.gpgSign=false", "-c", "push.gpgSign=false"},
			args...)
	}
	cmd := exec.CommandContext(t.Context(), program, args...)
	cmd.Dir = dir
	cmd.Env = append(
		fixturegit.Env(),
		"GOWORK=off",
		"MAKEFLAGS=",
		"MAKEOVERRIDES=",
		"MODULES=",
	)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %v: %s", program, args, output)
	return strings.TrimSpace(string(output))
}

func fixtureWrite(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func newReleaseFixture(t *testing.T) releaseFixture {
	t.Helper()
	for _, tool := range []string{"git", "go", "make", "bash"} {
		_, err := exec.LookPath(tool)
		require.NoError(t, err, "required prerequisite: %s", tool)
	}
	dir := t.TempDir()
	f := releaseFixture{repo: filepath.Join(dir, "caller"), remote: filepath.Join(dir, "origin.git")}
	require.NoError(t, os.Mkdir(f.repo, 0o755))
	fixtureCommand(t, dir, "git", "init", "--bare", f.remote)
	fixtureCommand(t, f.repo, "git", "init", "-b", "main")
	fixtureCommand(t, f.repo, "git", "config", "user.name", "Release test")
	fixtureCommand(t, f.repo, "git", "config", "user.email", "release@example.invalid")
	fixtureCommand(t, f.repo, "git", "config", "commit.gpgsign", "false")
	script, err := os.ReadFile("scripts/release.sh")
	require.NoError(t, err)
	fixtureWrite(t, filepath.Join(f.repo, "scripts/release.sh"), string(script))
	graph, err := os.ReadFile("scripts/release_graph.py")
	require.NoError(t, err)
	fixtureWrite(t, filepath.Join(f.repo, "scripts/release_graph.py"), string(graph))
	fixtureWrite(t, filepath.Join(f.repo, "library.go"), "package library\n")
	fixtureWrite(
		t,
		filepath.Join(f.repo, "extensions/widget/widget.go"),
		"package widget\nimport _ \"example.invalid/library\"\n",
	)
	makefile, err := os.ReadFile("Makefile")
	require.NoError(t, err)
	// Keep production discovery; lightweight source gates isolate the Git protocol.
	lines := strings.Split(string(makefile), "\n")
	_, release, found := strings.Cut(string(makefile), "\nrelease:\n")
	require.True(t, found)
	require.NoError(t, os.Chmod(filepath.Join(f.repo, "scripts/release.sh"), 0o755))
	fixtureWrite(t, filepath.Join(f.repo, "Makefile"), strings.Join(lines[:2], "\n")+`
modules:
	@printf '%s\n' $(MODULES)
lint test test-integration test-e2e test-live vuln cover fuzz bench:
	@echo $@ >> ../steps
	@test "$@" != "$$FAIL_STEP"
	@test -z "$$PROMPTY_RELEASE_FAIL_GATE"
release:
`+release)
	fixtureWrite(t, filepath.Join(f.repo, "go.mod"), "module example.invalid/library\n\ngo 1.27.5\n")
	fixtureWrite(
		t,
		filepath.Join(f.repo, "extensions/widget/go.mod"),
		"module example.invalid/library/extensions/widget\n\ngo 1.27.5\n\nrequire example.invalid/library v0.0.0\n\nreplace example.invalid/library => ../..\n",
	)
	fixtureWrite(t, filepath.Join(f.repo, ".hidden/go.mod"), "module ignored.invalid/hidden\n")
	fixtureWrite(t, filepath.Join(f.repo, "vendor/ignored/go.mod"), "module ignored.invalid/vendor\n")
	fixtureCommand(t, f.repo, "git", "add", ".")
	fixtureCommand(t, f.repo, "git", "commit", "--no-gpg-sign", "-m", "base")
	f.base = fixtureCommand(t, f.repo, "git", "rev-parse", "HEAD")
	fixtureCommand(t, f.repo, "git", "remote", "add", "origin", f.remote)
	fixtureCommand(t, f.repo, "git", "push", "--no-signed", "origin", "main")
	fixtureWrite(t, filepath.Join(f.repo, "source.txt"), "selected source\n")
	fixtureCommand(t, f.repo, "git", "add", "source.txt")
	fixtureCommand(t, f.repo, "git", "commit", "--no-gpg-sign", "-m", "source")
	f.source = fixtureCommand(t, f.repo, "git", "rev-parse", "HEAD")
	return f
}

func (f releaseFixture) run(t *testing.T, operation, answer string, extraEnv ...string) (string, error) {
	t.Helper()
	// /bin/bash exercises macOS's supported system Bash 3.2 and Linux's Bash.
	cmd := exec.CommandContext(t.Context(), "/bin/bash", "scripts/release.sh", operation)
	if operation == "break" {
		cmd = exec.CommandContext(t.Context(), "make", "release", "RELEASE_SOURCE="+f.source)
	}
	cmd.Dir = f.repo
	cmd.Env = append(
		fixturegit.Env(),
		"MAKEFLAGS=",
		"MAKEOVERRIDES=",
		"MODULES=",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdin = strings.NewReader(answer)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func (f releaseFixture) record(t *testing.T, field string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.repo, ".git/library-releases/active", field))
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

func (f releaseFixture) verifyPublication(t *testing.T, candidate string) {
	t.Helper()
	assert.NotEqual(t, f.source, candidate)
	assert.Equal(t, f.source, fixtureCommand(t, f.remote, "git", "rev-parse", "refs/heads/main"))
	for _, tag := range []string{"v0.0.1", "extensions/widget/v0.0.1"} {
		assert.Equal(t, candidate, fixtureCommand(t, f.remote, "git", "rev-parse", "refs/tags/"+tag))
	}
	assert.Contains(
		t,
		fixtureCommand(t, f.remote, "git", "show", "main:extensions/widget/go.mod"),
		"replace example.invalid/library => ../..",
	)
	manifest := fixtureCommand(t, f.remote, "git", "show", "v0.0.1:extensions/widget/go.mod")
	assert.NotContains(t, manifest, "replace")
	assert.Contains(t, manifest, "example.invalid/library v0.0.1")
	assert.Equal(t, f.source, fixtureCommand(t, f.repo, "git", "rev-parse", "HEAD"))
	assert.Equal(t, "main", fixtureCommand(t, f.repo, "git", "branch", "--show-current"))
	assert.Empty(t, fixtureCommand(t, f.repo, "git", "status", "--porcelain", "--untracked-files=no"))
	assert.Empty(t, fixtureCommand(t, f.repo, "git", "tag", "--list"))
	assert.Equal(
		t,
		"extensions/widget/go.mod\nextensions/widget/go.sum",
		fixtureCommand(t, f.remote, "git", "diff", "--name-only", f.source, candidate),
	)
}

func TestIntegrationReleaseSourceAndCandidate(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	fixtureWrite(t, filepath.Join(f.repo, "untracked.txt"), "caller notes\n")
	assert.Equal(t, ".\nextensions/widget", fixtureCommand(t, f.repo, "make", "--no-print-directory", "-s", "modules"))
	// Act.
	output, err := f.run(t, "patch", "y\n")
	// Assert.
	require.NoError(t, err, output)
	f.verifyPublication(t, f.record(t, "candidate"))
	assert.Equal(t, "?? untracked.txt", fixtureCommand(t, f.repo, "git", "status", "--porcelain"))
	output, err = f.run(t, "finish", "")
	require.NoError(t, err, output)
	_, err = os.Stat(filepath.Join(f.repo, ".git/library-releases/active"))
	assert.True(t, os.IsNotExist(err))
}

func TestIntegrationModulePaths(t *testing.T) {
	// Arrange.
	modules := strings.Split(fixtureCommand(t, ".", "make", "--no-print-directory", "-s", "modules"), "\n")
	rootPath := fixtureCommand(t, ".", "go", "list", "-m", "-f", "{{.Path}}")
	// Act and assert.
	for _, module := range modules {
		path := fixtureCommand(t, module, "go", "list", "-m", "-f", "{{.Path}}")
		expected := rootPath
		if module != "." {
			expected += "/" + module
		}
		assert.Equal(t, expected, path, "module directory: %s", module)
	}
}

func TestIntegrationReleaseFailedGate(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	// Act.
	output, err := f.run(t, "patch", "y\n", "PROMPTY_RELEASE_FAIL_GATE=1")
	// Assert.
	require.Error(t, err, output)
	assert.Equal(t, f.base, fixtureCommand(t, f.remote, "git", "rev-parse", "main"))
	assert.Empty(t, fixtureCommand(t, f.remote, "git", "tag", "--list"))
	assert.Equal(t, "preparing", f.record(t, "phase"))
	output, err = f.run(t, "resume", "y\n")
	require.NoError(t, err, output)
	f.verifyPublication(t, f.record(t, "candidate"))
}

func TestIntegrationReleaseAtomicRejectionAndRecovery(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	hook := filepath.Join(f.remote, "hooks/update")
	fixtureWrite(t, hook, "#!/bin/sh\ncase \"$1\" in refs/tags/extensions/widget/*) exit 1;; esac\nexit 0\n")
	require.NoError(t, os.Chmod(hook, 0o755))
	// Act.
	output, err := f.run(t, "patch", "y\n")
	// Assert.
	require.Error(t, err, output)
	candidate := f.record(t, "candidate")
	assert.Equal(t, f.base, fixtureCommand(t, f.remote, "git", "rev-parse", "main"))
	assert.Empty(t, fixtureCommand(t, f.remote, "git", "tag", "--list"))
	output, err = f.run(t, "finish", "")
	require.Error(t, err, output)
	require.NoError(t, os.Remove(hook))
	output, err = f.run(t, "inspect", "")
	require.NoError(t, err, output)
	assert.Contains(t, output, "status: none")
	output, err = f.run(t, "resume", "y\n")
	require.NoError(t, err, output)
	assert.Equal(t, candidate, f.record(t, "candidate"))
	assert.Equal(t, "v0.0.1", f.record(t, "version"))
	f.verifyPublication(t, candidate)
	// A lost response is recovered by observation without republishing.
	fixtureWrite(t, filepath.Join(f.repo, ".git/library-releases/active/status"), "unknown\n")
	output, err = f.run(t, "inspect", "")
	require.NoError(t, err, output)
	assert.Contains(t, output, "status: complete")
	output, err = f.run(t, "resume", "")
	require.NoError(t, err, output)
	assert.Equal(t, candidate, f.record(t, "candidate"))
}

func TestIntegrationReleaseTagCollision(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	output, err := f.run(t, "patch", "n\n")
	require.Error(t, err, output)
	candidate := f.record(t, "candidate")
	fixtureCommand(t, f.remote, "git", "update-ref", "refs/tags/v0.0.1", f.base)
	// Act.
	output, err = f.run(t, "inspect", "")
	// Assert.
	require.NoError(t, err, output)
	assert.Contains(t, output, "status: collision")
	output, err = f.run(t, "resume", "y\n")
	require.Error(t, err, output)
	assert.Equal(t, candidate, f.record(t, "candidate"))
	assert.Equal(t, f.base, fixtureCommand(t, f.remote, "git", "rev-parse", "main"))
	assert.Equal(t, f.base, fixtureCommand(t, f.remote, "git", "rev-parse", "v0.0.1"))
}

func TestIntegrationReleaseRejectsWrongModulePath(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	fixtureWrite(t, filepath.Join(f.repo, "extensions/widget/go.mod"), "module example.invalid/wrong\n\ngo 1.27.5\n")
	fixtureCommand(t, f.repo, "git", "add", ".")
	fixtureCommand(t, f.repo, "git", "commit", "--no-gpg-sign", "-m", "wrong module")
	// Act.
	output, err := f.run(t, "patch", "y\n")
	// Assert.
	require.Error(t, err)
	assert.Contains(t, output, "unexpected module path")
	assert.Equal(t, f.base, fixtureCommand(t, f.remote, "git", "rev-parse", "main"))
	assert.Empty(t, fixtureCommand(t, f.remote, "git", "tag", "--list"))
}

func (f releaseFixture) commit(t *testing.T, file, content string) string {
	t.Helper()
	fixtureWrite(t, filepath.Join(f.repo, file), content)
	fixtureCommand(t, f.repo, "git", "add", file)
	fixtureCommand(t, f.repo, "git", "commit", "--no-gpg-sign", "-m", "fixture")
	return fixtureCommand(t, f.repo, "git", "rev-parse", "HEAD")
}

func TestIntegrationReleaseBreak(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	fixtureCommand(t, f.remote, "git", "update-ref", "refs/tags/v0.17.3", f.base)
	fixtureCommand(t, f.remote, "git", "update-ref", "refs/tags/demo/refs/tags/v0.81.0", f.base)
	f.source = f.commit(t, "docs/releases/v0.18.0/NOTICE.md", "# v0.18.0\n")
	for _, key := range []string{"commit.gpgSign", "tag.gpgSign", "push.gpgSign"} {
		fixtureCommand(t, f.repo, "git", "config", key, "true")
	}
	fixtureCommand(t, f.repo, "git", "config", "gpg.program", "/nonexistent/signer")
	before := fixtureCommand(t, f.remote, "git", "show-ref")

	// Act.
	output, err := f.run(t, "break", "n\n")

	// Assert.
	require.Error(t, err)
	require.Contains(t, output, "aborted; candidate retained")
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	candidate := f.record(t, "candidate")
	require.NotEqual(t, f.source, candidate)
	require.Contains(t, f.record(t, "verified"), candidate)
	steps := f.record(t, "steps")
	require.Contains(t, steps, "lint\ntest\ntest-integration\ntest-e2e\ntest-live\nvuln\ncover\nfuzz\nbench")
	// A cached receipt cannot carry an expired decision through approval.
	output, err = f.run(t, "resume", "y\n", "FAIL_STEP=vuln")
	require.Error(t, err, output)
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	require.Equal(t, candidate, f.record(t, "candidate"))
	// A UTC rollover during remote checks invalidates the pre-push recheck.
	clock := t.TempDir()
	date := filepath.Join(clock, "date")
	fixtureWrite(t, date, `#!/bin/sh
if [ "$*" != "-u +%Y%m%d" ]; then exec /bin/date "$@"; fi
if [ -f "$0.seen" ]; then echo 20270119; else touch "$0.seen"; echo 20270118; fi
`)
	require.NoError(t, os.Chmod(date, 0o755))
	output, err = f.run(t, "resume", "y\n", "PATH="+clock+":"+os.Getenv("PATH"))
	require.Error(t, err, output)
	require.Contains(t, output, "UTC day changed")
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	require.Equal(t, candidate, f.record(t, "candidate"))
	output, err = f.run(t, "resume", "y\n", "FAIL_STEP=test-live")
	require.NoError(t, err, output)
	assert.Equal(t, steps+"\nvuln\nvuln\nvuln", f.record(t, "steps"))
	assert.Equal(t, f.source, fixtureCommand(t, f.remote, "git", "rev-parse", "main"))
	for _, ref := range []string{"v0.18.0", "extensions/widget/v0.18.0"} {
		assert.Equal(t, candidate, fixtureCommand(t, f.remote, "git", "rev-parse", "refs/tags/"+ref))
	}
	assert.NotContains(t, fixtureCommand(t, f.remote, "git", "cat-file", "commit", candidate), "gpgsig")
	assert.Equal(t, "complete", f.record(t, "status"))
}

func TestIntegrationReleasePreflight(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"notice", "NOTICE"}, {"wrong-version", "NOTICE"}, {"prerelease", "NOTICE"}, {"index", "clean"}, {"corrupt-index", "status failed"}, {"diverged", "fast-forward"},
		{"insteadOf", "URL rewrite"}, {"pushInsteadOf", "URL rewrite"},
		{"collision", "tag collision"}, {"manifest", "go.mod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange.
			f := newReleaseFixture(t)
			op := "patch"
			switch tc.name {
			case "notice":
				op = "break"
			case "wrong-version", "prerelease":
				op = "break"
				version := "v0.1.01"
				if tc.name == "prerelease" {
					version = "v0.1.0-rc.1"
				}
				f.source = f.commit(t, "docs/releases/v0.1.0/NOTICE.md", "# "+version+"\n")
			case "corrupt-index":
				fixtureWrite(t, filepath.Join(f.repo, ".git/index"), "broken")
			case "index":
				fixtureWrite(t, filepath.Join(f.repo, "dirty"), "index")
				fixtureCommand(t, f.repo, "git", "add", "dirty")
			case "diverged":
				fixtureCommand(t, f.repo, "git", "push", "--no-signed", "origin", "main")
				f.commit(t, "new", "new")
				fixtureCommand(t, f.repo, "git", "push", "--no-signed", "origin", "main")
				fixtureCommand(t, f.repo, "git", "switch", "-c", "old", f.source)
				fixtureCommand(t, f.repo, "git", "branch", "-m", "main", "ahead")
				fixtureCommand(t, f.repo, "git", "branch", "-m", "main")
			case "insteadOf", "pushInsteadOf":
				fixtureCommand(t, f.repo, "git", "config", "url.ssh://invalid/."+tc.name, f.remote)
			case "collision":
				fixtureCommand(t, f.remote, "git", "update-ref", "refs/tags/extensions/widget/v0.0.1", f.base)
			case "manifest":
				f.commit(t, "extensions/widget/go.mod", "invalid\n")
			}
			before := fixtureCommand(t, f.remote, "git", "show-ref")
			// Act.
			output, err := f.run(t, op, "y\n", "GIT_SSH_COMMAND=/nonexistent/ssh")
			// Assert.
			require.Error(t, err)
			require.Contains(t, output, tc.want)
			assert.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
			assert.NoDirExists(t, filepath.Join(f.repo, ".git/library-releases/active"))
			leftovers, globErr := filepath.Glob(filepath.Join(f.repo, ".git/library-releases/preflight.*"))
			require.NoError(t, globErr)
			assert.Empty(t, leftovers)
		})
	}
}

func TestIntegrationReleaseInterruptedGate(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	before := fixtureCommand(t, f.remote, "git", "show-ref")
	// Act.
	output, err := f.run(t, "patch", "y\n", "FAIL_STEP=bench")
	// Assert.
	require.Error(t, err, output)
	candidate := f.record(t, "candidate")
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	output, err = f.run(t, "resume", "y\n", "FAIL_STEP=test-live")
	require.Error(t, err, output)
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	output, err = f.run(t, "resume", "y\n")
	require.NoError(t, err, output)
	f.verifyPublication(t, candidate)
}

func TestIntegrationReleaseDamagedPreparation(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	before := fixtureCommand(t, f.remote, "git", "show-ref")
	output, err := f.run(t, "patch", "", "FAIL_STEP=lint")
	require.Error(t, err, output)
	active := filepath.Join(f.repo, ".git/library-releases/active")
	fixtureWrite(t, filepath.Join(active, "checkout/go.mod"), "incomplete\n")

	// Act.
	output, err = f.run(t, "abandon", "")

	// Assert.
	require.NoError(t, err, output)
	require.NoDirExists(t, active)
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	matches, err := filepath.Glob(
		filepath.Join(f.repo, ".git/library-releases/history/abandoned.*/transaction/checkout/go.mod"),
	)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	data, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	require.Equal(t, "incomplete\n", string(data))
}

func TestIntegrationReleaseBadGraph(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	f.commit(t, "extensions/widget/widget.go", "package widget\nimport _ \"example.invalid/library/missing\"\n")
	before := fixtureCommand(t, f.remote, "git", "show-ref")
	// Act.
	output, err := f.run(t, "patch", "y\n")
	// Assert.
	require.Error(t, err, output)
	require.Contains(t, output, "missing")
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
	output, err = f.run(t, "abandon", "")
	require.NoError(t, err, output)
	f.source = f.commit(t, "extensions/widget/widget.go", "package widget\nimport _ \"example.invalid/library\"\n")
	output, err = f.run(t, "patch", "y\n")
	require.NoError(t, err, output)
	f.verifyPublication(t, f.record(t, "candidate"))
}

func TestIntegrationReleaseTamper(t *testing.T) {
	// Arrange.
	f := newReleaseFixture(t)
	output, err := f.run(t, "patch", "n\n")
	require.Error(t, err)
	require.Contains(t, output, "aborted; candidate retained")
	state := filepath.Join(f.repo, ".git/library-releases/active")
	before := fixtureCommand(t, f.remote, "git", "show-ref")
	receipt := f.record(t, "verified")
	candidate := f.record(t, "candidate")

	// Act and assert each independent modification.
	for _, tc := range []struct{ field, original, changed, reason string }{
		{"verified", receipt, strings.ReplaceAll(receipt, candidate, f.source), "verification mismatch"},
		{"verified", receipt, receipt + "\nextra", "verification mismatch"},
		{"candidate", candidate, f.source, "candidate identity changed"},
		{"remote", f.record(t, "remote"), f.repo, "destination changed"},
	} {
		fixtureWrite(t, filepath.Join(state, tc.field), tc.changed+"\n")
		output, err = f.run(t, "resume", "y\n")
		require.Error(t, err)
		require.Contains(t, output, tc.reason)
		require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
		fixtureWrite(t, filepath.Join(state, tc.field), tc.original+"\n")
	}

	// A newer remote version cannot be silently rebased under the pending bump.
	fixtureCommand(t, f.remote, "git", "update-ref", "refs/tags/v0.1.0", f.base)
	before = fixtureCommand(t, f.remote, "git", "show-ref")
	output, err = f.run(t, "resume", "y\n")
	require.Error(t, err)
	require.Contains(t, output, "remote release version changed")
	require.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
}

func TestIntegrationReleaseURLAlias(t *testing.T) {
	// Arrange. Only inspect local Git configuration. Never contact this URL.
	f := newReleaseFixture(t)
	const url = "https://github.com/skosovsky/prompty.git"
	fixtureCommand(t, f.repo, "git", "config", "remote."+url+".url", url)
	fixtureCommand(t, f.repo, "git", "config", "remote."+url+".pushurl", f.remote)
	cmd := exec.CommandContext(t.Context(), "python3", "scripts/release_graph.py", "url", f.repo, url)
	cmd.Dir = f.repo
	cmd.Env = fixturegit.Env()

	// Act.
	output, err := cmd.CombinedOutput()

	// Assert.
	require.Error(t, err)
	assert.Contains(t, string(output), "remote alias")
}

func TestIntegrationReleaseTruncatedRefs(t *testing.T) {
	// Arrange. Main already contains source but no tags were delivered.
	f := newReleaseFixture(t)
	fixtureCommand(t, f.repo, "git", "push", "--no-signed", "origin", "main")
	output, err := f.run(t, "patch", "n\n")
	require.Error(t, err)
	require.Contains(t, output, "aborted; candidate retained")
	fixtureWrite(t, filepath.Join(f.repo, ".git/library-releases/active/refs"), "")

	// Act.
	output, err = f.run(t, "inspect", "")

	// Assert.
	require.Error(t, err, output)
	assert.NotEqual(t, "complete", f.record(t, "status"))
	assert.Empty(t, fixtureCommand(t, f.remote, "git", "tag", "--list"))
}

func TestIntegrationReleasePartialMain(t *testing.T) {
	// Arrange. Only main has advanced after an attempted publication.
	f := newReleaseFixture(t)
	output, err := f.run(t, "patch", "n\n")
	require.Error(t, err)
	require.Contains(t, output, "aborted; candidate retained")
	state := filepath.Join(f.repo, ".git/library-releases/active")
	fixtureWrite(t, filepath.Join(state, "attempted"), "yes\n")
	fixtureWrite(t, filepath.Join(state, "status"), "unknown\n")
	fixtureCommand(t, f.repo, "git", "push", "--no-signed", "origin", "main")

	// Act.
	output, err = f.run(t, "inspect", "")

	// Assert.
	require.NoError(t, err, output)
	require.Contains(t, output, "status: partial")
	output, err = f.run(t, "resume", "y\n")
	require.Error(t, err, output)
	assert.Empty(t, fixtureCommand(t, f.remote, "git", "tag", "--list"))
}

func TestIntegrationReleaseInvalidLeafArchive(t *testing.T) {
	// Arrange. The leaf compiles from disk but its archive is invalid for Go consumers.
	f := newReleaseFixture(t)
	f.commit(t, "extensions/widget/nonportable?.txt", "fixture")
	before := fixtureCommand(t, f.remote, "git", "show-ref")

	// Act.
	output, err := f.run(t, "patch", "y\n")

	// Assert.
	require.Error(t, err)
	require.Contains(t, output, "nonportable")
	assert.Equal(t, before, fixtureCommand(t, f.remote, "git", "show-ref"))
}

func TestIntegrationReleasePortableCheckout(t *testing.T) {
	// Arrange. Go exports module archives with LF even when user checkouts use CRLF.
	f := newReleaseFixture(t)
	config := filepath.Join(t.TempDir(), "fixture.config")
	fixtureWrite(t, config, "[core]\n\tautocrlf = true\n\teol = crlf\n")

	// Act.
	output, err := f.run(t, "patch", "n\n", "GIT_CONFIG_GLOBAL="+config)

	// Assert.
	require.Error(t, err)
	require.Contains(t, output, "aborted; candidate retained")
	data, err := os.ReadFile(filepath.Join(f.repo, ".git/library-releases/active/checkout/library.go"))
	require.NoError(t, err)
	assert.Equal(t, "package library\n", string(data))
}

func TestIntegrationFixtureIndexIsolation(t *testing.T) {
	// Arrange.
	dir := t.TempDir()
	index := filepath.Join(t.TempDir(), "external-index")
	t.Setenv("GIT_INDEX_FILE", index)
	fixtureWrite(t, filepath.Join(dir, "demo"), "demo")

	// Act.
	fixtureCommand(t, dir, "git", "init", "-b", "main")
	fixtureCommand(t, dir, "git", "add", "demo")

	// Assert.
	require.FileExists(t, filepath.Join(dir, ".git", "index"))
	require.NoFileExists(t, index)
}
