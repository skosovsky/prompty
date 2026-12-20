package ollama

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/ollama/ollama/api"

	"github.com/skosovsky/prompty/adapter"
)

// ChatClient is the host-owned official SDK Chat operation port.
// Production hosts inject *api.Client; the interface also permits offline doubles.
// SDK-OLLAMA-NUM and SDK-OLLAMA-FRAME in docs/official-sdk-migration.md
// describe decoding/scanner limits; this port makes no raw fidelity guarantee.
type ChatClient interface {
	Chat(context.Context, *api.ChatRequest, api.ChatResponseFunc) error
}

// SDK errors may contain provider bodies or host URLs. Preserve only safe
// cancellation and adapter callback categories, without parsing provider payloads.
type chatCallbackError struct{ cause error }

func (e *chatCallbackError) Error() string { return e.cause.Error() }
func (e *chatCallbackError) Unwrap() error { return e.cause }

func safeChatError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if callback, ok := errors.AsType[*chatCallbackError](err); ok {
		return callback.cause
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded,
		adapter.ErrMalformedArgs, adapter.ErrInvalidResponse} {
		if errors.Is(err, cause) {
			return cause
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return adapter.ErrInvalidResponse
}

// The SDK client hides its URL. Hosts must declare the actual route, including
// a negative profile for private proxies to Cloud.
func (a *Adapter) checkFormat(model string, structured bool) error {
	if !structured {
		return nil
	}
	route := strings.TrimSpace(a.endpoint)
	if !strings.Contains(route, "://") && !strings.HasPrefix(route, "//") {
		route = "//" + route
	}
	endpoint, err := url.Parse(route)
	if err != nil {
		return adapter.ErrUnsupportedCapability
	}
	host := strings.TrimSuffix(strings.ToLower(endpoint.Hostname()), ".")
	// Match the SDK's source suffix grammar. A registry port and a
	// model basename ending in "-cloud" do not select a cloud route.
	cloud := false
	if _, suffix, found := strings.CutLast(model, ":"); found {
		tag := strings.ToLower(strings.TrimSpace(suffix))
		cloud = tag == "cloud" || (!strings.Contains(tag, "/") && strings.HasSuffix(tag, "-cloud"))
	}
	if host == "ollama.com" || strings.HasSuffix(host, ".ollama.com") || cloud {
		return adapter.ErrUnsupportedCapability
	}
	return nil
}
