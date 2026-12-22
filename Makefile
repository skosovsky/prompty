export GOWORK := off
MODULES := $(sort $(patsubst ./%,%,$(shell find . -type d \( -name '.*' ! -name '.' -o -name vendor \) -prune -o -type f -name go.mod -exec dirname {} \;)))

.PHONY: test test-integration test-e2e test-live cover bench fuzz
.PHONY: lint fix modules
.PHONY: release-patch release release-inspect release-resume release-finish release-abandon

.PHONY: vuln matrix
test test-integration test-e2e test-live cover bench fuzz lint vuln:
	@set -e; if test "$@" = test && test -z "$$GOPROXY$$RELEASE_GATE"; then \
		proxy=$(cache_proxy); export GOPROXY="$$proxy" GONOPROXY=none; \
	fi; python3 -u scripts/check.py $(patsubst test-%,%,$@) $(MODULES)

matrix:
	@set -e; for target in modules lint test test-integration test-e2e test-live vuln cover fuzz bench; do \
		$(MAKE) --no-print-directory "$$target"; \
	done

# Apply Go fixes, formatting and automatic lint fixes.
fix:
	@for module in $(MODULES); do \
		printf '\n[fix] %s\n' "$$module"; \
		(cd "$$module" && go fix ./... && golangci-lint fmt && golangci-lint run --fix ./...) || exit $$?; \
	done

# List all discovered modules used by tests and releases.
modules:
	@printf '%s\n' $(MODULES)

# Prepare and publish the next patch release after confirmation.
release-patch:
	@./scripts/release.sh patch "$$RELEASE_SOURCE"

# Prepare a breaking release; v2+ requires an import-path migration.
release:
	@./scripts/release.sh break "$$RELEASE_SOURCE"

# Inspect the saved release and remote refs.
release-inspect:
	@./scripts/release.sh inspect

# Resume the saved release without changing its version or candidate.
release-resume:
	@./scripts/release.sh resume

# Archive a successfully published and verified release.
release-finish:
	@./scripts/release.sh finish

release-abandon:
	@./scripts/release.sh abandon

# Keep generated binaries and downloaded toolchains outside source archives.
TOOLS := $(HOME)/.local/share/prompty/$(shell awk '$$1=="go" {print $$2; exit}' go.mod)
export PATH := $(TOOLS)/bin:$(TOOLS)/go/bin:$(PATH)

.PHONY: setup build vet fmt generate run check
setup:
	@bash scripts/setup.sh

build vet fmt:
	@set -e; for module in $(MODULES); do \
		printf '[%s] %s\n' "$@" "$$module"; \
		if test "$@" = fmt; then (cd "$$module" && golangci-lint fmt ./...); \
		elif test "$@" = build; then (cd "$$module" && go build -mod=readonly -o /dev/null ./...); \
		else (cd "$$module" && go vet -mod=readonly ./...); fi; \
	done

generate:
	@cd cmd/prompty-gen && go run -mod=readonly . -config testdata/prompty.yaml generate

run:
	@cd examples/host_dispatch && go run -mod=readonly ./cmd/demo

# The generator tests also use an empty module cache. Let nested Go commands
# read setup's verified archives. Releases supply their own isolated Go proxy.
cache_proxy = $$(python3 -c 'import pathlib,subprocess; print((pathlib.Path(subprocess.check_output(["go","env","GOMODCACHE"],text=True).strip())/"cache/download").as_uri())')

check:
	@set -e; export GONOPROXY=none GOTOOLCHAIN=local; \
	proxy=$(cache_proxy); export GOPROXY="$$proxy"; \
	$(MAKE) --no-print-directory build vet lint; \
	for module in $(MODULES); do \
		printf '[test] %s\n' "$$module"; \
		(cd "$$module" && go test -mod=readonly -race ./...); \
	done
