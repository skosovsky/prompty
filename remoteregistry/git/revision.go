package git

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/skosovsky/prompty/remoteregistry"
)

var _ remoteregistry.RevisionFetcher = (*Fetcher)(nil)

// BindRevision binds a full commit hash and reads its blobs, independent of checkout.
// Moving branch/tag names and commits unavailable in the clone are rejected.
//
//nolint:nonamedreturns // Named results let deferred cleanup join its error with the operation error.
func (g *Fetcher) BindRevision(
	ctx context.Context,
	revision string,
) (result remoteregistry.Fetcher, operationErr error) {
	defer func() {
		if contextErr := ctx.Err(); contextErr != nil {
			result = nil
			operationErr = errors.Join(contextErr, operationErr)
		}
	}()
	decoded, err := hex.DecodeString(revision)
	if err != nil || len(decoded) != 20 {
		return nil, fmt.Errorf("%w: immutable full commit hash is required", remoteregistry.ErrFetchFailed)
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if cloneErr := g.ensureClone(ctx); cloneErr != nil {
		return nil, errors.Join(remoteregistry.ErrFetchFailed, cloneErr)
	}
	commit, err := g.repo.CommitObject(plumbing.NewHash(revision))
	if err != nil {
		return nil, fmt.Errorf("%w: unavailable commit %q: %w", remoteregistry.ErrFetchFailed, revision, err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, errors.Join(remoteregistry.ErrFetchFailed, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &revisionFetcher{owner: g, repo: g.repo, tree: tree}, nil
}

type revisionFetcher struct {
	owner *Fetcher
	repo  *gogit.Repository
	tree  *object.Tree
}

//nolint:nonamedreturns // Named results allow deferred cleanup to join operation errors.
func (r *revisionFetcher) Fetch(ctx context.Context, id string) (result []byte, operationErr error) {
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
	// go-git lazily fills a subtree cache even for a read. Serialize access
	// with the parent checkout, including refresh and Close.
	r.owner.mu.Lock()
	defer r.owner.mu.Unlock()
	if r.owner.repo != r.repo {
		return nil, fmt.Errorf("%w: closed revision checkout", remoteregistry.ErrFetchFailed)
	}
	for _, candidate := range remoteregistry.CandidatePaths(id) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := path.Clean(path.Join(r.owner.dir, candidate))
		if name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
			return nil, fmt.Errorf("%w: invalid revision source path", remoteregistry.ErrFetchFailed)
		}
		entry, err := r.tree.FindEntry(name)
		if errors.Is(err, object.ErrEntryNotFound) || errors.Is(err, object.ErrDirectoryNotFound) {
			continue
		}
		if err != nil {
			return nil, errors.Join(remoteregistry.ErrFetchFailed, err)
		}
		return r.readBlob(entry)
	}
	return nil, fmt.Errorf("%w: %q", remoteregistry.ErrNotFound, id)
}

// A present entry commits us to that blob. Tree.File conflates a missing
// blob with a missing filename, which would incorrectly permit fallback.
func (r *revisionFetcher) readBlob(entry *object.TreeEntry) ([]byte, error) {
	if entry.Mode != filemode.Regular && entry.Mode != filemode.Executable {
		return nil, fmt.Errorf("%w: revision source is not a regular blob", remoteregistry.ErrFetchFailed)
	}
	blob, err := r.repo.BlobObject(entry.Hash)
	if err != nil {
		return nil, errors.Join(remoteregistry.ErrFetchFailed, err)
	}
	reader, err := blob.Reader()
	if err != nil {
		return nil, errors.Join(remoteregistry.ErrFetchFailed, err)
	}
	data, readErr := io.ReadAll(reader)
	if err = errors.Join(readErr, reader.Close()); err != nil {
		return nil, errors.Join(remoteregistry.ErrFetchFailed, err)
	}
	return data, nil
}
