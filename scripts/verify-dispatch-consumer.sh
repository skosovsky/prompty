#!/usr/bin/env bash
# Build an independent consumer with source modules or versioned module archives.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
test "$#" -le 1
version=${1:-}
export GOWORK=off
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-dispatch.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
cp "$root/scripts/testdata/sdk_consumer/capability_test.go" "$root"/scripts/testdata/dispatch_consumer/*.go "$stage/"
cd "$stage"
go mod init example.org/dispatch-consumer
for path in . adapter/ollama adapter/gemini adapter/openai adapter/anthropic integration/toolsy; do
  module=github.com/skosovsky/prompty
  if [[ $path != . ]]; then module="$module/$path"; fi
  if [[ -z $version ]]; then
    go mod edit "-replace=$module=$root/$path"
  fi
  pin=v0.17.3
  if [[ $path == integration/toolsy ]]; then pin=v0.0.0; fi
  go mod edit "-require=$module@${version:-$pin}"
  cat "$root/$path/go.sum" >> sums
done
sort -u sums > go.sum
go mod tidy
go list -m -f '{{.Path}} {{.Version}} {{if .Replace}}replace{{end}}' all > graph
if [[ -n $version ]]; then
  if grep -q ' replace$' graph; then exit 1; fi
  awk -v v="$version" '$1 ~ /^github.com\/skosovsky\/prompty(\/|$)/ {if ($2 != v) exit 1; n++} END { if(n != 6) exit 1 }' graph
fi
grep '^github.com/skosovsky/' graph
go test -race -count=1 -mod=readonly -v -run '^TestDispatch' .
