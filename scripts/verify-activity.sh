#!/usr/bin/env bash
# Build an external consumer without extending the shipped module graph.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
mode=${1:-local}
case "$mode" in
  local) [[ $# -le 1 ]];;
  joint) [[ $# == 2 ]]; flowy=$(cd "$2" && pwd);;
  *) echo "usage: verify-activity.sh local | joint FLOWY_ROOT" >&2; exit 2;;
esac
export GOWORK=off GOENV=off GOFLAGS='' GOTOOLCHAIN=$(cd "$root" && go env GOVERSION)
stage=$(mktemp -d "${TMPDIR:-/tmp}/prompty-activity.XXXXXXXX")
container=''
cleanup() {
  if [[ -n $container ]]; then docker stop -t 2 "$container" >/dev/null; fi
  rm -rf "$stage"
}
trap cleanup EXIT
cd "$stage"
cp "$root"/scripts/testdata/activity/*.go "$root"/scripts/testdata/activity/"$mode"/*.go .
# Reuse the example's checkpoint owner, with no second operation journal.
sed '1s/package hostdispatch/package main/' "$root/examples/host_dispatch/recovery_store_test.go" > owner_test.go
go mod init example.org/activity
go mod edit -require=github.com/skosovsky/toolsy@v0.21.0 -require=github.com/stretchr/testify@v1.12.1
for module in . integration/toolsy; do
  path=github.com/skosovsky/prompty
  if [[ $module != . ]]; then path=$path/$module; fi
  go mod edit "-require=$path@v0.0.0" "-replace=$path=$root/$module"
done
if [[ $mode == joint ]]; then
  for module in . integration/toolsy adapters/checkpointer/postgres adapters/lease/postgres; do
    path=github.com/skosovsky/flowy
    if [[ $module != . ]]; then path=$path/$module; fi
    go mod edit "-require=$path@v0.0.0" "-replace=$path=$flowy/$module"
  done
  # Use the real workflow and signed decision code. The CLI and its backend
  # are replaced by this consumer's single registry and process test.
  for file in delivery execution host inbox postgres receipt retry; do
    cp "$flowy/examples/approval_recovery/$file.go" "$file.go"
  done
  go mod edit -require=github.com/jackc/pgx/v5@v5.13.0
fi
go version
go mod tidy
go mod verify
go list -mod=readonly -m all
go list -mod=readonly -m -json all
go mod download -json github.com/skosovsky/toolsy@v0.21.0
cat go.sum
go list -mod=readonly -deps -test -f '{{with .Module}}{{.Path}} {{.Version}}{{end}}' . | sort -u
go test -race -mod=readonly -c -o "$stage/consumer.test" .
if [[ $mode == joint ]]; then
  export POSTGRES_PASSWORD=$(openssl rand -hex 24)
  container=$(docker run --pull=never -d --rm -p 127.0.0.1::5432 -e POSTGRES_PASSWORD postgres:16.16-alpine)
  port=$(docker port "$container" 5432/tcp)
  [[ $port == 127.0.0.1:* ]]
  export ACTIVITY_TEST_DSN="postgres://postgres:$POSTGRES_PASSWORD@$port/postgres?sslmode=disable"
  unset POSTGRES_PASSWORD
  for ((i=0;i<60;i++)); do
    if docker exec "$container" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
    sleep 1
  done
  docker exec "$container" pg_isready -h 127.0.0.1 -U postgres
fi
export GORACE=atexit_sleep_ms=0
./consumer.test -test.v -test.timeout=180s
