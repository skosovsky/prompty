# Host tool dispatch

Use `localtools.ExecuteWithTypedTools` only for pure local functions.
The first handler failure stops the batch and returns a `localtools.CallError`
with the original ID and cause. Failed calls produce no history.

The supported bridge to toolsy is [integration/toolsy](../integration/toolsy/README.md).
Import it as dispatch. The [example](../examples/host_dispatch/README.md) owns application
policy, the provider calls and the lifetime of its registry. The host authenticates
the subject, supplies the independent access decision, decides consent, and assigns
operation, attempt and activity identities from trusted state. Never derive these
from model arguments, the tool name, CallID or argument equality. toolsy owns
RegistryView, Session, canonicalization, final validation, execution and its operation
protocol. prompty keeps the original scope, admits whole batches, orders calls, stops
and constructs the next model input. Core imports neither toolsy nor its SDK consumers.

## Dispatch transitions

| State | Input and checks | Next state |
|---|---|---|
| Unbound | New checks a nonempty independent grant against one view ID and exact names, takes its manifests and creates its session | Bound, or no bridge |
| Bound | Request checks current access, destination and original schemas and clones a scoped prompt | Ready for host dispatch |
| Sent | Admit checks the actual request, dispatch error, complete response, continuation, original schemas, optional pure validator and every ID. AdmitStream requires completed Status after consumption | Ready at zero, final answer without calls, or rejected before effects |
| Ready | Run checks context, access and continuation, then delegates once to Session.RunCall with a session-bound RunEnv or to the selected Activity | Evidence recorded at the current cursor |
| Recorded | Cancellation, revocation, Go failure, unknown outcome, denial, pending approval, control, error in progress, invalid projection or unapproved business error | Stopped, cause preserved, no complete history or automatic retry |
| Recorded | Normal success or explicitly allowed safe error result | Append under original ID, advance one, repeat or finish |
| Finished | Execution returns a clone with one assistant message followed by the ordered results | Host decides whether to make another request |

The host passes the same checked request used for dispatch and supplies the exact
destination even for a custom provider. Never pass an assembled stream prefix to
Admit. Use AdmitStream after Events has returned. The bridge rechecks authority and the full manifest set at
each boundary. Keep tool manifests immutable. Register dispatch.ObserveExecution
with toolsy.WithOnAfterExecute to retain typed errors before Session aggregation.
MapBusinessErrors forwards the wrapped tool's prepared execution support and
delegates independent host input checks to toolsy.AdmitInput. Bridge.Admit
does not invoke that binder. For typed actions use the final handler adapters
below even with IsError disabled.
Without them, toolsy can select a single cause before middleware sees the error. Enforce access atomically at the effect as well. A denied request cannot
undo prior effects. Use a new session boundary for another principal.

## Pure admission contract

`AdmitToolCalls(ctx, execution, response, validator)` returns owned, complete
`[]ToolCallPart` in source order, or no admitted calls and an error. It never calls
a provider or tool handler. Inputs are snapshotted; callers must not mutate them
concurrently. `ToolValidator` must be pure and concurrency-safe when shared.

Before returning calls it checks context, the retained execution scope, original
schema compilation, response metadata/outcome, continuation availability,
correlation (including confirmed name-only correlation), complete object arguments,
and all execution schemas plus caller validation. Even the last invalid call
rejects the whole batch. Compiler isolation follows the existing schema contract.
Provider-lowered schemas must never substitute for original execution schemas.
An empty completed response admits an empty batch. Refusal, incomplete and paused
provider outcomes are rejected; provider pause differs from host tool approval.

Response scope/metadata/outcome failures retain a cloned response in `ToolDispatchError`.
Argument failures use `ToolCallError` with original causes, a cloned response and
validation feedback. Feedback is diagnostic only; it is not approval to send error
strings to a model. Context causes remain discoverable via `errors.Is`. Admission
is not authentication and cannot roll back effects or prevent host-side races.
Hosts revalidate admission when resuming against changed policy or execution.

## Result policy

Project accepts a model-facing structured application/json document or UTF-8
text/plain with text delivery. Require matching envelope and result, with no
second JSON encoding. Empty or no-op successes require explicit opt-in. Require an
explicitly enabled dispatch.NewBusinessError returned alone and mapped by dispatch.MapBusinessErrors
on the original call. Typed handlers must return a zero result and use dispatch.BusinessHandler or
dispatch.TypedBusinessHandler as the final adapter. Require confirmation by the toolsy after
hook dispatch.ObserveExecution before emitting a constant IsError
result on Anthropic or Gemini. All other errors stop. Keep host effects, progress,
controls and private diagnostics out of history. Use CallContext for trusted subject and scope. Record receives full private outcomes. Halt and silent yield completion policies stop the batch after success. A stopped batch cannot be restarted
by calling Run. Reconcile uncertain effects through the host's operation store.

## Stream lifecycle ownership

One caller owns `Events()`. `Stream.Close()` is callback-safe, concurrent and
nonblocking: it requests cancellation, not cleanup completion. The caller closes
a completion channel only after consumption and its unwind finish. A separate
resource owner can join that channel in lifetime cleanup, retaining its permit
until cleanup completes. A callback calls `stream.Close()` directly; it must not
call the joining lifetime cleanup or wait for its own consumption to exit.

Close before consumption avoids provider dispatch. Cancellation is cooperative;
callback/transport work must honor it. No polling of Status, hidden producer,
retry, rollback or remote-rejection guarantee is introduced.

## Migration

For pure local functions, use `localtools.ExecuteWithTypedTools`. For native ID or
approval, replace ToolInvoker with the bridge and a checked provider call. Inspect business outcomes even when the
Go error is nil. Replace history built from `TextContent` with `AssistantMessage()`
and explicit `StatePreserve` persistence. Use consumption completion to join stream
cleanup. The recipe provides an offline contract test, not live provider, IAM or
durable-run certification.

## Recover a durable batch

The host pre-registers a unique run ID, a fresh subject/account/contract binding,
an expiry and the immutable request and response encoded with StatePreserve.
Use opaque, non-secret IDs. Keep confidential wire data, signatures, projected
results and approvals in protected host storage. Keep the authoritative head
independent of the checkpoint bytes. Validate the persisted shape before
constructing StoredRun. Reject repeated keys, unknown fields, invalid text,
missing fields and malformed records. Stamp compares typed values only.
The example requires the exact JSON encoding written by its own store.
For the separate request and response wire values use encoding/json as in
the example, or encoding/json/v2 with json.DefaultOptionsV1() from encoding/json.
The default v2 omission rules can change which content fields are emitted. A digest stored alongside untrusted data
cannot authenticate that data.

Call Batch.RunDurable on a freshly admitted batch instead of Run. On another
process call Bridge.Resume with a host and a reply for exactly one wait.
The versioned checkpoint (prompty.dispatch.v1) is a set of references. It binds
the run, subject, account, contract revision, expiry, view, destination, projection
and original exchange, every provider call, operation, attempt and activity ID,
spent attempts, and the ordered fingerprints of accepted model results. Their
count is the next cursor. The wait records its kind, ID and approval binding
fingerprint where applicable. Stamp treats nil and empty checkpoint sequences
(IDs, Spent and Accepted) as equivalent for storage with either Go JSON codec.
Argument and manifest values retain their original distinctions. The wait ID correlates a reply and confers no permission.

| Durable state | Required evidence | Action |
|---|---|---|
| Registered | Fresh host source, initial admission, no prior checkpoint or effects | Atomically claim the run and persist receipt wait before calling A |
| Receipt wait | Only the successful claimant can dispatch. A direct pre-effect toolsy approval challenge binds the operation | Persist approval wait, return the typed stop. A save error returns both causes. Reload the authoritative head to distinguish rejection (receipt) from a lost acknowledgment (approval) |
| Approval wait | Matching wait, authenticated affirmative decision, no previous effect, fresh host attempt and current toolsy grant for the actual prepared arguments | Repeat admission, claim receipt wait atomically and dispatch only this call |
| Receipt wait after interruption | Host independently checks authorization and obtains a completed receipt for this same binding and identity | Project the recorded outcome. No executor retry. Missing, contradictory or uncertain evidence stops the run |
| Accepted result | Persist the projected result and its fingerprint together with the next claim or completion | Only the winning owner may advance. Recheck authority before the next action |
| Complete | Successful final commit, current owner and valid continuation | Read the accepted history using the completion ID, including after a lost final acknowledgment. The host fences and deduplicates model handoff separately |

Load must authenticate the active owner, recheck subject, account, rights, contract,
expiry and provider signatures against trusted records. Commit compares the
previous trusted head and current owner atomically. Under the same lock verify
the previous checkpoint exists and its Stamp matches that head. Reject expired
authority, a deleted record or any corruption. Commit updates the protected head
and never recreates a missing run. Losing ownership invalidates pending writes.
The host must fence stale workers at the effect and model handoff as well.
The bridge compares StatePreserve fingerprints and repeats admission on restore.
Authorize verifies the exact wait, binding and decision before issuing an attempt.
The host and toolsy must validate authorization and idempotency again at the
operation boundary. Lookup is read-only. It may recover a committed receipt
after lost delivery. A timeout, denial, partial effect or missing record never
authorizes another invocation. Do not serialize grants or infer success from a
saved Response. Activity orchestration and durable effect records remain external.

Treat any Commit error as unconfirmed. Load the trusted head again before
choosing a reply. Never fall back to Run. In particular, a lost acknowledgment
can leave the next operation claimed without a receipt. Stop and reconcile.
A completed checkpoint accepts only its own Reply("") for a read-only recovery.
Access, scope, signatures, original calls and all accepted results are checked
again. Repeated reads cannot dispatch an action. The owner must atomically
reserve model delivery using the stable completion ID before sending, and
reconcile uncertain model delivery separately. The bridge makes no model calls.

Store the private stop reason and typed evidence in the host journal under
(run ID, operation ID, attempt ID). The checkpoint references that record via
Scope and IDs at the accepted prefix length. Use Record for executor evidence
and persist the returned error as well, including any failure to save the wait.
If the worker died first, receipt wait with no record means unknown. Never put
errors, arguments, approvals or provider bytes into public wait IDs.
