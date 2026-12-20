#!/bin/bash
# Run the offline consumer against explicit source trees or published modules.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
fail() { echo "host dispatch checks: $*" >&2; exit 1; }
mode=${1:-}; [[ $# == 0 ]] || shift
[[ "$mode" == local || "$mode" == published ]] || fail 'usage: host_dispatch_checks.sh local|published [--source NAME=PATH] [--ref VERSION] [--run] [--report LOG]'
ref=latest; explicit_ref=false; demo=false; report=
toolsy=; contexty=; routery=
while (( $# )); do
  case "$1" in
    --source)
      (( $# >= 2 )) || fail 'missing source'
      name=${2%%=*}; path=${2#*=}
      [[ "$path" != "$2" && -n "$path" ]] || fail 'source must be NAME=PATH'
      case "$name" in toolsy|contexty|routery) ;; *) fail "unknown source: $name";; esac
      [[ -z ${!name} ]] || fail "duplicate source: $name"
      path=$(cd "$path" && pwd)
      printf -v "$name" '%s' "$path"; shift 2;;
    --ref) (( $# >= 2 )) || fail 'missing ref'; ref=$2; explicit_ref=true; shift 2;;
    --report) (( $# >= 2 )) || fail 'missing report'; report=$2; shift 2;;
    --run) demo=true; shift;;
    *) fail "unknown argument: $1";;
  esac
done
if [[ "$mode" == local ]]; then
  [[ "$explicit_ref" == false ]] || fail '--ref requires published mode'
  [[ -n "$toolsy" && -n "$contexty" && -n "$routery" ]] || fail 'local mode requires toolsy, contexty and routery sources'
else
  [[ -z "$toolsy$contexty$routery" ]] || fail 'published mode forbids source overrides'
fi
if [[ -n "$report" ]]; then
  mkdir -p "$(dirname "$report")"
  exec > >(tee "$report") 2>&1
fi
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-host-dispatch.XXXXXX")
trap 'rm -rf "$stage"' EXIT
export GOWORK=off GOENV=off GOFLAGS=''
export GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
run() { printf '+'; printf ' %q' "$@"; printf '\n'; "$@"; }
cd "$stage"
mkdir "$stage/examples"
example=$stage/examples/host_dispatch
cp "$root/.golangci.yml" "$stage/.golangci.yml"
if [[ "$mode" == published ]]; then
  module=github.com/skosovsky/prompty/examples/host_dispatch
  [[ "$ref" == latest || "$ref" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "invalid release"
  go mod download -json "$module@$ref" > source.json
  cat source.json
  source_dir=$(python3 -c 'import json; print(json.load(open("source.json"))["Dir"])')
  version=$(python3 -c 'import json; print(json.load(open("source.json"))["Version"])')
  [[ "$ref" == latest || "$ref" == "$version" ]] || fail "wrong consumer version"
  cp -R "$source_dir" "$example"
  chmod -R u+w "$example"
  cd "$example"
  cp go.mod "$stage/original.mod"
  run go mod download $(go mod edit -json | python3 -c 'import json,sys; print(" ".join(x["Path"] for x in json.load(sys.stdin)["Require"] if x["Path"].startswith("github.com/skosovsky/prompty")))')
  run go mod download
  cmp go.mod "$stage/original.mod"
else
  cp -R "$root/examples/host_dispatch" "$example"
  cd "$example"
  for name in toolsy contexty routery; do
    path=${!name}
    actual=$(cd "$path" && go list -m -f '{{.Path}}')
    [[ "$actual" == "github.com/skosovsky/$name" ]] || fail "wrong module for $name"
    git -c commit.gpgSign=false -c tag.gpgSign=false -c push.gpgSign=false -C "$path" rev-parse HEAD
    run go mod edit "-replace=$actual=$path"
  done
  run go mod edit "-replace=github.com/skosovsky/contexty/integration/chat=$contexty/integration/chat"
  for dir in . adapter/openai integration/toolsy; do
    module=github.com/skosovsky/prompty
    if [[ "$dir" != . ]]; then module=$module/$dir; fi
    run go mod edit "-replace=$module=$root/$dir"
  done
  (cd "$root/integration/toolsy" && run go test -mod=readonly -race -count=1 ./...)
fi
run go version
run go mod verify
go list -mod=readonly -m all > "$stage/modules"
cat "$stage/modules"
go list -mod=readonly -deps -test -f '{{with .Module}}{{.Path}} {{.Version}}{{end}}' ./... | sort -u > "$stage/imports"
cat "$stage/imports"
if [[ "$mode" == published ]]; then
  if grep -q '=>' "$stage/modules"; then fail 'published graph contains replacements'; fi
  awk -v version="$version" '$1 ~ /^github.com\/skosovsky\/prompty(\/|$)/ && NF>1 {if ($2!=version) exit 1; n++} END {if(n<2) exit 1}' "$stage/imports"
else
  for name in prompty prompty/adapter/openai prompty/integration/toolsy toolsy contexty contexty/integration/chat routery; do
    grep -Fq "github.com/skosovsky/$name " "$stage/imports"
    grep -Eq "^github.com/skosovsky/$name [^ ]+ => " "$stage/modules"
  done
fi
run go build -mod=readonly ./...
run go test -race -mod=readonly -count=1 -v ./...
run golangci-lint run --allow-serial-runners --config "$stage/.golangci.yml" ./...
if [[ "$demo" == true ]]; then run go run -mod=readonly ./cmd/demo; fi
printf 'host dispatch %s: PASS\n' "$mode"
