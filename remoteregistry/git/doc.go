// Package git provides a Fetcher that reads YAML/JSON manifests from a Git repository.
// Mutable reads use the working tree. A file:// URL never triggers a pull.
// Use NewFetcher with the repo URL; the returned Fetcher implements remoteregistry.Fetcher for use with remoteregistry.New.
package git
