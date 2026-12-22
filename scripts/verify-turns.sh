#!/usr/bin/env bash
# Independent host experiments. No provider credentials or remote services.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
export GOWORK=off GOENV=off GOFLAGS='' GORACE=atexit_sleep_ms=0
export GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-turns.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
cd "$stage"
cp "$root"/scripts/testdata/turns/*_test.go .
sed '1s/package hostdispatch/package main/' "$root/examples/host_dispatch/recovery_store_test.go" > owner_test.go
go mod init example.org/turns
go mod edit -require=github.com/skosovsky/toolsy@v0.22.2 -require=github.com/stretchr/testify@v1.12.1
for dir in . integration/toolsy; do
  path=github.com/skosovsky/prompty
  if [[ $dir != . ]]; then path=$path/$dir; fi
  go mod edit "-require=$path@v0.0.0" "-replace=$path=$root/$dir"
done
go mod tidy
go mod verify
go list -m -mod=readonly all
go test -mod=readonly -race -v -count=1 .
python3 "$root/scripts/testdata/turns/measure.py"
