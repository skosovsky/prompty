# Migrating to v0.18.0

Before upgrading from v0.17.3, read the [v0.18.0 migration notice](releases/v0.18.0/NOTICE.md) for breaking changes, data recovery and rollback limits.

Replace a synchronous helper’s explicitly typed function parameter
`prompty.Invoker` with `prompty.SyncInvoker`. This applies to GenerateText,
ExecuteAsText (including the RenderPlan method), GenerateStructured,
ExecuteWithStructuredOutput, NewStructuredExecutor and the synchronous
tool helper. Remove dummy ExecuteStream methods from synchronous transports.
Keep both methods for Chain and streaming. Regenerate recipes and recompile
any function values. Go requires identical parameter types for assignments.

Text helpers return no bytes on error. Check `errors.Is(err, prompty.ErrResponseOutcome)`
and use `errors.As` with `*prompty.OutcomeError` for a known non-completed
outcome and its finish reason. See the [delivery table](provider-exchange-contract.md#synchronous-text-delivery).
For diagnostics call Execute explicitly. After checking the call error, use `response.CompletedText()` to validate metadata, outcome and content. StrictText alone cannot establish completion.

When upgrading from v0.16.3, search for `adapter.HasUnverifiedJSONNumbers`.
That helper was already removed before v0.18.0. Preserve the original JSON as
`json.RawMessage` and validate the numeric tokens before any float64 conversion.
For dynamic values call `decoder.UseNumber()` before Decode and parse
`json.Number` into the intended integer or decimal type. Lost digits cannot
be recovered by marshaling a rounded float64. Fetch the original bytes again.

## Explicit model selection

When forwarding diagnostics, preserve `RequirementCheck.Kind` in both sync and streaming responses.
Use keyed struct literals. A capability uses `prompty.CheckCapability` (the zero value, omitted on the wire).
Model option validation uses `prompty.CheckModelOptions` (`"kind":"model_options"`) and each input or output
MIME check uses `prompty.CheckMIME` (`"kind":"mime"`). Keep the original requirement string.
An application capability can have that same string. Its confirmation is separate.
Regenerate stored checks through preflight before using them for name correlation.

Gemini model IDs become URL paths. Remove percent escapes, empty or dot
segments (including a dot before a semicolon), braces, doubled dots, backslashes and query, fragment or action delimiters
before configuring profiles for new work. Keep exact profile bindings for existing resource handles, including their original model names. Preserve both ModelInPath and ModelCollections when wrapping RuntimeDescriptor.
Use a bare name, models/name or tunedModels/name on the Developer API.
Vertex supports qualified resources. Do not repeat provider settings, even
with JSON escapes. Duplicates fail before checking the model budget.
Validate UTF-8 at ingestion. The execution and response wire projections
reject malformed text, including capability names, nested MIME types and
state bindings. Recreate damaged records from their authoritative source.

For OpenAI Chat, Responses, Anthropic (including synthetic output), Gemini
and Ollama, remove every reliance on a constructor selecting a model.
Supply `WithModel(id)` for a shared selection or set `ModelOptions.Model`
on the execution. A nonempty execution ID takes precedence. Whitespace
invalidates the selected ID. Handle `adapter.ErrInvalidModel` before retrying.
Raw Execute and native stream requests must carry their own Model.
For ordinary text, an injected SDK client, `WithProfiles(endpoint)` and a
selection suffice. Required guarantees need exact profile evidence.
The model-options schema sees the effective ID, including a configured
fallback. Include the model property in closed schemas.

Match the declared provider, endpoint, model, input and output MIME,
capabilities and combinations. Keep distinct `openai` and `openai.responses`
profiles. For Gemini Developer use the SDK base URL. For Vertex use
`"vertex+" + baseURL` in WithProfiles, every profile and stored binding,
even behind the same gateway. Keep the unprefixed URL in SDK HTTPOptions.
The adapter checks the public backend and URL. Opaque references still
require host verification. Do not relabel existing handles or signatures.
Drain old work with its original client before migration. Recreate caches
and start a new conversation if the binding changes. Keep the exact input
and handle for Batch results. A changed WithModel cannot redirect reads.
Do not replay an unknown submission.

All reasoning settings require both explicit reasoning support and a valid
model-options schema. A schema alone cannot authorize dispatch. Select a
unique family per model within a batch. Do not declare a shared ModelFamily
unless the host has verified that scoped state can cross those models.
A shared family explicitly permits that continuation on the same provider
and endpoint. It never supplies missing profile capabilities or budgets.
OpenAI Batch rejects a conflicting returned model before accepting new
status or output file references.

Check the full effective options document. Anthropic supplies max_tokens
1024 when omitted, including in synthetic output and Message Batches.
Allow this field in closed schemas or set a smaller explicit value within
the contract. Gemini rejects explicit max_tokens outside 1 through
2147483647 before generation or batch upload. It never clamps this value.
Results reject inconsistent Gemini batch families before GET or file download.

For a non-streaming Responses result with a retained ID and an invalid
model, reconcile the unknown status through Get using the original binding.
CreateStream rejects invalid framing and malformed field types before
observing an ID. If the ID is independently verified but the model is
missing, ambiguous or foreign, a first observation can retain that ID with
unknown status. A later rejected model cannot advance the previous status.
Use Get only with an established ID.
Previous requires a verified completed handle, including after persistence.
Do not resubmit automatically when acceptance is unknown.

### Operator checklist

Use one row per deployed route and account. Record the actual account,
region, selected and observed IDs, endpoint and date, allowed input/output
MIME, quotas, price, context/output limits, thinking settings, signature
rules and correlation evidence. Repeat for each worker and fallback.

| Route | Account, ID and endpoint | Quota, price and limits | Thinking and correlation |
|---|---|---|---|
| Main generation and streams | Verify access to the explicit ID and API, including local Ollama inventory | Measure request and token quotas, input, output and cached prices, context and stream limits | Check budget or level, tool IDs, ordered signed parts and both turns |
| Service and cache | Check helper, title and summary models separately, bind cache owner and endpoint | Check separate quotas, token floors, storage price, TTL and size | Disable unverified settings, match cache identity and request IDs |
| Background | Verify Responses account, exact model, store and poll permissions | Check creation, inspection and cancellation rates, cost and retention | Match observed model, response ID and previous handle, verify phases and signatures |
| Batch | Verify account, model and API for every item and file port | Check enqueued tokens, item, file and output limits, expiry and batch price | Check supported settings per item, custom IDs, attempts, result digest and duplicate handling |

Historical planning inputs from the 18 December 2026 audit follow. Recheck
availability on the migration date. These are candidates for account tests.

| Route | Audit dates | Operator action |
|---|---|---|
| Claude API | 30.11.2026 retirement of claude-sonnet-4-5-20250929 | Check Sonnet 5.5 for Messages and Message Batches |
| Gemini Developer | 01.06.2026 retirement of gemini-2.0-flash | Check Gemini 3.6 Flash separately for Developer and Vertex |
| OpenAI GPT-4o | Announced cutoff 14.01.2027, latest estimated start 21.12.2026 | Reserve 5 days for development, 2 for release, 10 for rollout and 7 for rollback. Check actual access to GPT-4o and GPT-6 Luna on both Chat and Batch on the migration date |
| OpenAI GPT-6.2 tools | 17.11.2026 | Select Responses explicitly for tools. The OpenAI Batch adapter here uses Chat |
| Kosmify | Reported gemini-2.5-flash to 3.5 Flash-Lite routing change on 01.12.2026 | Compare the deployed variable in `compose.prod.yml` (audit line 59) with effective configuration and observed model ID. Compare tariffs, thinking_budget versus thinking_level, signed history and name-based call correlation on upgrade and rollback. Pin a verified selector and matching profile |

| Unverified environment | Outstanding evidence |
|---|---|
| Claude account | Model access, price, quotas and batch support |
| Gemini Developer account | Served ID, pricing, thinking and signature behavior |
| Vertex project | Location, permissions, pricing and tool correlation |
| Kosmify deployment | Production variable, served ID and actual tariff |
| OpenAI account | Chat, Responses and Batch access, limits, pricing and tool support |
| Ollama installation | Installed tags, context limits and tool support |

### Offline comparison and catalogue decision

From `examples/basic_chat/profile_diff` run
`go run . testdata/before.json testdata/after.json`. Supply paths under
the current directory. This narrow example expects the fixture Chat
destination and an integer max_tokens maximum. It prints only scenario
IDs, diagnostic digests, decisions and limits. A sibling model has a
larger budget and Responses allows tools. Neither grants Chat permission.
Use the same process with a host's own fixed scenarios before deployment.

The two snapshots each contain five distinct destinations. Five keys
repeat across snapshots, three records are identical and two budgets change.
There are zero duplicate destinations within either snapshot and zero
endpoint disagreements across snapshots. Only the fixture consumes these
records. Kosmify is a potential second consumer with no confirmed shared
records or maintenance owner. Keep the example and leave profile updates
with each host. Reconsider a shared catalogue when two independent hosts
identify common records and an owner accepts ongoing verification.

## Earlier migrations for tasks 38–43

These contracts replace previous behaviour. Regenerate and validate persisted data
at the application boundary; no compatibility loader, wrapper or instruction to
ignore admission errors is supplied. The [capability matrix](provider-capability-matrix.md)
is the current implementation map.

| Change | Required consumer action | Executable contract / evidence |
| --- | --- | --- |
| 38: ExtractSchema now returns schema and error; malformed explicit providers do not fall back to reflection | Handle the error; provide explicit schema for recursive/custom codecs and unsupported inference | [schema contract](schema-data-contract.md), [reflection](../schema_reflect.go) |
| 38: dynamic numbers are exact json.Number; composition rejects conflicting property/root constraints | Remove float64 assumptions and local schema override expectations; preserve original validation separately from domain Validate | [JSON document](../jsondoc.go), [composition](../manifest/compose.go) |
| 38: generated DTOs validate original schema and track presence, not nonzero | Regenerate recipes/DTOs. Required zero/false/empty can be valid; optional nullable pointer layers distinguish missing/null/value. Generated numeric fields use json.Number | [generator](../cmd/prompty-gen/gen/schema.go), [schema contract](schema-data-contract.md) |
| 39: explicit empty ToolScope.Allowed denies all tools; nil scope differs | Use WithToolScope; supply required definitions and exact schemas/dialects/capabilities. Do not mutate a retained scope or use a broader registry as admission | [tool contract](tool-execution-contract.md), [scope](../tool_contract.go) |
| 39: handlers and tool invocation receive context.Context | Use localtools.NewTypedTool with context-aware callbacks. Handle retained result + error/cancellation | [binding](../localtools/tool_binding.go), [orchestration](../localtools/execute.go) |
| 39: execution wire is prompty.execution.v2 with explicit scope | Persist/restore with designated MarshalExecution/UnmarshalExecution, not arbitrary json.Marshal of execution. Old wire markers are rejected; runtime recipe scope is explicitly rebound | [execution wire](../wire.go), [tool contract](tool-execution-contract.md) |
| 40: captured immutable source generation replaces Verify then separate Plan | Use CaptureManifest/VerifiedManifestPlan and the capture port for custom verified registries; retain the captured snapshot under host restore policy. Ordinary BYOT Registry remains a low-level unverified path | [source contract](source-snapshot-contract.md), [snapshot](../manifest_snapshot.go) |
| 40: source descriptors and compiled wire version3 replace old digest/compiled constructors | Regenerate checkpoints/constructors; create compiled checkpoints FromRenderPlan(ctx, capturedPlan), not by rereading registry. Bind immutable remote revisions explicitly; mutable capture is not atomic remote revision | [source contract](source-snapshot-contract.md), [compiled checkpoint](../internal/compiled) |
| 42: Gemini source arguments and native result IDs preserved; unverifiable SDK floats fail | The official SDK migration supersedes observed IO/encoding paths: use SDK representations with the documented numeric/source limitations. Require tools for any history containing calls or results. Preserve native IDs and declare tool_name_correlation for ID-less histories, never invent IDs from names | [exchange contract](provider-exchange-contract.md), [Gemini source](../adapter/gemini/response_source.go) |
| 42: IsError is preserved only with a native mapping; Ollama reasoning interleaving limited | Handle explicit unsupported errors on Chat/Responses/Ollama error results; use Gemini output/error or Anthropic is_error when appropriate. Keep Ollama reasoning as a contiguous prefix | [exchange contract](provider-exchange-contract.md), [Ollama continuation fixtures](../adapter/ollama/reasoning_continuation_test.go) |
| 41: DropOldest/DropOldestStrategy/TruncateWithStrategy and message Strategy.Truncate removed | Use execution-based Apply with explicit estimator, protection/removal policy and report. Default middleware blocks unsatisfied budgets; advisory is explicit. Message estimates do not guarantee whole-request limits | [budget migration](../ext/truncate/README.md), [middleware](../middleware/contextx/README.md) |
| 43: RemoteResponseRequest.HostedTools removed | Move declarations to PromptExecution.HostedTools; keep adapter-owned kinds/settings separate from local ToolScope. Clone/wire/batch identity preserve declarations | [hosted contract](../hosted_tools.go), [matrix](provider-capability-matrix.md) |
| 43: hosted history requires scoped Required MessageAnnotations and a verified source-order manifest | Retain complete AssistantMessage via StatePreserve. Unmarked/edited/foreign history is rejected. StateOmit revokes continuation when required metadata is omitted; private state stays in envelopes | [annotation scope](../provider_state.go), [Anthropic history](../adapter/anthropic/hosted_history.go), [Responses history](../adapter/openai/responses_hosted_history.go) |
| 43: Anthropic pause_turn is OutcomePaused | Distinguish pause from completed/incomplete/refused. Persist known response and explicitly choose a new request; typed output/tool helpers do not accept pause as success or handler permission | [outcomes](../response.go), [pause fixture](../adapter/anthropic/paused_test.go) |
| 43: Responses native stream/strict controls, Ollama Format/Think and Gemini image results require explicit profiles | Select existing ports and allowed settings/feature combinations. No native-to-buffered/synthetic fallback, model-name inference or hidden strict-schema rewriting. Close lazy streams and inspect partial Status/RemoteResult | [matrix](provider-capability-matrix.md), [Responses stream example](../adapter/openai/responses_stream_example_test.go), [Ollama example](../adapter/ollama/format_think_example_test.go), [Gemini example](../adapter/gemini/function_result_media_example_test.go) |

Restore validators/transports/capture policy explicitly; runtime ports and credentials
are not persisted. Error results can retain known provider output/usage/identity;
inspect that evidence before host reconciliation. Library cancellation does not
roll back tool effects, cancel a remote job automatically, or authorize retry.

Historical independent acceptance and checks for tasks 38–43 are local-only
artifacts under the ignored `.cursor/` directory and are not distributed with
the repository. They attest their frozen snapshots; current source contracts,
regression tests and documentation provide the published migration evidence.

Use the [local function migration](#local-functions-and-actions) for the replacement API.

Structured streams accept invocation-local StructuredStreamOptions with one
positive MaxObjectBytes; omitted options retain 10 MiB per object. Cache wrappers
return ErrRegistryCapabilityUnavailable for unsupported optional operations rather
than empty catalogs/missing IDs. Persistent Git checkouts must match configured
branch/origin before credential use; reconcile foreign clones explicitly.

`PlanInputWithComposeContext` now returns `(RegistryPlanInput, error)` and honors optional ValidateComposeContext before reading values. Handle its error before registry access. Use CheckedComposeValuesFromPairs for dynamic path/value admission; NewComposeValuesFromPairs panics on invalid paths, collisions or nonfinite numbers. CachePolicy.Mode uses CacheMode; explicitly convert runtime strings and validate as before, without changing wire values.

`NewRenderPlan(nil)` now panics immediately as programmer misuse; use the checked `NewRenderPlanFromPlanInput` for error-return admission. RNG failures in randomHex fail rendering instead of generating an empty delimiter. `localtools.NewTypedTool` requires an object-root argument schema; scalar JSON decoding remains available through DecodeToolArgs. TypedToolRegistry copies ready-JSON result buffers; direct typed handler values retain their generic ownership contract.

OpenAI Chat inline audio accepts explicit mp3/wav MIME families only; unsupported/empty/malformed MIME types are rejected rather than passed as arbitrary native format strings. Part state/annotation identifiers reject whitespace-only values consistently with message metadata. synchronous Chat requires exactly one callback. Synchronous OTel wrappers end spans on caller-port panic with a safe category and propagate the original panic without exporting its value.

## Official SDK migration

Remove `ollama.NewHTTPChatClient` calls and inject `api.NewClient(url, hostHTTPClient)` through WithClient. Gemini now borrows the supplied genai client directly, removes original-body observers and schema/content request rewrites, and captures SDK representations. Signed continuation validates that representation; finite numeric SDK arguments are accepted; exact caller/persisted signed state that SDK serialization changes fails with ErrProviderState and requires fresh state. Native schema dynamic numeric constraints retain SDK serialization limits. Accepted malformed responses have no recovered identity unless the SDK returns it. Anthropic batch Results uses the SDK iterator. Follow the [complete matrix/register](official-sdk-migration.md) and [upgrade checks](verification.md#sdk-upgrade-verification). These are explicit guarantee changes; upstream limitations are not fixed.


Ordinary numeric tool calling is supported by SDK representation, including nested
zero/one/fractions and string references. Schema checks remain on the available
value. OpenAI/Anthropic retain raw JSON precision; Gemini/Ollama may round large
integers or precise decimals. Scalar zero usage without public presence evidence
stays unknown, including trailing native usage; unknown does not establish zero
cost or budget safety. See [capability refinement](sdk-capability-contract.md) for
state migration and consumer expectation changes.

### Preserving the selected model through parsing

Forward `adapter.ProfileResponseParser` when wrapping Gemini or Anthropic.
For low-level parsing of signed responses, pass the original checked request's
`Diagnostics.Profile` to `ParseResponseForProfile`. An unbound SDK message
cannot establish a safe scope from the adapter fallback or a reported version.
Raw `ParseResponse` rejects state that needs this binding. If the original
destination was lost, mark the history unavailable for continuation.

Use an absent or empty `ModelFamily` for an exact-model binding. Specify a
shared family only with evidence that signed history is portable across those
IDs. Whitespace and control characters are invalid in either ID. For stored
family-only scopes leave the model empty. Discard unverifiable scopes and
rebuild from verified request metadata before reuse.

### Restoring model selectors

Use `MarshalExecution` and the handle encoders before storage. Pass original
bytes directly to `DecodeExecutionJSON` and the corresponding handle decoders.
Wire JSON requires unique object names and valid Unicode, including in nested
objects. A permissive intermediate JSON decoder can replace malformed bytes or
discard a duplicate selector before validation. Recover a damaged ID from the
verified original request or block continuation.

Endpoint and account bindings must survive UTF-8 serialization exactly.
Reject damaged records before use, including stored Batch, cache and Responses
handles. The offline comparison reads case-sensitive profile fields and
rejects duplicate and unknown members. Invalid Unicode in an observed SDK
model cannot verify the selected destination.

Only a unique string ID can establish a remote binding. A duplicate ID in
Responses creation cannot support Get or Cancel. A created event cannot
establish completion. Require exact string IDs for Batch resources and result
correlation. Gemini JSONL uses the case-sensitive field `key`. Reject invalid
UTF-8 in observed response metadata and diagnostic identities before storage.

### Vertex cache identity

When the SDK has a project and location, replace `models/<id>` with the
intended full resource in both the execution and profile. For collection
scope use a full project path. Create a new cache and retire the previous
one under its original binding. Never relabel a saved handle.

## OpenAI Responses and SDK v4

Use `github.com/openai/openai-go/v4` v4.15.0 and its v4 subpackages in
the same change as `adapter/openai.WithClient(&client)`. Configure HTTPS.
In local tests trust only the fixture server via its Client method.

### Response history cutover

Stop writers before copying snapshots. Keep originals and the previous binary
together for rollback. The current reader requires the scoped
`openai.responses.output_order.v2` annotation on assistant messages, even
without hosted tools. Use Response.AssistantMessage and StatePreserve.
Keep the annotations and provider state private. They may contain commentary,
citations and search results. The digest detects accidental modification and
does not authenticate untrusted data. Protect archives at the application boundary.

1. For a one-off offline rebuild, supply a copy of the original JSON object
   `{"handle": …, "response": …}` with the saved checked handle and the exact
   provider object. Import
   `github.com/skosovsky/prompty/adapter/openai/migration/responsehistory`.
   Pass `responsehistory.Rebuild(ctx, archive, binding)` the trusted SHA-256 of
   the archive from an independent host record, the original response ID,
   account reference, profile with retrieve and required capabilities,
   original output schema, tools and validator. Never derive proof from a
   damaged snapshot. Rebuild has no network path.
2. If the provider document is missing, only the host may authorize a new
   Get of a stored response under that same ID, account, profile and schema.
   Check the returned handle, model outcome and error. Save the result via
   MarshalResponse with StatePreserve, decode it and validate the complete
   AssistantMessage for the original destination. Never infer a phase from
   text, including a valid JSON string.
3. Load the new copy in isolation. Verify order, phase, citations and private
   part associations. Switch readers only after reserialization and a checked
   continuation test. If proof, state or schema is missing, stop the transfer.
   Restore the original with the previous application on rollback. Do not
   dual-write or strip the required markers.

A server-side follow-up uses the completed stored handle as Previous and
only the new turn. A stateless follow-up uses the full preserved assistant
message. Provider storage, permissions and retention are host responsibilities.

For a completed OpenAI Responses handle, retain ToolCalls along with the original
tool schema digests and forced selection. Rebuild and an authorized Get compare
the observed call IDs and names with that binding. On mismatch, keep the
original record for investigation and stop. Do not retry with a rewritten handle.

## Anthropic Messages v2

1. Finish pending jobs and paused messages on the original client. Save
   the scoped wire history, tool IDs and signatures before updating.
2. Import github.com/anthropics/anthropic-sdk-go/v2 and its option package.
   Pass the address of the v2 client to WithClient. Migrate direct access
   to MessageParam.Content to OfUser.Content or OfAssistant.Content
   after checking the selected role.
3. Remove temperature, top_p and top_k from Anthropic settings. Configure
   an explicit model and verify that the endpoint accepts 2026-10-21.
   Do not override version headers or add retries in your transport.
4. For OutcomePaused, preserve the required scoped message annotation.
   AssistantMessage marks a pause without this record unavailable for
   continuation. An empty pause cannot resume. Store the entire response
   in trusted storage. The SDK cannot authenticate caller-edited history.
   On pause_turn, keep the complete assistant message and authorize the
   next request explicitly. Never dispatch a paused response as a tool
   package. If signed state is incomplete, stop and use an intact original
   copy. For rollback restore the client, adapter, module files, profiles
   and history from the same snapshot.

### Ollama client and server

Pin the Go client to v0.40.25 with the updated adapter. Verify the [route and risk matrix](../adapter/ollama/README.md#published-advisory-scope) before enabling a deployment. Record the server image, configuration, model digest, template, tokenizer and immutable model-store snapshot independently of the application build. Stop dispatch and drain active streams before either rollback.

* Client rollback restores the previous application build or its matched adapter, go.mod and go.sum together. Keep the server and model digest fixed. Recheck the serialized schema, thinking, correlation and cancellation before restoring traffic.
* Server rollback keeps the current application and restores only a previously approved daemon image and configuration against a copy of the pinned model store. Verify the model digest before and after startup. Never pull a floating tag during rollback. If storage or model formats differ, leave the route disabled. Recheck Chat with and without tools in isolation and reapprove the endpoint profile before use.

### Local functions and actions

* For pure functions import `github.com/skosovsky/prompty/localtools`. Change the qualifier on TypedTool, NewTypedTool, TypedToolRegistry, NewTypedToolRegistry, RegisterTool, DecodeToolArgs and ExecuteWithTypedTools. See the [executable DTO example](../localtools/example_test.go). Complete registration before sharing a registry. Keep the original tool definitions and bind ToolScope on the execution. On failure discard history and inspect `*localtools.CallError` with errors.As for ID, Name and the underlying cause. The first failed function stops the batch. Tool validation results contain generic feedback and the host can inspect ToolCallError.
* For a custom dispatcher use a pure `prompty.ToolValidator` and `prompty.AdmitToolCalls` on the entire response. For preflight before the model call use `prompty.PrepareToolAdmission` and then `plan.Admit` on the response from that execution. Validate access separately. Remove ToolInvoker implementations and registry.InvokeTool calls. No dispatch by name and raw JSON is exposed.
* For actions requiring consent, recovery or access rechecks use the separate [integration/toolsy module](../integration/toolsy/README.md). Replace ToolInvoker with dispatch.New on an authorized view, Request, Admit or AdmitStream, then Batch.RunDurable for recovery or Batch.Run for in-memory execution. Use Execution after success. Keep the provider CallID separate from host operation, attempt and activity IDs. On failure inspect Pending and Outcomes. Do not retry a partly executed batch without reconciling its effects.

## Unfinished host actions

Remove the example's ResumeApproval loop. Its cursor lived only in process
memory. SaveResponse retained provider history without a verified mapping
to operations, attempts and committed effects. There is no portable checkpoint
to convert. Finish outstanding sessions with the previous isolated executor
where its evidence still exists, or reconcile them manually against the system
of record. Keep the originals for that review. Never infer a fresh authorization
or create a new operation from a saved tool call.

For new runs adopt [RunDurable and Resume](../integration/toolsy/README.md#restart-after-approval-or-lost-delivery).
Accept only `prompty.dispatch.v1` and stop on an unknown format, missing head,
changed policy, or expired authority. The [two-process example](../examples/host_dispatch/README.md#restart-a-stopped-batch)
covers duplicate delivery and recovery from committed receipts.
