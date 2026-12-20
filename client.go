package prompty

import "context"

// SyncInvoker performs one synchronous model exchange.
// Implementations must check required guarantees against their effective
// destination before dispatch and fail closed when they cannot establish them.
// Helpers enforce local schema/outcome/tool contracts but cannot independently
// inspect an arbitrary host implementation's transport, profile or SDK ports.
// Use a checked adapter client, or delegate unchanged executions to one, when
// provider preflight is required. Wrappers must not discard requirements or
// replace requested native streaming with buffered execution.
type SyncInvoker interface {
	Execute(ctx context.Context, exec *PromptExecution) (*Response, error)
}

// Invoker adds streaming to SyncInvoker. Chain middleware requires both methods.
type Invoker interface {
	SyncInvoker
	ExecuteStream(ctx context.Context, exec *PromptExecution, mode StreamMode) *Stream
}
