# Caller-owned full dispatch

This optional module runs without credentials or paid requests. It imports the
real tool executor, semantic context and resource lifetime consumers. Core has
no dependency on them. See [the contract](../../docs/host-tool-dispatch.md).

From the repository root, run the offline demo using the declared workspace:

```sh
go run ./examples/host_dispatch/cmd/demo
```

It makes a checked SDK request to a local HTTP fixture, stores/restores the full
response through a registered opaque context codec, admits the whole tool batch,
passes native IDs/raw JSON to the real caller session and sends the correlated
results in the next checked request. The exact integer is retained as raw JSON.

The [dispatch bridge](../../integration/toolsy/README.md) owns admission and
the in-memory cursor. This example owns the independent grant, registry lifetime,
host identities, input extractor, context codecs and next provider request.
A pending approval stops the batch. Retain the cause and reconcile outstanding
effects before any further action. The demo has no persistent approval service.

Business errors require explicit opt-in, the outermost dispatch.MapBusinessErrors middleware, the dispatch.ObserveExecution after hook and a provider that preserves IsError.
The OpenAI Chat test verifies rejection before HTTP. Host controls, effects and
progress never become model text.

`SaveResponse`/`RestoreResponse` implement an opaque storage profile preserving
all canonical wire fields. It is not a semantic budgeting adapter; the host
retains preceding history separately. For semantic history create a
`chat.NewMapper(destination)` for the authorized endpoint, provider and model.
Use `ImportHistory` with ordered `chat.Record` values and stable host IDs.
Keep the returned `HistoryProof` (destination, required state IDs and SHA-256 digest)
in the trusted host checkpoint, separately from the exact ordered messages.
Verify before trimming or editing. Import an intentionally changed segment
again only from trusted originals after checking its required state. Use
`contexty.MessageCodec{Extensions: mapper.Codec.Extensions}` for persistence
and `ExportHistory` with the same mapper and proof before sending.
Contexty v0.14.0 requires a matching result for every tool call at export.
Keep pending calls in the host checkpoint until their results are available.
The chat adapter owns metadata and exact argument strings. This host admits
text, images and tool exchanges. It rejects ambiguous image sources and
reasoning projections. See [the round trips and rejection cases](checkpoint_test.go).

For streaming, create `OwnStream`, run `Consume` on your chosen caller goroutine,
and close the stream from callbacks. `Lifetime.Close` cancels and joins only from
outside consumption. Even a closed-before-start handle is consumed once so its
completion signal closes. It starts no goroutine itself. Retain resource permits
until the joining cleanup finishes.

## Dependency matrix

From the repository root, run the standalone example without sibling checkouts.

```sh
(cd examples/host_dispatch && GOWORK=off go run ./cmd/demo)
```

The following cross-repository checks are optional. Set TOOLSY_DIR, CONTEXTY_DIR
and ROUTERY_DIR to the corresponding checkout paths for local mode.
Each consumer runs the tests shipped with its own revision.

```sh
scripts/host_dispatch_checks.sh local \
  --source "toolsy=$TOOLSY_DIR" --source "contexty=$CONTEXTY_DIR" --source "routery=$ROUTERY_DIR" \
  --run --report /tmp/host-local.log
# After publication or with verified local module archives
scripts/host_dispatch_checks.sh published --ref v0.18.0 --run --report /tmp/host-published.log
```

Both modes use a temporary module with `GOWORK=off`. Local mode replaces the
root, OpenAI, dispatch, toolsy, contexty, contexty/integration/chat and routery
with explicit source directories. Published mode downloads the example module
for the requested tag, checks its pinned imports without replacements and fills
missing checksums in the copy. Use `--ref v0.17.3` for the historical example,
which predates the dispatch module.
The separate `host-dispatch.yml` CI workflow runs local mode on main and pull requests, and both modes on root release tags. Source checkouts
are pinned to the commits behind the declared external consumer releases.
Source mode also accepts
current local working trees and records their HEAD and resolved module paths;
passing those trees does not prove that remote default branches pass.

Both modes run `-race -count=1`, lint and optionally the demo, and record actual
module refs and commands in a text log (`--report`). Neither mode edits your
go.mod/workspace files. Published mode rejects replacements anywhere in the
resolved dependency graph. Tag-triggered CI checks that exact release. During development the example uses v0.0.0 with a relative replace for the new dispatch module.

The [external Activity consumer](../../scripts/testdata/activity) runs with
`scripts/verify-activity.sh local`. To exercise the joint workflow, use
`scripts/verify-activity.sh joint "$FLOWY_DIR"` with a compatible checkout containing
the approval recovery example, Docker and a local `postgres:16.16-alpine`
image. The script creates a disposable loopback-only database. The fixture
reuses the workflow's signed decision and wait implementation. Each worker
registers one tool. The no-grant preparation obtains a challenge and stops
before any effect. Only the approved Activity can dispatch. A lost delivery
resumes through authorized receipt inspection. An unknown receipt blocks
continuation. The model endpoint in this test is a local assertion on the
ordered results. Neither profile tests a production service.

Offline fixtures establish contracts, not live model support, signatures,
production storage durability, authenticated approvals or remote rollback.

## Restart a stopped batch

Run `(cd examples/host_dispatch && go test -race -count=1 -run '^TestRecoveryAcrossProcesses$' -v .)`
from the repository root on macOS or Linux. The first model call uses the
OpenAI client against local TLS. A child process opens the private file journal,
reaches approval for A and exits. Fresh workers race to deliver the same
decision through separate workers and through a shared host. The latter
keeps pending bindings by attempt for the life of one delivery group. Only
the winner issues the toolsy grant. B checks its own access
and the receipt for A. The other cases race a separate decision for B or
lose delivery after toolsy commits A or B. The final case loses the acknowledgment
of the completed checkpoint. A separate owner reservation under the completion
ID prevents a second send even when two readers recover identical history.
The second HTTP request contains the original assistant and both tool results.

The directory, decision issuer and fixed account belong to the fixture.
The host compares the previous head under a directory lock and publishes
a new owner record by rename. Abandoned locks require manual inspection.
The single effect per operation holds for these injected failures and this
local journal. The append to the effects file and the operation commit are
separate writes. A crash between them requires reconciliation with the
external system. See [migration](../../docs/migration.md#unfinished-host-actions).
