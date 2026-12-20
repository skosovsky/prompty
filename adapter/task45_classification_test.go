package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/skosovsky/prompty"
)

type classificationFixture struct {
	*checkedFixture

	err error
}

func (f *classificationFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	return nil, f.err
}

func (f *classificationFixture) StreamEvents(
	context.Context,
	*prompty.PromptExecution,
) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) { f.calls++; yield(nil, f.err) }
}

type brokenIsError struct{}

func (*brokenIsError) Error() string { return "private error" }
func (*brokenIsError) Is(error) bool { panic("private error") }

type brokenTraversalError struct{}

func (*brokenTraversalError) Error() string { return "private error" }
func (*brokenTraversalError) Unwrap() error { panic("private error") }

func TestCaptureErrorClassificationAcrossModes(t *testing.T) {
	t.Parallel()
	parseErr := &url.Error{Op: "parse", Err: url.EscapeError("%zz")}
	getErr := &url.Error{Op: "Get", Err: errors.New("private")}
	dns := &net.DNSError{Err: "private", Name: "private"}
	deep := errors.Join(dns, errors.New("private"))
	for range 70 {
		deep = fmt.Errorf("wrap: %w", deep)
	}
	for _, test := range []struct {
		name string
		err  error
		kind string
	}{
		{"panic in Is", new(brokenIsError), "operation"},
		{"panic in Unwrap", new(brokenTraversalError), "operation"},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "canceled"},
		{"cancel", fmt.Errorf("wrapped: %w", context.Canceled), "canceled"},
		{"local", errors.New("private local preparation error"), "operation"},
		{"transport", &url.Error{Op: "Get", URL: "https://private.invalid", Err: errors.New("private connection")}, "transport"},
		{"deep", deep, "transport"},
		{"joined refusal", errors.Join(&prompty.OutcomeError{Outcome: prompty.OutcomeRefusal}, dns), "transport"},
		{"joined preflight", errors.Join(dns, ErrInvalidModel), "transport"},
		{"joined usage", errors.Join(dns, prompty.ErrUsage), "transport"},
		{"joined protocol", errors.Join(dns, prompty.ErrStreamProtocol), "protocol"},
		{"joined report", errors.Join(dns, prompty.ErrCaptureReport), "capture"},
		{"URL joined", errors.Join(parseErr, getErr), "transport"},
		{"URL reversed", errors.Join(getErr, parseErr), "transport"},
		{"DNS", &net.DNSError{Err: "private", Name: "private"}, "transport"},
		{"empty operation", &url.Error{Err: errors.New("private")}, "operation"},
		{"URL parse", &url.Error{Op: "parse", URL: "https://private.invalid", Err: errors.New("private local URL")}, "operation"},
		{"parse", prompty.ErrSchemaJSONDecode, "parse"},
		{"schema", prompty.ErrSchemaMismatch, "schema_validation"},
		{"capture", prompty.ErrCapture, "capture"},
	} {
		for _, mode := range []prompty.StreamMode{"", prompty.StreamBuffered, prompty.StreamNative} {
			t.Run(test.name+"/"+string(mode), func(t *testing.T) {
				checkCaptureClassification(t, mode, test.err, test.kind)
			})
		}
	}
}

func checkCaptureClassification(t *testing.T, mode prompty.StreamMode, cause error, kind string) {
	t.Helper()
	t.Parallel()
	// Arrange: caller context remains alive; errors occur after executor admission.
	fixture := &classificationFixture{
		checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
		err:            cause,
	}
	var records []prompty.CaptureRecord
	ports := captureBindingFixture{records: &records}
	execution := prompty.SimplePrompt("fixture")
	execution.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
	execution.Requirements.Capture = prompty.CaptureRequirement{
		Stages:   []prompty.CaptureStage{prompty.CaptureTerminal},
		Accuracy: prompty.CaptureSemantic,
	}
	client := NewClient(fixture)
	// Act.
	var err error
	if mode == "" {
		result, e := client.Execute(t.Context(), execution)
		err = e
		require.Nil(t, result)
	} else {
		stream := client.ExecuteStream(t.Context(), execution, mode)
		terminals := 0
		for event, e := range stream.Events() {
			if event.Kind == prompty.StreamTerminal {
				terminals++
				err = e
			}
		}
		require.Equal(t, 1, terminals)
		if result := stream.Status().Result; result != nil {
			require.Empty(t, result.Outcome)
			require.Empty(t, result.Content)
		}
	}
	// Assert: cause, dispatch possibility and known outcome are independent.
	require.ErrorIs(t, err, cause)
	require.NoError(t, t.Context().Err())
	require.Equal(t, 1, fixture.calls)
	terminalRecords := 0
	for _, record := range records {
		if record.Stage != prompty.CaptureTerminal {
			continue
		}
		terminalRecords++
		require.True(t, record.AfterDispatch)
		require.Empty(t, record.Projection.Metadata.Outcome)
		var payload struct {
			ErrorKind string `json:"error_kind"`
		}
		require.NoError(t, json.Unmarshal(record.Projection.Payload, &payload))
		require.Equal(t, kind, payload.ErrorKind)
		require.NotContains(t, string(record.Projection.Payload), "private")
	}
	require.Equal(t, 1, terminalRecords)
}

type failedValueCheck struct{ cause error }

func (v failedValueCheck) CompileSchema(prompty.JSONDocument, string) (prompty.ValueValidator, error) {
	return v, nil
}

func (v failedValueCheck) ValidateJSON(prompty.JSONDocument) error { return v.cause }

type emptyObjectFixture struct{ *checkedFixture }

func (f *emptyObjectFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	return prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "{}"}}), nil
}

type oneTimeInspectionError struct{ calls int }

func (*oneTimeInspectionError) Error() string { return "private error" }

func (e *oneTimeInspectionError) Is(error) bool {
	e.calls++
	if e.calls == 1 {
		panic("private error")
	}
	return false
}

func TestBrokenSchemaErrorStopsCorrections(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{new(brokenIsError), new(brokenTraversalError), new(oneTimeInspectionError)} {
		t.Run(fmt.Sprintf("%T", cause), func(t *testing.T) {
			t.Parallel()
			// Arrange
			fixture := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
			var records []prompty.CaptureRecord
			ports := captureBindingFixture{records: &records}
			ex := prompty.SimplePrompt("fixture")
			ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
			ex.Requirements.Capture = prompty.CaptureRequirement{
				Stages: []prompty.CaptureStage{prompty.CaptureTerminal}, Accuracy: prompty.CaptureSemantic,
			}
			ex.ResponseFormat = &prompty.SchemaDefinition{
				Schema: prompty.JSONDocument(`{"type":"object","required":["amount"]}`),
			}
			ex.Validator = failedValueCheck{cause}
			steps := prompty.NewStructuredSteps[struct{}](NewClient(fixture), ex)

			// Act
			out, response, err := steps.Step(t.Context())
			_, _, again := steps.Step(t.Context())

			// Assert
			require.Nil(t, out)
			require.NotNil(t, response)
			require.ErrorIs(t, err, cause)
			require.False(t, steps.Ready())
			require.ErrorIs(t, again, prompty.ErrStructuredStep)
			require.Equal(t, 1, fixture.calls)
			var kinds []string
			for _, record := range records {
				if record.Stage == prompty.CaptureTerminal {
					var payload struct {
						Kind string `json:"error_kind"`
					}
					require.NoError(t, json.Unmarshal(record.Projection.Payload, &payload))
					kinds = append(kinds, payload.Kind)
				}
			}
			require.Equal(t, []string{"operation"}, kinds)
		})
	}
}

type invalidAmount struct{}

func (invalidAmount) Validate() error { return new(brokenIsError) }

func TestBrokenDomainErrorStopsCorrections(t *testing.T) {
	t.Parallel()
	// Arrange
	fixture := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
	ex := prompty.SimplePrompt("fixture")
	ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
	execute := prompty.NewStructuredExecutor[invalidAmount](NewClient(fixture), ex)

	// Act
	value, err := execute(t.Context())
	_, again := execute(t.Context())

	// Assert
	require.Nil(t, value)
	var cause *brokenIsError
	require.ErrorAs(t, err, &cause)
	require.ErrorIs(t, again, prompty.ErrStructuredStep)
	require.Equal(t, 1, fixture.calls)
}

type changingInspectionError struct{ calls int }

func (*changingInspectionError) Error() string { return "failure" }

func (e *changingInspectionError) Unwrap() error {
	e.calls++
	if e.calls == 1 {
		panic("inspection")
	}
	return context.Canceled
}

func TestCaptureDoesNotReclassifyFailure(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{prompty.StreamNative, prompty.StreamBuffered} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()
			// Arrange
			cause := new(changingInspectionError)
			fixture := &classificationFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				err:            cause,
			}
			var records []prompty.CaptureRecord
			ports := captureBindingFixture{records: &records}
			ex := prompty.SimplePrompt("fixture")
			ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
			ex.Requirements.Capture = prompty.CaptureRequirement{
				Stages: []prompty.CaptureStage{prompty.CaptureTerminal}, Accuracy: prompty.CaptureSemantic,
			}
			stream := NewClient(fixture).ExecuteStream(t.Context(), ex, mode)

			// Act
			terminals := 0
			for frame := range stream.Events() {
				if frame.Kind == prompty.StreamTerminal {
					terminals++
				}
			}

			// Assert
			require.Equal(t, 1, terminals)
			require.Equal(t, 1, cause.calls)
			require.Equal(t, prompty.StreamFailed, stream.Status().State)
			require.ErrorIs(t, stream.Status().Err, cause)
			require.Equal(t, 1, fixture.calls)
			require.NotEmpty(t, records)
			require.Contains(t, string(records[len(records)-1].Projection.Payload), "operation")
		})
	}
}

func TestOutputCancellationCapture(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		// Arrange
		fixture := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
		var records []prompty.CaptureRecord
		ports := captureBindingFixture{records: &records}
		ex := prompty.SimplePrompt("fixture")
		ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
		ex.Requirements.Capture = prompty.CaptureRequirement{
			Stages:   []prompty.CaptureStage{prompty.CaptureTerminal},
			Accuracy: prompty.CaptureSemantic,
		}
		ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument(`{"type":"object"}`)}
		ex.Validator = failedValueCheck{fmt.Errorf("wrapped: %w", cause)}

		// Act
		_, err := NewClient(fixture).Execute(t.Context(), ex)

		// Assert
		require.ErrorIs(t, err, cause)
		require.Equal(t, 1, fixture.calls)
		require.NotEmpty(t, records)
		require.Contains(t, string(records[len(records)-1].Projection.Payload), "canceled")
	}
}

type parseClassificationFixture struct {
	*checkedFixture

	failure error
}

func (f *parseClassificationFixture) ParseResponse(*prompty.Response) (*prompty.Response, error) {
	return nil, f.failure
}

type previousCaptureFailure struct {
	captureBindingFixture

	failure error
}

func (f previousCaptureFailure) WriteCapture(
	ctx context.Context,
	record prompty.CaptureRecord,
) (prompty.CaptureAck, error) {
	if record.Stage == prompty.CaptureProviderResponse && f.failure != nil {
		return prompty.CaptureAck{}, f.failure
	}
	return f.captureBindingFixture.WriteCapture(ctx, record)
}

func TestSyncParseFailurePriority(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		parse, record error
		want          string
	}{
		{"parse", ErrInvalidResponse, nil, "parse"},
		{"protocol", prompty.ErrStreamProtocol, nil, "protocol"},
		{"schema", prompty.ErrSchemaMismatch, nil, "schema_validation"},
		{"joined", errors.Join(ErrInvalidResponse, &net.DNSError{Err: "private"}), nil, "transport"},
		{"missing", nil, errors.New("storage"), "capture"},
		{"broken parser", new(brokenTraversalError), errors.New("storage"), "operation"},
		{"deadline", ErrInvalidResponse, context.DeadlineExceeded, "canceled"},
		{"cancel", context.Canceled, errors.New("storage"), "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange
			f := &parseClassificationFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				failure:        tc.parse,
			}
			var records []prompty.CaptureRecord
			binding := captureBindingFixture{records: &records}
			ports := previousCaptureFailure{captureBindingFixture: binding, failure: tc.record}
			e := prompty.SimplePrompt("fixture")
			e.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
			e.Requirements.Capture = prompty.CaptureRequirement{
				Stages:   []prompty.CaptureStage{prompty.CaptureProviderResponse, prompty.CaptureTerminal},
				Accuracy: prompty.CaptureSemantic,
			}
			// Act
			r, err := NewClient(f).Execute(t.Context(), e)
			// Assert
			require.Nil(t, r)
			require.Equal(t, 1, f.calls)
			if tc.parse != nil {
				require.ErrorIs(t, err, tc.parse)
			} else {
				require.ErrorIs(t, err, ErrInvalidResponse)
			}
			if tc.record != nil {
				require.ErrorIs(t, err, tc.record)
			}
			require.NotEmpty(t, records)
			last := records[len(records)-1]
			require.Equal(t, prompty.CaptureTerminal, last.Stage)
			var terminal struct {
				Kind string `json:"error_kind"`
			}
			require.NoError(t, json.Unmarshal(last.Projection.Payload, &terminal))
			require.Equal(t, tc.want, terminal.Kind)
		})
	}
}

type partialDeadline struct{ *checkedFixture }

func (*partialDeadline) ParseResponse(r *prompty.Response) (*prompty.Response, error) {
	r.Usage = prompty.Usage{TotalTokens: 9, Known: []prompty.UsageCounter{prompty.UsageTotal}}
	return r, context.DeadlineExceeded
}

type failedFrameRecord struct {
	captureBindingFixture

	cause error
	stage prompty.CaptureStage
}

func (f failedFrameRecord) WriteCapture(ctx context.Context, r prompty.CaptureRecord) (prompty.CaptureAck, error) {
	if r.Stage == f.stage {
		return prompty.CaptureAck{}, f.cause
	}
	return f.captureBindingFixture.WriteCapture(ctx, r)
}

func TestBufferedFrameFailureKeepsParserDeadline(t *testing.T) {
	t.Parallel()
	for _, stop := range []bool{false, true} {
		// Arrange
		f := &partialDeadline{&checkedFixture{descriptor: fixtureDescriptor()}}
		var records []prompty.CaptureRecord
		ports := failedFrameRecord{
			captureBindingFixture{records: &records},
			errors.New("frame"),
			prompty.CaptureCanonicalParts,
		}
		ex := prompty.SimplePrompt("fixture")
		ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
		ex.Requirements.Capture = prompty.CaptureRequirement{
			Stages:   []prompty.CaptureStage{prompty.CaptureCanonicalParts, prompty.CaptureTerminal},
			Accuracy: prompty.CaptureSemantic,
		}
		h := NewClient(f).ExecuteStream(t.Context(), ex, prompty.StreamBuffered)
		// Act
		terminals := 0
		for chunk, err := range h.Events() {
			if err != nil {
				terminals++
			}
			if stop && chunk != nil {
				break
			}
		}
		status := h.Status()
		// Assert
		require.Equal(t, 1, f.calls)
		require.Equal(t, prompty.StreamCanceled, status.State)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.True(t, status.Result.ContinuationUnavailable)
		require.ErrorIs(t, status.Err, context.DeadlineExceeded)
		require.ErrorIs(t, status.Err, ports.cause)
		if stop {
			require.Zero(t, terminals)
		} else {
			require.Equal(t, 1, terminals)
		}
	}
}

func TestMixedOutputFailureStopsChain(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{prompty.ErrProviderState, prompty.ErrStateUnavailable, prompty.ErrStateExpired, prompty.ErrStateDestination, prompty.ErrCapture, prompty.ErrStreamProtocol, &net.DNSError{Err: "network"}} {
		// Arrange
		f := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
		ex := prompty.SimplePrompt("fixture")
		ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"object\"}")}
		ex.Validator = failedValueCheck{errors.Join(prompty.ErrSchemaMismatch, cause)}
		steps := prompty.NewStructuredSteps[struct{}](NewClient(f), ex)
		// Act
		v, response, err := steps.Step(t.Context())
		_, _, again := steps.Step(t.Context())
		// Assert
		require.Nil(t, v)
		require.NotNil(t, response)
		require.ErrorIs(t, err, prompty.ErrSchemaMismatch)
		require.ErrorIs(t, err, cause)
		require.False(t, steps.Ready())
		require.ErrorIs(t, again, prompty.ErrStructuredStep)
		require.Equal(t, 1, f.calls)
	}
}

func TestBufferedFrameDeadlinePrecedesBrokenValidationHook(t *testing.T) {
	t.Parallel()
	for _, stage := range []prompty.CaptureStage{prompty.CaptureProviderResponse, prompty.CaptureCanonicalParts, prompty.CaptureTerminal} {
		checkBufferedRecordingDeadline(t, stage)
	}
}
func checkBufferedRecordingDeadline(t *testing.T, stage prompty.CaptureStage) {
	t.Helper()
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		// Arrange
		f := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
		var records []prompty.CaptureRecord
		ports := failedFrameRecord{captureBindingFixture{records: &records}, cause, stage}
		ex := prompty.SimplePrompt("fixture")
		ex.Capture = &prompty.CaptureBinding{Sink: ports}
		ex.Requirements.Capture = prompty.CaptureRequirement{Accuracy: prompty.CaptureMetadata}
		ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"object\"}")}
		broken := new(brokenTraversalError)
		ex.Validator = failedValueCheck{broken}
		h := NewClient(f).ExecuteStream(t.Context(), ex, prompty.StreamBuffered)
		// Act
		terminals := 0
		for frame := range h.Events() {
			if frame.Kind == prompty.StreamTerminal {
				terminals++
			}
		}
		status := h.Status()
		// Assert
		require.Equal(t, 1, terminals)
		require.Equal(t, 1, f.calls)
		require.Equal(t, prompty.StreamCanceled, status.State)
		require.True(t, status.Result.ContinuationUnavailable)
		require.ErrorIs(t, status.Err, cause)
		require.ErrorIs(t, status.Err, broken)
	}
}

type cancelSchemaCheck struct {
	cancel context.CancelFunc
	calls  int
}

func (v *cancelSchemaCheck) CompileSchema(prompty.JSONDocument, string) (prompty.ValueValidator, error) {
	return v, nil
}
func (v *cancelSchemaCheck) ValidateJSON(prompty.JSONDocument) error {
	v.calls++
	v.cancel()
	return nil
}

func TestBufferedCancelDuringSchemaKeepsUsage(t *testing.T) {
	t.Parallel()
	// Arrange
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "12"}})
	r.Usage = prompty.Usage{TotalTokens: 9, Known: []prompty.UsageCounter{prompty.UsageTotal}}
	f := &loweringFixture{checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()}, response: r}
	check := &cancelSchemaCheck{cancel: cancel}
	ex := prompty.SimplePrompt("fixture")
	ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"integer\",\"minimum\":10}")}
	ex.Requirements.Schema = prompty.SchemaPolicy{
		Mode:              prompty.SchemaLowering,
		AllowedTransforms: []string{"fixture.drop-minimum"},
	}
	ex.Validator = check
	h := NewClient(f).ExecuteStream(ctx, ex, prompty.StreamBuffered)
	// Act
	terminals := 0
	for frame := range h.Events() {
		if frame.Kind == prompty.StreamTerminal {
			terminals++
		}
	}
	status := h.Status()
	// Assert
	require.Equal(t, 1, f.calls)
	require.Equal(t, 1, check.calls)
	require.Equal(t, 1, terminals)
	require.ErrorIs(t, status.Err, context.Canceled)
	require.Equal(t, prompty.StreamCanceled, status.State)
	require.Equal(t, 9, status.Result.Usage.TotalTokens)
	require.Equal(t, []prompty.UsageCounter{prompty.UsageTotal}, status.Result.Usage.Known)
	require.Empty(t, status.Result.Content)
	require.True(t, status.Result.ContinuationUnavailable)
}

type canceledParseFixture struct {
	*checkedFixture

	response *prompty.Response
	cancel   context.CancelFunc
}

func (f *canceledParseFixture) Execute(context.Context, *prompty.PromptExecution) (*prompty.Response, error) {
	f.calls++
	return f.response, nil
}

func (f *canceledParseFixture) ParseResponse(r *prompty.Response) (*prompty.Response, error) {
	f.cancel()
	return r, nil
}

func TestCanceledBufferedUsageRequiresValidFrame(t *testing.T) {
	t.Parallel()
	for _, invalid := range []bool{true, false} {
		// Arrange
		ctx, cancel := context.WithCancel(t.Context())
		r := prompty.NewResponse([]prompty.ContentPart{prompty.TextPart{Text: "ok"}})
		r.Usage = prompty.Usage{TotalTokens: 9, Known: []prompty.UsageCounter{prompty.UsageTotal}}
		if invalid {
			r.Content[0] = (*prompty.TextPart)(nil)
		}
		f := &canceledParseFixture{&checkedFixture{descriptor: fixtureDescriptor()}, r, cancel}
		h := NewClient(f).ExecuteStream(ctx, prompty.SimplePrompt("fixture"), prompty.StreamBuffered)
		// Act
		terminals := 0
		for frame := range h.Events() {
			if frame.Kind == prompty.StreamTerminal {
				terminals++
			}
		}
		status := h.Status()
		cancel()
		// Assert
		require.Equal(t, 1, f.calls)
		require.Equal(t, 1, terminals)
		require.ErrorIs(t, status.Err, context.Canceled)
		require.Equal(t, prompty.StreamCanceled, status.State)
		require.Empty(t, status.Result.Content)
		require.True(t, status.Result.ContinuationUnavailable)
		if invalid {
			require.ErrorIs(t, status.Err, prompty.ErrStreamProtocol)
			require.Zero(t, status.Result.Usage.TotalTokens)
			require.Empty(t, status.Result.Usage.Known)
		} else {
			require.Equal(t, 9, status.Result.Usage.TotalTokens)
			require.Equal(t, []prompty.UsageCounter{prompty.UsageTotal}, status.Result.Usage.Known)
		}
	}
}

type brokenCaptureInspectionError struct{ match error }

func (*brokenCaptureInspectionError) Error() string { return "validation" }
func (e *brokenCaptureInspectionError) Is(target error) bool {
	if errors.Is(target, prompty.ErrCapture) {
		panic("capture inspection")
	}
	return e.match != nil && errors.Is(target, e.match)
}

func TestRecordingFailurePrecedesTargetSpecificHook(t *testing.T) {
	t.Parallel()
	for _, match := range []error{nil, context.Canceled, context.DeadlineExceeded} {
		checkRecordingBeforeHook(t, match)
	}
}
func checkRecordingBeforeHook(t *testing.T, match error) {
	t.Helper()
	for _, stage := range []prompty.CaptureStage{prompty.CaptureProviderResponse, prompty.CaptureCanonicalParts, prompty.CaptureTerminal} {
		// Arrange
		f := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
		var records []prompty.CaptureRecord
		ports := failedFrameRecord{captureBindingFixture{records: &records}, errors.New("recording"), stage}
		ex := prompty.SimplePrompt("fixture")
		ex.Capture = &prompty.CaptureBinding{Sink: ports}
		ex.Requirements.Capture = prompty.CaptureRequirement{Accuracy: prompty.CaptureMetadata}
		ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"object\"}")}
		broken := &brokenCaptureInspectionError{match: match}
		ex.Validator = failedValueCheck{broken}
		h := NewClient(f).ExecuteStream(t.Context(), ex, prompty.StreamBuffered)
		// Act
		terminals := 0
		for event := range h.Events() {
			if event.Kind == prompty.StreamTerminal {
				terminals++
			}
		}
		status := h.Status()
		// Assert
		require.Equal(t, 1, f.calls)
		require.Equal(t, 1, terminals)
		if match == nil {
			require.Equal(t, prompty.StreamFailed, status.State)
		} else {
			require.Equal(t, prompty.StreamCanceled, status.State)
			require.ErrorIs(t, status.Err, match)
		}
		require.ErrorIs(t, status.Err, prompty.ErrCapture)
		require.ErrorIs(t, status.Err, ports.cause)
		require.ErrorIs(t, status.Err, broken)
		var capture *prompty.CaptureError
		require.ErrorAs(t, status.Err, &capture)
		require.Equal(t, stage, capture.Stage)
	}
}

type twoCallFixture struct{ *toolSchemaLoweringFixture }

func (f *twoCallFixture) Execute(ctx context.Context, e *prompty.PromptExecution) (*prompty.Response, error) {
	r, _ := f.toolSchemaLoweringFixture.Execute(ctx, e)
	r.Content = append(r.Content, prompty.ToolCallPart{ID: "second", Name: "lookup", Args: f.args})
	r.Usage = prompty.Usage{TotalTokens: 9, Known: []prompty.UsageCounter{prompty.UsageTotal}}
	return r, nil
}

func (f *twoCallFixture) StreamEvents(
	ctx context.Context,
	e *prompty.PromptExecution,
) iter.Seq2[*prompty.ResponseChunk, error] {
	return func(yield func(*prompty.ResponseChunk, error) bool) {
		r, _ := f.Execute(ctx, e)
		yield(
			&prompty.ResponseChunk{
				Kind:     prompty.StreamFinish,
				Outcome:  r.Outcome,
				Usage:    r.Usage,
				Content:  r.Content,
				Identity: prompty.StreamIdentity{PartIDs: []string{"A", "B"}},
			},
			nil,
		)
	}
}

type cancelStateFixture struct {
	nativeCheckedFixture

	count  int
	cancel func()
}

func (f *cancelStateFixture) ValidateProviderState(*prompty.PromptExecution, prompty.ProfileIdentity) error {
	f.count++
	if f.count == 2 {
		f.cancel()
		return prompty.ErrStateUnavailable
	}
	return nil
}

func TestIndependentToolFailures(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{prompty.StreamNative, prompty.StreamBuffered} {
		// Arrange
		f := &twoCallFixture{
			&toolSchemaLoweringFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				args:           "{\"value\":10}",
			},
		}
		first := new(brokenTraversalError)
		v := &recordingArgumentValidator{failures: []error{first, context.DeadlineExceeded}}
		ex := toolLoweringExecution()
		ex.Validator = v
		h := NewClient(f).ExecuteStream(t.Context(), ex, mode)
		// Act
		for range h.Events() {
		}
		status := h.Status()
		// Assert
		require.ErrorIs(t, status.Err, first)
		require.ErrorIs(t, status.Err, context.DeadlineExceeded)
		require.Equal(t, prompty.StreamCanceled, status.State)
		require.Equal(t, 9, status.Result.Usage.TotalTokens)
		require.Len(t, v.checked, 2)
		require.Equal(t, 1, f.calls)
	}
}

func TestCancellationDuringStateCheck(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{prompty.StreamNative, prompty.StreamBuffered} {
		// Arrange
		ctx, cancel := context.WithCancelCause(t.Context())
		cause := new(brokenTraversalError)
		desc := fixtureDescriptor()
		desc.Profiles[0].Capabilities[prompty.CapabilityProviderState] = prompty.CapabilitySupported
		desc.MessageAnnotationCapabilities = map[string][]string{"fixture.history": {}}
		f := &cancelStateFixture{
			nativeCheckedFixture: nativeCheckedFixture{&checkedFixture{descriptor: desc}},
			cancel:               func() { cancel(cause) },
		}
		h := NewClient(f).ExecuteStream(ctx, requiredAnnotationExecution(desc), mode)
		// Act
		for range h.Events() {
		}
		status := h.Status()
		cancel(nil)
		// Assert
		require.ErrorIs(t, status.Err, prompty.ErrStateUnavailable)
		require.ErrorIs(t, status.Err, cause)
		require.Equal(t, prompty.StreamCanceled, status.State)
		require.Zero(t, f.calls)
	}
}

func TestTypedToolTurnStillValidatesArguments(t *testing.T) {
	t.Parallel()
	for _, mode := range []prompty.StreamMode{prompty.StreamNative, prompty.StreamBuffered} {
		// Arrange
		f := &twoCallFixture{
			&toolSchemaLoweringFixture{
				checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()},
				args:           "{\"value\":10}",
			},
		}
		f.descriptor.Profiles[0].ForbiddenCombinations = nil
		first := errors.New("first argument")
		v := &recordingArgumentValidator{failures: []error{first, context.DeadlineExceeded}}
		ex := toolLoweringExecution()
		ex.Validator = v
		ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"object\"}")}
		// Act
		var failure error
		for _, err := range prompty.StreamStructuredOutput[struct{}](t.Context(), NewClient(f), ex, mode) {
			failure = err
		}
		// Assert
		require.ErrorIs(t, failure, prompty.ErrResponseOutcome)
		require.ErrorIs(t, failure, first)
		require.ErrorIs(t, failure, context.DeadlineExceeded)
		require.Len(t, v.checked, 2)
		require.Equal(t, 1, f.calls)
	}
}

func TestTerminalRecordingAfterFailedProviderInspection(t *testing.T) {
	t.Parallel()
	// Arrange
	cause := new(brokenTraversalError)
	f := &classificationFixture{checkedFixture: &checkedFixture{descriptor: fixtureDescriptor()}, err: cause}
	var records []prompty.CaptureRecord
	ports := stepCaptureFailure{captureBindingFixture{records: &records}}
	ex := prompty.SimplePrompt("fixture")
	ex.Capture = &prompty.CaptureBinding{Sink: ports, Projector: ports}
	ex.Requirements.Capture = prompty.CaptureRequirement{Accuracy: prompty.CaptureSemantic}
	// Act
	r, err := NewClient(f).Execute(t.Context(), ex)
	// Assert
	require.Nil(t, r)
	require.Equal(t, 1, f.calls)
	require.ErrorIs(t, err, cause)
	require.ErrorIs(t, err, prompty.ErrCapture)
	var capture *prompty.CaptureError
	require.ErrorAs(t, err, &capture)
	require.Equal(t, prompty.CaptureTerminal, capture.Stage)
}

func TestInspectionFailureRemainsFinalAcrossValidation(t *testing.T) {
	t.Parallel()
	// Arrange
	f := &emptyObjectFixture{&checkedFixture{descriptor: fixtureDescriptor()}}
	ex := prompty.SimplePrompt("fixture")
	ex.ResponseFormat = &prompty.SchemaDefinition{Schema: prompty.JSONDocument("{\"type\":\"object\"}")}
	once := new(oneTimeInspectionError)
	ex.Validator = failedValueCheck{once}
	client := NewClient(f)
	_, failure := client.Execute(t.Context(), ex)
	require.Error(t, failure)
	require.Equal(t, 1, once.calls)
	prior := fmt.Errorf("check: %w", failure)
	ex.Validator = failedValueCheck{prior}
	steps := prompty.NewStructuredSteps[struct{}](client, ex)
	// Act
	blocked := prompty.StopsStructuredCorrection(prior)
	_, _, err := steps.Step(t.Context())
	// Assert
	require.True(t, blocked)
	require.False(t, steps.Ready())
	require.ErrorIs(t, err, once)
	require.Equal(t, 1, once.calls)
	require.Equal(t, 2, f.calls)
}
