package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/remoteregistry"
)

var _ remoteregistry.Fetcher = (*Fetcher)(nil)

// Fetcher reads manifests from a Git checkout. Close releases the checkout
// and deletes temporary clones. See WithCloneDir for persistent clones.
type Fetcher struct {
	repoURL   string
	branch    string
	dir       string
	depth     int
	authToken string
	cloneDir  string // if set, clone/open here and do not remove on Close
	localDir  string
	mu        sync.Mutex
	repo      *git.Repository
}

// NewFetcher creates a Fetcher. Repo is cloned on first Fetch. Use Close to cleanup.
// Returns error if repoURL is empty.
func NewFetcher(repoURL string, opts ...Option) (*Fetcher, error) {
	if strings.TrimSpace(repoURL) == "" {
		return nil, errors.New("remoteregistry/git: repo URL must not be empty")
	}
	g := &Fetcher{
		repoURL: repoURL,
		branch:  "main",
		depth:   1,
		dir:     "", authToken: "", cloneDir: "", localDir: "", mu: sync.Mutex{}, repo: nil,
	}
	for _, opt := range opts {
		opt(g)
	}
	if strings.TrimSpace(g.branch) == "" {
		return nil, errors.New("remoteregistry/git: branch must not be empty")
	}
	if g.dir != "" && g.dir != "." && (!fs.ValidPath(g.dir) || strings.Contains(g.dir, "\\")) {
		return nil, errors.New("remoteregistry/git: dir must be a relative slash path without parent/empty segments")
	}
	return g, nil
}

// Fetch reads the manifest from the repo: {dir}/{id}.yaml, .yml or .json.
//
//nolint:nonamedreturns // Named results let deferred cleanup join its error with the operation error.
func (g *Fetcher) Fetch(ctx context.Context, id string) (result []byte, operationErr error) {
	defer func() {
		if contextErr := ctx.Err(); contextErr != nil {
			result = nil
			operationErr = errors.Join(contextErr, operationErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := remoteregistry.ValidatePathForFetch(id); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureClone(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", remoteregistry.ErrFetchFailed, err)
	}
	absPath, _, err := g.resolvePath(id)
	if err != nil {
		if errors.Is(err, remoteregistry.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", remoteregistry.ErrFetchFailed, err)
	}
	data, err := os.ReadFile(absPath) // #nosec G304 -- absPath from resolvePath (validated path)
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", remoteregistry.ErrFetchFailed, absPath, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// resolvePath finds the physical file for id (tries .yaml then .yml). Returns absolute path and path from repo root (forward slashes).
// Caller must hold g.mu and have called ensureClone. Uses [os.Stat] only (no ReadFile).
func (g *Fetcher) resolvePath(id string) (string, string, error) {
	baseDir := filepath.Clean(filepath.Join(g.localDir, g.dir))
	for _, rel := range remoteregistry.CandidatePaths(id) {
		path := filepath.Join(g.localDir, g.dir, rel)
		cleanPath := filepath.Clean(path)
		relPath, relErr := filepath.Rel(baseDir, cleanPath)
		if relErr != nil || strings.HasPrefix(relPath, "..") || filepath.IsAbs(relPath) {
			continue
		}
		if _, statErr := os.Stat(cleanPath); statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return "", "", statErr
		}
		relPathFromRepoRoot := filepath.ToSlash(filepath.Join(g.dir, relPath))
		return cleanPath, relPathFromRepoRoot, nil
	}
	return "", "", fmt.Errorf("%w: %q", remoteregistry.ErrNotFound, id)
}

var _ remoteregistry.Lister = (*Fetcher)(nil)

func trimManifestExt(s string) string {
	for _, ext := range []string{".yaml", ".yml", ".json"} {
		s = strings.TrimSuffix(s, ext)
	}
	return s
}

// ListIDs returns all template ids (relative path without .yaml/.yml/.json, forward slashes) under the manifest dir.
//
//nolint:gocognit,nonamedreturns // Named results allow deferred cleanup to join operation errors.
func (g *Fetcher) ListIDs(ctx context.Context) (result []string, operationErr error) {
	defer func() {
		if contextErr := ctx.Err(); contextErr != nil {
			result = nil
			operationErr = errors.Join(contextErr, operationErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureClone(ctx); err != nil {
		return nil, err
	}
	baseDir := filepath.Clean(filepath.Join(g.localDir, g.dir))
	seen := make(map[string]bool)
	var ids []string
	err := fs.WalkDir(os.DirFS(baseDir), ".", func(path string, d fs.DirEntry, err error) error {
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		base := filepath.Base(path)
		id := trimManifestExt(base)
		if id == base {
			return nil
		}
		rel, relErr := filepath.Rel(".", path)
		if relErr != nil {
			return relErr
		}
		id = filepath.ToSlash(rel)
		id = trimManifestExt(id)
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list ids: %w", err)
	}
	slices.Sort(ids)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

var _ remoteregistry.Statter = (*Fetcher)(nil)

// Stat returns template metadata without parsing the manifest body. Version is the commit hash; UpdatedAt is commit time.
//
//nolint:nonamedreturns // Named results let deferred cleanup join its error with the operation error.
func (g *Fetcher) Stat(ctx context.Context, id string) (result prompty.TemplateInfo, operationErr error) {
	defer func() {
		if contextErr := ctx.Err(); contextErr != nil {
			result = prompty.TemplateInfo{ID: "", Version: "", UpdatedAt: time.Time{}}
			operationErr = errors.Join(contextErr, operationErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return prompty.TemplateInfo{}, err
	}
	if err := remoteregistry.ValidateID(id); err != nil {
		return prompty.TemplateInfo{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.ensureClone(ctx); err != nil {
		return prompty.TemplateInfo{}, err
	}
	_, relPathFromRepoRoot, err := g.resolvePath(id)
	if err != nil {
		if errors.Is(err, remoteregistry.ErrNotFound) {
			return prompty.TemplateInfo{}, fmt.Errorf("%w: %q", prompty.ErrTemplateNotFound, id)
		}
		return prompty.TemplateInfo{}, err
	}
	ref, err := g.repo.Head()
	if err != nil {
		return prompty.TemplateInfo{}, fmt.Errorf("head: %w", err)
	}
	cIter, err := g.repo.Log(&git.LogOptions{
		From: ref.Hash(),
		PathFilter: func(p string) bool {
			return p == relPathFromRepoRoot
		},
	})
	if err != nil {
		return prompty.TemplateInfo{}, fmt.Errorf("log: %w", err)
	}
	commit, err := cIter.Next()
	if err != nil {
		cIter.Close()
		if errors.Is(err, io.EOF) {
			if contextErr := ctx.Err(); contextErr != nil {
				return prompty.TemplateInfo{}, contextErr
			}
			return prompty.TemplateInfo{ID: id, Version: "", UpdatedAt: time.Time{}}, nil
		}
		return prompty.TemplateInfo{}, err
	}
	cIter.Close()
	if err := ctx.Err(); err != nil {
		return prompty.TemplateInfo{}, err
	}
	return prompty.TemplateInfo{
		ID:        id,
		Version:   commit.Hash.String(),
		UpdatedAt: commit.Committer.When,
	}, nil
}

//nolint:gocognit,nestif // Keep checkout validation and refresh errors in acquisition order.
func (g *Fetcher) ensureClone(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if g.repo != nil {
		if g.cloneDir != "" {
			if err := g.validatePersistentCheckout(g.repo); err != nil {
				return err
			}
		}
		return g.refresh(ctx)
	}
	opened := false
	var repo *git.Repository
	var err error
	if g.cloneDir != "" {
		g.localDir = g.cloneDir
		gitDir := filepath.Join(g.cloneDir, ".git")
		if _, statErr := os.Stat(gitDir); statErr == nil {
			repo, err = git.PlainOpen(g.cloneDir)
			if err == nil {
				err = g.validatePersistentCheckout(repo)
			}
			opened = true
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return fmt.Errorf("stat checkout: %w", statErr)
		} else {
			if mkErr := os.MkdirAll(g.cloneDir, 0o750); mkErr != nil {
				return fmt.Errorf("mkdir clone dir: %w", mkErr)
			}
			cloneOpts := g.buildCloneOptions()
			repo, err = git.PlainCloneContext(ctx, g.cloneDir, false, cloneOpts)
			if err != nil {
				g.localDir = ""
				return fmt.Errorf("clone: %w", err)
			}
		}
	} else {
		dir, mkErr := os.MkdirTemp("", "prompty-git-*")
		if mkErr != nil {
			return fmt.Errorf("temp dir: %w", mkErr)
		}
		g.localDir = dir
		cloneOpts := g.buildCloneOptions()
		repo, err = git.PlainCloneContext(ctx, dir, false, cloneOpts)
		if err != nil {
			_ = os.RemoveAll(dir)
			g.localDir = ""
			return fmt.Errorf("clone: %w", err)
		}
	}
	if err != nil {
		if g.cloneDir == "" {
			g.localDir = ""
		}
		return fmt.Errorf("clone/open: %w", err)
	}
	g.repo = repo
	// A fresh clone already observes the remote. Persistent opens need refresh.
	if opened {
		return g.refresh(ctx)
	}
	return ctx.Err()
}

// file:// selects a frozen local checkout. Otherwise follow only the configured branch.
func (g *Fetcher) refresh(ctx context.Context) error {
	if !strings.HasPrefix(g.repoURL, "file://") {
		wt, err := g.repo.Worktree()
		if err != nil {
			return fmt.Errorf("worktree: %w", err)
		}
		pullOpts := &git.PullOptions{ReferenceName: plumbing.NewBranchReferenceName(g.branch)}
		if g.authToken != "" {
			pullOpts.Auth = &http.BasicAuth{
				Username: "x-access-token",
				Password: g.authToken,
			}
		}
		err = wt.PullContext(ctx, pullOpts)
		if contextErr := ctx.Err(); contextErr != nil {
			return errors.Join(contextErr, err)
		}
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return fmt.Errorf("refresh: %w", err)
		}
	}
	return ctx.Err()
}

func (g *Fetcher) validatePersistentCheckout(repo *git.Repository) error {
	head, err := repo.Head()
	if err != nil {
		return fmt.Errorf("persistent checkout: read HEAD: %w", err)
	}
	if head.Name() != plumbing.NewBranchReferenceName(g.branch) {
		return errors.New("persistent checkout: current branch differs from configured branch")
	}
	// An exact file:// reference to this checkout deliberately freezes local data.
	if localURL, ok := strings.CutPrefix(g.repoURL, "file://"); ok {
		local, localErr := filepath.Abs(localURL)
		clone, cloneErr := filepath.Abs(g.cloneDir)
		if localErr == nil && cloneErr == nil && local == clone {
			return nil
		}
	}
	origin, err := repo.Remote("origin")
	if err != nil {
		return fmt.Errorf("persistent checkout: configured origin is unavailable: %w", err)
	}
	urls := origin.Config().URLs
	if len(urls) != 1 || urls[0] != g.repoURL {
		return errors.New("persistent checkout: origin differs from configured URL")
	}
	return nil
}

func (g *Fetcher) buildCloneOptions() *git.CloneOptions {
	opts := &git.CloneOptions{
		URL:           g.repoURL,
		ReferenceName: plumbing.NewBranchReferenceName(g.branch),
		SingleBranch:  true,
		Progress:      nil,
	}
	if g.depth > 0 {
		opts.Depth = g.depth
	}
	if g.authToken != "" {
		opts.Auth = &http.BasicAuth{
			Username: accessTokenUsername,
			Password: g.authToken,
		}
	}
	return opts
}

// Close removes the local clone directory (or only releases repo when using WithCloneDir). Safe to call multiple times.
func (g *Fetcher) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.localDir == "" {
		return nil
	}
	g.repo = nil
	dir := g.localDir
	g.localDir = ""
	if g.cloneDir != "" {
		// Persistent clone: do not remove directory.
		return nil
	}
	return os.RemoveAll(dir)
}

const accessTokenUsername = "x-access-token"
