# Existing provider exchange fidelity

## Gemini arguments and continuation

The checked generation paths use google.golang.org/genai v1.85.0 through its public GenerateContent/GenerateContentStream APIs. The SDK owns HTTP/SSE decoding; the adapter maps returned DTOs and serializes SDK part representations for scoped continuation. It cannot attest original source spelling, duplicate keys, unknown fields or numeric precision lost during decoding. Part order, count, signature bytes, scope, partial-state completion and canonical binding remain enforced on available SDK representations. Incremental args remain provisional until completion.

Sync, buffered/native streaming, inline/file batch submission and cache creation use public SDK serialization unchanged. No ExtrasRequestProvider repair hook restores native contents, numbers or empty argument objects. Dynamic JSON values can round through float64; SDK encoding can omit an empty args object. Signed caller state that changes numerically through SDK encoding is rejected before IO. Native ResponseJsonSchema/ParametersJsonSchema ports remain supported for their documented structural subset, including supported local references. Numeric constraints can round; final checked validation uses the original exact schema. See [the versioned migration register](official-sdk-migration.md) and [schema contract](schema-data-contract.md).

Finite SDK argument values, including float64, retain only the decoded representation. Signed replay rejects exact persisted values that change through SDK encoding. Unserializable arguments fail explicitly. Caller-provided DTO provenance and runtime callbacks remain host-owned.

Gemini WithResponsePayloadLimit bounds the serialized SDK DTO after SDK decoding and allocation. It does not bound HTTP body reads, SSE lines, original source bytes or SDK allocation. Positive limit overflow retains known usage in a failed usage-only result without content/state; absent counters remain unknown. No source observer or request rewrite is installed.

Gemini typed Schema mapping accepts type/properties/required/items/description and string enum under existing shape constraints. Other typed-schema keywords fail with a JSON pointer rather than disappearing. The separate native JSON Schema ports support their documented subset; neither path promises complete provider schema support.
Managed cache Create/Get/UpdateExpiry/Delete remain explicit scoped provider
operations; renewal workers, recaching, memory storage and retry policy belong to
the host.

Anthropic explicit block-marker mapping retains at most four markers and requires
1h markers before 5m markers, without sorting/repairing caller intent. This agrees
with the [provider caching contract](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)
checked on 2026-10-07. Unsupported required controls fail before dispatch; advisory
controls can be removed with diagnostics. This rule does not imply a cache hit,
host renewal policy or support for all newer provider caching modes.

Ollama ParseStreamChunk is a raw parts-only callback decoder. It does not admit
finish/correlation/lifecycle semantics; use StreamEvents or checked ExecuteStream
for authoritative outcomes and lifecycle ownership.

When a later Gemini/Ollama part fails decoding, already accepted canonical parts remain available together with the error. The partial response has unknown outcome/finish and unavailable continuation; it cannot be treated as successful completion. No automatic retry occurs. Failed or canceled checked streams conservatively mark a retained exchange unavailable for continuation, including malformed whole frames, transport errors, missing finish, conflicting call assembly and consumer stop. Observed finish metadata, when already known, remains evidence rather than a success guarantee. SDK errors before any accepted content or known usage produce no invented partial response. Ollama maps official api.Client callbacks and preserves ordinary reasoning/text and preceding valid calls on downstream argument admission failure; sync and buffered/native parsing publish this prefix without a successful finish. An undecodable SDK frame cannot be salvaged. SDK map decoding can lose duplicate keys and original numeric spelling; the adapter cannot claim duplicate-key rejection before decoding.

Gemini `FunctionResponse.ID` receives the canonical `ToolCallID`. Parallel repeated function names are correlated by distinct native IDs. Duplicate calls/results, changed names, unknown results within supplied call history and ambiguous ID-less/mixed correlation fail instead of guessing. A result-only low-level request can carry explicit native IDs without a preceding call in that request; its earlier provider history is host-owned. No ID is generated from a function name.

Checked execution requires `tools` for call or result history, even without new declarations. It also derives `tool_name_correlation` from ID-less call/result history, even without an explicit requirement. The profile must confirm it and the adapter must implement the native mapping port. Low-level Translate/Execute expose native protocol mechanics and do not provide checked profile admission; hosts choosing them own capability confirmation. Gemini and Ollama retain their native name-preserving mapping ports.

## Reasoning and result semantics

Ollama v0.40.25 continuation maps a contiguous canonical reasoning prefix to `Message.Thinking`. Multiple adjacent reasoning parts concatenate in order. Ordinary text remains in `Content`; subsequent reasoning after another part is explicitly unsupported because one native field cannot preserve that interleaving. The ordinary sync/buffered/native response → wire → next HTTP request paths preserve thinking without automatically logging it. Explicit host capture policies remain independent.

| Existing result path | IsError | Content shapes |
|---|---|---|
| Gemini | Native `error` or `output` response key; native call ID retained | Existing text and supported SDK multimodal result mappings; unsupported forms rejected |
| Anthropic | Existing native `is_error` retained | Existing text/image mappings; other shapes rejected |
| OpenAI Chat | Explicit unsupported error before dispatch | Existing text-only tool result mapping |
| OpenAI Responses | Existing explicit unsupported error | Existing checked result shapes |
| Ollama | Explicit unsupported error before dispatch | Existing text-only results; unsupported multimodal forms rejected |

An error result is never silently encoded as success. Additional provider features require an explicit capability contract. Ollama has no batch path in this library; Gemini's existing inline/file batch parsing uses the same argument contract. No new provider number/state types enter core, and existing incompatible state/wire formats remain rejected.

Protocol references checked against the pinned local SDKs: [Gemini function calling](https://ai.google.dev/gemini-api/docs/function-calling), [Ollama tool calling and follow-up fields](https://docs.ollama.com/capabilities/tool-calling), [Ollama thinking](https://docs.ollama.com/capabilities/thinking). Actual local HTTP/SSE/JSONL fixtures establish serialization conformance; they are not live model capability evidence.

Migration: declare name-correlation support in host profiles for ID-less history. Regenerate provider tests expecting silent IsError loss or SDK number normalization. Use canonical exact args and checked invocation for provider admission; remove legacy repair/fabricated-ID assumptions.

## Ownership and execution lifecycle (task45)

These are target contracts for task45; the remediation acceptance record tracks implementation. Immutable publication boundaries seal JSON-domain maps/slices/bytes and preserve json.Number. Cloning is not a universal Go object-graph copier: cycles and arbitrary mutable struct/port graphs require caller-owned types and ownership policy.

| Surface | Ownership and concurrency contract |
| --- | --- |
| ManifestSnapshot / captured RenderPlan | Captured sources are immutable. Template defaults and returned defensive template clones own independent nested JSON values; construction options reused across templates do not share mutable JSON. Parsed templates can be shared read-only. Concurrent execution requires read-only host funcs/ports. |
| RegistryPlanInput | Binding can borrow caller map/slice values until Plan takes its snapshot. Keep payload immutable from token creation through planning; do not mutate it concurrently. History/compose owned copies do not imply universal payload cloning. |
| PromptExecution, Response, typed recipes/checkpoints, RuntimeOptions | Mutable caller DTOs. Do not mutate during dispatch, cloning or binding; shallow generic Input/LateInput fields do not promise deep copies of arbitrary T. Explicit clone/wire/snapshot boundaries provide only their documented isolation. |
| NewStructuredExecutor | Retained optional serial helper, one logical attempt chain and one provider attempt per call. Private owned execution/scratchpad; ValidationError/ToolCallError may append feedback. Host bounds calls/history, decides retries/backoff, and discards the closure to reset. No concurrent calls or implicit loop/scheduler. |
| Stream | Lazy single-use, one Events consumer. Status returns owned snapshots and concurrent Close requests cancellation. Close is not a join; final status follows unwind. Close before consumption avoids dispatch. |
| Registry/cache and injected ports | Follow the source lifecycle contract. Shared ports must support concurrent invocations; tool registration finishes before invocation. Host callbacks honor cancellation and do not re-enter the same capture session. |

Cancellation is not rollback or proof of remote rejection. Known partial evidence remains available; unknown remote outcome needs host reconciliation before another mutation. Usage unknown differs from known zero. Observer callbacks impose synchronous backpressure; retention limits on observed payloads do not bound SDK/transport allocation or bytes transferred. Error strings can contain legacy structured-output previews/decoder values; capture redaction does not sanitize errors. Hosts must treat errors as sensitive until choosing an explicit redaction policy. Arbitrary host callback panics are not normal provider errors and have no blanket containment promise.

## Canonical source stream event shapes (task45)

A source emits the following event union. It cannot supply Result or StreamTerminal; the lifecycle alone constructs terminal Result. Identity.PartIDs aligns with frame Content, state/annotation indices refer to that frame, and source MessageID is empty. Finalizations refer to previously accepted logical parts. Every nonempty Outcome must be a valid enum on every kind; empty is unobserved except on Finish. Usage is independently validated on every kind. For token accounting a provider supplied by the response is sufficient even without a snapshot. Empty frames preserve it. Diagnostics with a snapshot take precedence over profiles without one. Diagnostics/model metadata remain observed evidence, never profile attestation. ContinuationUnavailable is a monotonic revocation flag: true on an accepted Delta, Finish or metadata Usage is retained; false never restores availability. It can accompany Start metadata too. Invalid event shape cannot install this flag.

| Kind | Before provider finish | After provider finish |
| --- | --- | --- |
| Start | Optional informational event; repetition allowed, not a required phase. Metadata/usage only, no content/state/finalization/part annotations. | Rejected. |
| Delta | Content, associated state/annotations/updates, finalizations and metadata/usage; finish fields can be provisional valid observations. | Rejected. |
| Usage | Metadata/usage and ordered MessageAnnotations; no Content, ProviderState, StateUpdates, Finalizations or Annotations (`[]PartAnnotation`). | Same shape; Outcome/FinishReason must be omitted or exactly repeat the accepted finish fields. |
| Finish | Exactly one, valid nonempty Outcome; may carry final content/state/finalizations/annotations/usage. Establishes immutable Outcome and FinishReason. | Another Finish is rejected. |
| Terminal | Source emission rejected. | Source emission rejected. |

Contradictory trailing finish fields fail atomically with ErrStreamProtocol before metadata/usage from that bad frame is installed. Prior accepted finish, usage and content remain partial evidence, with failed continuation unavailable; no replay and one terminal. Legitimate late MessageAnnotations and usage remain accepted in source order. EOF without Finish is a protocol error. Transport completion with incomplete/refusal/paused/tool_calls outcome does not become successful typed structured output.

A non-nil empty TextPart is a valid no-op fragment for structured parsing, including citation-bearing frames. Nil/non-text fragments remain invalid for a text document. Only finalization classifies the whole empty document as ErrEmptyTextResponse. Item parser limits do not bound total retained response: the stream retains O(total response) data; host cancellation/transport budgets remain explicit.

StreamStructuredOutput accepts at most one StructuredStreamOptions with a positive
MaxObjectBytes. Without options the per-object byte limit is 10 MiB. Explicit zero,
negative limits or multiple options reject before schema/provider work. The limit
is invocation-local; it bounds each parsed object, not total retained document,
whole stream bytes or upstream SDK allocation. No mutable package-wide limit exists.

## Raw and observed ingress boundaries (task45)

Public raw parsers reject untyped nil, typed nil and wrong SDK input types with an invalid-response typed/sentinel error rather than dereferencing them. Raw caller-constructed SDK DTOs have no source-presence attestation; their documented low-level behavior does not replace checked admission. SDK-available consumed text/tool identity/usage fields are validated; public RawJSON/field metadata supports exact checks where available, while Gemini/Ollama DTO losses remain accepted dependency limits; unknown optional fields do not imply exhaustive top-level rejection. Foreign explicit Gemini/Ollama roles fail, omitted roles remain allowed by the agreed DTO contract, and unsupported Ollama images fail rather than disappearing. Sync, buffered and native modes follow the same admissible envelopes while preserving their different lifecycle guarantees.

OpenAI Chat preserves distinct system/developer roles and ordering through the native role mapping, with no model-name-based collapse. Inline PDF uses a filename and reversible application/pdf base64 data URI; unimplemented inline formats fail explicitly. Media fetching/uploading and endpoint capability knowledge remain host-owned. These are wire mapping requirements, not live model certification.

Chat inline audio accepts explicit mp3 (audio/mp3, audio/mpeg) and wav (audio/wav, audio/wave, audio/x-wav) MIME types only. MIME parameters do not change the format; empty, malformed or unsupported MIME types fail before dispatch. The adapter does not guess from bytes or claim codec validation. OpenAI Responses combines system/developer text into its single Instructions field in message order, separated by two newlines; this projection cannot preserve distinct native roles as Chat does.

Part and message metadata use the same nonblank identifier rule: Provider, Codec, annotation Kind and at least one of Model/ModelFamily must contain non-whitespace text. Identifiers are validated without trimming or rewriting their original values. PartIndex is a canonical index in the associated content frame, not a provider block ordinal: a provider text block at ordinal 7 can yield frame Content[0] and therefore PartIndex 0. Finalizations and StateUpdates retain their separate immutable identity/scope checks; they are not arbitrary patches.

Sync, buffered and native terminal capture share a cause classifier. Wrapped cancellation/deadline, schema, parse, capture and protocol causes retain their safe categories. An arbitrary executor error is `operation`; entry into Execute proves only dispatch possibility, not transport IO. Typed URL/network operation errors provide transport evidence. Categories contain no raw error text; safe domain error identity remains available separately; sanitized SDK-origin errors do not retain private provider causes. `AfterDispatch` is independent of category and does not prove a physical attempt or remote rejection.

Structured parser diagnostic suffix remains byte-for-byte bounded to the last 1 KiB, including its legacy sensitive error preview. A fixed ring implements that suffix without copying it per input byte. Anthropic text history accumulates privately until block close, then materializes the complete source once; canonical deltas and citation order are unchanged, and incomplete/private state is never published as verified continuation.

Ollama synchronous Chat requires exactly one response callback with stream=false and done=true. Native finish waits for successful SDK return. When a provider callback cannot be encoded, adapter.RecordProviderChunkEncodingFailure records a missing provider_chunk with kind encoding and AfterDispatch=true. The report remains incomplete. A required failure prevents publication of that frame and preserves the typed capture cause alongside any parse error. Zero or multiple callbacks fail with ErrInvalidResponse rather than fabricating an empty result or replacing earlier evidence with the last frame. Host http.Client redirects/transports can cause multiple physical requests; one explicit Chat operation is not a physical-attempt guarantee.

## Capture callback policy

CaptureSession serializes Emit callbacks with a mutex. Waiting for that mutex is not cancellation-aware; a queued canceled caller can still enter projection before the pre-sink context check. Projectors and sinks honor their context, do not re-enter the session, and bound their own work. Serialization does not impose a memory or latency bound: concurrent callers can queue, and advisory Report.Failures grows per failure. Hosts bound stream duration/event count and discard completed sessions; required capture failures stop their caller. Failure identities remain per event for reconciliation rather than being silently aggregated.

CaptureBinding.MaxBytes validates the final approved payload. It cannot prevent allocation in source serialization, projection, digests or metadata, and does not bound record counts. For example, a host limits an HTTP response body before decoding, selects metadata-only projection, and limits session duration; setting MaxBytes alone is insufficient for those goals. Direct SDK response buffering can still precede observation limits, as documented for each adapter.

Injected capture ports are non-nil concrete implementations. A typed-nil interface is caller misuse; there is no general reflective nil validation or panic containment across these ports. The budgeting estimator has its own explicit invalid-config nil check, which does not expand other port guarantees. CaptureRecordMetadata.Validate checks known usage/outcome/status; SchemaDigests, response/request IDs and names are trusted opaque diagnostic strings. They are neither portable validated schema references nor authorization evidence. The host projector allowlists/redacts them before sink delivery.

Anthropic native thinking_delta and signature_delta are retained privately until
content_block_stop verifies and closes that block. Reasoning therefore appears at
block completion rather than token by token; this latency preserves signed
continuation and does not promise a streaming reasoning UI.

Gemini cache mutation errors deliberately retain only ErrCacheResourceUnknown and
identifiable cancellation, without SDK bodies or raw causes. Unknown means the
remote mutation may have occurred; inspect explicit resource identity rather than
retrying automatically. Safe structured status diagnostics remain a future API
change, not a reason to expose provider text. Usage presence is conservative:
Ollama and Gemini scalar zeros remain unknown without SDK presence metadata. Profiles remain caller-owned
knowledge bound to the actual endpoint/model; raw Translate representability is
separate from checked Preflight admission. Ollama IsError tool results are rejected
because this mapping has no faithful native error-result representation.

Provider response acquisition belongs to official SDKs. Public RawJSON/event metadata may drive canonical validation; no independent body parser or request rewrite restores lost SDK data. Gemini signed parts are SDK representations, with limits in [the migration register](official-sdk-migration.md). Known nonzero usage survives downstream mapping failure even when no content is publishable. SDK-origin errors are sanitized without blanket panic recovery; the genai process logger limitation is explicitly accepted.

An unknown cache handle may retain a valid SDK resource ID with unknown expiration for persistence and explicit Get/Delete reconciliation. Active/expired/deleted handles require expiration evidence; generation reuse always rejects unknown state. Genai successful HTTP status is unknown in DTO-only resource capture; public APIError.Code retains known rejection evidence. Positive DTO-limit failure keeps usage-only failed results rather than discarding counters.


Ordinary Gemini/Ollama tool args serialize finite SDK values, not original wire
numeric spelling or arbitrary precision. Float64 alone is not malformed; invalid
JSON, nonfinite/unsupported values and original-schema mismatch still reject.
OpenAI/Anthropic raw argument JSON stays on the public raw/string path. Signed
Gemini envelopes retain SDK representation, signature association and order through
persistence. Scope/destination/model, expiry and required-state gates remain.
Legacy exact signed state that SDK encoding would change fails ErrProviderState;
obtain fresh provider state with representable domain inputs, without altering
protected state. See [SDK capability contract](sdk-capability-contract.md).

## Synchronous text delivery

`GenerateText`, `ExecuteAsText` and `RenderPlan.ExecuteAsText` share one
delivery check in `Response.CompletedText`. For direct responses, check the
call error first. For streaming, also require successful exhaustion and
`StreamCompleted` before calling `status.Result.CompletedText()`.
After local admission each issues one Execute call. Apply
the first matching row before passing any bytes to an output sink.

| Condition in priority order | Return value |
|---|---|
| Execute returned an error, even with a response | Empty string and the original error |
| Missing response, unrecognized outcome or invalid metadata | Empty string and the error from ValidateResponseMetadata |
| Valid refusal, incomplete response, pause or tool calls | Empty string and *OutcomeError with Outcome and FinishReason, matching ErrResponseOutcome |
| Completed with mixed parts, a nil part or no text | Empty string and ErrNonTextResponse or ErrEmptyTextResponse |
| Completed with plain text | Concatenated text and nil |

A host that needs partial data for diagnostics can call Execute and examine
Response explicitly. StrictText checks the parts alone. Chain middleware
observes the provider exchange before helper validation. Only forward the
helper result to delivery middleware after checking the error.

Run `bash scripts/verify-text-consumer.sh` from the repository root to check
the public signatures and delivery through routery and a permissive guardy
policy in an external module. It resolves published dependencies and uses
a local model fixture. No provider credentials are needed.

## Structured stream document identity

Objects from StreamStructuredOutput are provisional until the iterator
exhausts without error. A break, cancellation or missing Finish confirms
nothing. Keep effects outside the loop. The bytes fed to the incremental
parser, including deferred text and Finish content, must have the same byte
length and SHA-256 digest as the final StrictText document before schema
validation. This compares original bytes, including whitespace and Unicode,
without JSON normalization. A mismatch fails with ErrStreamProtocol and
prevents continuation from the failed exchange. The provider outcome takes
precedence over parsing a refusal. Late usage remains observable.

Ordinary streams may interleave logical parts. The additional identity check
applies to structured decoding, where regrouping parts could change a value.

A provider may first declare a refusal at Finish. After an incremental
JSON error in a delta, stop yielding items and retain the error while
draining to the terminal outcome. A completed document still fails with
the parse error. Missing Finish fails the protocol. Cancellation, transport
failure and exceeding MaxObjectBytes can interrupt the drain. Bound both
duration and total response size at the host.

When a provisional outcome pauses delivery, the parser still counts
object bytes. It holds complete raw objects until a successful Finish
permits DTO decoding. An unmarked delta may already have invoked the
application decoder. Keep decoding and Validate free of external effects.
A later refusal overrides a provisional validation error. Malformed JSON
at Finish still allows trailing accounting. A domain rejection during
completed Finish cancels the producer immediately, so only already
observed usage is available in that case.

The structured iterator checks cancellation before each DTO decode, domain validation, provisional delivery and schema or application finalizer. Cancellation cannot interrupt a host callback already in progress. The adapter also checks cancellation before validating each tool call. After a clean Finish and EOF, tool arguments still undergo prepared validation when the structured iterator cannot return a DTO. Argument validation never executes a tool. If a buffered response is canceled during local validation before the frame is delivered, the stream retains valid usage and its presence flags without installing the response content. This requires the same frame shape, identity, provider state, annotation and usage checks as ordinary accumulation. A rejected frame contributes no counters.

A voluntary break releases the producer while keeping the invocation
context alive for terminal capture. The stop reason is consumer_stop.
A failed or canceled stream cannot supply continuation history, even
if only annotations or no output at all were received.

A rejected DTO stops further application decoding. The parser continues
checking object boundaries and sizes in the same frame and subsequent
deltas while the array structure is readable. After a framing error the
parser cannot locate new elements reliably. Only the host's response
budget and deadline bound the remaining drain.

A malformed suffix cannot mask an earlier typed decoder error. Use
errors.As to inspect the original cause. If the first domain rejection
arises during a completed Finish, cancellation takes effect even when
the same frame also contains a malformed suffix.

Check text fragments in arrival order, even within a mixed frame.
A non-text part prevents acceptance. A later non-text part cannot hide
an earlier size violation. After a fully scanned Completed finish, the stream still checks the document bytes if recording, transport or consumption stops before normal closeout. This preserves parser and DTO errors without invoking ValidateJSON or the application finalizer on a failed stream. For fully scanned text, a failed DTO check
and a document mismatch can coexist. Use errors.Is(err, ErrStreamProtocol)
independently of errors.As for the domain error. The direct marker from document comparison precedes caller-owned errors, including recording failures. This order does not apply to arbitrary protocol errors wrapped by a host. The adapter validates the same bytes for TextPart and non-nil *TextPart. Its schema check skips reasoning values and non-nil reasoning pointers. Strict text extraction still rejects mixed content.

After a JSON framing error, keep hashing the remaining text in arrival
order without restarting decoding. At completion, compare the full text
even if the parser could not consume it. Bad JSON alone does not imply
that parts were reordered.

After a DTO rejection, syntax checks on subsequent complete objects use
their original bytes. They preserve the first syntax error without
invoking application decoding again, even when regrouping would have
produced valid JSON.

A syntax error raised inside Validate can refer to a nested application
field. It does not establish a syntax error in the outer stream. The
parser checks deferred objects in arrival order before application decoding.

## OpenAI Responses output and replay

Create, stream completion and Get project the same ordered output. A successful
text turn needs exactly one completed assistant message without a phase, or
exactly one completed `final_answer` after zero or more `commentary` messages.
Only the selected message supplies text and citation indices for the result
and original output schema. A tool turn can include commentary and carries
function calls as its own outcome. Refusal and interruption take precedence.
Unknown, mixed, repeated or missing final phases cannot confirm an answer.
An HTTP success or a parsable commentary document proves no such result.

SSE binds item ID, output and content indices, kind and phase at addition.
Deltas must agree with done records and the terminal output. Commentary stays
out of public text deltas. A failed stream does not authorize local replay.
For stateless continuation preserve the required scoped
`openai.responses.output_order.v2` annotation with the assistant message.
It binds the response ID, account reference, exact profile, schema binding
and source order. Public entries retain native messages, citations and search
records. Private entries reference canonical part indices with opaque state.
Missing state, altered associations or foreign bindings fail before dispatch.
Server continuation uses the independently verified Previous handle without
reconstructing local history. Old flat histories cannot establish phases.

The response-level text object configures formatting. Only output_text
parts supply answer bytes. A completed response cannot also carry a
non-null error or incomplete_details. Search records retain output order
across concurrent completion. Reasoning summary boundaries and finished
search status must agree with the corresponding SSE evidence. Provisional
encrypted content and search action fields can be incomplete on addition.
The checked done item and terminal response supply replay evidence.

OpenAI checks decoded status strings. A completed response with a non-null
error or incomplete_details cannot authorize Previous. Item IDs with leading
or trailing whitespace are invalid. Citation offsets count Unicode code points
in the annotated text part. URL citations require absolute URIs. In Chat,
Batch and Responses a fractional token counter fails with ErrUsage without
discarding independently observed integers, including explicit zero.

Consumed response keys such as phase and id require the exact documented
spelling. Independent extensions are retained. response.created starts with
no output. A response.in_progress update may omit output or repeat the current
ordered snapshot, with each record matching its added or done event. A changed
record, omission from a supplied array or unannounced insertion fails the
stream. An unresolved function call prevents a completed binding even when
another item supplies a refusal. Preserve the provider ID for explicit Get.

An invalid output projection, including malformed hosted results, cannot
authorize Previous. Keep the resource ID for a separately authorized Get.
A verified refusal remains observable on a conflicting done or terminal
record. The stream still reports the protocol error.

Responses defers a successful Finish and its remote continuation binding
until the SDK stream ends cleanly. A second terminal record is a protocol
error. Canceling while processing the order manifest leaves the response
ID available for Get without authorizing Previous. Create and Get likewise
withhold completion on failure of the original output schema.

### Explicit long output

With transport retries and redirects disabled by the host, a GenerateContent
call (including buffered or native streaming) makes one model request.
CONTINUATION means incomplete. Never execute tools or append this prefix to
chat. To opt in, use Adapter.Start with an account binding, expiry, step limit
and a budget reservation callback. After the call or stream terminates,
obtain Step.Continuation and explicitly call Adapter.Resume with the same
account and handle. Invoke each step once on the same immutable adapter and
execution, with the same profile, mode, model, schema and output limit.
Use ordinary Invoker middleware around each step. The host must keep the
client, credentials, transport and runtime policies stable for the run.

The handle is process-local and single-use. No persistence, wire export,
capture or recovery from thought signatures is supported. Discard old
incomplete output without a handle. Restart only with fresh authorization.
Each resumed result replaces the previous preview, including streamed
content. Validate the complete document once. Usage snapshots within one
exchange are cumulative. Only counters known on every exchange have an
exact total. Reserve the worst-case cost before sending even if previous
usage is unknown. Local SDK fixtures do not establish provider availability.

The opt-in API handles long text and reasoning prefixes, including signed
empty parts. Incomplete tools or media, prompt feedback, failed capture,
cancellation, missing EOF, missing terminal token, a previously consumed
token and exhausted limits provide no usable next step. Intermediate SDK
checkpoints cannot authorize replay of later content. A schema-bound prefix
may carry OutcomeError. Inspect Step.Continuation only after consuming the
stream or receiving the sync result. A failed or stopped stream cannot be
used for history. Final tools still require normal admission.

GenerationLimits.MaxSteps includes the initial exchange. ExpiresAt is a
host deadline, with no guarantee that the service will accept a token for
that long. Reserve must cover one physical exchange, including input, output,
thinking and any side costs. Consumption is atomic before the callback.
Cancellation or budget denial does not refund or restore a handle. Reuse
the original validator and exact request. The adapter injects the token into
a private SDK configuration after translated-request capture and removes
it from candidate DTOs before response capture. Inline and file Batch
results also omit candidate tokens and cannot be resumed. The host must
disable raw transport logs, isolate SDK process logs, and protect captures
and signatures as sensitive application data.

A continuation response supplies the next suffix. Equal text in two suffixes
can be legitimate. Each step returns one accumulated preview and preserves
part boundaries. Citation offsets are interpreted as hop-local UTF-8 bytes
of visible text. Grounding chunk and part indices are rebased separately.
Grounding uses SDK part positions, including omitted empty placeholders.
PartState uses canonical positions. Every checkpoint, including a provisional
one, contributes a digest. A repeated token within or across requests
blocks the next exchange.
Provider captures describe the current exchange. Canonical captures include
the accumulated preview. Counters are per-request cumulative snapshots.
Only Known can authorize exact accounting. A missing field on any request
precludes an exact sum for that field. Never add successive previews.

Native FINISH_REASON_UNSPECIFIED remains provisional. A subsequent terminal
checkpoint must identify the same candidate (index zero). Contradictory
prompt blocking and candidate content fail admission. Failure of even an
optional capture stage prevents exporting a new handle. Cancellation before
reservation leaves the old handle unused, but the Step itself cannot be used
twice. An explicit new Resume is required. After reservation a failed
dispatch consumes the handle. The deadline controls dispatch, not the
duration of the HTTP flight. Use context deadlines for the latter.
A failed suffix with counters still contributes to the aggregate usage.

Only explicitly enabled Vertex native streams can return incremental function
arguments. Reject unsolicited fragments on either backend. SDK server tool
calls and tool responses do not map to signed empty parts. A failed native
suffix retains the accepted prefix, including on metadata offset overflow.
Copies of Continuation share only the private consumption state. Replacing
a returned wrapper cannot replace the token held by the step.

In an explicit run, citation boundaries must lie on UTF-8 boundaries in
visible text already received in the current exchange. A token is valid
only on a provisional checkpoint or CONTINUATION, never with STOP or
tool completion. Reject duplicate full calls with the same native ID across
events. An empty partialArgs array exposed by the SDK is still a fragment.
A full args map, even empty, conflicts with an incremental call. Check the
SDK field before serialization, including on the closing frame.

After a dispatched Resume, an SDK rejection or decoding failure leaves the
previous text as a failed preview. The absent sync DTO is represented by
JSON null for semantic capture. Usage lacking evidence for the latest hop
retains earlier counts as estimates outside Known. Stream accumulation
preserves nonzero cumulative estimates. Deltas added to an estimate cannot
make it exact. A later exact cumulative counter replaces the estimate.

A continuation with only usage is still a metered exchange. A checkpoint
after a terminal event is invalid even without text. Inline and file Batch
check candidate finish/token consistency before admitting tools. Neither
a successful job status nor credential redaction implies item success.

If cancellation interrupts a dispatched resumed stream before the preview
can be delivered, the final status retains the **previously accepted**
prefix and estimated usage. The SDK-free StreamOption
`WithStreamFailurePrefix` binds a lazy callback before consumption. It runs
on cancellation after the source exits and before terminal capture, when
no output was accepted. Return nil before dispatch. Otherwise return an
isolated StreamDelta or StreamUsage with its prior identity and no finish,
result, finalizations or state updates. It must never include data from the
canceled exchange. It cannot create success, known usage or reusable state.
No additional data event is emitted on a canceled context.

## Logical telemetry boundary

The [exclusive field list and dashboard migration](../ext/otelprompty/README.md#default-span-fields)
are part of this contract. Operation, logical scope, outcome, stream mode/state,
resource kind/status and error.type are bounded strings. Use gen_ai.operation.name
for generation and fetch, prompty.operation.name otherwise. Token counts and
resource size are int64 tokens. Report generation counters only when Known,
including zero. Do not sum included subsets, retrievals or cumulative frames.
For Gemini, the candidate count excludes thoughts. Combine the two when
both are known on a profiled response. Subtract that sum from a complete
provider total to account for tool prompts. Without known thoughts, require
prompt plus candidates to exhaust the total. Omit ambiguous or inconsistent
inclusive counts instead of forwarding an invalid breakdown. The response
retains the original provider fields. Check partial counters against a known
overall total too. For an unknown input, bound it below by the larger known cache bucket. For an unknown output, use known reasoning as its lower bound. If these minima and the observed opposite side exceed total, omit both inclusive counts. Unprofiled partial cumulative snapshots cannot establish
inclusive positive counts. Omit those and retain known zeros.
Capture and tracing use the same test for network operations. Capture records transport and tracing uses transport_failure for a typed DNS error, net.OpError or URL operation other than parsing. Local URL or CIDR parsing and filesystem errors alone do not establish transport. For the same error tree, cancellation comes first, then capture errors, schema decoding or mismatch, stream protocol, and network evidence. Independent network failure outranks a provider outcome, usage error or local preparation failure. Terminal capture describes the source before its own write. Tracing also observes a failure of that write. A buffered adapter passes the available frame and its earlier failure into the stream together. If canonical recording or another frame check fails, the terminal result retains both causes. A consumer break retains them in Status. Synchronous parser failures, including missing responses, follow the same precedence. A previous required recording failure remains visible even when parsing or validation fails. A pure refusal or incomplete cause must match the response on every branch, regardless of wrapper count. This classification cannot establish physical dispatch.
The only projection failure flag is prompty.projection.failed (bool).
Sync and resource spans end on return or panic. Native and buffered streams
start on consumption and finish once after finalization with the last known
usage, including on failure. Refusal, incomplete, consumer stop and explicit
close leave span status unset. Other errors use Error and a fixed category.
Before dispatch, between items and finalizers, and after a yield, stream contexts poll their parents and forward cancellation even if notification is delayed. StreamStructuredOutput checks both its input context and the context supplied by the invoker, including middleware timeouts. If both contexts are canceled, errors.Is can find each cause in the terminal error and Status.Err. Cancellation during buffered response validation retains the verified diagnostics needed to interpret usage without accepting content or outcome. At terminal commit the stream checks the original parent even if its cancellation has yet to reach the child. Tracing inspects independent causes under a single recovery boundary. A panic in host error hooks falls back to operation_failure and leaves the original
cause accessible. After an inspection panic in the adapter, tracing uses the recorded failure without consulting the same hooks again, including through middleware using %w or errors.Join. A failed cancellation check during stream finalization preserves the
failure and terminal event. Cancellation and Close take precedence at the terminal commit,
including during error inspection. Tracing uses this final stop decision without inspecting causes again. A panic inspecting a returned error
falls back to the operation category for capture. The stream classifies source cancellation before terminal capture. The stream retains each matched cancellation sentinel independently of the validator error that matched it. Independent recording failures with working error hooks precede validator errors even when a validator signaled cancellation. This ordering also applies when a validator hook fails only on a later diagnostic target. This preserves access to CaptureError and independent sink causes when the provider response, frame and terminal writes fail separately, even after a consumer break. Use errors.Is and errors.As on the terminal error and on the source error passed to WithStreamCaptureObserver. The stream isolates each independent failure so a panic in one branch does not prevent a match in another. Each tool argument validation is independent, including in buffered mode. Two calls returning the same error instance produce two separate checks. A failed inspection is remembered for that occurrence. A terminal recording deadline cancels the stream even when lifecycle binding fails before dispatch. Isolation also covers a later JSON syntax or framing error, a rejected failure prefix or capture report, and the cancellation cause supplied during terminal capture. Direct traversal of private wrappers is unsupported. Hosts remain responsible for providing nonpanicking error methods. Recording failures are assessed separately. RemoteResult panics
end the span with caller_panic and propagate without exporting panic text. Even after cancellation, Close or consumer stop, this failure sets Error. The handle keeps its stop reason and the span retains the terminal state and observed usage.
Keep provider/model/finish strings, exception text, arguments and content
out of default export. A raw parser error can contain the tail of a response.
Explicit projection, capture and HTTP instrumentation each need their own
redaction policy. The host owns SDK Resource (1.45.0 on SDK 1.48), the metry
GenAI Development scope uses 0.1.0-dev. A borrowed tracer retains its scope.

For a direct `ValidationError` or `ToolCallError` without a synchronous response,
`WithTracing` records `operation_failure`. Step inspects the cause first to
decide whether another attempt is allowed. A custom projection that inspects
caller-owned error methods must keep them free of side effects.
