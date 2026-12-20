package git

// Option configures Fetcher.
type Option func(*Fetcher)

// WithBranch selects the branch for cloning and refresh. The default is main.
func WithBranch(branch string) Option {
	return func(g *Fetcher) {
		g.branch = branch
	}
}

// WithDir sets the subdirectory within the repo to read manifests from (e.g. "prompts").
// Default is "" (repo root).
// Non-root values must be valid relative slash paths; this is not a symlink sandbox.
func WithDir(dir string) Option {
	return func(g *Fetcher) {
		g.dir = dir
	}
}

// WithDepth sets the clone depth (number of commits). Default is 1 (shallow clone).
// Use 0 for full clone.
func WithDepth(depth int) Option {
	return func(g *Fetcher) {
		g.depth = depth
	}
}

// WithAuth sets the token for HTTPS auth (e.g. GitHub/GitLab personal access token).
// Used as BasicAuth username "x-access-token" with password token.
func WithAuth(token string) Option {
	return func(g *Fetcher) {
		g.authToken = token
	}
}

// WithCloneDir keeps the checkout in dir across Close calls. On reuse,
// the branch and origin must match the configuration. A file:// URL never
// triggers a pull, even on reopen. Use a new directory for a fresh clone.
// A file:// URL pointing at dir itself does not require an origin.
func WithCloneDir(dir string) Option {
	return func(g *Fetcher) {
		g.cloneDir = dir
	}
}
