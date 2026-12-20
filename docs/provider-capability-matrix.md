# Provider capability matrix

This is the current implementation map, including accepted tasks38–43. It is not a
model catalogue or live account certification. SDK versions below are pinned in
the adapter modules. The evidence column links implementation and offline fixtures;
fixtures exercise serialization, local admission and protocol interpretation.

**Implemented** means a port exists; a caller-owned profile must still confirm the
exact provider, actual endpoint, effective model, MIME types, settings and feature
combinations. **Unknown** means that knowledge is absent. **Unsupported** means the
mapping/port is absent or the declared profile rejects it. Neither may be promoted
to support by a model name, SDK field, profile override or silent fallback.

Checked generation uses `adapter.NewClient`/`NewRuntimeClient`; separate Responses,
batch and resource managers perform their own operation admission. Raw
Translate/SDK Execute/ParseResponse does not provide the complete checked
profile/schema lifecycle. Some raw mappers reject impossible contracts themselves;
that does not confer the guarantees of the checked path. Explicit `StreamBuffered`
uses synchronous execution; it never satisfies `native_stream`. No port implements
agent loops, model discovery, automatic resume/polling or host retry policy.

## Pinned native event admission

### Anthropic operation boundaries

The v2.25.0 adapter uses one anthropic-version header, 2026-10-21. No beta
header or asynchronous tool protocol is required by these paths. Disable
SDK retries on each operation and disable host transport retries separately.

| Operation | Version | Events or payload | Stop and next action |
| --- | --- | --- | --- |
| Messages | 2026-10-21 | Single message or native sequence below | end_turn and stop_sequence complete text. tool_use requires separate admission. refusal refuses. max_tokens and model_context_window_exceeded are incomplete. |
| Synthetic | 2026-10-21 | One sync message, optionally buffered, no SSE | Only tool_use with exactly the named output object can supply a schema result. All other stops withhold success. |
| Hosted search and fetch | 2026-10-21 | Message or native sequence with server_tool_use and linked results | Messages stops apply. Provider results never authorize local execution. |
| Pause | 2026-10-21 | Message or native sequence with full ordered history | pause_turn yields OutcomePaused. Resume explicitly with complete scoped state. |
| Message Batches | 2026-10-21 | Job DTO, then results by custom_id, no SSE | succeeded embeds Messages stops including pause_turn. errored, canceled and expired never complete a row. |

Anthropic rejects a non-null stop marker at message_start. A non-null
stop_details object is accepted only for a matching refusal. These checks
also apply to SDK messages returned through synthetic and batch paths.
A null toolset_name is an ordinary direct tool call, subject to admission.

Observed Messages must identify a message from the assistant with a
nonblank ID, a content array and a known stop reason. An error envelope
cannot authorize a tool. A stop_sequence reason requires its exact nonempty
string, including whitespace or line breaks. Other reasons reject any
non-null stop_sequence. Keep content deltas and
message-level stop metadata separate. The adapter rejects conflicting
union fields before publishing their payload. A tool_use stop needs an
actual local call. Duplicate local IDs, unknown citation variants and
mixed call/result fields invalidate the message. An unfinished server
call can remain in incomplete evidence at either token or context limits.
A failed synthetic projection cannot resume a paused turn. Batch result
arms exclude one another even when the embedded message parses. A job
with an error envelope has unknown status. A malformed content block
retains observed usage independently of valid preceding parts.
A nonblank signature closes thinking to further deltas. Native streams
publish finish after clean EOF and a cancellation check. Pauses with
content require the order annotation even without hosted tools. Preserve
citations, signed and redacted blocks when explicitly resuming.

Unknown semantic variants cannot certify success. Local fixtures establish
the mapping only for tested SDK representations.

The optional output_tokens_details.thinking_tokens count maps to
UsageReasoning, including an explicit zero. It is part of output_tokens.
SSE emits output and cache counters first. When reading ends, a separate
usage event supplies the final snapshot with the reasoning subset and
the representable prompt and total sums. Consumers that stop reading
early can lack these values. An overflowing total remains unknown.

Anthropic Messages support below is pinned to anthropic-sdk-go v2.25.0. Additional
optional source fields may survive; unknown semantic event/block/delta variants
fail before successful canonical publication. SDK upgrades require replaying the
existing local SDK SSE fixtures and adding explicit mapping fixtures for newly
supported semantics, not treating unknown variants as pings.

| Native source | Admitted interpretation |
| --- | --- |
| ping | No semantic output; ignored before stop |
| message_start | One assistant message with empty starting content and observed model/usage |
| content_block_start | text, tool_use, thinking, redacted_thinking; checked hosted server_tool_use plus web_search_tool_result/web_fetch_tool_result |
| content_block_delta | text_delta/citations_delta on text; input_json_delta on local/hosted calls; thinking_delta/signature_delta on thinking |
| content_block_stop | Closes the same open indexed block and publishes verified finalization/state |
| message_delta | Observed usage/stop reason after blocks close; known outcome mappings only |
| message_stop | Finalizes a known finish exactly once; EOF without it fails |
| SDK error or unknown variant | Propagates failure; accepted prefix remains partial and cannot certify continuation |

Offline upgrade evidence: [source fixtures](../adapter/anthropic/native_stream_source_test.go),
[protocol fixtures](../adapter/anthropic/stream_test.go),
[hosted fixtures](../adapter/anthropic/hosted_stream_test.go), and
[unknown semantic variants](../adapter/anthropic/task45_unknown_event_test.go).
OpenAI support below is pinned to openai-go/v4 v4.14.0. Chat uses
ChatCompletionChunk rather than the Responses named-event protocol.

| OpenAI source | Admitted interpretation |
| --- | --- |
| Chat single choice index 0 | Content/refusal text and indexed tool-call ID/name/argument deltas; multiple/nonzero choices fail |
| Chat empty choices | Model/usage observations, including usage-only chunks after finish |
| Chat finish_reason | stop, length/content_filter, tool_calls map to known outcomes; unknown finishes retain OutcomeIncomplete and the original finish reason, allowing observed trailing usage; EOF without finish fails |
| Responses response.created / response.in_progress | One in-progress response identity, model and lifecycle usage; increasing sequence numbers |
| response.output_item.added / done | Ordered message, reasoning, function_call, web_search_call and file_search_call items; checked final snapshots |
| response.content_part.added / done; response.reasoning_summary_part.added / done | Indexed text/refusal or reasoning-summary parts, verified closure |
| response.output_text, response.refusal, response.function_call_arguments, response.reasoning_summary_text .delta / .done | Correlated provisional deltas plus exact final snapshots |
| response.output_text.annotation.added | Bound supported citations |
| response.web_search_call / response.file_search_call .in_progress / .searching / .completed | Status for the matching hosted item; never a local handler |
| response.completed / response.failed / response.incomplete | One terminal response with authoritative checked outcome and retained evidence |
| error; unknown Responses event | Failure, never an ignored ping or successful completion |

Replay [Chat choice/protocol tests](../adapter/openai/stream_contract_test.go),
[Responses event machine](../adapter/openai/responses_sse_machine.go),
[unknown-event fixtures](../adapter/openai/responses_stream_errors_test.go) and
[source-type fixtures](../adapter/openai/responses_stream_source_types_test.go)
after SDK upgrades. Widening one protocol does not authorize widening the other.

| Adapter / API / pinned SDK | Operation and stream | Local / hosted tools | Reasoning controls and continuation | Output / media and result shapes | Batch / cache | Code and offline evidence |
| --- | --- | --- | --- | --- | --- | --- |
| OpenAI Chat Completions; openai-go/v4 v4.14.0 | Checked sync, buffered and native SDK SSE; lazy single-use native lifecycle | Native functions and named ForcedTool; hosted unsupported; results text-only, IsError unsupported | `reasoning_effort` requires reasoning + profile ModelOptionsSchema; no opaque reasoning-state mapper | Native strict JSON schema with explicit named lowering permissions when selected; final original validation; user image/audio/file MIME mapping | Separate Chat batch; implicit-prefix request controls | [mapper](../adapter/openai/openai.go), [schema](../adapter/openai/schema.go), [checked SDK example](../adapter/openai/checked_example_test.go), [native protocol](../adapter/openai/stream_contract_test.go), [result rejection](../adapter/openai/tool_error_contract_test.go) |
| OpenAI Responses; same SDK, profile provider `openai.responses` | Explicit foreground Create and native CreateStream; background Create selected explicitly; no native background streaming or Get polling | Native local functions, call_id correlation and forced selection; StrictTools opt-in requires strict_tools and compatible original closed/all-required schemas; hosted web/file search | effort none/minimal/low/medium/high/xhigh; summary auto/concise/detailed via profile options schema. Summary does not request encrypted state. Private original items use scoped envelopes | Native JSON schema/original final validation; ordered text, PNG/JPEG/WebP/GIF input bytes/HTTP(S), document URL/inline PDF; function results text/image/PDF arrays, IsError unsupported; no audio/video output | Request implicit-prefix controls; Responses batch unsupported | [request](../adapter/openai/responses_request.go), [strict](../adapter/openai/responses_tools.go), [controls fixture](../adapter/openai/responses_controls_test.go), [input fixture](../adapter/openai/responses_input_test.go), [result fixture](../adapter/openai/responses_function_result_test.go), [native mixed SSE](../adapter/openai/responses_stream_conformance_test.go) |
| OpenAI Responses; same endpoint binding | Explicit Get / Cancel / Previous continuation; operation capabilities separate from generation | Original tool/schema bindings required for retrieval; current declarations are explicit on new Create | Retains observed handle/status and known partial result; encrypted-state requirement persisted. Cancel closes remote operation only when provider acknowledges; local Close does not claim remote cancel | Same original validation for retrieved output; missing/changed bindings fail before IO | No automatic reconciliation or persistence | [operations](../adapter/openai/responses.go), [operation-only fixtures](../adapter/openai/responses_operation_options_test.go), [state retrieval](../adapter/openai/responses_state_retrieve_test.go), [stream close](../adapter/openai/responses_stream_close_test.go) |
| OpenAI Responses hosted search; same SDK | Create/native CreateStream and explicit history replay | HostedWebSearch / HostedFileSearch in execution.HostedTools; checked closed settings; no local handler, corpus CRUD or vector-store deployment | Required scoped message records + verified output-order manifest; private state referenced, not copied; StateOmit revokes continuation | Ordered native sources/results with unknown/unavailable/available/partial coverage; text citations retain binding | No hosted execution service in core | [hosted mapper](../adapter/openai/responses_hosted_request.go), [records fixture](../adapter/openai/responses_hosted_test.go), [history SDK example](../adapter/openai/responses_hosted_history_example_test.go), [mixed stream](../adapter/openai/responses_stream_test.go) |
| OpenAI Batch; same SDK, Chat endpoint only | Submit / Get / Cancel / Results; no generation stream | Checked Chat requests and original result bindings; no handlers | Same applicable Chat contracts | Native file JSONL preserves per-item source, outcomes and usage; job/download/correlation/item success are separate | Caller-bound BatchFileTransport; optional NewBatchFiles SDK port; no Responses/embeddings batch | [manager](../adapter/openai/batch.go), [files](../adapter/openai/batch_files.go), [fault fixtures](../adapter/openai/batch_test.go), [example](../adapter/openai/batch_example_test.go) |
| Anthropic Messages; anthropic-sdk-go v2.25.0 | Checked sync/buffered/native Messages SSE | Local tool_use and named ForcedTool; is_error and supported text/media result blocks | thinking_mode/budget/visibility/reasoning_effort require reasoning support and profile options schema; signed/redacted blocks in required scoped state | Native OutputConfig.Format with original validation; image bytes/URL, PDF bytes/URL, text/plain inline document; MIME required | Ephemeral block markers, separate batch | [mapper](../adapter/anthropic/anthropic.go), [state](../adapter/anthropic/state.go), [schema fixture](../adapter/anthropic/native_output_test.go), [native example](../adapter/anthropic/stream_example_test.go), [cache fixture](../adapter/anthropic/cache_test.go) |
| Anthropic hosted Messages; same SDK | Sync/native stream/batch + explicit pause continuation | Only web_search_20250305 and web_fetch_20250910; server calls/results/errors stay hosted annotations, never local ToolCallPart | pause_turn → OutcomePaused; no automatic resume or handler permission; verified source-order manifest + private-state digests; required metadata scope | Search/fetch citations and exact nullable fields; fetched text/PDF document source preserved without download | Hosted declarations participate in batch digests; synthetic profile unsupported | [declarations](../adapter/anthropic/hosted_request.go), [source](../adapter/anthropic/hosted_source.go), [history](../adapter/anthropic/hosted_history.go), [stream fixtures](../adapter/anthropic/hosted_stream_test.go), [batch fixtures](../adapter/anthropic/hosted_batch_test.go), [offline example](../adapter/anthropic/hosted_example_test.go) |
| Anthropic SyntheticOutputAdapter; same SDK | Explicit sync/buffered received-result validation; native stream unsupported | One named synthetic output tool; real tools/ForcedTool conflict; hosted declarations/history unsupported | Incoming supported signed state checked; manual enabled thinking conflicts with synthetic mode | OutputSyntheticTool + caller response name and separate synthetic/tools/forced-selection profile; final original-schema validation, no constrained-decoding claim | Not an implicit native-output fallback | [mapper](../adapter/anthropic/synthetic.go), [fixture/example](../adapter/anthropic/synthetic_example_test.go), [buffered fixture](../adapter/anthropic/synthetic_buffered_test.go) |
| Anthropic Message Batches; same SDK | Submit / Get / Cancel / Results | Checked ordinary Messages items, local and supported hosted parsing, no handlers | Same state/pause source contract | SDK JSONL iterator and original execution binding; per-item outcomes/usage separate from ended job | Multiple models allowed with individual profiles; no scheduler/retry | [manager](../adapter/anthropic/batch.go), [results](../adapter/anthropic/batch_results.go), [fault fixtures](../adapter/anthropic/batch_test.go), [example](../adapter/anthropic/batch_example_test.go) |
| Gemini GenerateContent; google.golang.org/genai v1.85.0; Developer API and Vertex | Checked sync/buffered/native SSE. One physical model request with auto-continuation and retries off. [Start and Resume](../adapter/gemini/README.md#explicit-long-output) require host approval, a fresh terminal token, the same request and an unexpired in-memory handle. [Local TLS tests](../adapter/gemini/resume_test.go) | Native functions, ForcedTool ANY + one name; native call IDs, explicit name-only correlation capability for ID-less history; output/error result key | thinking/budget/level require reasoning support and profile schema; SDK signed part representations and source ordinals retain interleaved continuation | Default strict typed schema subset unchanged. Opt-in native JSON Schema preserves acyclic local refs/$defs, anyOf, prefixItems, array bounds, nullable types, date/time formats and propertyOrdering; original validation; no lowering. URI/inline input parts; backend/MIME profile remains caller-owned | Separate Developer batch and managed cache ports | [mapper](../adapter/gemini/gemini.go), [schema](../adapter/gemini/schema.go), [native subset](../adapter/gemini/README.md#opt-in-native-json-schema), [native wire fixtures](../adapter/gemini/native_schema_references_test.go), [SDK representation mapping](../adapter/gemini/response_source.go), [exchange fixtures](../adapter/gemini/exchange_precision_test.go), [native fixture](../adapter/gemini/stream_test.go), [source binding fixture](../adapter/gemini/mixed_source_binding_test.go) |
| Gemini Google Search grounding; same SDK | GenerateContent sync/native mapped setting | `gemini_search_grounding=true` selects native GoogleSearch; distinct from canonical hosted declarations and local handlers | Candidate grounding/citation metadata stays message-level, provider indices are not invented canonical part indices | Ordered metadata updates retain SDK DTO JSON; host owns rendering/redaction | No search service or model inference | [setting mapper](../adapter/gemini/gemini.go), [request fixture](../adapter/gemini/gemini_test.go), [metadata fixtures](../adapter/gemini/message_metadata_test.go) |
| Gemini Vertex incremental arguments; same SDK | Native only; explicit gemini.partial_args and tools/native profile | Path/value progress is provisional annotation; final complete Args snapshot; provider IDs may interleave | Signed partial SDK parts + state updates/ordinals; completed verified Vertex continuation only | MLDev mapping unsupported; no JSON ArgsChunk emulation; sync/buffered rejected | No implicit backend switch | [partial stream](../adapter/gemini/partial_stream.go), [partial state](../adapter/gemini/partial_state.go), [offline example](../adapter/gemini/partial_example_test.go), [state fixtures](../adapter/gemini/partial_state_test.go) |
| Gemini multimodal function results; both backends | Sync/native/batch checked translation | tools + gemini.function_result_media; preserve native ToolCallID/name, output/error and ordered text + image refs | Existing signature/order rules retained | PNG/JPEG/WebP inline bytes both backends; gs://bucket/object URI only Vertex; query/fragment/userinfo and other MIME rejected; no upload/download | Same canonical execution/result representation | [mapper](../adapter/gemini/function_result_media.go), [SDK fixtures](../adapter/gemini/function_result_media_test.go), [offline example](../adapter/gemini/function_result_media_example_test.go) |
| Gemini Developer Batch; same SDK | Inline NewBatches or file-backed NewFileBatches: Submit / Get / Cancel / Results | Checked GenerateContent items + original result contracts | Same SDK-number/state parsing | Native keys/JSONL, separate remote/download/correlation/item outcomes; one model | Vertex batch, embeddings and inline file-result fallback unsupported; host file transport explicit | [inline](../adapter/gemini/batch.go), [file](../adapter/gemini/batch_file.go), [fixtures](../adapter/gemini/batch_test.go), [file example](../adapter/gemini/batch_file_example_test.go) |
| Gemini CachedContent; same SDK | Create / Get / UpdateExpiry / Delete; generation reuse separate | Explicit immutable system/tools contract, conflicting base reuse rejected | Scope/account/expiry checked; no implicit recache | Resource TokenCount scalar-zero unknown separate from billed generation usage | Caller TTL/expiry; capability cache_reuse + WithCacheAccountBinding for generation; no store/cleanup worker | [manager](../adapter/gemini/cache_resources.go), [dispatch](../adapter/gemini/cache_resources.go), [SDK fixtures](../adapter/gemini/cache_resources_test.go), [offline example](../adapter/gemini/cache_resources_example_test.go) |
| Ollama Chat; ollama v0.40.25 | Checked sync/buffered/native Chat callbacks; official api.Client.Chat | Native functions and explicit name correlation; ForcedTool unsupported; text-only results, IsError unsupported | think bool/null/low/medium/high requires reasoning + profile schema, even false/null. Contiguous ReasoningPart prefix maps Message.Thinking; later interleaving rejected; no opaque-state mapper | SDK tool schema round-trip now preserves nested required arrays; native original object schema → Format; final original validation, fragments provisional; user inline image only, URL resolution explicit | Batch/managed cache/block markers unsupported; no invented implicit-cache mapping | [mapper](../adapter/ollama/ollama.go), [SDK port](../adapter/ollama/chat_client.go), [format schema](../adapter/ollama/schema.go), [SDK fixtures](../adapter/ollama/capabilities_task43_test.go), [thinking continuation](../adapter/ollama/reasoning_continuation_test.go), [offline example](../adapter/ollama/format_think_example_test.go) |
| Request caching across generation adapters | Checked intent, not a cache-resource lifecycle or hit guarantee | Does not change tool execution | Profile-scoped disposition only | OpenAI Chat/Responses prompt_cache_key + retention; Anthropic block markers/TTL; Gemini only profile-known implicit prefix, no fabricated request field; Ollama unmapped intent rejected/diagnosed | Required unknown/unsupported fails; advisory omission is diagnostic | [generic admission](../adapter/request_cache.go), [OpenAI mapper + fixture](../adapter/openai/request_cache_test.go), [Anthropic fixture](../adapter/anthropic/cache_test.go), [Gemini fixture](../adapter/gemini/cache_dispatch_test.go), [generic negatives](../adapter/cache_combination_test.go) |

## Shared fidelity and observation boundary

Checked schema admission compiles original contracts before IO. Explicit lowering
requires named permissions and never replaces final original-schema validation.
Refusal, incomplete and paused outputs are outcomes, not successful structured
values. Known usage zero remains distinct from unknown; cache/reasoning subsets
are not added twice to total. Tool helpers admit the whole scoped batch before
handlers and propagate the invocation context. See [schema contract](schema-data-contract.md),
[exchange contract](provider-exchange-contract.md) and [migration](migration.md).

SDK acquisition and decoding determine available response evidence. Finite SDK numeric DTO values are accepted as their available representation; they cannot establish original lexical or arbitrary numeric precision. OpenAI/Anthropic raw arguments remain exact where publicly available. Caller JSON numbers/Go integers remain separately accepted where documented, subject to protected-state SDK encoding checks. Gemini limits apply to serialized DTO projections after SDK allocation, and state captures SDK representations.
This does not make semantic capture HTTP-byte evidence or a count of physical
attempts. Capture defaults to host-projected metadata and does not imply telemetry
of prompt/tool/reasoning/opaque content. Separate remote/batch/cache operations do
not pass through ordinary Invoker middleware; use explicit extension observation
wrappers for those ports. See [telemetry extension](../ext/otelprompty/README.md).

Core is the module boundary for contracts, templates, local/embed registries,
parser/manifest and schema/runtime/codegen consumer types. Vendor SDKs stay in four
adapter modules; remote Git, generator, telemetry and example modules remain
optional. [go.work](../go.work) is the authoritative workspace inventory. There is
no browser executor, sandbox, session service, pricing catalogue or durable agent
memory hidden behind these mappings.

## Official SDK migration boundary

The [operation migration matrix and dependency register](official-sdk-migration.md) supersede prior promises of Gemini original-wire fidelity and Ollama custom numeric-preserving transport. Gemini zero scalar counters remain unknown; normalized/rounded SDK data cannot recover original spelling, duplicates or signed-wire provenance. Public native schema ports remain mapped with documented numeric converter limits. Batch destinations missing from SDK DTOs remain unavailable, without REST fallback. Anthropic Results uses the public SDK iterator with generic byte telemetry; public RawJSON validation remains canonical domain mapping.

## Model and endpoint selection

All four adapters require an explicit model for new work. This includes
native and buffered streams, OpenAI Responses, background creation, Batch
items and Gemini cache creation. A nonempty ModelOptions.Model wins over
WithModel. Whitespace is invalid. Reject a missing or invalid effective ID
before file upload or transport. Existing resources use the validated handle
identity and, for batch results, the original request digest. A new default
cannot redirect a read.

Profiles match the exact provider, endpoint and effective model. Keep
OpenAI Chat separate from openai.responses. Bind Gemini Developer and
Vertex to separate endpoints. A profile for a similar model grants nothing.
Ambiguous matching profiles, a mismatched override, unsupported MIME and
unknown required features fail before dispatch. A simple text request
without additional requirements needs no capability catalogue. The host
must bind the injected SDK transport to the declared endpoint and account.

Use the unprefixed Gemini Developer base URL and a `vertex+` prefix for
Vertex endpoint identities. Keep the SDK URL unprefixed. See the
[operator checklist](migration.md#operator-checklist).

All adapter-declared reasoning settings require both CapabilityReasoning
support and a matching ModelOptionsSchema. Apply this gate to each Batch
item before uploading. All items for one destination must agree on the
model family. An explicitly shared family authorizes scoped continuation
only, never capability or budget inheritance.

RuntimeDescriptor.DefaultMaxTokens records the value supplied for omitted
max_tokens. Anthropic sends 1024 and checks it against the effective schema.
Gemini accepts explicit values only within the positive int32 range.
Malformed Responses models never authorize Previous. See
[model migration](migration.md#explicit-model-selection).

Check forbidden combinations against the entire request. Include hosted tools
with cache, Responses native streaming with cache, and Gemini tool result
media with native streaming or cache creation. Use `native_json_schema` for
Ollama structured output. A capability allowed alone can still conflict with
another requirement.

For Gemini structured generation confirm `application/json` in `OutputMIME`.
An explicit incompatible MIME fails before transport. Vertex
`gemini.partial_args` requires a native generation request, including a
confirmed `native_stream` and tools. Do not set it for cache creation.
Do not enable Google Search when reusing immutable cached tools.
Vertex cache model comparison uses the SDK's publisher, project and location
qualification. Retain the selected ID in the handle and profile.

### OpenAI Responses projection

| Operation | Local SDK evidence | Boundary |
| --- | --- | --- |
| Create, CreateStream, Get | TestAuditAssistantPhase on openai-go v4.14.0 | A single completed final_answer or one unphased message supplies text and schema bytes. Tool calls have a separate outcome. |
| Assistant history | TestResponsesHostedHistoryMixedPrivateStateAndOmission | Preserve the required v2 order manifest, profile, account and private state. Commentary has no public text index. |
| Previous | TestPhaseReplayAndPreviousTLS | Scoped response ID on an independent follow-up. No account storage guarantee. |
