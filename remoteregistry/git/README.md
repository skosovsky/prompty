# Git registry for prompty

Provides a `remoteregistry.Fetcher` that reads YAML/JSON prompt manifests from a Git repository. Pass this Fetcher to `remoteregistry.New` to get a stateless registry and optionally wrap it with `remoteregistry.WithCache`.

## Install

```bash
go get github.com/skosovsky/prompty/remoteregistry/git
```

## Configuration

- **Repo URL:** required in `NewFetcher(repoURL, opts...)`. Use HTTPS; for private repos use `WithAuth(token)` (e.g. GitHub/GitLab personal access token). Auth is sent as BasicAuth with username `x-access-token` and password equal to the token.
- **Cache:** the Fetcher does not implement TTL itself; wrap the base registry explicitly: `cached := remoteregistry.WithCache(base, d)`. `Evict`/`EvictAll` live on `CachedRegistry`.

## Capabilities

- **Usage:** `git.NewFetcher(repoURL, opts...)` returns a `*git.Fetcher` implementing `remoteregistry.Fetcher`. Pass it to `remoteregistry.New(fetcher, opts...)` to get a `prompty.Registry`. Resolve templates by id; manifest resolution is `{dir}/{id}.yaml`, `.yml` or `.json` (see `WithDir`).
- **Clone behavior:** The first read opens or clones the repository. The default clone depth is 1. Use `WithDepth(0)` for full history.
- **Options:**
  - `WithBranch(branch)` — branch to clone and refresh (default `main`), independent of remote HEAD.
  - `WithDir(subdir)` — subdirectory inside the repo to read manifests from (default repo root).
  - `WithDepth(depth)` — clone depth; 1 = shallow, 0 = full clone.
  - `WithAuth(token)` — HTTPS auth (e.g. personal access token).
  - `WithCloneDir(dir)` keeps the checkout after `Close()`.
- **Resources:** call `Close()` on the Fetcher (or the registry that holds it) to release the clone. When not using `WithCloneDir`, the temporary clone is removed on `Close()`.

See [pkg.go.dev](https://pkg.go.dev/github.com/skosovsky/prompty/remoteregistry/git) for the full API.

A `file://` URL never triggers a pull. After `Close()`, the next read creates a fresh temporary clone or reopens the same persistent checkout. To pick up upstream changes with `WithCloneDir`, choose a new empty directory. Other sources refresh on each mutable read after cloning.

Persistent checkouts must match the configured branch and sole origin URL exactly
before refresh/credential use. A file:// reference to that same checkout needs no
origin and selects frozen local data. Detached or foreign checkouts reject; the
host reconciles them explicitly. WithDir admits only the root or relative slash
paths without parent/empty segments. Trusted working-tree symlinks remain outside
any sandbox promise. Mutable refresh failures return errors; no stale fallback.

### Pinned reads

`BindRevision` accepts a full commit hash. Share the resulting reader across
callers while its parent fetcher stays open. Tree lookup and blob reads use
the parent's lock. Rebind after closing and reopening the checkout. An
already captured manifest owns its bytes independently.

The reader tries the next suffix only when the tree has no matching entry.
If all candidates are absent it returns `remoteregistry.ErrNotFound`.
A missing or unreadable object for an existing entry returns no bytes.
Use `errors.Is(err, remoteregistry.ErrFetchFailed)` to classify a checkout
or object read failure. Its original cause is retained.
