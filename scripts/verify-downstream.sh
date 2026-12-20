#!/usr/bin/env bash
# Historical sources are isolated from the candidate and never built into prompty.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
case "${1:-}" in
  tags) profiles=(contracts nine kosmify latest runtime);;
  candidate) profiles=(contracts runtime);;
  *) echo 'usage: verify-downstream.sh tags|candidate [flowy-source]' >&2; exit 2;;
esac
mode=$1
flowy=${2:-}
if [[ -n $flowy ]]; then
  [[ $mode == candidate && $# == 2 ]] || exit 2
  flowy=$(cd "$flowy" && pwd)
fi
source_dir="$root/scripts/testdata/downstream/$mode"
export GOWORK=off GOENV=off GOFLAGS='' GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-downstream.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
for name in "${profiles[@]}"; do
  printf 'Checking %s %s\n' "$mode" "$name"
  dir="$stage/$name"
  mkdir "$dir"
  cd "$dir"
  cp "$source_dir/$name/go.mod.in" go.mod
  cp "$source_dir/$name/go.sum.in" go.sum
  if [[ $name == contracts ]]; then
    cp -R "$source_dir/contracts/." .
  else
    cp "$source_dir/$name/imports.go.txt" imports.go
    cp "$source_dir"/report*.go* .
  fi
  if [[ $mode == tags ]]; then
    while read -r file; do mv "$file" "${file%.txt}"; done < <(find . -name '*.go.txt')
  else
    for module in . integration/toolsy ext/otelprompty adapter/gemini;do
      path=github.com/skosovsky/prompty
      if [[ $module != . ]];then path=$path/$module;fi
      go mod edit "-replace=$path=$root/$module"
    done
    if [[ -n $flowy ]]; then
      go mod edit "-replace=github.com/skosovsky/flowy=$flowy"
      if [[ $name == runtime ]]; then cp "$source_dir/joint_host.go.txt" host_test.go; fi
    elif [[ $name == runtime ]]; then
      cp "$source_dir/published_host.go.txt" host_test.go
    fi
  fi
  go version
  go mod verify
  go list -mod=readonly -m all > modules.log
  cat modules.log
  if [[ $mode == tags ]] && grep -q '=>' modules.log;then exit 1;fi
  go list -mod=readonly -deps -test -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}' ./... | sort -u > imports.log
  cat imports.log
  if [[ $mode == candidate ]]; then
    paths=(.)
    if [[ $name == contracts ]]; then
      paths+=(integration/toolsy ext/otelprompty)
    else
      paths+=(adapter/gemini)
    fi
    for path in "${paths[@]}"; do
      module=github.com/skosovsky/prompty
      if [[ $path != . ]]; then module=$module/$path; fi
      grep -Fq "$module " imports.log
      actual=$(go list -mod=readonly -m -f '{{.Dir}}' "$module")
      [[ "$actual" -ef "$root/$path" ]]
    done
    if [[ -n $flowy ]]; then
      actual=$(go list -mod=readonly -m -f '{{.Dir}}' github.com/skosovsky/flowy)
      [[ "$actual" -ef "$flowy" ]]
    fi
  fi
  go build -mod=readonly ./...
  go test -race -mod=readonly -count=1 -v ./...
done
