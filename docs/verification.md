# Repository verification

Run `make setup` once with network access and repeat after dependency changes.
On minimal Debian or Ubuntu use `bash scripts/setup.sh` as root first.
Review the generated fixture diff. Run `make check` for an offline build,
vet, lint and ordinary race tests across all modules. Go may reuse test results.
The local module proxy reads the download cache populated by setup.
Use `make run` for the loopback demo. Keep the complete release sequence
in the [runbook](release/runbook.md) separate from this development check.

Make uses scripts/check.py to report Go and golangci-lint results. Modules are discovered
from go.mod files, excluding hidden directories and vendor. Make exports
`GOWORK=off` for each module. During `make test`, the generator’s
`TestGeneratedConsumerPreservesPresence` runs a nested consumer test with a
temporary workspace. During `make test-e2e`, `TestE2EGeneratedPackage`
regenerates fixtures, compares the checked-in output and runs tests and vet
in standalone modules with `GOWORK=off`.

The runner and release script set GOENV=off and unset GOFLAGS
for their child processes to keep local build tags and filters out of the
matrix. They check the actual registry for live tests outside the live profile.
Use `make matrix` for the complete sequential release checks.

| Command | Scope |
|---|---|
| `make modules` | List all discovered development modules. |
| `make test` | Fresh ordinary race tests across all modules. |
| `make test-integration` | Files with integration build tag; execute TestIntegration… functions only. |
| `make test-e2e` | Files with e2e build tag; execute TestE2E… functions only. |
| `make test-live` | Files with live build tag; execute TestLive… functions only, including paid calls. |
| `make lint` | Formatting diff and lint without rewriting files. |
| `make fix` | Go fix, formatting and lint fixes; modifies files. |
| `make fuzz` | Every discovered fuzz function separately, 30 seconds per function. |
| `make bench` / `make cover` | Benchmarks / temporary per-module coverage profiles. |
| `make vuln` | Run govulncheck v1.11.0 per module, printing scanner version and database timestamp. See the [client decision](#temporary-ollama-client-decision). |
| `make matrix` | modules, lint, test, test-integration, test-e2e, test-live, vuln, cover, fuzz and bench in order. |

Install the scanner with `go install golang.org/x/vuln/cmd/govulncheck@v1.11.0`.
Use the public database for release checks. Only offline test fixtures set VULN_DB.
Run `python3 -B -m unittest discover -s scripts -v` to verify the runner against local failures.
The runner reads the generated test registries from `go list -test` before any
TestMain executes. It matches names to Go declarations by file so that different
implementations under mutually exclusive tags are counted separately. It checks the race and ordinary builds for missing groups.
It requires a terminal event for each test and fuzz target and a measurement
for each benchmark. A failure event fails the profile even if a custom
TestMain returns zero. Fuzz and benchmark checks also compare ordinary,
race and tagged registrations for targets excluded by the build flags.
Test profiles print discovery exclusions, Go JSON events (including skip reasons)
and exit codes. A tagged test outside the group prefix fails discovery. Check
the selected count for each module. A zero count records absence of a suite.

The runner walks each module before executing tests. Files outside every
Make profile fail discovery, including files requiring multiple suite tags.
Keep TestLive functions in files with `//go:build live`. The runner rejects
them if another execution profile also compiles the file. As with ./...,
testdata, vendor and hidden directories are outside ordinary discovery.

Build tags alone do not exclude ordinary test files. Profile targets combine the tag
with a matching test-name prefix so a module without such tests executes none.
Use the same convention for new tests; each profile runs directly through Go too:

```sh
GOWORK=off go test -race -tags=integration -run '^TestIntegration' ./...
GOWORK=off go test -race -tags=e2e -run '^TestE2E' ./...
```

Recipes use tools from PATH and explicitly propagate command failures.
CI pins Go and golangci-lint. CI jobs
run lint, fresh unit tests, integration and e2e sequentially.

## Project content

`examples/` contains runnable consumer examples. All 14 discovered modules are
in the check and release inventory, including examples, provider adapters,
`integration/toolsy`, `cmd/prompty-gen`,
`ext/otelprompty` and `remoteregistry/git`. No separate publication inventory exists.

Integration checks cover template helpers, YAML parsing, HTTP/Git registry composition, provider runtime descriptors
and token estimators. Infrastructure tests run the release protocol against temporary
local bare repositories with lightweight fixture gates. E2E checks cover composed
manifest execution/checkpoints, provider cache policies and code generation.
The codegen e2e profile explicitly executes `cmd/prompty-gen/testdata/gen_out`,
which Go's recursive package discovery otherwise excludes. The temporary
generated packages and presence test run through the same Python runner.
Their separate counts, names, skips and exit codes appear in the parent test's
output. RELEASE_GATE=1 propagates to these runs and rejects nested skips.

All profiles require Python 3.9+, Go 1.27.5, Git, Make and Bash; race tests require CGO and a C compiler.
Missing prerequisites fail selected checks. PDF runtimes, Docker and provider
credentials are not prerequisites for unit/integration/e2e tests. The separate joint Activity check requires Docker
and a locally available `postgres:16.16-alpine` image on every platform. It uses
`--pull=never`. Optional Linux verification on macOS also uses Docker.
Paid runnable examples require their
provider credentials and are executed manually. No live-provider tests currently exist.

The release matrix includes performance measurements, fuzz campaigns and the live profile. Budget separately for source and changed candidate trees.

## SDK upgrade verification

The [migration register](official-sdk-migration.md) records exact pins and dependency behavior. For each official published upgrade, inspect public API/union changes and rerun numeric/schema, signed-state normalization, malformed identity, stream scanner/logging/panic, iterator errors, host retry/cancellation and both genai backend fixtures. A changed characterization requires revising the register and replacing it with a corrected-behavior regression; passing characterization never means upstream fixed.

Run `make test`, `make lint`, `make test-integration`, and `make test-e2e` with GOWORK=off (Make exports it). Modules with no profile tests are reported as empty, not as integration evidence. Run offline adapter Examples with `GOWORK=off go test -run '^Example' ./...` inside each adapter module. Run `scripts/verify-sdk-consumer.sh` for an independent temporary consumer module that imports all four optional adapters with workspace disabled and runs local official-SDK fixtures. SDK pins must remain in optional modules, never root. Live paid examples and release targets are outside these checks.

## v0.18.0 source and dependency checks

Use three independent inputs. The development commit 6c59c68 passed the
original root race suite. The local checkout adds four untracked source files.
Its old orchestration test fails both test and vet because the handler lacks
context and ExecuteWithToolValidation is gone. Keep those files in the
original checkout. Run acceptance on committed sources with the new scope
regression. The published v0.17.3 modules at 7183d58 have release manifests
and the Anthropic module lacks a root checksum. A clean external consumer
cannot import the untracked ComposeClosureDigestSHA256 helper from this tag.

Compare make modules with go.work and tracked manifests. For each module run
go list -m all, go mod graph, go mod verify and go vet ./... with GOWORK=off.
Check changes to sums after each dependency group. Run the tagged suites,
regenerate the examples twice, compare output and check the workspace separately.
Scan source and binaries. Attribute findings to reachable symbols and record
the Go, scanner and database versions. An unavailable scan is inconclusive.

### Dependency baseline on 18 December 2026

All 13 module directories matched the workspace and Make inventory. The
original 359 requirements and 959 per-module selections matched the audit.
Development requirements for sibling modules now use the published v0.17.3
with local replacements. The release script rewrites these pins in isolation.
Keep generator tests independent of untracked files.

Go 1.27.5 selects x/net v0.65.0 in all 13 graphs after updating x/crypto.
The v0.64.0 experiment selected v0.63.0 after tidy in modules without an
x/net import. The workspace used v0.64.0. For x/tools, a temporary upgrade
to v0.54.0 built successfully but tidy restored v0.53.0 through the parent
graph. No package imports x/tools directly. The Go Git registry uses
go-git/v5 v5.19.5. A `file://` checkout never pulls. After `Close`, the next
read clones again for a temporary directory. With `WithCloneDir`, reopening
reuses the existing files. Capturing an updated branch in a fresh clone
must leave the first snapshot intact.

The parser and generator import go.yaml.in/yaml/v4 v4.0.0 directly.
Some dependency graphs still include v3 through other packages. Run the
exact-number and manifest tests and compare generated output after upgrades.

Use golangci-lint v2.16.0 with the mapliteral exhaustive check. Both workflows
use checkout v7.0.1 and setup-go v7.1.0. Host dispatch uploads logs with
upload-artifact v7.0.2. These pins were checked against upstream releases.
Local runs do not certify a hosted Actions job.

With govulncheck v1.11.0 and the 2026-12-16 21:59 UTC database, the workspace
source scan reported 21 IDs on Go 1.27.2, 14 after changing Go alone, then
8 with either tested x/net upgrade. The last eight findings involved the
Ollama dependency. Its client and server require separate review before
acceptance. All eight executable builds scanned clean with x/net v0.65.0.
The later 14-module run with Go 1.27.5, govulncheck v1.11.0 and the
same database still returned exit 3 with the same eight source IDs.
The number of reported symbols per ID increased from 16 to 18. All nine
current commands returned 0 in binary mode. These are prompty-gen,
context_budget, basic_chat, its direct and profile_diff variants,
funcmap_tools, git_prompts, host_dispatch/cmd/demo and secure_prompt.
A clean binary report does not clear a source finding. Publication remains
blocked while the required source check fails.

The core dependency check covers every package under the root module,
including internal/streamtest. The first check detected testify in this
shared test helper. Its assertions now use the standard library. The earlier
vet failure came from intentionally ambiguous JSON tags in a schema test.
The fixture now creates the ambiguous type at run time. The module graphs,
checksums, tidy checks, workspace vet and build and two regeneration passes
were checked separately. The offline SDK consumer uses four local transports.
No integration evidence is inferred from modules with zero selected tests.

## Temporary Ollama client decision

Only the release owner may renew the [eight individual decisions](../adapter/ollama/README.md#published-advisory-scope).
They expire on 2027-01-19 at 00:00 UTC. No configuration flag enables them.
Run `make vuln` unfiltered. A clean scan needs no decision. For the reviewed
client, the runner prints the original output, exit 3 and a line per accepted
ID. A failed scan, missing evidence or a different finding blocks publication.

The constants in `scripts/check.py` bind this decision to the SHA-256 of the
complete `govulncheck -db https://vuln.go.dev -show traces,version ./...`
output from `adapter/ollama` (including the 2026-12-16 21:59:06 UTC database)
and the build inputs from `client_profile()`. The latter include the Go
environment, selected packages, non-standard source files and dependency
versions and sums. The local core replacement and prepared core v0.18.3 must
supply identical compiled source. Server imports or changes in any of these
inputs invalidate the decision. Even an unrelated database refresh requires
review while the scanner still reports findings.

For reassessment, compare the complete report and build inputs to the
previous review. Recheck all affected Go records, the separate client,
test binaries and executable examples. Record owners and residual risk.
Remove obsolete decisions or obtain explicit authorization and independent
review for a new bounded decision. Do not automatically refresh fingerprints.
Run `python3 -B -m unittest discover -s scripts` and repeat the full matrix.

## External consumers for v0.18.0

Use an empty consumer directory per profile and `GOWORK=off`. The scripts print
the module graph and the modules that supply compiled packages. A blank import
in an inventory file proves compilation only. A request in these tests reaches
a fixture, never a paid endpoint. The numbers below separate model calls from
HTTP attempts and application effects.

| Command under scripts/ | Inputs and owner | What ran |
|---|---|---|
| `verify-downstream.sh tags` | Original consumer files and their own manifests, prompty v0.17.3, contexty v0.13.4, guardy v0.14.3, flowy v0.14.3, routery v0.7.3, metry v0.10.2 | 44 contracts including one example and 12 report cases each in nine, kosmify, latest and runtime. toolsy v0.20.9 in contracts and latest, v0.20.6 in the other three. No replacements. |
| `verify-downstream.sh candidate` | Explicit local prompty sources, toolsy v0.21.0, metry v0.11.0, guardy/integration/downstream v0.14.3 | The host validates the entire batch, stops on approval, preserves call IDs and validates transformed arguments. A timeout preserves DeadlineExceeded and invokes no handler. |
| `verify-downstream.sh candidate "$FLOWY_DIR"` | Same consumer with local flowy | The two cancellation cases must expose both cancellation and checkpoint failure via errors.Is. Published flowy v0.14.3 lacks the exported sentinel. Its separate test host retains cancellation and checks the original save error. |
| `verify-sdk-consumer.sh v0.17.3` and `verify-generated.sh v0.17.3` | Consumer and generator archives at 7183d58 | Four SDK tests and four SDK demo clients. Nineteen generated package tests after two complete regenerations. |
| `verify-sdk-consumer.sh` and `verify-generated.sh` | Local core and optional modules | SDK fixtures, dispatch and twenty generated package tests. Every generated file must match the checked-in output twice. |
| `host_dispatch_checks.sh` | [Source and tag commands](../examples/host_dispatch/README.md#dependency-matrix) | Published mode uses the example from the requested release. The candidate uses contexty/integration/chat v0.14.0 to preserve raw arguments, profile and required state. Loss of state or a reasoning projection stops continuation. |
| `verify-activity.sh local` and `verify-activity.sh joint "$FLOWY_DIR"` | Host Activity port or flowy/integration/toolsy source with PostgreSQL, both using toolsy filejournal | Five subprocess scenarios per profile. After Finish, one dispatch, one effect, authorized Inspect and no second claim. Missing evidence or revoked access means zero model continuations. A and B need independent signed decisions. Invalid B prevents both dispatches. |

Historical test sources live under [tags](../scripts/testdata/downstream/tags)
as data. Their expectations include failing to preserve identity, continuing
after a pause and unsafe release of provisional text. The
[candidate probes](../scripts/testdata/downstream/candidate) require the opposite
and replace the removed typed execution helper with explicit admission.
The routery owner had no published or local `routery/integration/prompty`
module in this check. The host retains the permit through joined cleanup,
including Close before consumption. Twelve concurrent routes check isolation.
The Activity integration uses local flowy sources. The standalone profile
makes no claim about the availability of a released pair.

| Scenario | Model calls | Reads | Release rule |
|---|---:|---:|---|
| Support success | 2 | 1 | One matching lookup result, order-17 and shipped. The observer sees only a value copy. |
| Support limit 1 | 1 | 1 | Stop before the second model turn. |
| Support cancellation, first-stream interruption or foreign order | 1 | 0 | No result. A complete provisional JSON argument grants no access. |
| Payroll report | 2 | 1 | req-42, four messages and no tools on turn two. Verify wages:oct:r3, −2000 and +3000 kopecks. |
| Wrong month, unauthorized tool, extra call or cancellation before dispatch | 1 | 0 | No report. A missing source row after one read also stops before turn two. |
| Refusal, incomplete response, truncated JSON, wrong sign, wrong reference or late cancellation | 2 | 1 | No report. |
| Known payroll source with missing row | 0 until clarification, then 1 | Host supplies the corrected row | flowy owns the wait. Reject a stale revision or foreign period. One serialized owner consumes the unique thread on success. Zero payroll is present. A provider pause creates no human question. |

These support and report models are in-process invokers with zero physical HTTP
requests. PostgreSQL, the single-owner checkpoint transfer, simulated side
effects and the local SDK servers cover only the stated fixture boundaries.

### Host turn comparison

Run `bash scripts/verify-turns.sh` from the repository root. Each pair uses
the same simulated model, app policy, DTOs and assertions in a clean external
module. No model HTTP requests occur. The clinic deliberately exits with
code 89 after the operation store commits. A new process checks the original
signed approval, current access and independent request and notification
receipts. The signed provider part must survive history storage. The fixture
assumes private local files and one serialized host. Booking policy and
production permissions belong to the application.

| Host | Limit | Run | Continue | Stop |
|---|---:|---|---|---|
| Invoice | 2 | One catalog call, one price read | One structured response with no tools | Release Invoice only for the same SKU and authorized price. Refusal, interruption and a one-cent error yield no invoice. |
| Invoice | 1 | One call, one read | None | Turn limit |
| Invoice | 2 | Canceled after first model call | None | Zero reads |
| Clinic | 1 | One booking proposal, no effects | Cancel or lose the mandatory signature before approval | Zero requests and notifications |
| Clinic | 1 | Wait for approval | Approve, crash after Finish, deliver the same signed decision twice | One request, one notification, waiting for doctor, zero visits and no further model call |
| Clinic | 1 | Same wait | Crash, then hide either receipt | Check both effects and stop for reconciliation |
| Clinic | 1 | Same wait | Crash, then revoke access or alter consent | No status released, no repeated effect |

[Measurement](../scripts/testdata/turns/measure.py) covers nonblank,
noncomment lines starting at the first function of each formatted path
file. It includes braces and local validators. Shared fixture services and
application checks are excluded. Call counts are explicit ToolCall literals.
ID transfers count writes of CallID or ToolCallID and construction of host
identity from a model ID. Stops count explicit non-success return sites
including a durable wait. Each host admits one call, so neither has a tail
to copy. The separate Activity A/B exercise covers a nonempty pending tail.

| Host and path | Lines | Calls assembled | ID transfers | Tail copies | Stop sites |
|---|---:|---:|---:|---:|---:|
| Invoice manual | 48 | 1 | 2 | 0 | 9 |
| Invoice adapter | 38 | 0 | 1 | 0 | 9 |
| Clinic manual | 79 | 1 | 3 | 0 | 16 |
| Clinic adapter | 48 | 0 | 1 | 0 | 11 |

Keep the existing adapters. Both hosts shed manual assembly and projection.
Only Invoice immediately requests another model turn. Clinic correlates
durable attempts and approvals across processes and stops for human review.
A common loop would still need both control flows. These experiments provide
no independent use case or dependency boundary for another module.

### Physical HTTP exchanges

`TestPhysicalExchange` runs real SDK clients against loopback TLS servers
and a separate two-line HTTP Invoker through the same middleware chain.
It counts received requests, including the synthetic host retry. Each case
owns its server. The stream callbacks must begin outside-in, emit exactly
one terminal event and close inside-out. The terminal error must match
Status. Success carries three input tokens and two output tokens. Anthropic
also reports explicit zero cache reads and writes. Length and refusal
withhold completed text. Ollama has no equivalent refusal signal here.

| Consumer | Sync | Buffered | Native | Zero HTTP | One HTTP | Two HTTP |
|---|---:|---:|---:|---:|---:|---:|
| OpenAI Chat | 8 | 9 | 10 | 6 | 18 | 3 |
| Anthropic Messages | 8 | 9 | 10 | 6 | 18 | 3 |
| Gemini | 8 | 9 | 10 | 6 | 18 | 3 |
| Ollama | 7 | 8 | 9 | 6 | 15 | 3 |
| External Invoker | 8 | 9 | 10 | 6 | 18 | 3 |

Cancellation before dispatch and required batch submission on the generation
port make zero requests. Success, refusal where supported, length, broken
input and an unretried 429 make one. Cancellation on first content in both
stream modes and an unknown native frame followed by EOF also make one.
Unknown wire fields may disappear inside an SDK. The assertion covers the
absence of a successful finish. A test-only transport retries exactly once
on a known pre-execution 429. It never retries an emitted fragment.

Dedicated batch tests count a separate operation sequence. OpenAI
`TestBatchesActualSDKFilesReverseCorrelationAndLifecycle` sends six requests
(upload, submit, inspect, cancel and two file reads). Anthropic
`TestMessageBatchesActualSDKReverseOrderLifecycle` and Gemini
`TestActualSDKInlineBatchLifecycleAndCorrelation` each send four. Their
preflight tests reject invalid identity before upload or submission.
Ollama and the line client have no batch port. The signed continuation and
schema tests in the same SDK consumer check original arguments and
unsupported profiles separately. The contexty candidate probe uses the
published chat mapper. It rejects an unknown role and refuses structured
tool data until the application explicitly chooses validated JSON text.

### Fourteen-module inventory

On darwin/arm64 with Go 1.27.5, `make modules`, workspace entries and
module manifests agree. There are 415 require entries and 975 module
selections counted separately across the 14 builds. These include 14 main
modules and 22 local replacements. Compared with the 940 selections
after the initial Go and YAML migration, 76 module paths were added
across the builds, 41 removed and 296 changed version. Each comparison
uses the consuming module and dependency path as a pair.

Build directly from the checked-in manifests. In an isolated Go 1.27.5
checkout, `go work sync` rewrote 27 files. In Gemini it removed four
explicit telemetry minimums and added regexp2 without the checksum
required by the standalone build. After intentional dependency changes,
check `GOWORK=off go list -mod=readonly -m all` in each module and run
`make test` from the repository root.

The update query
`go list -mod=readonly -m -u -json all` found 233 transitive selections
with newer versions and 20 deprecation notices, with zero retractions.
Comparing by exact module path with `go list -deps -test` showed no such
updates or notices in the packages built for this platform. A module can
be selected without providing a compiled package. Keep transitive changes
with the importing dependency. The gcfg pseudo-version is newer than the
latest tag.

All modules passed verification and vet. Workspace vet, workspace build
and two generator comparisons passed. Eleven modules had empty tidy diffs.
For adapter/gemini, examples/basic_chat and examples/git_prompts,
`go mod tidy -diff` returned 1, proposing removal of four indirect minima
and associated sums. Keep the GCP detector v1.39.0, metric exporter v0.63.0,
contrib detector v1.48.0 and otelgrpc v0.73.0 to avoid downgrading the
graph selected by genai. No package import was added to retain a version.
These measurements cover the development modules. Release archives use
their own selection and checksum checks.

### External contract inventory

Both `verify-downstream.sh tags` and `verify-downstream.sh candidate`
run 43 tests and one executable example in the contracts module. Each group
below uses in-process fixtures with **zero model HTTP requests**. The
published baseline uses prompty and ext/otelprompty v0.17.3. The candidate
uses the local modules, including integration/toolsy. Version arrows
describe the two graphs. Report profiles have their own manifests and
their 12 cases are counted separately.

| Probe directory | Cases | Owners and versions | Historical and current checks |
|---|---:|---|---|
| contexty-prompty-probe | 8 | contexty v0.13.4, candidate chat v0.13.4 | Preserve developer, reject unknown roles and unsupported projection, keep opaque state. The candidate tests both safe persistence and read-time cleanup of the second request. |
| guardy-probes | 6 | guardy and jsonschema v0.14.3, candidate downstream v0.14.3 | Verify final schema after mutation and preserve deadline errors. The candidate blocks partial output and handler execution on invalid data. |
| lifecycle-probe | 2 | flowy v0.14.3 and toolsy v0.20.9 → v0.21.0 | Reconcile committed results after lost delivery. Stop at the first pending approval. |
| memory-retrieval-probes | 8 | memy v0.4.2, ragy v0.11.1, contexty v0.13.4, toolsy memory and rag toolkits v0.20.9 → v0.21.0 | Retain scoped bounded retrieval, cancellation, artifact projection and removal. Distinguish rank from observed zero. The host owns materialization and forgetting. |
| probes/observation-evals | 5 + 1 example | metry v0.10.2 → v0.11.0, evaly v0.4.3, routery/ext/otel v0.7.3 | Check shared traces, presence, token budgets, trusted judge instructions and the example run. Preserve unknown usage separately from zero. |
| prompty-toolsy-probe | 9 | toolsy v0.20.9 → v0.21.0, candidate dispatch adapter | The original detects identity and control losses. Require original IDs, full admission before effects and a stop for pause or unmapped failure. |
| routing-flow/probes | 5 | routery v0.7.3 and flowy v0.14.3 | No retry on lazy failure. Keep permits through cleanup, including early Close. Check 12 distinct request and tenant identities in the candidate. |
