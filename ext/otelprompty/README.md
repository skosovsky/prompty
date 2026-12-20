# Logical operation tracing

`WithTracing` wraps a checked Invoker. Configure `WithTracerProvider(provider)` or
`WithTracer(tracer)` with caller-owned OTel instances; no process-wide singleton
is required. `WithTracerName` chooses the instrumentation name. With no injected
tracer/provider, the existing OTel global provider is used. OTel stays in this
extension module; core DTOs have no telemetry dependency.

Tracing retains the shared ToolScope validation as defense in depth before
delegation, in sync and stream modes. It validates the same portable scope contract
as checked execution, without authenticating scope or defining an alternate policy.

## Contract and conventions

The shared profile and Resource belong to metry. This extension uses the
[GenAI Development subset](https://github.com/open-telemetry/semantic-conventions-genai/tree/d0e74ba6c48bcc4ded473b1828a8212f06b23753)
pinned by metry v0.11.0. Scopes created here declare
`https://opentelemetry.io/schemas/semconv-genai-dev/0.1.0-dev`. A tracer
passed directly keeps its original scope. The host supplies the Resource.
Do not merge a hard-coded 1.43.0 Resource with SDK 1.48 (1.45.0).
The extension imports neither metry nor the SDK at runtime.

### Default span fields

| Key | OTel type | Meaning |
|---|---|---|
| `gen_ai.operation.name` | string | generate_content or fetch_response |
| `prompty.operation.name` | string | Only operations without a standard mapping, such as batch.get, cache.delete and response.cancel |
| `prompty.operation.scope` | string | logical |
| `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, `prompty.usage.total_tokens` | int64 | Reported token counts |
| `gen_ai.usage.cache_read.input_tokens`, `gen_ai.usage.cache_write.input_tokens`, `gen_ai.usage.reasoning.output_tokens` | int64 | Included components, in tokens |
| `prompty.outcome` | string | Validated generation outcome |
| `prompty.stream.mode`, `prompty.stream.state` | string | Defined stream enums |
| `prompty.resource.kind`, `prompty.resource.status` | string | Resource type and its own declared state |
| `prompty.resource.token_count` | int64 | Known cache size in tokens |
| `error.type` | string | Bounded category on returned errors or panic |
| `prompty.projection.failed` | bool | Only on a host projection panic |

The operation key is exclusive. Span names contain only the operation.
Only counters in Usage.Known are emitted. Missing is unknown, zero is a
measurement. Do not add components to inclusive totals or sum cumulative
frames. The [Gemini SDK](https://pkg.go.dev/google.golang.org/genai@v1.85.0#GenerateContentResponseUsageMetadata)
reports disjoint candidates and thoughts. With a Gemini response profile,
the extension combines known candidates and thoughts once. With all primary
counts known, total minus that output includes tool-use prompts. Without a
thought count, use the pair only if prompt and candidates exhaust the total.
The original Usage remains unchanged. Other profiles must supply inclusive
counts. Anthropic already includes known cache buckets. No provider is
inferred from a request override or a raw response.

A contradictory total without an applicable conversion suppresses the
input/output pair. An oversized component suppresses its enclosing count.
An input or output exceeding a known overall total is contradictory
even for partial data. If only one side is available, reserve at least the larger known cache bucket for missing input or the known reasoning count for missing output. Omit the pair if it cannot fit the total. For an unprofiled partial cumulative snapshot,
positive input/output may exclude tool prompts or thoughts and are omitted.
An explicit zero remains known. Positive reasoning without a profile or
complete primary data can make the output ambiguous. Independent known components
and the reported overall total remain available. A host mapping raw DTOs
must apply provider-specific normalization before reconciling a budget.
The host owns units and prices. No cost, token histogram or duration metric is emitted.
For the same final input/output snapshots a ten-token reservation retains
10 for partial data, 0 for 0+0 and 5 for 2+3 under the test policy. Map
outcomes explicitly to application status. Never cast them to metry status.

A span represents one caller-visible logical operation, not an HTTP attempt.
Nested SDK transport spans remain separate. The extension observes no retry count
and exports no token metrics of its own. Applying the same middleware twice is
caller instrumentation twice; wrap each port once to avoid duplicate observations.

Sync responses are recorded even when returned with capture/schema/other errors.
Machine categories distinguish preflight, schema/capture, transport where known,
provider control outcomes and interruption. Both terminal capture and tracing recognize the same network evidence. For transport, look for net.DNSError, net.OpError or url.Error with a nonempty operation other than parse. Local parsing and filesystem errors alone are insufficient. For finite error trees, cancellation takes priority, followed by capture, schema, stream protocol and transport. Independent network evidence precedes provider outcomes, usage, preflight and other local errors in a join. Buffered frame recording failures preserve an earlier parser or provider capture failure, including cancellation. Terminal capture cannot see the failure of its own write. It includes earlier required capture failures even on a parse error. A pure matching refusal or incomplete error retains its category through any finite number of wrappers. Unclassified errors stay operation
failures: no fabricated transport/dispatch evidence. Refusal/incomplete/paused
metadata does not become a network error automatically. Default span status and
attributes use categories, never arbitrary `error.Error()` text.

Synchronous invocation and resource wrappers, including RemoteResult during
stream closeout, end their logical span on caller-port
panic and re-panic with the original value. They record only the safe category
`caller_panic`, with no panic payload. If RemoteResult panics after cancellation, Close or consumer stop, the span records Error and caller_panic. The stream retains its original state, stop reason and usage. This cleanup is not error-return recovery;
SDK exporters must return normally. A host projection panic discards its additions,
sets prompty.projection.failed and preserves the operation result or panic.
For custom invokers supply Diagnostics.Profile.Provider on the response or a stream frame. Token accounting works without a snapshot. Diagnostics with a snapshot take precedence. Cancellation in buffered validation retains the response profile for token accounting. For example, 4 Gemini candidate tokens and 5 thought tokens still give 9 output tokens. Tracing stops inspection at the first panic, including within independently reported failures. It checks internal failure markers without calling host As methods. A panic in a host error classification hook yields operation_failure without
an exception event. A canceled stream supplies its final stop reason directly, even when capture triggered cancellation. The original cause stays accessible. Tracing honors an adapter inspection failure without repeating the failed classification, including under %w and errors.Join. Span status is Unset for provider refusal/incomplete, consumer stop and
explicit close. Other errors set Error and a bounded description. Without
an error, read prompty.outcome and stream state directly.

## Lazy streaming

The observer attaches to the original stream handle through `ObserveLifecycle`.
Span creation occurs at consumption, and closeout ends it once. Unused handles and
Close before consumption create no fictitious provider duration. Consumer stop,
Close during reading and parent cancellation retain available output/usage/model
and have distinct `StreamStatus.StopReason` metadata. Close after terminal keeps
final status immutable. No producer goroutine or second Events loop is added.

A RemoteResponseStreamer must transfer a fresh lazy handle whose lifecycle can
accept observation. If registration fails on an already consumed/malformed handle,
the wrapper closes that transferred original to cancel owned work, returns a fresh
failure stream and preserves RemoteResult for reconciliation. It never starts a
second provider iterator or rewrites the original terminal status. Sharing that
same handle with another consumer violates the port contract; the caller owns
reconciliation of any operation already started by such a malformed port.

## Explicit resource operations

`WrapRemoteResponses` observes Create/Get/Cancel; `WrapResponseStreaming` observes
native foreground CreateStream. `WrapBatch` observes Submit/Get/Cancel/Results;
`WrapCache` observes Create/Get/UpdateExpiry/Delete. These wrappers implement the
original ports and return original results/errors. They do not expose an optional
port that the caller did not provide or add polls, retries and automatic resume.

Generation usage is recorded on explicit Responses Create/stream operations.
Get/Cancel keep model and finish for projection and report outcome alongside resource
metadata, without generation token attributes. Batch/cache record job/resource
metadata, not generation token attributes. Fetching the same result again therefore does
not count its model usage again. Batch job state differs from per-item outcome;
cache `TokenCount` is resource size, not invocation billing. Item results and raw
resource observations are available to explicit host projection; no item execution
or synthetic generation spans are invented from a downloaded file.

## Privacy and projection

Default tracing omits prompts, prompt IDs, tools/arguments/results, reasoning,
opaque state, credentials, request URLs, account refs, resource IDs and raw error
text. It does not claim to be a general secret scanner. Host owns exporter,
projection policy and retention. Provider, request and response model and
finish reasons are untrusted strings available only to explicit projection.
Parser errors can include a tail of the raw provider response. Do not log,
record as an exception or forward their text. Capture is a separate host
sink. Select metadata only and redact before enabling any payload capture.
Configure HTTP instrumentation independently. With otelhttp 0.73 use a
query-filtering handler such as metry v0.11.0 and verify every exporter.

`WithProjection(func(ctx context.Context, observation Observation)
[]attribute.KeyValue)` explicitly selects/redacts additions. Observation includes
owned execution/response/resource metadata and the error for caller classification.
The error preserves its identity; host projections must not mutate error objects.
Returned attributes are exported as supplied. The extension does not auto-record
payloads or exception events; a projection can intentionally export sensitive data
and must be reviewed by the host. Projection cannot mutate original results via
its owned snapshot. See in-memory exporter tests and runnable Examples.

### Module graph

Gemini v1.85.0 brings cloud.google.com/go and gRPC. Their module graphs
still refer to the deprecated GCP detector and metric exporter. This
release pins the selected modules at v1.39.0 and v0.63.0, respectively,
and the contrib detector at v1.48.0. The adapter and examples do not
import those packages. The SDK owners must move actual imports to
contrib/detectors/gcp and an OTLP metric exporter. The HTTP and gRPC
instrumentations select v0.73.0 in the Anthropic, Gemini, basic_chat
and git_prompts graphs. Some selections only affect the module graph.
A later go mod tidy can prune these indirect requirements. After editing
dependencies verify the selected versions with GOWORK=off go list -m all
in each affected module.

## Migration

Switch queries at deployment. Keep old data in its original time window.
For example, replace the operation and failure grouping in a SQL view
with a string map named attrs.

```sql
SELECT COALESCE(NULLIF(attrs['gen_ai.operation.name'], ''),
                attrs['prompty.operation.name']) AS operation,
       attrs['error.type'] AS failure, count(*)
FROM spans WHERE attrs['prompty.operation.scope'] = 'logical'
GROUP BY operation, failure
```

Replace response.get with fetch_response and prompty.error.category with
error.type for failures. Count control outcomes via prompty.outcome and
stream interruptions via prompty.stream.state. Remove grouping by model,
provider or finish unless the host projects approved values. Under the
shared profile tool arguments and results are maps, message collections
are arrays of maps. Previously serialized strings must be queried separately.
This extension omits both by default. Split metry input/output token
histograms and keep seconds, tokens and currency in separate panels.
Use metry v0.11.0 with SDK 1.48 and HTTP 0.73. The earlier metry v0.10.2
plus SDK 1.48 fails Resource creation, and HTTP 0.73 can expose url.query
under the old handler. Never use go.work to mask that conflict.

Legacy `prompty.prompt_id`, `prompty.model`, `prompty.tokens_total` and raw exception
message/status export have been replaced by the pinned attributes and safe
categories. Update dashboards explicitly; no compatibility aliases are emitted.
`RemoteResponseStream` now exposes lifecycle observation, and portable responses
carry optional observed model. For the other breaking changes see the root
[migration guide](../../docs/migration.md) and [capability matrix](../../docs/provider-capability-matrix.md).

For a direct `ValidationError` or `ToolCallError` without a synchronous response,
`WithTracing` records `operation_failure`. Step inspects the cause first to
decide whether another attempt is allowed. A custom projection that inspects
caller-owned error methods must keep them free of side effects.
