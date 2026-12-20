#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
export GOWORK=off GOENV=off GOFLAGS=''
export GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
consumer_dir=$(mktemp -d "${TMPDIR:-/tmp}/prompty-sdk-consumer.XXXXXXXX")
trap 'rm -rf "$consumer_dir"' EXIT
cd "$consumer_dir"
go mod init example.org/sdk-consumer
version=${1:-}
[[ $# -le 1 ]]
modules=(. adapter/ollama adapter/gemini adapter/openai adapter/anthropic)
if [[ -n $version ]]; then
  [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  go mod download -json "github.com/skosovsky/prompty@$version" > source.json
  source_dir=$(python3 -c 'import json; print(json.load(open("source.json"))["Dir"])')
  cat source.json
else
  export GOPROXY=off
  source_dir=$root
fi
cp "$source_dir"/scripts/testdata/sdk_consumer/*.go .
if [[ -d "$source_dir/scripts/testdata/dispatch_consumer" ]]; then
  modules+=(integration/toolsy)
  cp "$source_dir"/scripts/testdata/dispatch_consumer/*.go .
elif [[ -z $version ]]; then
  echo "missing dispatch consumer" >&2
  exit 1
fi
for dir in "${modules[@]}"; do
  module=github.com/skosovsky/prompty
  if [[ $dir != . ]]; then module=$module/$dir; fi
  if [[ -n $version ]]; then
    go mod edit "-require=$module@$version"
  else
    go mod edit "-require=$module@v0.0.0" "-replace=$module=$root/$dir"
    cat "$root/$dir/go.sum" >> sums
  fi
done
if [[ -z $version ]]; then sort -u sums > go.sum; fi
go version
go list -mod=mod -deps -test -f '{{with .Module}}{{.Path}} {{.Version}}{{end}}' . | sort -u > imports
cat imports
go mod verify
go list -mod=readonly -m all > graph
cat graph
if [[ -n $version ]] && grep -q '=>' graph; then exit 1; fi
for dir in "${modules[@]}"; do
  module=github.com/skosovsky/prompty
  if [[ $dir != . ]]; then module=$module/$dir; fi
  grep -Fq "$module " imports
  if [[ -n $version ]]; then
    grep -Fxq "$module $version" graph
  else
    actual=$(go list -mod=readonly -m -f '{{.Dir}}' "$module")
    [[ $actual -ef "$root/$dir" ]]
  fi
done
go build -mod=readonly .
go test -mod=readonly -race -count=1 -v .
go run -mod=readonly .
