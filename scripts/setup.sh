#!/usr/bin/env bash
# On a minimal Debian/Ubuntu system invoke this file directly before using make.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(awk '$1=="go" {print $2; exit}' go.mod)
tools="$HOME/.local/share/prompty/$version"
export PATH="$tools/bin:$tools/go/bin:$PATH" GOWORK=off GOENV=off
if [[ $(uname -s) == Linux ]]; then
  for tool in git curl make cc python3 tar gzip sha256sum; do
    if ! command -v "$tool" >/dev/null || [[ ! -s /etc/ssl/certs/ca-certificates.crt ]]; then
      if ! command -v apt-get >/dev/null || (( EUID != 0 )); then
        echo "Install git, curl, make, a C compiler, Python 3, tar, gzip, coreutils and CA certificates first." >&2
        exit 1
      fi
      export DEBIAN_FRONTEND=noninteractive
      apt-get -o Acquire::Retries=3 update
      apt-get -o Acquire::Retries=3 install -y --no-install-recommends ca-certificates curl git make gcc libc6-dev python3 tar gzip coreutils
      break
    fi
  done
fi
for tool in git make cc python3; do command -v "$tool" >/dev/null; done
python3 -c 'import sys; sys.exit("Python 3.9+ required" if sys.version_info < (3,9) else 0)'
mkdir -p "$tools/bin"
if [[ $(GOTOOLCHAIN=local go env GOVERSION 2>/dev/null || true) != "go$version" ]]; then
  case "$version-$(uname -s)-$(uname -m)" in
    1.27.5-Linux-x86_64) arch=amd64; sum=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
    1.27.5-Linux-aarch64) arch=arm64; sum=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
    *) echo "Install Go $version first" >&2; exit 1 ;;
  esac
  tmp=$(mktemp -d "$tools/bootstrap.XXXXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  curl --retry 4 -fsSL "https://go.dev/dl/go$version.linux-$arch.tar.gz" -o "$tmp/go.tgz"
  echo "$sum  $tmp/go.tgz" | sha256sum -c -
  tar -C "$tmp" -xzf "$tmp/go.tgz"
  test ! -e "$tools/go" || { echo "Unexpected Go installation in $tools/go" >&2; exit 1; }
  mv "$tmp/go" "$tools/go"
fi
export GOTOOLCHAIN=local GOBIN="$tools/bin"
test "$(go env GOVERSION)" = "go$version"
install_tool() {
  local command=$1 module=$2 pin=$3
  if [[ -x "$GOBIN/$command" ]] && go version -m "$GOBIN/$command" | awk -v v="$pin" -v go="go$version" '
      NR==1 {ok=($NF==go)} $1=="mod" && $3==v {found=1} END {exit !(ok && found)}'; then
    return
  fi
  go install "$module@$pin"
}
install_tool golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint v2.16.0
install_tool govulncheck golang.org/x/vuln/cmd/govulncheck v1.11.0
# Download what the selected packages actually import. Avoid unrelated SDK servers.
modules=$(make --no-print-directory -s modules)
while IFS= read -r module; do
  echo "[setup] $module"
  (cd "$module" && go list -mod=readonly -deps -test -tags=integration,e2e ./... >/dev/null)
done <<< "$modules"
# The generator tests build a separate workspace and a standalone consumer.
GOWORK="$PWD/go.work" go list -deps -test ./... >/dev/null
go mod tidy -diff
make --no-print-directory generate
