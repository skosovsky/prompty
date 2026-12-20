package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty/remoteregistry"
)

func bindFixture(t *testing.T) (*Fetcher, remoteregistry.Fetcher, string) {
	t.Helper()
	dir := t.TempDir()
	initRepo(
		t,
		dir,
		map[string]string{"prompts/agent.yaml": "first", "prompts/agent.yml": "second", "prompts/only.yml": "only"},
	)
	hash, err := fixtureGit(t.Context(), dir, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	f, err := NewFetcher("file://"+dir, WithCloneDir(dir), WithDir("prompts"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	bound, err := f.BindRevision(t.Context(), strings.TrimSpace(string(hash)))
	require.NoError(t, err)
	return f, bound, dir
}

func TestBoundReadFailure(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"missing", "corrupt", "subtree"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			// Arrange. Keep a valid second candidate and the checkout unchanged.
			_, bound, dir := bindFixture(t)
			name := "HEAD:prompts/agent.yaml"
			if failure == "subtree" {
				name = "HEAD:prompts"
			}
			raw, err := fixtureGit(t.Context(), dir, "rev-parse", name).Output()
			require.NoError(t, err)
			hash := strings.TrimSpace(string(raw))
			require.Len(t, hash, 40)
			file := filepath.Join(dir, ".git", "objects", hash[:2], hash[2:])
			require.NoError(t, os.Rename(file, file+".saved"))
			if failure == "corrupt" {
				require.NoError(t, os.WriteFile(file, []byte("invalid"), 0600))
			}
			// Act.
			data, err := bound.Fetch(t.Context(), "agent")
			// Assert.
			require.ErrorIs(t, err, remoteregistry.ErrFetchFailed)
			require.NotErrorIs(t, err, remoteregistry.ErrNotFound)
			require.Nil(t, data)
			if failure != "corrupt" {
				require.ErrorIs(t, err, plumbing.ErrObjectNotFound)
			}
		})
	}
}

func TestBoundConcurrentReads(t *testing.T) {
	t.Parallel()
	// Arrange.
	_, bound, _ := bindFixture(t)
	start := make(chan struct{})
	type read struct {
		data []byte
		err  error
	}
	results := make(chan read, 12)
	// Act.
	for range cap(results) {
		go func() {
			<-start
			data, err := bound.Fetch(t.Context(), "agent")
			results <- read{data: data, err: err}
		}()
	}
	close(start)
	// Assert.
	for range cap(results) {
		got := <-results
		require.NoError(t, got.err)
		require.Equal(t, "first", string(got.data))
	}
	only, err := bound.Fetch(t.Context(), "only")
	require.NoError(t, err)
	require.Equal(t, "only", string(only))
	_, err = bound.Fetch(t.Context(), "missing")
	require.ErrorIs(t, err, remoteregistry.ErrNotFound)
}

func TestBoundCloneFailure(t *testing.T) {
	t.Parallel()
	// Arrange.
	f, err := NewFetcher("file://" + filepath.Join(t.TempDir(), "missing"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	// Act.
	bound, err := f.BindRevision(t.Context(), strings.Repeat("a", 40))
	// Assert.
	require.ErrorIs(t, err, remoteregistry.ErrFetchFailed)
	require.Nil(t, bound)
}

func TestBoundReadAfterClose(t *testing.T) {
	t.Parallel()
	// Arrange.
	parent, bound, dir := bindFixture(t)
	raw, err := fixtureGit(t.Context(), dir, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	require.NoError(t, parent.Close())
	reopened, err := parent.BindRevision(t.Context(), strings.TrimSpace(string(raw)))
	require.NoError(t, err)
	// Act.
	stale, staleErr := bound.Fetch(t.Context(), "agent")
	fresh, freshErr := reopened.Fetch(t.Context(), "agent")
	// Assert.
	require.ErrorIs(t, staleErr, remoteregistry.ErrFetchFailed)
	require.Nil(t, stale)
	require.NoError(t, freshErr)
	require.Equal(t, "first", string(fresh))
}

func TestPersistentCheckoutCause(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"head", "origin", "stat"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			// Arrange.
			dir := t.TempDir()
			initRepo(t, dir, map[string]string{"agent.yaml": "first"})
			raw, err := fixtureGit(t.Context(), dir, "rev-parse", "HEAD").Output()
			require.NoError(t, err)
			url := "file://" + dir
			var cause error
			switch failure {
			case "head":
				require.NoError(t, fixtureGit(t.Context(), dir, "symbolic-ref", "HEAD", "refs/heads/absent").Run())
				cause = plumbing.ErrReferenceNotFound
			case "origin":
				url = "file://" + t.TempDir()
				cause = gogit.ErrRemoteNotFound
			case "stat":
				dir = filepath.Join(dir, "agent.yaml")
				_, err = os.Stat(filepath.Join(dir, ".git"))
				require.Error(t, err)
				var pathErr *os.PathError
				require.ErrorAs(t, err, &pathErr)
				cause = pathErr.Err
			}
			f, err := NewFetcher(url, WithCloneDir(dir))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, f.Close()) })
			// Act.
			bound, bindErr := f.BindRevision(t.Context(), strings.TrimSpace(string(raw)))
			data, fetchErr := f.Fetch(t.Context(), "agent")
			// Assert.
			require.Nil(t, bound)
			require.Nil(t, data)
			for _, result := range []error{bindErr, fetchErr} {
				require.ErrorIs(t, result, remoteregistry.ErrFetchFailed)
				require.ErrorIs(t, result, cause)
				if failure == "stat" {
					var pathErr *os.PathError
					require.ErrorAs(t, result, &pathErr)
					require.Equal(t, filepath.Join(dir, ".git"), pathErr.Path)
				}
			}
		})
	}
}

func TestRefreshConfiguredBranch(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fresh", "persistent"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Arrange. The source's default branch is a descendant of the requested branch.
			dir, clone := t.TempDir(), t.TempDir()
			initRepoWithBranches(
				t,
				dir,
				map[string]string{"agent.yaml": "main"},
				"dev",
				map[string]string{"agent.yaml": "dev"},
			)
			if mode == "persistent" {
				require.NoError(
					t,
					fixtureGit(t.Context(), dir, "clone", "--no-tags", "--branch", "main", dir, clone).Run(),
				)
			}
			f, err := NewFetcher(dir, WithBranch("main"), WithCloneDir(clone), WithDepth(0))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, f.Close()) })
			// Act.
			first, firstErr := f.Fetch(t.Context(), "agent")
			next, nextErr := f.Fetch(t.Context(), "agent")
			require.NoError(t, fixtureGit(t.Context(), dir, "checkout", "main").Run())
			require.NoError(t, os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte("updated"), 0600))
			require.NoError(t, fixtureGit(t.Context(), dir, "commit", "--no-gpg-sign", "-am", "update main").Run())
			require.NoError(t, fixtureGit(t.Context(), dir, "checkout", "dev").Run())
			latest, latestErr := f.Fetch(t.Context(), "agent")
			require.NoError(t, fixtureGit(t.Context(), clone, "checkout", "-b", "other").Run())
			foreign, foreignErr := f.Fetch(t.Context(), "agent")
			// Assert.
			require.NoError(t, firstErr)
			require.Equal(t, "main", string(first))
			require.NoError(t, nextErr)
			require.Equal(t, "main", string(next))
			require.NoError(t, latestErr)
			require.Equal(t, "updated", string(latest))
			require.ErrorIs(t, foreignErr, remoteregistry.ErrFetchFailed)
			require.Nil(t, foreign)
		})
	}
}

func TestLocalPersistentReopen(t *testing.T) {
	t.Parallel()
	// Arrange.
	dir := t.TempDir()
	initRepo(t, dir, map[string]string{"agent.yaml": "first"})
	persistent, err := NewFetcher("file://"+dir, WithCloneDir(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, persistent.Close()) })
	_, err = persistent.Fetch(t.Context(), "agent")
	require.NoError(t, err)
	require.NoError(t, persistent.Close())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte("second"), 0600))
	require.NoError(t, fixtureGit(t.Context(), dir, "commit", "--no-gpg-sign", "-am", "update").Run())
	fresh, err := NewFetcher("file://" + dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, fresh.Close()) })
	// Act.
	retained, retainErr := persistent.Fetch(t.Context(), "agent")
	updated, updateErr := fresh.Fetch(t.Context(), "agent")
	// Assert.
	require.NoError(t, retainErr)
	require.NoError(t, updateErr)
	require.Equal(t, "first", string(retained))
	require.Equal(t, "second", string(updated))
}
