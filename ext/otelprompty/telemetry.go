package otelprompty

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/skosovsky/prompty/internal/diagnostic"
	"github.com/skosovsky/prompty/internal/errclass"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

const operationFailure = "operation_failure"
const tracerName = "github.com/skosovsky/prompty/ext/otelprompty"

var errCallerPanic = errors.New("prompty: caller port panic")

// SemanticConventionsRevision pins the Development GenAI conventions used here.
const SemanticConventionsRevision = "d0e74ba6c48bcc4ded473b1828a8212f06b23753"

// Observation is a projection input. DTO collections are isolated from the
// invocation. Err preserves identity; the host must not mutate error objects.
// Resource is an owned operation-specific DTO supplied by explicit wrappers.
type Observation struct {
	// SuppressGenerationUsage retains response metadata for resource observations
	// without billing a previously observed generation again.
	SuppressGenerationUsage bool
	Operation               string
	Provider                string
	RequestModel            string
	ResponseModel           string
	Outcome                 string
	ErrorCategory           string
	Execution               *prompty.PromptExecution
	Response                *prompty.Response
	Err                     error
	StreamStatus            *prompty.StreamStatus
	Resource                any
	ResourceStatus          string
	ResourceKind            string
	ResourceTokenCount      *int64
}

// Projection explicitly selects/redacts additional telemetry. Returned values
// may contain sensitive information; exporter policy remains host-owned.
type Projection func(context.Context, Observation) []attribute.KeyValue

// Option configures invocation and explicit operation wrappers.
type Option func(*config)
type config struct {
	tracerName string
	tracer     trace.Tracer
	provider   trace.TracerProvider
	projection Projection
}

// WithTracerName selects the instrumentation scope name.
func WithTracerName(name string) Option { return func(c *config) { c.tracerName = name } }

// WithTracer selects a caller-owned tracer without global configuration.
func WithTracer(tracer trace.Tracer) Option { return func(c *config) { c.tracer = tracer } }

// WithTracerProvider selects a caller-owned provider without global configuration.
func WithTracerProvider(provider trace.TracerProvider) Option {
	return func(c *config) { c.provider = provider }
}

// WithProjection enables explicit host projection of content and sensitive metadata.
func WithProjection(projection Projection) Option {
	return func(c *config) { c.projection = projection }
}

func resolveConfig(opts []Option) *config {
	cfg := new(config)
	cfg.tracerName = tracerName
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	if cfg.tracer == nil {
		schema := trace.WithSchemaURL("https://opentelemetry.io/schemas/semconv-genai-dev/0.1.0-dev")
		if cfg.provider != nil {
			cfg.tracer = cfg.provider.Tracer(cfg.tracerName, schema)
		} else {
			cfg.tracer = otel.Tracer(cfg.tracerName, schema)
		}
	}
	return cfg
}

type operationSpan struct {
	ctx  context.Context
	span trace.Span
	cfg  *config
	once sync.Once
}

// begin transfers span ownership to operationSpan.finish, including lazy lifecycle closeout.
//
//nolint:spancheck // Ownership is returned explicitly and ended exactly once by finish.
func begin(ctx context.Context, cfg *config, obs Observation) (context.Context, *operationSpan) {
	spanCtx, span := cfg.tracer.Start(
		ctx,
		obs.Operation,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(requestAttributes(obs)...),
	)
	return spanCtx, &operationSpan{ctx: spanCtx, span: span, cfg: cfg, once: sync.Once{}}
}
func (s *operationSpan) finish(obs Observation) {
	s.once.Do(func() {
		// Calling End directly as a deferred function lets the SDK record
		// in-flight panics as exceptions, including arbitrary error hook text.
		defer func() { s.span.End() }()
		obs = normalizeObservation(obs)
		s.span.SetAttributes(resultAttributes(obs)...)
		if obs.Err != nil {
			s.span.SetAttributes(attribute.String("error.type", obs.ErrorCategory))
			if obs.ErrorCategory != "provider_refusal" && obs.ErrorCategory != "provider_incomplete" &&
				obs.ErrorCategory != "consumer_stop" &&
				obs.ErrorCategory != "closed" {
				s.span.SetStatus(codes.Error, obs.ErrorCategory)
			}
		}
		if s.cfg.projection != nil {
			s.project(obs)
		}
	})
}

// finishOnReturn is deferred directly by synchronous wrappers. The panic value
// stays on the caller's stack and is never supplied to telemetry projection.
func (s *operationSpan) finishOnReturn(obs *Observation) {
	if value := recover(); value != nil {
		obs.Err, obs.ErrorCategory = errCallerPanic, "caller_panic"
		s.finish(*obs)
		panic(value)
	}
	s.finish(*obs)
}

// Projection runs inside the operation boundary. Never let the SDK record
// a recovered projection panic as an exception or replace the caller's result.
func (s *operationSpan) project(obs Observation) {
	defer func() {
		if recover() != nil {
			s.span.SetAttributes(attribute.Bool("prompty.projection.failed", true))
		}
	}()
	attrs := s.cfg.projection(s.ctx, cloneObservation(obs))
	s.span.SetAttributes(attrs...)
}

func requestAttributes(obs Observation) []attribute.KeyValue {
	op := obs.Operation
	key := "gen_ai.operation.name"
	switch op {
	case "response.get":
		op = "fetch_response"
	case "generate_content", "chat":
	default:
		key = "prompty.operation.name"
	}
	return []attribute.KeyValue{attribute.String(key, op), attribute.String("prompty.operation.scope", "logical")}
}

func normalizeObservation(obs Observation) Observation {
	if obs.Response != nil {
		if obs.Provider == "" {
			obs.Provider = obs.Response.Diagnostics.Profile.Provider
		}
		if obs.RequestModel == "" {
			obs.RequestModel = obs.Response.Diagnostics.Profile.Model
		}
		if obs.ResponseModel == "" {
			obs.ResponseModel = obs.Response.Model
		}
		if obs.Outcome == "" {
			obs.Outcome = string(obs.Response.Outcome)
		}
	}
	// RemoteResult can panic after the stream has already stopped.
	// Report that failure without changing the stream's terminal state.
	if obs.ErrorCategory != "caller_panic" && obs.StreamStatus != nil &&
		obs.StreamStatus.State == prompty.StreamCanceled {
		switch obs.StreamStatus.StopReason {
		case prompty.StreamStopConsumer:
			obs.ErrorCategory = "consumer_stop"
		case prompty.StreamStopClosed:
			obs.ErrorCategory = "closed"
		case prompty.StreamStopCanceled:
			fallthrough
		default:
			obs.ErrorCategory = "cancellation"
		}
		return obs
	}
	if obs.ErrorCategory == "" {
		obs.ErrorCategory = errclass.Inspect(
			operationFailure,
			func() string {
				if errclass.Failed(obs.Err) {
					return operationFailure
				}
				return errorCategory(obs.Err, obs.Response)
			},
		)
	}
	return obs
}

func resultAttributes(obs Observation) []attribute.KeyValue {
	var attrs []attribute.KeyValue
	switch prompty.Outcome(obs.Outcome) {
	case prompty.OutcomeCompleted,
		prompty.OutcomeToolCalls,
		prompty.OutcomeRefusal,
		prompty.OutcomeIncomplete,
		prompty.OutcomePaused:
		attrs = append(attrs, attribute.String("prompty.outcome", obs.Outcome))
	}
	if obs.ResourceKind != "" {
		attrs = append(attrs, attribute.String("prompty.resource.kind", obs.ResourceKind))
	}
	if knownStatus(obs.ResourceKind, obs.ResourceStatus) {
		attrs = append(attrs, attribute.String("prompty.resource.status", obs.ResourceStatus))
	}
	if obs.ResourceTokenCount != nil && *obs.ResourceTokenCount >= 0 {
		attrs = append(attrs, attribute.Int64("prompty.resource.token_count", *obs.ResourceTokenCount))
	}
	if obs.StreamStatus != nil {
		switch state := obs.StreamStatus.State; state {
		case prompty.StreamCreated,
			prompty.StreamRunning,
			prompty.StreamFailed,
			prompty.StreamCompleted,
			prompty.StreamCanceled:
			attrs = append(attrs, attribute.String("prompty.stream.state", string(state)))
		}
		if mode := obs.StreamStatus.Mode; mode == prompty.StreamNative || mode == prompty.StreamBuffered {
			attrs = append(attrs, attribute.String("prompty.stream.mode", string(mode)))
		}
	}
	if obs.Response != nil && !obs.SuppressGenerationUsage {
		attrs = append(attrs, usageAttributes(obs.Response.Diagnostics.Profile.Provider, obs.Response.Usage)...)
	}
	return attrs
}

func knownStatus(kind, status string) bool {
	switch kind {
	case "batch":
		switch prompty.BatchStatus(status) {
		case prompty.BatchQueued,
			prompty.BatchRunning,
			prompty.BatchCanceling,
			prompty.BatchEnded,
			prompty.BatchFailed,
			prompty.BatchExpired,
			prompty.BatchCanceled,
			prompty.BatchUnknown:
			return true
		}
	case "cache":
		switch prompty.CacheResourceState(status) {
		case prompty.CacheResourceActive,
			prompty.CacheResourceExpired,
			prompty.CacheResourceDeleted,
			prompty.CacheResourceUnknown:
			return true
		}
	case responseResource:
		switch prompty.RemoteResponseStatus(status) {
		case prompty.RemoteResponseQueued,
			prompty.RemoteResponseRunning,
			prompty.RemoteResponseCompleted,
			prompty.RemoteResponseFailed,
			prompty.RemoteResponseIncomplete,
			prompty.RemoteResponseCanceled,
			prompty.RemoteResponseUnknown:
			return true
		}
	}
	return false
}

// Use only the response profile. A request override cannot attest which
// provider produced counters in a raw or partial response.
func usageAttributes(provider string, u prompty.Usage) []attribute.KeyValue {
	if u.Validate() != nil {
		return nil
	}
	input, output := inclusiveTokens(provider, u)

	counters := []struct {
		counter prompty.UsageCounter
		key     string
		value   int
	}{
		{prompty.UsagePrompt, "gen_ai.usage.input_tokens", input},
		{prompty.UsageCompletion, "gen_ai.usage.output_tokens", output},
		{prompty.UsageTotal, "prompty.usage.total_tokens", u.TotalTokens},
		{prompty.UsageCacheRead, "gen_ai.usage.cache_read.input_tokens", u.PromptTokensCached},
		{prompty.UsageCacheWrite, "gen_ai.usage.cache_write.input_tokens", u.PromptTokensCacheCreation},
		{prompty.UsageReasoning, "gen_ai.usage.reasoning.output_tokens", u.CompletionTokensReasoning},
	}
	var attrs []attribute.KeyValue
	for _, counter := range counters {
		if counter.value >= 0 && slices.Contains(u.Known, counter.counter) {
			attrs = append(attrs, attribute.Int(counter.key, counter.value))
		}
	}
	return attrs
}

func errorCategory(err error, resp *prompty.Response) string {
	if errclass.Matches(err, context.Canceled) || errclass.Matches(err, context.DeadlineExceeded) {
		return "cancellation"
	}
	switch diagnostic.Classify(err) {
	case diagnostic.Recording:
		return "capture_failure"
	case diagnostic.Decode, diagnostic.Schema:
		return "schema_failure"
	case diagnostic.Protocol:
		return "protocol_failure"
	case diagnostic.Transport:
		return "transport_failure"
	case diagnostic.Other:
	}
	if errclass.Matches(err, adapter.ErrUnsupportedContentType) {
		return "unsupported_content"
	}
	if errclass.Matches(err, adapter.ErrUnsupportedRole) {
		return "unsupported_role"
	}
	if isPreflightError(err) {
		return "preflight_rejection"
	}
	// A retained provider outcome is a separate fact. Only a matching outcome
	// error (or no error) classifies the provider outcome itself; an unrelated
	// unknown error remains an operation failure without guessed transport stage.
	if err != nil && (resp == nil || !onlyOutcomeCauses(err, resp.Outcome)) {
		return operationFailure
	}
	if resp != nil {
		if resp.Outcome == prompty.OutcomeRefusal {
			return "provider_refusal"
		}
		if resp.Outcome == prompty.OutcomeIncomplete {
			return "provider_incomplete"
		}
	}
	if err != nil {
		return operationFailure
	}
	return ""
}

func cloneObservation(obs Observation) Observation {
	if obs.Execution != nil {
		obs.Execution = obs.Execution.Clone()
	}
	obs.Response = ownedResponse(obs.Response)
	if obs.StreamStatus != nil {
		status := *obs.StreamStatus
		status.Result = ownedResponse(status.Result)
		status.Identity.PartIDs = slices.Clone(status.Identity.PartIDs)
		obs.StreamStatus = &status
	}
	if obs.ResourceTokenCount != nil {
		value := *obs.ResourceTokenCount
		obs.ResourceTokenCount = &value
	}
	return obs
}

func ownedResponse(resp *prompty.Response) *prompty.Response {
	return prompty.CloneResponse(resp)
}

func isPreflightError(err error) bool {
	return errclass.Matches(err, adapter.ErrInvalidModel) || errclass.Matches(err, adapter.ErrNoRuntimeDescriptor) ||
		errclass.Matches(err, adapter.ErrUnsupportedCapability) ||
		errclass.Matches(err, adapter.ErrUnsupportedCombination) ||
		errclass.Matches(err, adapter.ErrInvalidProfileOverride) ||
		errclass.Matches(err, adapter.ErrCapabilityRequirement) ||
		errclass.Matches(err, adapter.ErrUnknownProfile) ||
		errclass.Matches(err, adapter.ErrInvalidProfile) ||
		errclass.Matches(err, adapter.ErrNilExecution) ||
		errclass.Matches(err, adapter.ErrInvalidProviderSettings) ||
		errclass.Matches(err, adapter.ErrStructuredOutputNotSupported) ||
		errclass.Matches(err, prompty.ErrToolScope) ||
		errclass.Matches(err, prompty.ErrCapabilityProfile) ||
		errclass.Matches(err, prompty.ErrSchemaUnsupported) ||
		errclass.Matches(err, prompty.ErrSchemaValidatorRequired)
}

// onlyOutcomeCauses checks every leaf, rather than finding one matching sentinel
// among unrelated joined failures. Wrappers preserve their single cause; joins
// qualify only when each branch ends in a matching typed provider outcome.
//
//nolint:errorlint // Inspect each direct node: errors.As would skip unrelated joined leaves.
func onlyOutcomeCauses(err error, outcome prompty.Outcome) bool {
	stack := []error{err}
	for len(stack) > 0 {
		n := len(stack) - 1
		current := stack[n]
		stack = stack[:n]
		switch cause := current.(type) {
		case *errclass.BranchError:
			stack = append(stack, cause.Cause())
		case *prompty.OutcomeError:
			if cause == nil || cause.Outcome != outcome {
				return false
			}
		case interface{ Unwrap() []error }:
			children := cause.Unwrap()
			if len(children) == 0 {
				return false
			}
			stack = append(stack, children...)
		case interface{ Unwrap() error }:
			stack = append(stack, cause.Unwrap())
		default:
			return false
		}
	}
	return true
}
