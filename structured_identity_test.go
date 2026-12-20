package prompty_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/skosovsky/prompty/localtools"

	"github.com/stretchr/testify/require"

	p "github.com/skosovsky/prompty"
)

type auditSource struct {
	p.Invoker

	stream  *p.Stream
	frames  []*p.ResponseChunk
	stopped bool
	options []p.StreamOption
}

func (a *auditSource) ExecuteStream(ctx context.Context, _ *p.PromptExecution, mode p.StreamMode) *p.Stream {
	a.stream = p.NewStream(ctx, mode, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(yield func(*p.ResponseChunk, error) bool) {
			defer func() { a.stopped = true }()
			for _, frame := range a.frames {
				if !yield(frame, nil) {
					return
				}
			}
		}
	}, a.options...)
	return a.stream
}

func auditDelta(id, text string) *p.ResponseChunk {
	return &p.ResponseChunk{
		Kind:     p.StreamDelta,
		Identity: p.StreamIdentity{PartIDs: []string{id}},
		Content:  []p.ContentPart{p.TextPart{Text: text}},
	}
}

func TestAuditAmount(t *testing.T) {
	t.Parallel()
	type payment struct {
		Amount int `json:"amount"`
	}
	for _, tc := range []struct {
		name, second, x, y, final string
		want                      error
	}{
		{"interleaved", "B", "2", "1", "1", p.ErrStreamProtocol},
		{"adjacent", "A", "1", "2", "12", nil},
		{"invalid amount", "A", "2", "1", "21", p.ErrSchemaMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			const prefix = `{"amount":`
			e := p.SimplePrompt("fixture")
			e.ResponseFormat = &p.SchemaDefinition{
				Schema: p.JSONDocument(
					`{"type":"object","required":["amount"],"properties":{"amount":{"type":"integer","maximum":15}}}`,
				),
			}
			src := &auditSource{frames: []*p.ResponseChunk{
				auditDelta("A", prefix),
				auditDelta(tc.second, tc.x),
				auditDelta("A", tc.y),
				auditDelta("C", "}"),
				{
					Kind:    p.StreamFinish,
					Outcome: p.OutcomeCompleted,
					Finalizations: []p.StreamPartFinalization{
						{PartID: "A", Content: p.TextPart{Text: prefix + tc.final}},
					},
				},
				{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
			}}
			// Act
			var pending, confirmed []payment
			var failure error
			for item, err := range p.StreamStructuredOutput[payment](t.Context(), src, e, p.StreamNative) {
				if err != nil {
					failure = err
					break
				}
				pending = append(pending, item)
			}
			if failure == nil {
				confirmed = pending
			}
			status := src.stream.Status()
			// Assert
			require.True(t, src.stopped)
			require.Equal(t, 9, status.Result.Usage.TotalTokens)
			if tc.want != nil {
				require.ErrorIs(t, failure, tc.want)
				require.ErrorIs(t, status.Err, tc.want)
				require.Empty(t, confirmed)
				if errors.Is(tc.want, p.ErrStreamProtocol) {
					message, err := status.Result.AssistantMessage()
					require.NoError(t, err)
					err = p.ValidateContinuation([]p.ChatMessage{message}, p.ProfileIdentity{}, time.Now())
					require.ErrorIs(t, err, p.ErrStateUnavailable)
				}
				return
			}
			require.NoError(t, failure)
			require.Equal(t, []payment{{Amount: 12}}, confirmed)
			doc, err := status.Result.StrictText()
			require.NoError(t, err)
			require.Equal(t, `{"amount":12}`, doc)
		})
	}
}

func TestStructuredByteSplits(t *testing.T) {
	t.Parallel()
	type row struct {
		Value string `json:"value"`
	}
	for _, doc := range []string{` {"value":"кофе ☕"} `, ` [ {"value":"кофе ☕"} ] `} {
		for i := 0; i <= len(doc); i++ {
			// Arrange
			first := auditDelta("A", doc[:i])
			last := auditDelta("A", doc[i:])
			finish := &p.ResponseChunk{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted}
			if i%2 == 0 {
				first.Outcome = p.OutcomeIncomplete
				last.Kind = p.StreamFinish
				last.Outcome = p.OutcomeCompleted
				finish = last
			}
			src := &auditSource{frames: []*p.ResponseChunk{first, auditDelta("A", "")}}
			if finish != last {
				src.frames = append(src.frames, last)
			}
			src.frames = append(src.frames, finish)
			// Act
			var got []row
			for item, err := range p.StreamStructuredOutput[row](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				require.NoError(t, err, "split %d", i)
				got = append(got, item)
			}
			// Assert
			require.Equal(t, []row{{Value: "кофе ☕"}}, got)
			require.Equal(t, p.StreamCompleted, src.stream.Status().State)
		}
	}
}
func TestAuditToolEOF(t *testing.T) {
	// Arrange
	reg := localtools.NewTypedToolRegistry()
	invoked := 0
	tool, e := localtools.NewTypedTool(
		"lookup",
		func(context.Context, struct{}) (string, error) { invoked++; return "ok", nil },
	)
	if e != nil {
		t.Fatal(e)
	}
	if e = localtools.RegisterTool(reg, tool); e != nil {
		t.Fatal(e)
	}
	exec := p.SimplePrompt("query")
	exec.Tools = reg.Definitions()
	stream := p.NewStream(t.Context(), p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(yield func(*p.ResponseChunk, error) bool) {
			yield(
				&p.ResponseChunk{
					Kind:     p.StreamDelta,
					Outcome:  p.OutcomeToolCalls,
					Content:  []p.ContentPart{p.ToolCallPart{ID: "a", Name: "lookup", Args: "{}"}},
					Identity: p.StreamIdentity{PartIDs: []string{"a"}},
				},
				nil,
			)
		}
	})
	// Act
	for range stream.Events() {
	}
	s := stream.Status()
	calls, e := p.AdmitToolCalls(t.Context(), exec, s.Result, reg)
	// Assert
	if !errors.Is(s.Err, p.ErrStreamProtocol) || !errors.Is(e, p.ErrStateUnavailable) || len(calls) != 0 ||
		invoked != 0 {
		t.Fatalf("%v %v %v %d", s.Err, e, calls, invoked)
	}
}

func TestAuditCloseBeforeStart(t *testing.T) {
	t.Parallel()
	// Arrange
	calls := 0
	s := p.NewStream(t.Context(), p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		calls++
		return func(func(*p.ResponseChunk, error) bool) {}
	})
	// Act
	err := s.Close()
	for range s.Events() {
	}
	// Assert
	require.NoError(t, err)
	require.Zero(t, calls)
	require.Equal(t, p.StreamCanceled, s.Status().State)
}

func TestUnmarkedRefusal(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"", "[{}"} {
		// Arrange
		src := &auditSource{frames: []*p.ResponseChunk{
			auditDelta("A", prefix), auditDelta("A", "declined"),
			{Kind: p.StreamFinish, Outcome: p.OutcomeRefusal},
			{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
		}}
		// Act
		var failure error
		count := 0
		for _, err := range p.StreamStructuredOutput[struct{}](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			if err != nil {
				failure = err
				break
			}
			count++
		}
		status := src.stream.Status()
		// Assert
		require.ErrorIs(t, failure, p.ErrResponseOutcome)
		require.NotErrorIs(t, failure, p.ErrStructuredStream)
		require.Equal(t, p.OutcomeRefusal, status.Result.Outcome)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.Equal(t, p.StreamFailed, status.State)
		require.Equal(t, prefix != "", count == 1)
		require.True(t, src.stopped)
	}
}

func TestObjectLimitStopsBeforeFinish(t *testing.T) {
	t.Parallel()
	// Arrange
	src := &auditSource{frames: []*p.ResponseChunk{
		auditDelta("A", "{}"),
		{Kind: p.StreamFinish, Outcome: p.OutcomeRefusal},
	}}
	// Act
	var failure error
	for _, err := range p.StreamStructuredOutput[struct{}](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative, p.StructuredStreamOptions{MaxObjectBytes: 1}) {
		failure = err
	}
	// Assert
	require.ErrorIs(t, failure, p.ErrStructuredStream)
	require.True(t, src.stopped)
	require.Empty(t, src.stream.Status().Result.Outcome)
}

type nonzeroItem struct {
	X int `json:"x"`
}

func (n nonzeroItem) Validate() error {
	if n.X == 0 {
		return errors.New("zero")
	}
	return nil
}

func TestLateStreamFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		frames []*p.ResponseChunk
		want   error
		items  int
	}{
		{"domain before refusal", []*p.ResponseChunk{auditDelta("A", `[{"x":1},`), auditDelta("A", `{"x":0}]`), {Kind: p.StreamFinish, Outcome: p.OutcomeRefusal}}, p.ErrResponseOutcome, 1},
		{"syntax in finish", []*p.ResponseChunk{{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted, Identity: p.StreamIdentity{PartIDs: []string{"A"}}, Content: []p.ContentPart{p.TextPart{Text: "no"}}}}, p.ErrStructuredStream, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			src := &auditSource{
				frames: append(
					tc.frames,
					&p.ResponseChunk{
						Kind:  p.StreamUsage,
						Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}},
					},
				),
			}
			// Act
			var failure error
			count := 0
			for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				if err != nil {
					failure = err
					break
				}
				count++
			}
			// Assert
			require.ErrorIs(t, failure, tc.want)
			require.Equal(t, tc.items, count)
			require.Equal(t, 9, src.stream.Status().Result.Usage.TotalTokens)
			require.True(t, src.stopped)
		})
	}
}

func TestProvisionalObjectLimit(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"", "{", "[{},"} {
		// Arrange
		part := auditDelta("A", "{}")
		if first == "{" {
			part = auditDelta("A", "}")
		}
		if first == "[{}," {
			part = auditDelta("A", "{ }")
		}
		part.Outcome = p.OutcomeIncomplete
		limit := 1
		if first == "[{}," {
			limit = 2
		}
		src := &auditSource{
			frames: []*p.ResponseChunk{auditDelta("A", first), part, {Kind: p.StreamFinish, Outcome: p.OutcomeRefusal}},
		}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[struct{}](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative, p.StructuredStreamOptions{MaxObjectBytes: limit}) {
			failure = err
		}
		// Assert
		require.ErrorIs(t, failure, p.ErrStructuredStream)
		require.True(t, src.stopped)
		require.NotEqual(t, p.OutcomeRefusal, src.stream.Status().Result.Outcome)
	}
}

func TestLimitAfterRejectedDTO(t *testing.T) {
	t.Parallel()
	for _, split := range []int{0, 4, 5} {
		for _, outcome := range []p.Outcome{"", p.OutcomeIncomplete} {
			// Arrange
			const doc = `[{},{ }]`
			last := auditDelta("A", doc[split:])
			last.Outcome = outcome
			src := &auditSource{
				frames: []*p.ResponseChunk{
					auditDelta("A", doc[:split]),
					last,
					{Kind: p.StreamFinish, Outcome: p.OutcomeRefusal},
				},
			}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative, p.StructuredStreamOptions{MaxObjectBytes: 2}) {
				failure = err
			}
			// Assert
			require.ErrorIs(t, failure, p.ErrStructuredStream)
			require.NotEqual(t, p.OutcomeRefusal, src.stream.Status().Result.Outcome)
			require.True(t, src.stopped)
		}
	}
}

func TestFirstStructuredFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		prefix, tail     string
		domain, deferred bool
	}{
		{`[{"x":}`, ",]", false, false},
		{"", `[{"x":},]`, false, false},
		{"[{}", ",]", true, false},
		{"", "[{},]", true, false},
		{"", "{}!", true, false},
		{`[{"x":},]`, "", false, true},
		{"[{},]", "", true, true},
	} {
		// Arrange
		first := auditDelta("A", tc.prefix)
		if tc.deferred {
			first.Outcome = p.OutcomeIncomplete
		}
		last := auditDelta("A", tc.tail)
		last.Kind = p.StreamFinish
		last.Outcome = p.OutcomeCompleted
		src := &auditSource{frames: []*p.ResponseChunk{first, last,
			{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}}}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		status := src.stream.Status()
		// Assert
		var syntax *json.SyntaxError
		var domain *p.ValidationError
		for _, err := range []error{failure, status.Err} {
			if tc.domain {
				require.ErrorAs(t, err, &domain)
			} else {
				require.ErrorAs(t, err, &syntax)
			}
		}
		if tc.domain && (tc.prefix == "" || tc.deferred) {
			require.Zero(t, status.Result.Usage.TotalTokens)
		} else {
			require.Equal(t, 9, status.Result.Usage.TotalTokens)
		}
		require.True(t, src.stopped)
	}
}

func TestMixedFrameIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text    string
		limit   int
		reverse bool
		want    error
	}{
		{"{}", 1, false, p.ErrStructuredStream},
		{"{}", 1, true, p.ErrStructuredStream},
		{`{"x":1}`, 32, true, p.ErrNonTextResponse},
		{`{"x":1}`, 32, false, p.ErrNonTextResponse},
		{`{"x":}`, 32, false, p.ErrStructuredStream},
		{"{}", 32, false, nil},
	} {
		// Arrange
		f := auditDelta("A", tc.text)
		f.Kind = p.StreamFinish
		f.Outcome = p.OutcomeCompleted
		f.Content = append(f.Content, p.ReasoningPart{Text: "fixture"})
		f.Identity.PartIDs = append(f.Identity.PartIDs, "B")
		if tc.reverse {
			f.Content[0], f.Content[1] = f.Content[1], f.Content[0]
		}
		src := &auditSource{
			frames: []*p.ResponseChunk{
				f,
				{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
			},
		}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative, p.StructuredStreamOptions{MaxObjectBytes: tc.limit}) {
			require.Error(t, err)
			failure = err
		}
		// Assert
		if tc.want != nil {
			require.ErrorIs(t, failure, tc.want)
		} else {
			var domain *p.ValidationError
			require.ErrorAs(t, failure, &domain)
			require.Zero(t, src.stream.Status().Result.Usage.TotalTokens)
		}
		require.True(t, src.stopped)
	}
}

func TestReorderedRejectedDTO(t *testing.T) {
	t.Parallel()
	for _, deferDecode := range []bool{false, true} {
		// Arrange
		first := auditDelta("A", `{"x":`)
		if deferDecode {
			first.Outcome = p.OutcomeIncomplete
		}
		src := &auditSource{frames: []*p.ResponseChunk{
			first,
			auditDelta("B", "1"),
			auditDelta("A", "2"),
			auditDelta("C", "}"),
			{
				Kind:          p.StreamFinish,
				Outcome:       p.OutcomeCompleted,
				Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: `{"x":2`}}},
			},
		}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[rejectTwelve](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		// Assert
		var domain *p.ValidationError
		require.ErrorAs(t, failure, &domain)
		require.ErrorIs(t, failure, p.ErrStreamProtocol)
		require.True(t, src.stream.Status().Result.ContinuationUnavailable)
	}
}

type rejectTwelve struct {
	X int `json:"x"`
}

func (v rejectTwelve) Validate() error {
	if v.X == 12 {
		return errors.New("twelve")
	}
	return nil
}

func TestMalformedStreamIdentity(t *testing.T) {
	t.Parallel()
	type row struct {
		X string `json:"x"`
	}
	for _, reorder := range []bool{true, false} {
		for _, deferred := range []bool{true, false} {
			// Arrange
			a := auditDelta("A", `[{"x":"`)
			if deferred {
				a.Outcome = p.OutcomeIncomplete
			}
			finish := auditDelta("D", " ")
			finish.Kind = p.StreamFinish
			finish.Outcome = p.OutcomeCompleted
			comma := auditDelta("C", ",")
			if reorder {
				comma = auditDelta("A", ",")
				finish.Finalizations = []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: `[{"x":",`}}}
			}
			src := &auditSource{frames: []*p.ResponseChunk{a, auditDelta("B", `"}]`), comma, finish}}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[row](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				if err != nil {
					failure = err
				}
			}
			// Assert
			require.ErrorIs(t, failure, p.ErrStructuredStream)
			require.Equal(t, reorder, errors.Is(failure, p.ErrStreamProtocol))
			require.True(t, src.stream.Status().Result.ContinuationUnavailable)
		}
	}
}

func TestRejectedItemInTruncatedArray(t *testing.T) {
	t.Parallel()
	for _, outcome := range []p.Outcome{"", p.OutcomeIncomplete} {
		for _, reorder := range []bool{false, true} {
			// Arrange
			first := auditDelta("A", "[{}")
			first.Outcome = outcome
			finish := &p.ResponseChunk{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted}
			if reorder {
				finish.Finalizations = []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: "[{}\t"}}}
			}
			src := &auditSource{frames: []*p.ResponseChunk{first, auditDelta("B", " "), auditDelta("A", "\t"), finish}}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				failure = err
			}
			// Assert
			var domain *p.ValidationError
			require.ErrorAs(t, failure, &domain)
			require.ErrorIs(t, failure, p.ErrStructuredStream)
			require.Equal(t, reorder, errors.Is(failure, p.ErrStreamProtocol))
			require.True(t, src.stream.Status().Result.ContinuationUnavailable)
		}
	}
}

func TestMalformedObjectAfterRejection(t *testing.T) {
	t.Parallel()
	for _, outcome := range []p.Outcome{"", p.OutcomeIncomplete} {
		for _, suffix := range []string{"{]]", `{"x":}]`, "{}]"} {
			// Arrange
			first := auditDelta("A", "[{},")
			first.Outcome = outcome
			last := auditDelta("A", suffix)
			last.Kind = p.StreamFinish
			last.Outcome = p.OutcomeCompleted
			src := &auditSource{frames: []*p.ResponseChunk{first, last}}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				failure = err
			}
			// Assert
			var domain *p.ValidationError
			require.ErrorAs(t, failure, &domain)
			require.Equal(t, suffix != "{}]", errors.Is(failure, p.ErrStructuredStream))
			_, found := errors.AsType[*json.SyntaxError](failure)
			require.Equal(t, suffix != "{}]", found)
		}
	}
}

type nestedJSONItem struct {
	Data string `json:"data"`
}

func (v nestedJSONItem) Validate() error {
	var inner any
	return json.Unmarshal([]byte(v.Data), &inner)
}

func TestNestedJSONFailure(t *testing.T) {
	t.Parallel()
	for _, outcome := range []p.Outcome{"", p.OutcomeIncomplete} {
		for _, tail := range []string{"{}]", `{"data":}]`} {
			// Arrange
			first := auditDelta("A", `[{"data":"!"},`)
			first.Outcome = outcome
			last := auditDelta("A", tail)
			last.Kind = p.StreamFinish
			last.Outcome = p.OutcomeCompleted
			src := &auditSource{frames: []*p.ResponseChunk{first, last}}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[nestedJSONItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
				failure = err
			}
			// Assert
			var domain *p.ValidationError
			require.ErrorAs(t, failure, &domain)
			var syntax *json.SyntaxError
			require.ErrorAs(t, domain, &syntax)
			require.Equal(t, tail != "{}]", errors.Is(failure, p.ErrStructuredStream))
			require.Equal(t, tail != "{}]", errors.Is(src.stream.Status().Err, p.ErrStructuredStream))
		}
	}
}

func TestFirstSyntaxPosition(t *testing.T) {
	t.Parallel()
	for _, outcome := range []p.Outcome{"", p.OutcomeIncomplete} {
		// Arrange
		first := auditDelta("A", `[{},{"x":},`)
		first.Outcome = outcome
		last := auditDelta("A", `{"abc":}]`)
		last.Kind = p.StreamFinish
		last.Outcome = p.OutcomeCompleted
		src := &auditSource{frames: []*p.ResponseChunk{
			first,
			{
				Kind:     p.StreamDelta,
				Content:  []p.ContentPart{p.ReasoningPart{Text: "fixture"}},
				Identity: p.StreamIdentity{PartIDs: []string{"B"}},
			},
			last,
		}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[nonzeroItem](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		// Assert
		var syntax *json.SyntaxError
		require.ErrorAs(t, failure, &syntax)
		require.Equal(t, int64(6), syntax.Offset)
		var domain *p.ValidationError
		require.ErrorAs(t, failure, &domain)
	}
}

type brokenDomainError struct{}

func (*brokenDomainError) Error() string { return "domain" }

func (*brokenDomainError) Is(error) bool { panic("inspection") }

type rejectedAmount struct {
	Amount int `json:"amount"`
}

func (rejectedAmount) Validate() error { return new(brokenDomainError) }

func TestProtocolMarkerPrecedesDomainError(t *testing.T) {
	t.Parallel()
	// Arrange
	const prefix = `{"amount":`
	src := &auditSource{frames: []*p.ResponseChunk{
		auditDelta("A", prefix), auditDelta("B", "2"), auditDelta("A", "1"), auditDelta("C", "}"),
		{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted,
			Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}}},
	}}
	// Act
	var failure error
	for _, err := range p.StreamStructuredOutput[rejectedAmount](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
		failure = err
	}
	// Assert
	require.ErrorIs(t, failure, p.ErrStreamProtocol)
	var domain *p.ValidationError
	require.ErrorAs(t, failure, &domain)
	require.True(t, src.stream.Status().Result.ContinuationUnavailable)
}

func TestCaptureFailurePrecedesBrokenDomainHook(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		// Arrange
		writes := 0
		closeout := p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
			writes++
			return nil, &p.CaptureError{Stage: p.CaptureTerminal, AfterDispatch: true, Cause: cause}
		})
		const prefix = "{\"amount\":"
		src := &auditSource{options: []p.StreamOption{closeout}, frames: []*p.ResponseChunk{
			auditDelta("A", prefix),
			auditDelta("B", "2"),
			auditDelta("A", "1"),
			auditDelta("C", "}"),
			{
				Kind:          p.StreamFinish,
				Outcome:       p.OutcomeCompleted,
				Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}},
			},
			{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
		}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[rejectedAmount](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		status := src.stream.Status()
		// Assert
		require.Equal(t, 1, writes)
		require.Equal(t, p.StreamCanceled, status.State)
		require.True(t, status.Result.ContinuationUnavailable)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.ErrorIs(t, failure, p.ErrStreamProtocol)
		require.ErrorIs(t, failure, cause)
		var capture *p.CaptureError
		require.ErrorAs(t, failure, &capture)
		var domain *p.ValidationError
		require.ErrorAs(t, failure, &domain)
	}
}

func TestFrameDeadlinePrecedesBrokenDomainHook(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		// Arrange
		writes := 0
		closeout := p.WithStreamFrameObserver(func(_ context.Context, frame *p.ResponseChunk) error {
			if frame.Kind != p.StreamFinish {
				return nil
			}
			writes++
			return &p.CaptureError{Stage: p.CaptureCanonicalParts, AfterDispatch: true, Cause: cause}
		})
		const prefix = "{\"amount\":"
		first := auditDelta("A", prefix)
		first.Outcome = p.OutcomeIncomplete
		other := context.DeadlineExceeded
		if errors.Is(cause, context.DeadlineExceeded) {
			other = context.Canceled
		}
		terminals := 0
		terminal := p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
			terminals++
			return nil, &p.CaptureError{Stage: p.CaptureTerminal, AfterDispatch: true, Cause: other}
		})
		src := &auditSource{options: []p.StreamOption{closeout, terminal}, frames: []*p.ResponseChunk{
			first,
			auditDelta("B", "2"),
			auditDelta("A", "1"),
			auditDelta("C", "}"),
			{
				Kind:          p.StreamFinish,
				Outcome:       p.OutcomeCompleted,
				Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}},
				Usage:         p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
		}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[rejectedAmount](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		status := src.stream.Status()
		// Assert
		require.Equal(t, 1, writes)
		require.Equal(t, p.StreamCanceled, status.State)
		require.True(t, status.Result.ContinuationUnavailable)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.ErrorIs(t, failure, p.ErrStreamProtocol)
		require.ErrorIs(t, failure, cause)
		require.ErrorIs(t, failure, other)
		require.Equal(t, 1, terminals)
		var capture *p.CaptureError
		require.ErrorAs(t, failure, &capture)
		var domain *p.ValidationError
		require.ErrorAs(t, failure, &domain)
	}
}

func TestMetadataOnlyFailureBlocksContinuation(t *testing.T) {
	t.Parallel()
	for _, annotations := range [][]p.MessageAnnotation{nil, {{Kind: "fixture", Value: p.JSONDocument("{}")}}} {
		// Arrange
		src := &auditSource{frames: []*p.ResponseChunk{
			{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted, MessageAnnotations: annotations},
			{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
			{Kind: p.StreamUsage, Outcome: p.OutcomeRefusal},
		}}

		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[struct{}](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		status := src.stream.Status()
		msg, err := status.Result.AssistantMessage()

		// Assert
		require.ErrorIs(t, failure, p.ErrStreamProtocol)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.NoError(t, err)
		require.ErrorIs(
			t,
			p.ValidateContinuation([]p.ChatMessage{msg}, p.ProfileIdentity{}, time.Now()),
			p.ErrStateUnavailable,
		)
	}
}

func TestCompletedDocumentSurvivesRecordingFailure(t *testing.T) {
	t.Parallel()
	for _, stage := range []p.StreamEventKind{p.StreamFinish, p.StreamUsage} {
		// Arrange
		failed := errors.New("recording")
		record := p.WithStreamFrameObserver(func(_ context.Context, frame *p.ResponseChunk) error {
			if frame.Kind == stage {
				return failed
			}
			return nil
		})
		finalized := 0
		final := p.WithStreamFinalizer(func(context.Context, *p.Response) error { finalized++; return nil })
		const prefix = "{\"amount\":"
		finish := &p.ResponseChunk{
			Kind:          p.StreamFinish,
			Outcome:       p.OutcomeCompleted,
			Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}},
		}
		usage := &p.ResponseChunk{
			Kind:  p.StreamUsage,
			Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}},
		}
		if stage == p.StreamFinish {
			finish.Usage = usage.Usage
		}
		src := &auditSource{options: []p.StreamOption{record, final}, frames: []*p.ResponseChunk{
			auditDelta("A", prefix), auditDelta("B", "2"), auditDelta("A", "1"), auditDelta("C", "}"), finish, usage,
		}}
		// Act
		var failure error
		for _, err := range p.StreamStructuredOutput[rejectedAmount](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
			failure = err
		}
		status := src.stream.Status()
		// Assert
		require.Zero(t, finalized)
		require.ErrorIs(t, failure, p.ErrStreamProtocol)
		require.ErrorIs(t, failure, failed)
		var domain *p.ValidationError
		require.ErrorAs(t, failure, &domain)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.True(t, status.Result.ContinuationUnavailable)
	}
}

type cancelDuringSchema struct {
	stop  func()
	calls int
}

func (v *cancelDuringSchema) CompileSchema(p.JSONDocument, string) (p.ValueValidator, error) {
	return v, nil
}

func (v *cancelDuringSchema) ValidateJSON(p.JSONDocument) error {
	v.calls++
	v.stop()
	return nil
}

func TestCancellationBetweenStreamFinalizers(t *testing.T) {
	t.Parallel()
	for _, mode := range []p.StreamMode{p.StreamNative, p.StreamBuffered} {
		for _, closeHandle := range []bool{false, true} {
			// Arrange
			ctx, cancel := context.WithCancel(t.Context())
			check := &cancelDuringSchema{stop: cancel}
			ex := p.SimplePrompt("fixture")
			ex.Validator = check
			ex.ResponseFormat = &p.SchemaDefinition{Schema: p.JSONDocument("{\"type\":\"object\"}")}
			finalized := 0
			final := p.WithStreamFinalizer(func(context.Context, *p.Response) error { finalized++; return nil })
			src := &auditSource{options: []p.StreamOption{final}, frames: []*p.ResponseChunk{
				auditDelta("A", "{}"),
				{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted},
				{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
			}}
			if closeHandle {
				check.stop = func() { _ = src.stream.Close() }
			}
			// Act
			var failure error
			for _, err := range p.StreamStructuredOutput[struct{}](ctx, src, ex, mode) {
				failure = err
			}
			status := src.stream.Status()
			cancel()
			// Assert
			require.Equal(t, 1, check.calls)
			require.Zero(t, finalized)
			require.ErrorIs(t, failure, context.Canceled)
			require.Equal(t, p.StreamCanceled, status.State)
			require.Equal(t, 9, status.Result.Usage.TotalTokens)
			require.True(t, status.Result.ContinuationUnavailable)
		}
	}
}

type itemCancelSource struct {
	p.Invoker

	next int
}

func (s *itemCancelSource) ExecuteStream(ctx context.Context, _ *p.PromptExecution, mode p.StreamMode) *p.Stream {
	return p.NewStream(ctx, mode, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		return func(yield func(*p.ResponseChunk, error) bool) {
			if yield(auditDelta("A", "[{},{}]"), nil) {
				s.next++
			}
		}
	})
}
func TestCancelBetweenProvisionalItems(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	src := new(itemCancelSource)
	count := 0
	var failure error
	// Act
	for _, err := range p.StreamStructuredOutput[struct{}](ctx, src, p.SimplePrompt("fixture"), p.StreamNative) {
		if err != nil {
			failure = err
			continue
		}
		count++
		cancel()
	}
	// Assert
	require.ErrorIs(t, failure, context.Canceled)
	require.Equal(t, 1, count)
	require.Zero(t, src.next)
}

type protocolInspectionError struct{ protocolChecks int }

func (*protocolInspectionError) Error() string { return "recording" }
func (*protocolInspectionError) As(any) bool   { panic("type inspection") }
func (e *protocolInspectionError) Is(target error) bool {
	if errors.Is(target, p.ErrStreamProtocol) {
		e.protocolChecks++
		panic("protocol inspection")
	}
	return errors.Is(target, context.DeadlineExceeded)
}

func TestIndependentRecordingCannotHideDocumentMismatch(t *testing.T) {
	t.Parallel()
	// Arrange
	cause := new(protocolInspectionError)
	record := p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
		return nil, &p.CaptureError{Stage: p.CaptureTerminal, Cause: cause, AfterDispatch: true}
	})
	const prefix = "{\"amount\":"
	src := &auditSource{options: []p.StreamOption{record}, frames: []*p.ResponseChunk{
		auditDelta("A", prefix),
		auditDelta("B", "2"),
		auditDelta("A", "1"),
		auditDelta("C", "}"),
		{
			Kind:          p.StreamFinish,
			Outcome:       p.OutcomeCompleted,
			Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}},
			Usage:         p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}},
		},
	}}
	// Act
	var failure error
	for _, err := range p.StreamStructuredOutput[rejectedAmount](t.Context(), src, p.SimplePrompt("fixture"), p.StreamNative) {
		failure = err
	}
	status := src.stream.Status()
	// Assert
	require.Equal(t, p.StreamCanceled, status.State)
	before := cause.protocolChecks
	require.ErrorIs(t, failure, p.ErrStreamProtocol)
	require.Equal(t, before, cause.protocolChecks)
	require.ErrorIs(t, failure, p.ErrCapture)
	require.ErrorIs(t, failure, context.DeadlineExceeded)
	var validation *p.ValidationError
	require.ErrorAs(t, failure, &validation)
	require.Equal(t, 9, status.Result.Usage.TotalTokens)
	require.True(t, status.Result.ContinuationUnavailable)
}

func (*brokenDomainError) As(any) bool { panic("type inspection") }

type terminalStopError struct{ error }

func (e *terminalStopError) Unwrap() error { return e.error }

func TestStreamIndependentTerminalCauses(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	stop := &terminalStopError{errors.New("stop")}
	record := p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
		cancel(stop)
		return &p.CaptureReport{Complete: true}, new(brokenDomainError)
	})
	src := &auditSource{options: []p.StreamOption{record}, frames: []*p.ResponseChunk{
		auditDelta("A", "[{}, {\"amount\":}]"),
		{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted},
		{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
	}}
	// Act
	var failure error
	for _, err := range p.StreamStructuredOutput[rejectedAmount](ctx, src, p.SimplePrompt("fixture"), p.StreamNative) {
		failure = err
	}
	// Assert
	var syntax *json.SyntaxError
	var validation *p.ValidationError
	var cause *terminalStopError
	require.ErrorAs(t, failure, &syntax)
	require.ErrorAs(t, failure, &validation)
	require.ErrorAs(t, failure, &cause)
	require.Same(t, stop, cause)
	require.ErrorIs(t, failure, stop.error)
	require.ErrorIs(t, failure, p.ErrCaptureReport)
	require.ErrorIs(t, failure, p.ErrStructuredStream)
	require.Equal(t, 9, src.stream.Status().Result.Usage.TotalTokens)
	require.Equal(t, p.StreamCanceled, src.stream.Status().State)
}

func TestLifecycleFailureWithTerminalDeadline(t *testing.T) {
	t.Parallel()
	// Arrange
	h := p.NewStream(
		t.Context(),
		p.StreamNative,
		nil,
		p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
			return nil, context.DeadlineExceeded
		}),
	)
	require.NoError(t, h.ObserveLifecycle(func(context.Context) (context.Context, func(p.StreamStatus)) {
		return context.Background(), func(p.StreamStatus) {}
	}))
	// Act
	for range h.Events() {
	}
	status := h.Status()
	// Assert
	require.ErrorIs(t, status.Err, p.ErrStreamProtocol)
	require.ErrorIs(t, status.Err, context.DeadlineExceeded)
	require.Equal(t, p.StreamCanceled, status.State)
	require.True(t, status.Result.ContinuationUnavailable)
}

func TestCaptureObserverCanInspectIndependentProtocolFailure(t *testing.T) {
	t.Parallel()
	// Arrange
	ex := p.SimplePrompt("fixture")
	ex.ResponseFormat = &p.SchemaDefinition{Schema: p.JSONDocument(`{"type":"object"}`)}
	var protocol bool
	record := p.WithStreamCaptureObserver(
		func(_ context.Context, _ p.StreamStatus, src error) (*p.CaptureReport, error) {
			protocol = errors.Is(src, p.ErrStreamProtocol)
			return nil, nil //nolint:nilnil // No capture report requested.
		},
	)
	frame := p.WithStreamFrameObserver(func(_ context.Context, c *p.ResponseChunk) error {
		if c.Kind == p.StreamUsage {
			return new(protocolInspectionError)
		}
		return nil
	})
	const prefix = "{\"amount\":"
	src := &auditSource{options: []p.StreamOption{frame, record}, frames: []*p.ResponseChunk{
		auditDelta("A", prefix),
		auditDelta("B", "2"),
		auditDelta("A", "1"),
		auditDelta("C", "}"),
		{
			Kind:          p.StreamFinish,
			Outcome:       p.OutcomeCompleted,
			Finalizations: []p.StreamPartFinalization{{PartID: "A", Content: p.TextPart{Text: prefix + "1"}}},
		},
		{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
	}}
	// Act
	for range p.StreamStructuredOutput[map[string]int](t.Context(), src, ex, p.StreamNative) {
	}
	// Assert
	require.True(t, protocol)
	require.ErrorIs(t, src.stream.Status().Err, p.ErrStreamProtocol)
	require.Equal(t, 9, src.stream.Status().Result.Usage.TotalTokens)
}

// Delay notification to the child independently of the parent Done channel.
type laggingParent struct {
	context.Context

	release <-chan struct{}
}

func (c laggingParent) Value(any) any { return nil }

func (c laggingParent) AfterFunc(f func()) func() bool {
	return context.AfterFunc(c.Context, func() {
		<-c.release
		f()
	})
}

func TestParentCanceledBeforeChildNotification(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	failure := errors.New("record failed")
	observer := p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
		cancel()
		return nil, failure
	})
	stream := p.NewStream(
		laggingParent{Context: ctx, release: release},
		p.StreamNative,
		func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
			return func(yield func(*p.ResponseChunk, error) bool) { yield(nil, p.ErrStreamProtocol) }
		},
		observer,
	)
	// Act
	var terminal []error
	for _, err := range stream.Events() {
		terminal = append(terminal, err)
	}
	status := stream.Status()
	// Assert
	require.Len(t, terminal, 1)
	require.ErrorIs(t, terminal[0], failure)
	require.ErrorIs(t, terminal[0], p.ErrStreamProtocol)
	require.ErrorIs(t, terminal[0], context.Canceled)
	require.Equal(t, p.StreamCanceled, status.State)
	require.Equal(t, p.StreamStopCanceled, status.StopReason)
	require.True(t, status.Result.ContinuationUnavailable)
}

type timeoutInvoker struct {
	p.Invoker

	cancel context.CancelFunc
}

func (w *timeoutInvoker) ExecuteStream(ctx context.Context, exec *p.PromptExecution, mode p.StreamMode) *p.Stream {
	child, cancel := context.WithTimeout(ctx, time.Minute)
	w.cancel = cancel
	return w.Invoker.ExecuteStream(child, exec, mode)
}

func TestDelayedParentCancellation(t *testing.T) {
	t.Parallel()
	for _, mode := range []p.StreamMode{p.StreamNative, p.StreamBuffered} {
		for _, stage := range []string{"item", "validator", "terminal"} {
			t.Run(string(mode)+"/"+stage, func(t *testing.T) {
				t.Parallel()
				checkDelayedCancellation(t, mode, stage, false)
				checkDelayedCancellation(t, mode, stage, true)
			})
		}
	}
}

func checkDelayedCancellation(t *testing.T, mode p.StreamMode, stage string, withTimeout bool) {
	t.Helper()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	parent := laggingParent{Context: ctx, release: release}
	exec := p.SimplePrompt("fixture")
	exec.ResponseFormat = &p.SchemaDefinition{Schema: p.JSONDocument("{\"type\":\"array\"}")}
	if stage == "validator" {
		exec.Validator = &cancelDuringSchema{stop: cancel}
	}
	finalizers := 0
	src := &auditSource{frames: []*p.ResponseChunk{
		auditDelta("A", "[{},{}]"),
		{Kind: p.StreamFinish, Outcome: p.OutcomeCompleted},
		{Kind: p.StreamUsage, Usage: p.Usage{TotalTokens: 9, Known: []p.UsageCounter{p.UsageTotal}}},
	}, options: []p.StreamOption{
		p.WithStreamFinalizer(func(context.Context, *p.Response) error { finalizers++; return nil }),
		p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
			if stage == "terminal" {
				cancel()
			}
			return nil, nil //nolint:nilnil // No capture report requested.
		}),
	}}
	var invoker p.Invoker = src
	if withTimeout {
		wrapper := &timeoutInvoker{Invoker: src}
		defer func() {
			if wrapper.cancel != nil {
				wrapper.cancel()
			}
		}()
		invoker = wrapper
	}
	// Act
	var terminal error
	items := 0
	for _, err := range p.StreamStructuredOutput[struct{}](parent, invoker, exec, mode) {
		if err != nil {
			terminal = err
			break
		}
		items++
		if stage == "item" {
			cancel()
		}
	}
	status := src.stream.Status()
	// Assert
	require.ErrorIs(t, terminal, context.Canceled)
	require.Equal(t, p.StreamCanceled, status.State)
	require.True(t, status.Result.ContinuationUnavailable)
	if stage == "item" {
		require.Equal(t, 1, items)
	} else {
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
	}
	if stage != "terminal" {
		require.Zero(t, finalizers)
	}
}

func TestDelayedCancellationBeforeDispatch(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	release := make(chan struct{})
	defer close(release)
	parent := laggingParent{Context: ctx, release: release}
	calls := 0
	stream := p.NewStream(parent, p.StreamNative, func(context.Context) iter.Seq2[*p.ResponseChunk, error] {
		calls++
		return func(func(*p.ResponseChunk, error) bool) {}
	})
	// Act
	cancel()
	for range stream.Events() {
	}
	// Assert
	require.Zero(t, calls)
	require.ErrorIs(t, stream.Status().Err, context.Canceled)
}

type cancelingInvoker struct {
	p.Invoker

	stop context.CancelCauseFunc
}

func (w *cancelingInvoker) ExecuteStream(ctx context.Context, exec *p.PromptExecution, mode p.StreamMode) *p.Stream {
	child, stop := context.WithCancelCause(ctx)
	w.stop = stop
	return w.Invoker.ExecuteStream(child, exec, mode)
}

func TestMiddlewareAndCallerCancellation(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	first, second := errors.New("middleware"), errors.New("caller")
	src := &auditSource{frames: []*p.ResponseChunk{
		auditDelta("A", "{}"), {Kind: p.StreamFinish, Outcome: p.OutcomeCompleted},
	}}
	wrapper := &cancelingInvoker{Invoker: src}
	src.options = []p.StreamOption{
		p.WithStreamCaptureObserver(func(context.Context, p.StreamStatus, error) (*p.CaptureReport, error) {
			wrapper.stop(first)
			cancel(second)
			return nil, nil //nolint:nilnil // No capture report requested.
		}),
	}
	// Act
	var terminal error
	for _, err := range p.StreamStructuredOutput[struct{}](ctx, wrapper, p.SimplePrompt("fixture"), p.StreamNative) {
		terminal = err
	}
	status := src.stream.Status()
	// Assert
	require.Equal(t, p.StreamCanceled, status.State)
	for _, err := range []error{terminal, status.Err} {
		require.ErrorIs(t, err, first)
		require.ErrorIs(t, err, second)
		require.ErrorIs(t, err, context.Canceled)
	}
}
