package gemini

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"google.golang.org/genai"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/adapter"
)

// ErrContinuation prevents a missing, expired, mismatched or unauthorized step.
var ErrContinuation = errors.New("gemini: generation step unavailable")

// GenerationLimits apply to the entire run, including the first exchange.
// Reserve must authorize one request using a 1-based step number and prior usage.
// The host owns pricing and any reconciliation after a failed dispatch.
type GenerationLimits struct {
	ExpiresAt time.Time
	Reserve   func(context.Context, int, prompty.Usage) bool
	MaxSteps  int
}

// Continuation is a single-use in-memory capability. Copies share consumption.
type Continuation struct{ state *checkpoint }

func (Continuation) String() string               { return "[gemini continuation]" }
func (c Continuation) GoString() string           { return c.String() }
func (Continuation) MarshalJSON() ([]byte, error) { return nil, ErrContinuation }

type binding struct {
	owner                *Adapter
	client               *genai.Client
	limits               GenerationLimits
	validator            prompty.SchemaValidator
	account, endpoint    string
	mode                 prompty.StreamMode
	original, translated [32]byte
	step                 int
	providerParts        int
}
type checkpoint struct {
	binding

	prefix *prompty.Response
	token  []byte
	seen   map[[32]byte]bool
	used   atomic.Bool
}

// Step implements prompty.Invoker for exactly one exchange. Apply middleware with prompty.Chain.
type Step struct{ call *generationCall }

type generationCall struct {
	owner    *Adapter
	account  string
	limits   GenerationLimits
	previous *checkpoint
	resume   bool
	started  atomic.Bool
	exchange generationExchange
	mu       sync.Mutex
	stream   *prompty.Stream
	result   *prompty.Response
	err      error
	next     *Continuation
}

type generationExchange struct {
	binding

	previous   *checkpoint
	input      *prompty.PromptExecution
	token      []byte
	blocked    bool
	sdkFailure error
	dispatched bool
	visible    strings.Builder
	seen       map[[32]byte]bool
}

// Start opts into resumable generation. account must identify the active credentials.
func (a *Adapter) Start(account string, limits GenerationLimits) *Step {
	c := new(generationCall)
	c.owner, c.account, c.limits = a, account, limits
	return &Step{call: c}
}

// Resume creates a step for an existing run. A nil handle never starts a fresh request.
func (a *Adapter) Resume(account string, previous *Continuation) *Step {
	c := new(generationCall)
	c.owner, c.account, c.resume = a, account, true
	if previous != nil {
		c.previous = previous.state
	}
	return &Step{call: c}
}

func (s *Step) invocation() *generationCall {
	if s == nil {
		return nil
	}
	return s.call
}

func (c *generationCall) prepare(
	exec *prompty.PromptExecution,
	mode prompty.StreamMode,
) (prompty.Invoker, *prompty.PromptExecution, error) {
	if c == nil || !c.started.CompareAndSwap(false, true) {
		return nil, nil, ErrContinuation
	}
	if c.owner == nil || exec == nil || strings.TrimSpace(c.account) == "" || !utf8.ValidString(c.account) ||
		c.owner.cacheAccountBinding != "" && c.owner.cacheAccountBinding != c.account {
		return nil, nil, ErrContinuation
	}
	input := exec.Clone()
	wire, err := prompty.MarshalExecution(input, prompty.WirePolicy{State: prompty.StatePreserve})
	if err != nil {
		return nil, nil, err
	}
	data, err := json.Marshal(
		[]any{wire, c.owner.profiles, c.owner.defaultModel, c.owner.nativeJSONSchema, c.owner.cacheAccountBinding},
	)
	if err != nil {
		return nil, nil, ErrContinuation
	}
	x := &c.exchange
	x.owner, x.client, x.endpoint = c.owner, c.owner.client, c.owner.endpoint
	x.original, x.account, x.mode = sha256.Sum256(data), c.account, mode
	x.limits, x.validator, x.step = c.limits, input.Validator, 1
	if c.resume {
		p := c.previous
		if p == nil || p.owner != x.owner || p.account != x.account || p.mode != mode || p.client != x.client ||
			p.endpoint != x.endpoint || p.original != x.original || p.used.Load() || p.step >= p.limits.MaxSteps {
			return nil, nil, ErrContinuation
		}
		x.previous, x.step, x.limits, x.validator = p, p.step+1, p.limits, p.validator
		input.Validator = p.validator
	}
	x.seen = make(map[[32]byte]bool)
	if x.previous != nil {
		x.providerParts = x.previous.providerParts
		maps.Copy(x.seen, x.previous.seen)
	}
	x.input = input.Clone()
	local := *c.owner
	local.exchange = x
	return adapter.NewClient(&local), input, nil
}

// Execute performs one checked request.
func (s *Step) Execute(ctx context.Context, exec *prompty.PromptExecution) (*prompty.Response, error) {
	c := s.invocation()
	inv, input, err := c.prepare(exec, "")
	if err != nil {
		return nil, err
	}
	result, err := inv.Execute(ctx, input)
	c.mu.Lock()
	if cause := ctx.Err(); cause != nil {
		err = errors.Join(err, cause)
		if result != nil {
			prior := new(prompty.Response)
			if c.previous != nil && c.exchange.dispatched {
				prior = prompty.CloneResponse(c.previous.prefix)
			}
			prior.Outcome, prior.FinishReason = "", ""
			prior.Usage = result.Usage
			prior.Diagnostics = result.Diagnostics
			prior.Model = result.Model
			prior.ContinuationUnavailable = true
			result = prior
		}
	}
	c.result, c.err = prompty.CloneResponse(result), err
	c.mu.Unlock()
	return result, err
}

// ExecuteStream defers reservation and dispatch until iteration.
func (s *Step) ExecuteStream(
	ctx context.Context,
	exec *prompty.PromptExecution,
	mode prompty.StreamMode,
) *prompty.Stream {
	c := s.invocation()
	inv, input, err := c.prepare(exec, mode)
	if err != nil {
		return prompty.ErrorStream(ctx, mode, err)
	}
	stream := inv.ExecuteStream(ctx, input, mode)
	if c.previous != nil {
		prompty.WithStreamFailurePrefix(func() *prompty.ResponseChunk {
			if !c.exchange.dispatched {
				return nil
			}
			return prefixDelta(c.previous.prefix)
		})(stream)
	}
	c.mu.Lock()
	c.stream = stream
	c.mu.Unlock()
	return stream
}

// Continuation returns the same capability on repeated reads of a clean
// CONTINUATION terminal. A checked output schema can report OutcomeError here.
func (s *Step) Continuation() (*Continuation, error) {
	c := s.invocation()
	if c == nil {
		return nil, ErrContinuation
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.result, c.err
	if c.stream != nil {
		status := c.stream.Status()
		if status.State == prompty.StreamCreated || status.State == prompty.StreamRunning {
			return nil, ErrContinuation
		}
		r, err = status.Result, status.Err
	}
	if r == nil || err != nil && !IsContinuationOutcome(err) || r.Outcome != prompty.OutcomeIncomplete ||
		r.FinishReason != string(genai.FinishReasonContinuation) {
		return nil, ErrContinuation
	}
	if report := r.Diagnostics.Capture; report != nil && len(report.Failures) > 0 {
		return nil, ErrContinuation
	}
	if c.next == nil {
		c.next = c.exchange.checkpoint(r)
	}
	if c.next == nil || c.next.state.used.Load() || !time.Now().Before(c.next.state.limits.ExpiresAt) {
		return nil, ErrContinuation
	}
	return &Continuation{state: c.next.state}, nil
}

// IsContinuationOutcome recognizes a sole CONTINUATION outcome from a
// schema check. Any additional middleware error stops the exchange.
// The caller must still obtain a valid Step.Continuation.
func IsContinuationOutcome(err error) bool {
	switch e := err.(type) { //nolint:errorlint // Reject joined secondary failures, even if one matches.
	case *prompty.OutcomeError:
		return e != nil && e.Outcome == prompty.OutcomeIncomplete &&
			e.FinishReason == string(genai.FinishReasonContinuation)
	case interface{ Unwrap() []error }:
		list := e.Unwrap()
		return len(list) == 1 && IsContinuationOutcome(list[0])
	default:
		return false
	}
}

func (x *generationExchange) checkpoint(r *prompty.Response) *Continuation {
	if len(x.token) == 0 || x.blocked || x.step >= x.limits.MaxSteps {
		return nil
	}
	for _, part := range r.Content {
		switch part.(type) {
		case prompty.ReasoningPart, prompty.TextPart:
		default:
			return nil
		}
	}
	p := new(checkpoint)
	p.binding, p.prefix, p.token = x.binding, prompty.CloneResponse(r), slices.Clone(x.token)
	p.seen = maps.Clone(x.seen)
	return &Continuation{state: p}
}

func (a *Adapter) authorizeGeneration(ctx context.Context, req *Request) error {
	if len(req.Config.ContinuationToken) != 0 {
		return ErrContinuation
	}
	x := a.exchange
	if x == nil {
		return ctx.Err()
	}
	data, err := json.Marshal([]any{req.Model, req.Contents, req.Config})
	if err != nil || x.limits.Reserve == nil || x.step > x.limits.MaxSteps || !time.Now().Before(x.limits.ExpiresAt) {
		return ErrContinuation
	}
	x.translated = sha256.Sum256(data)
	if err = ctx.Err(); err != nil {
		return err
	}
	var spent prompty.Usage
	if p := x.previous; p != nil {
		if p.translated != x.translated || !p.used.CompareAndSwap(false, true) {
			return ErrContinuation
		}
		req.Config.ContinuationToken = slices.Clone(p.token)
		spent = p.prefix.Usage
		spent.Known = slices.Clone(spent.Known)
	}
	allowed := x.limits.Reserve(ctx, x.step, spent)
	if err = ctx.Err(); err != nil {
		return err
	}
	if !allowed || !time.Now().Before(x.limits.ExpiresAt) {
		return ErrContinuation
	}
	report, err := adapter.Preflight(a.RuntimeDescriptor(), x.input, x.mode, true)
	if err != nil {
		return err
	}
	destination := report.Profile
	if err := adapter.ValidateDispatchState(a, x.input, destination); err != nil {
		return err
	}
	if h := x.input.CacheResource; h != nil {
		if err := a.ValidateCacheResource(*h, destination); err != nil {
			return err
		}
	}
	if !time.Now().Before(x.limits.ExpiresAt) {
		return ErrContinuation
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	x.dispatched = true
	return nil
}

// Extract before provider capture, preserving only the terminal checkpoint.
// A token on an intermediate chunk cannot authorize replay of later content.
func (a *Adapter) takeToken(raw *genai.GenerateContentResponse) bool {
	if raw == nil {
		return true
	}
	valid := a.validGenerationFrame(raw)
	for _, candidate := range raw.Candidates {
		if candidate != nil && len(candidate.ContinuationToken) != 0 {
			data, err := json.Marshal(raw)
			valid = valid && err == nil && len(data) <= a.responseLimit
			break
		}
	}
	a.extractToken(raw, valid)
	return valid
}

func (a *Adapter) extractToken(raw *genai.GenerateContentResponse, valid bool) {
	x := a.exchange
	if x != nil && (!valid || raw.PromptFeedback != nil) {
		x.blocked = true
	}
	for _, candidate := range raw.Candidates {
		if candidate == nil {
			continue
		}
		token := candidate.ContinuationToken
		candidate.ContinuationToken = nil
		if x == nil || len(token) == 0 {
			continue
		}
		digest := sha256.Sum256(token)
		if len(token) > a.responseLimit || candidate.Index != 0 || x.seen[digest] {
			x.blocked = true
		}
		x.seen[digest] = true
		if candidate.FinishReason == genai.FinishReasonContinuation && !x.blocked {
			x.token = slices.Clone(token)
		}
	}
}

func hasGenerationToken(raw *genai.GenerateContentResponse) bool {
	if raw == nil {
		return false
	}
	for _, candidate := range raw.Candidates {
		if candidate != nil && candidate.ContinuationToken != nil {
			return true
		}
	}
	return false
}

func (a *Adapter) validGenerationFrame(raw *genai.GenerateContentResponse) bool {
	for _, candidate := range raw.Candidates {
		if candidate == nil {
			continue
		}
		if !validGenerationCandidate(candidate) {
			return false
		}
		if a.exchange != nil && candidate.Content != nil {
			// Grounding refers to SDK positions, including filtered placeholders.
			a.exchange.providerParts += len(candidate.Content.Parts)
		}
		if a.exchange != nil && !a.exchange.validCitations(candidate) {
			return false
		}
	}
	return true
}

func validGenerationCandidate(candidate *genai.Candidate) bool {
	if candidate == nil {
		return false
	}
	if candidate.Content != nil {
		for _, part := range candidate.Content.Parts {
			if part != nil && part.FunctionCall != nil && part.FunctionCall.PartialArgs != nil &&
				len(part.FunctionCall.PartialArgs) == 0 {
				return false
			}
		}
	}
	if candidate.ContinuationToken != nil {
		reason := candidate.FinishReason
		if reason != "" && reason != genai.FinishReasonUnspecified && reason != genai.FinishReasonContinuation {
			return false
		}
	}
	return true
}

func (x *generationExchange) validCitations(candidate *genai.Candidate) bool {
	if candidate.Content != nil {
		for _, part := range candidate.Content.Parts {
			if part != nil && !part.Thought {
				x.visible.WriteString(part.Text)
			}
		}
	}
	if candidate.CitationMetadata == nil {
		return true
	}
	text := x.visible.String()
	for _, c := range candidate.CitationMetadata.Citations {
		if c == nil || c.StartIndex < 0 || c.EndIndex < c.StartIndex || int(c.EndIndex) > len(text) {
			return false
		}
		if !byteBoundary(text, int(c.StartIndex)) || !byteBoundary(text, int(c.EndIndex)) {
			return false
		}
	}
	return true
}
func byteBoundary(text string, index int) bool {
	return index == len(text) || utf8.RuneStart(text[index])
}
