# Dispatch actions through toolsy

Import `dispatch "github.com/skosovsky/prompty/integration/toolsy"`.
Register handlers once in toolsy. For actions, install
`toolsy.WithOnAfterExecute(dispatch.ObserveExecution)` when building the registry.
The hook captures the error visible after middleware. For typed tools also install
the final handler adapter below even when AllowBusinessError is false.
Otherwise toolsy can discard joined causes before middleware observes them. Without this hook, treat any stopped call as requiring
reconciliation. An in-process Activity delegating to Session.RunCall with the supplied context
uses the same observation as local execution. A remote Activity must preserve
those causes itself. Handled errors of nested tools stay with the caller.
With those adapters, Run, Pending, Record and Fact.Cause retain both handler and middleware failures.
Inspect the outcome passed to Record even if the Go error is nil. A concurrent
stop, including cancellation, preserves ExecutionError in the returned cause.
Check for an unknown operation outcome before considering any retry. Use the application DTO in a typed tool.
For pure functions without external effects see [localtools](../../localtools).
For a runnable two-turn example see [host_dispatch](../../examples/host_dispatch).

## Preserve handler and middleware errors

Install MapBusinessErrors as the outermost registry middleware.
For toolsy.NewTool pass `dispatch.BusinessHandler(name, handler)` directly as the handler.
For toolsy.NewTypedTool set `spec.Handler = dispatch.TypedBusinessHandler(spec.Name, spec.Handler)`
immediately before construction. Use the registered name. The middleware binds rejections to the original tool name and call ID. These adapters inspect the original return
before toolsy can select one error from a chain. Return the zero result on rejection.
MapBusinessErrors preserves prepared execution when the wrapped tool supports it.
For operations install toolsy.WithExecutionProfile on this registry. Read the
trusted binding with dispatch.IdentityFromContext in Prepare. A pending approval
stops before the handler. The host may independently use toolsy.AdmitInput
on a registered typed tool. It may run the binder and never grants permission.
Never wrap the adapted handler again. Put application decorators inside it.

```go
registry, err := toolsy.NewRegistryBuilder(toolsy.WithOnAfterExecute(dispatch.ObserveExecution)).
    Use(dispatch.MapBusinessErrors).
    Add(action).
    Build()
```

## Replace ToolInvoker

1. Remove the name and JSON invocation adapter. Create one RegistryView with
   explicit allowed names. Refuse an empty selection. Never pass nil to Subset.
   Supply an independent Access callback that reads the current authenticated
   principal's authorized names and approved snapshot ID from trusted state.
   Copying this information from the requested view defeats the check.
2. Bind the provider, endpoint and selected model to Config.Destination.
   Set Config.ForcedTool for a fixed choice across requests. Limit the catalog
   through the view and grant. Use a separate
   bridge for each authority boundary. Use Request on a prompt without local
   declarations. Keep the original schemas even if the SDK lowers them. The bridge uses the
   same JSON encoding as the toolsy view, including null values for nil slices.
   The serialized $schema sets the dialect. Fields excluded from JSON stay private.
3. Dispatch the returned request to the selected provider. Allocate a fresh
   host binding for each local call in response order. Preserve CallID verbatim.
   Supply separate, nonempty OperationID, AttemptID and ActivityID values,
   unique across the batch including provider IDs. Do not reuse a native ID
   already present in a call or result in the input history. Persist these bindings
   before effects. Never infer them from arguments or model output.
4. Pass the actual request, full response and send error to Admit. For a stream
   consume Events once and use AdmitStream. Discard partial responses.
   Admission checks all calls before dispatch. Optional Validator must be pure.
   toolsy performs final binding and validation at execution time.

```go
func dispatchTurn(ctx context.Context, bridge *dispatch.Bridge,
    sent *prompty.PromptExecution, response *prompty.Response, sendErr error,
    ids []dispatch.Identity,
) (*prompty.PromptExecution, *prompty.Response, error) {
    batch, err := bridge.Admit(ctx, sent, response, sendErr, ids)
    if err != nil {
        return nil, nil, err
    }
    if len(ids) == 0 {
        final, err := batch.Final()
        return nil, final, err
    }
    if err := batch.Run(ctx); err != nil {
        // Inspect batch.Pending() and batch.Outcomes() here before returning.
        return nil, nil, err
    }
    next, err := batch.Execution()
    return next, nil, err
}
```

The host sends the next request after checking current access. Run checks access
before and after each successful action. Handlers can read IdentityFromContext.
Use Config.CallContext to return a fresh toolsy.NewCallContext(subject, scope)
from the authenticated host for each action. Without it use NoSubject and NoScope.
Opaque values must be immutable or independently owned. Never derive principal
or scope from the model. A local call gets a fresh RunEnv bound to the same Session. Enforce
authorization and idempotency at the effect itself. An Activity replaces
Session.RunCall for the whole bridge and must enforce the same view, validation,
consent, operation protocol and cancellation. There is no local fallback.
Config.Record receives the complete private toolsy outcome and Go error once
after each returned execution, even on cancellation. Copy receipts and progress
there before returning, without mutating inputs. A record error stops the batch.
The host owns retention and durable writes. Outcomes keeps counts for opaque data.
CompletionHalt and CompletionSilentYield stop after success. Activity must return
the manifest completion policy. If Access revokes the grant and cancels the context in the same step,
Run and Pending retain both ErrAccess and the cancellation cause.
A stopped cursor stays stopped. Reconcile partial or unknown effects in trusted
storage. This in-memory cursor alone cannot provide durable recovery. Treat facts
and errors as private. Read them after Run exits and treat error chains as immutable.

Only model text and structured JSON pass by default. AllowEmpty permits a fixed
message for explicit empty or no-op success. AllowBusinessError permits a fixed
IsError message on Anthropic and Gemini. This opt-in requires the after hook above.
If you already have an after hook, call ObserveExecution from it with the same
arguments. Return a fresh `dispatch.NewBusinessError("private reason")` directly
as the sole error from the handler. Avoid error formatters that discard causes. The hook verifies a single rejection before RunCall combines
outcomes. Middleware must preserve the original failure. A wrapper or errors.Join
with a second cause, a previous result, or missing observation blocks projection.
An Activity delegating to toolsy must install the same handler adapter, middleware and the after hook, pass the supplied context through and preserve the
in-process error. The observation binds to the original host identities. A serialized error cannot grant permission to continue. Generic validation failures, policy decisions and errors
that have lost the local marker stop the batch. Only use the constructor for
known application refusals that the model may correct. Never wrap an unknown
effect or denial with it.
The dispatcher retains causes from all progress errors. Controls and progress errors stop dispatch, including a progress error
followed by a successful result. When using Projection.Project separately, check
the execution Go error first. See [the transition table](../../docs/host-tool-dispatch.md).

## Handoff for the toolsy example maintainer

In `toolsy/examples/host_dispatch_integration/adapters.go` replace manual
manifest conversion with New and Request on the authorized view. Replace the
call loop with Admit and RunDurable for recoverable operations. Keep principal access, consent, identity assignment
and provider transport in the host. Use Execution for the second turn. Verify
the original IDs and stop on the first pending approval. This change belongs
in the consuming repository after the module tag is available.

## Restart after approval or lost delivery

Use [the durable transitions](../../docs/host-tool-dispatch.md#recover-a-durable-batch)
for actions that can outlive the worker. Register the approved source exchange
and a unique RunScope with the host before calling `batch.RunDurable(ctx, runID, host)`.
Keep the operation IDs stable even across independent workers. Never start a
replacement run to retry an uncertain effect.

On restart build a fresh Bridge and call `bridge.Resume(ctx, host, reply)`.
Construct the reply with `point.Reply(decisionID)` for an approval and
`point.Reply("")` to check a receipt or read completed history after a lost
acknowledgment. Reload the trusted head after any commit error. Check the error
before using the batch. Read-only completion does not issue a new delivery
right. Reserve model delivery once per completion ID in the host.
A nil batch rejects the resume. A stopped batch exposes Pending and Outcomes
for this attempt. Read the durable prefix from StoredRun.Results, and the
remaining identities from `point.IDs[len(point.Accepted):]`.
Only a successful return allows Execution. Recheck the caller and fence
the owner again before forwarding it to the bound destination.

Implement Recovery on the trusted side. Use an independent authority for Load
and Commit, including an immutable registration and a non-reusable run key.
Authorize must verify an authenticated decision for this exact wait, confirm
the operation has not run, check MatchesApproval against the original private
binding and supply fresh authorization to the matching toolsy operation only.
A duplicate decision may race before Commit. Keep grant issuance idempotent
or scoped to the winning attempt. The operation profile independently binds
the actual arguments. When delegating through Activity, preserve that same
check and use a PendingApprovalError only before any effect. Preserve every
cause. An approval pause signal must have reason approval_required. Matching halt
and silent yield policies apply after success, so the approval stays resumable. A pause mixed with a
result, a conflicting completion policy or an uncertain outcome requires Lookup.
Lookup must check access and the complete operation binding, including the
attempt, and return only a committed outcome. It does not call Record again.
Preserve raw causes and any private diagnostics in the host journal.
