# Ollama adapter for prompty

Maps prompty's `PromptExecution` to Ollama Chat and returns a full `prompty.Response`, including available usage, finish outcome and exposed reasoning text.

## Install

```bash
go get github.com/skosovsky/prompty/adapter/ollama
```

## Configuration

- **Endpoint:** inject the official `api.NewClient(endpointURL, hostHTTPClient)` with `WithClient`. Host owns authentication, transport, redirects, timeout and lifecycle.
- **Model selection** requires `WithModel(id)` or a nonempty `ModelOptions.Model` on the request. The request wins. Missing or whitespace IDs fail before dispatch. Bind the exact provider, endpoint and model. See [migration and operator checks](../../docs/migration.md#explicit-model-selection).

## Implemented mappings

Chat uses the official `api.Client.Chat` for synchronous and native callback execution. `ChatClient` is an optional provider boundary for injection, not a core dependency. Finite inbound SDK numeric arguments are accepted and canonicalized from the available SDK value, including nested values, zero and fractions. Original spelling and precision lost during decoding cannot be recovered; checked schema validation applies to that value. Use string domain schemas for exact identifiers/decimals. Caller-constructed exact arguments can use json.Number. There is no replacement NDJSON parser or frame-limit constructor. SDK frame/decode behavior and numeric limitations are recorded in the [migration contract](../../docs/official-sdk-migration.md).

Ordinary tools are mapped, but native named-tool selection is not implemented. ForcedTool now fails with `adapter.ErrUnsupportedCapability`, including raw Translate, instead of adding a system instruction. A profile override cannot create that mapping; use ordinary tools without the forced guarantee or a supported adapter.

Bind caller-owned `WithProfiles(endpoint, profiles...)` to the actual injected client/model. Required unknown support fails before dispatch. SDK representability is not model capability evidence. See the [migration guide](../../docs/migration.md).

`WithClient` alone no longer implies the default endpoint. Checked execution requires `WithProfiles(actualEndpoint)` even without capability profiles; configure the SDK URL from the same caller-owned value. Missing/blank binding fails before translation or dispatch. An execution override cannot replace this binding, and the adapter does not inspect SDK-private configuration.

- **Types:** `Translate` returns `*api.ChatRequest`; `ParseResponse(raw)` expects `*api.ChatResponse`. `StreamEvents` uses native Chat callbacks with stream=true, immediate consumer-stop propagation and no sync fallback. Use checked `ExecuteStream(..., StreamNative)` with an endpoint/model-specific native capability profile; `StreamBuffered` remains a separate choice. Incoming tool arguments are complete snapshots (`Args`), not `ArgsChunk` deltas. SDK indices have no presence metadata and do not establish correlation. IDs remain provider-owned; ID-less calls stay ID-less. One-shot tool helpers permit name correlation only with explicit checked `CapabilityToolNameCorrelation` and unique batch names; tool results preserve `tool_name`.

Run the offline example with `go test -run ExampleAdapter_StreamEvents`. Usage zeros remain unknown when SDK presence is unavailable. Semantic SDK callback capture is not original NDJSON-byte or physical-attempt capture. Protocol EOF/invalid frames retain partial output; caller requests are not modified by sync/native mode selection. Tool support is model-dependent, not universal Ollama support.
- **Messages:** system, user, assistant. **Tools:** native Ollama tool definitions and tool call/result format.
- **Media:** Ollama chat request supports only `images`; this adapter accepts only `image/*` user media. For image URLs use a value `MediaPart` and call `exec.ResolvedMedia(ctx, fetcher)` before `Translate`. The resolver skips pointers. For `*MediaPart` supply resolved image bytes directly. With an unresolved URL the adapter returns `adapter.ErrMediaNotResolved`. Tool results remain text-only in this adapter.
- **Model options:** `exec.ModelOptions` maps `Model`, `Temperature`, `MaxTokens`, `TopP`, and `Stop` into the request.
- **Schema/output:** tool schemas must survive actual SDK decode/serialization without field loss or numeric rounding; unsupported shapes fail with a source pointer before dispatch. Native `ResponseFormat` maps the original schema object to `ChatRequest.Format` with no prompt injection or lowering. Both checked sync and native stream validate the final output against the original schema; stream fragments remain provisional. Exposed reasoning is a separate channel and does not enter output JSON. Opaque provider-state translation is not implemented.
- **Thinking controls:** `ProviderSettings.think` maps to top-level `ChatRequest.Think`, never `Options`. The adapter accepts booleans, null and `low`/`medium`/`high`; other named levels fail explicitly even though SDK v0.40.25 accepts arbitrary strings. Even false/null require a caller-owned profile declaring `reasoning` and a `ModelOptionsSchema` constraining allowed values. Unsupported feature combinations fail before dispatch. No model-name inference or automatic `/api/show` call.

These new features also require profile knowledge for direct `Translate`. For native output declare `native_json_schema` (`prompty.CapabilityStructuredOutput`); for native streaming additionally declare `native_stream`. Bind capabilities to your actual endpoint and model, including `ForbiddenCombinations` where needed. The [Ollama documentation](https://docs.ollama.com/capabilities/structured-outputs) currently excludes cloud structured outputs; fixtures prove serialization and local validation, not server/model support. Thinking controls are [model-specific](https://docs.ollama.com/capabilities/thinking); profiles must not permit controls merely because the SDK represents them. Run `go test -run ExampleAdapter_nativeFormatAndThink` for a complete offline SDK fixture and zero-IO negative example.
- Use `prompty.ExecuteAsText` for plain text. After a successful direct call, `response.CompletedText()` validates the outcome and text. For a stream, first consume every event and check for successful completion.

See [pkg.go.dev](https://pkg.go.dev/github.com/skosovsky/prompty/adapter/ollama) for the full API.

The [unified capability matrix](../../docs/provider-capability-matrix.md) records pinned SDKs, operation/backend limits, checked/raw guarantees and linked offline evidence. The [clear-break migration](../../docs/migration.md) covers accepted tasks38–43.

Sync Chat requires exactly one callback; native Chat owns correlated multi-frame lifecycle. Zero/multiple sync responses fail explicitly. Redirect/transport policy belongs to the host, so an explicit Chat call is not proof of exactly one physical HTTP request. EstimateTokens/EstimateTokensStrict use an approximate message counter, exclude tools/schema/native wrapping and do not certify a context window.

## Client and server evidence

| Go client | Server and model | Mode | Result |
| --- | --- | --- | --- |
| v0.40.0, v0.40.23, v0.40.24, v0.40.25 | loopback HTTP fixture, qwen3:8b request label | native Chat without tools / with lookup | TestQwenCallbacks observed content → done / content → one call → done. One POST per case. Hanoi, id_7 and city=Hanoi preserved |
| same four | same synthetic Qwen route | sync and native | TestQwenAbort rejected missing done and cancellation at callback return. One POST per case |
| v0.40.23, v0.40.24 and selected v0.40.25 | local SDK fixture | tool schema | root additionalProperties=false, nested minimum and required survived. v0.40.0 dropped the first two. Rounded enum still rejected |
| v0.40.25 | local SDK fixture | checked sync/native and raw Chat | original format validation, think=false/null on wire, contiguous thinking prefix replay, no dispatch for unsupported inputs |
| any | installed app 0.30.10, no prepared Qwen model in default store | actual local inference | NOT_RUN |
| any | Ollama Cloud or other server/model combinations | remote inference and server-side Qwen parsing | NOT_RUN |

Only the selected Go client is pinned. The fixtures exercise [Chat](https://docs.ollama.com/api/chat) serialization and callback order. They cannot validate server parsing or the quality of generated tool calls. Sync requires done. Native finish waits for successful SDK return. Treat all preceding fragments as provisional. Host transports can still introduce additional attempts. Disable redirects and retries when enforcing a physical budget.

Declare `profile.Capabilities[prompty.CapabilityStructuredOutput] = prompty.CapabilityUnsupported` for Cloud. Direct ollama.com routes, subdomains and explicit :cloud or :tag-cloud model suffixes reject Format even with an incorrect positive claim. A hidden proxy or model alias cannot be inferred from ChatClient. Bind its true capabilities explicitly. Keep Batch, managed cache, forced selection, error results and unsupported media disabled.

## Published advisory scope

Go 1.27.5, darwin/arm64, govulncheck v1.11.0, Go database dated 2026-12-16. All eight Go entries cover the entire github.com/ollama/ollama module from version zero, without a fixed version or individual unsafe symbol. Each row below applies to client v0.40.25. The linked CVEs describe separate server conditions. Do not infer a safe server version from a client pin.

* Path A runs through adapter.Translate → decodeToolSchema → api.NewToolPropertiesMap or adapter.Execute → api.Client.Chat in the standalone Chat consumer. The adapter and basic_chat test binaries also import the SDK. All three binaries returned exit 3 with the same eight IDs. The adapter package and consumer source scans returned 3. The interface alone does not establish which Chat implementation a host injects.
* Path B covers basic_chat and basic_chat/direct executables. Neither imports Ollama. Source and binary scans returned 0 for each. The core dependency inventory also excludes the SDK. These findings concern only these builds.
* For every row, A includes client symbols, B has none. Neither links Ollama server packages, model runners or management handlers. No path from these clients to the server implementation exists inside these binaries. An operator's remote daemon can still be affected. Keep each matching or unverified deployment profile blocked until remediation or a documented risk-owner decision. The [temporary release decision](#temporary-client-risk-decision) below covers only this library’s checked client profile. It grants no deployment approval.

| Go report | Server condition and component | Client path / server code in binaries | Required control and owner |
| --- | --- | --- | --- |
| [GO-2025-4251](https://pkg.go.dev/vuln/GO-2025-4251) | [management API through 0.12.3](https://nvd.nist.gov/vuln/detail/CVE-2025-63389), missing authentication | A/B as above, management absent | Platform owner isolates daemon, authenticates access and denies management on Chat ingress |
| [GO-2025-3824](https://pkg.go.dev/vuln/GO-2025-3824) | [0.6.7 registry authorization](https://nvd.nist.gov/vuln/detail/CVE-2025-51471), server.auth.getAuthorizationToken | A/B, server auth absent. Client auth.Sign is separate | Registry owner restricts registry destinations and credential scope, blocks cross-origin forwarding |
| [GO-2025-3695](https://pkg.go.dev/vuln/GO-2025-3695) | [0.5.11 server manifest handling](https://nvd.nist.gov/vuln/detail/CVE-2025-1975) | A/B, manifest loader absent | Runtime owner permits approved immutable manifests only and limits resources |
| [GO-2025-3689](https://pkg.go.dev/vuln/GO-2025-3689) | [server model processing, division by zero](https://nvd.nist.gov/vuln/detail/CVE-2024-8063) | A/B, model processor absent | Model owner verifies artifacts offline and blocks untrusted model creation |
| [GO-2025-3582](https://pkg.go.dev/vuln/GO-2025-3582) | [GGUF through 0.3.14, nil dereference](https://nvd.nist.gov/vuln/detail/CVE-2025-0312) | A/B, loader absent | Model owner restricts imports and validates provenance |
| [GO-2025-3559](https://pkg.go.dev/vuln/GO-2025-3559) | [GGUF through 0.3.14, division by zero](https://nvd.nist.gov/vuln/detail/CVE-2025-0317) | A/B, loader absent | Model owner admits only reviewed digests and isolates loading |
| [GO-2025-3558](https://pkg.go.dev/vuln/GO-2025-3558) | [GGUF through 0.3.14, out-of-bounds read](https://nvd.nist.gov/vuln/detail/CVE-2024-12055) | A/B, reader absent | Runtime owner isolates model workers and restricts artifact access |
| [GO-2025-3557](https://pkg.go.dev/vuln/GO-2025-3557) | [GGUF through 0.3.14, resource exhaustion](https://nvd.nist.gov/vuln/detail/CVE-2025-0315) | A/B, allocator absent | Runtime owner restricts uploads and enforces memory and CPU limits |

### Temporary client risk decision

The prompty release owner accepts residual risk for each of the eight rows above
from 2026-12-20 UTC until **2027-01-19 00:00 UTC** (exclusive). The basis is
the absence of the respective server component in the reviewed client, as
documented in each row. The findings remain visible. This is neither a fix nor
a classification as false positives. The decision applies only to the source
check of `adapter/ollama` on Go 1.27.5, darwin/arm64 v8.0, CGO enabled, with
the official SDK v0.40.25. It does not cover a daemon, Cloud, model, application,
test binary or another module.

[Verification](../../docs/verification.md#temporary-ollama-client-decision)
stops for review on expiry or any mismatch in the checked build or scanner
report. The release owner must reassess each affected row before a new
decision. A zero scanner exit needs no exception.

See [independent rollback](../../docs/migration.md#ollama-client-and-server).
