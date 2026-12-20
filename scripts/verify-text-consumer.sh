#!/usr/bin/env bash
# Compile a sync-only consumer against the checkout and published routing modules.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
consumer="$(mktemp -d "${TMPDIR:-/tmp}/prompty-text.XXXXXXXX")"
trap 'rm -rf "$consumer"' EXIT
cp "$root"/scripts/testdata/guardy-probes/*.go "$consumer/"
cd "$consumer"
export GOWORK=off
go mod init example.invalid/prompty-text
go mod edit -require=github.com/skosovsky/prompty@v0.17.3 \
    "-replace=github.com/skosovsky/prompty=$root" \
    -require=github.com/skosovsky/guardy@v0.14.3 \
    -require=github.com/skosovsky/routery@v0.7.3
go mod tidy
go test -race -count=1 -v .
