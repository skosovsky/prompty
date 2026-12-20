#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
export GOWORK=off GOENV=off GOFLAGS=''
export GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-gen.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
cd "$stage"
go mod init example.org/generated
base=github.com/skosovsky/prompty
version=${1:-}
[[ $# -le 1 ]]
if [[ -n "$version" ]]; then
  [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  go mod download -json "$base/cmd/prompty-gen@$version" > archive.json
  cat archive.json
  src=$(python3 -c 'import json; print(json.load(open("archive.json"))["Dir"])')
  go mod edit "-require=$base@$version" "-require=$base/cmd/prompty-gen@$version"
else
  src="$root/cmd/prompty-gen"
  go mod edit "-require=$base@v0.0.0" "-require=$base/cmd/prompty-gen@v0.0.0" \
    "-replace=$base=$root" "-replace=$base/cmd/prompty-gen=$src"
fi
go build -mod=mod -o generator "$base/cmd/prompty-gen"
go version -m generator
cp -R "$src/testdata/prompts" .
chmod u+w prompts
cp "$src/testdata/prompty.yaml" .
mkdir gen_out
cp "$src"/testdata/gen_out/*_test.go gen_out/
for pass in 1 2; do
  ./generator -config prompty.yaml generate
  diff -ru "$src/testdata/gen_out" gen_out
done
go mod tidy
go mod verify
go list -mod=readonly -m all > graph
cat graph
if [[ -n "$version" ]]; then
  if grep -q '=>' graph; then exit 1; fi
  grep -Fxq "$base $version" graph
fi
go test -mod=readonly -count=1 -race -v ./gen_out
