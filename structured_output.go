package prompty

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/structuredcheck"
	"github.com/skosovsky/prompty/internal/toolcheck"
)

const (
	validationFeedbackText = "Return a valid JSON value that matches the requested schema."
	semanticGuidance       = "The data violates business rules. Return a corrected JSON value."
)

// Validatable allows caller-owned types to enforce post-unmarshal business rules.
type Validatable interface {
	Validate() error
}

// ExecuteWithStructuredOutput performs a single request to the LLM and parses the response as JSON into type T.
func ExecuteWithStructuredOutput[T any](
	ctx context.Context,
	invoker SyncInvoker,
	exec *PromptExecution,
) (*T, error) {
	var attempt structuredAttempt
	value, err := runStructured[T](ctx, invoker, exec, &attempt)
	return value, err
}

type structuredAttempt struct {
	work             *PromptExecution
	response         *Response
	correction       bool
	retryDocument    bool
	outputClassified bool
}

func runStructured[T any](
	ctx context.Context,
	invoker SyncInvoker,
	exec *PromptExecution,
	a *structuredAttempt,
) (*T, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := toolcheck.Err(ctx); err != nil {
		return nil, err
	}
	value, err := executeStructuredAttempt[T](ctx, invoker, exec, a)
	if canceled := toolcheck.Err(ctx); canceled != nil {
		a.correction = false
		a.retryDocument = false
		return nil, errclass.JoinIndependent(canceled, err)
	}
	return value, err
}

func executeStructuredAttempt[T any](
	ctx context.Context,
	invoker SyncInvoker,
	exec *PromptExecution,
	a *structuredAttempt,
) (*T, error) {
	if toolcheck.Missing(invoker) {
		return nil, errors.New("structured output: invoker is nil")
	}
	work, err := prepareStructuredExecution[T](exec)
	if err != nil {
		return nil, err
	}
	validator, err := compileSchemaSnapshot(work.Validator, work.ResponseFormat.Schema, work.ResponseFormat.Dialect)
	if err != nil {
		return nil, err
	}
	for _, msg := range work.Messages {
		if err = validateStructuredMessage(msg); err != nil {
			return nil, err
		}
	}
	var destination ProfileIdentity
	if err = checkToolContinuation(work, nil, destination); err != nil {
		return nil, err
	}
	if err = validateDispatchBoundary(ctx, work); err != nil {
		return nil, err
	}
	a.work = work
	callCtx := structuredcheck.Begin(ctx)
	response, callErr := invoker.Execute(callCtx, work.Clone())
	err = a.receive(response, callErr)
	var value *T
	if kind := structuredcheck.Match(callCtx, response, callErr); kind != structuredcheck.Unknown &&
		a.response != nil && a.response.Outcome == OutcomeCompleted {
		err = a.outputError(callErr, kind)
	} else if err == nil &&
		ctx.Err() == nil {
		value, err = readStructured[T](a, validator)
	}
	return value, err
}

func (a *structuredAttempt) receive(response *Response, callErr error) error {
	// A direct validation failure in lieu of a response can supply repair
	// evidence. Only a verified local output check can override a separate error.
	if response == nil && callErr != nil {
		switch e := callErr.(type) { //nolint:errorlint // Wrapped transport errors cannot authorize correction.
		case *ToolCallError:
			if e != nil {
				response = e.Response
				a.correction = true
			}
		case *ValidationError:
			a.correction = e != nil
		}
	}
	if response == nil {
		if callErr != nil {
			return callErr
		}
		return errors.New("structured output: nil response")
	}
	if err := ValidateResponseMetadata(response); err != nil {
		a.correction = false
		if callErr != nil {
			return errclass.JoinIndependent(callErr, err)
		}
		return err
	}
	a.response = CloneResponse(response)
	if callErr != nil {
		return callErr
	}
	if response.Outcome != OutcomeCompleted {
		return &OutcomeError{Outcome: response.Outcome, FinishReason: response.FinishReason}
	}
	return nil
}

func (a *structuredAttempt) outputError(err error, kind structuredcheck.Kind) error {
	a.outputClassified = true
	switch kind {
	case structuredcheck.Decode:
		a.retryDocument = true
	case structuredcheck.Invalid:
		return a.invalid(err, validationFeedbackText)
	case structuredcheck.Unknown:
		return errclass.PreserveFailure(err)
	case structuredcheck.Stopped, structuredcheck.Canceled:
		// A failed inspection cannot authorize a retry or a correction.
	}
	return err
}

func (a *structuredAttempt) invalid(cause error, feedback string) error {
	assistantMsg, err := a.response.AssistantMessage()
	if err != nil {
		return errclass.JoinIndependent(cause, err)
	}
	a.correction = true
	return &ValidationError{RawAssistantMessage: &assistantMsg, FeedbackPrompt: feedback, Err: cause}
}

func readStructured[T any](a *structuredAttempt, validator ValueValidator) (*T, error) {
	resp := a.response
	rawText, err := resp.StrictText()
	if err != nil {
		return nil, a.invalid(err, validationFeedbackText)
	}
	if validationErr := validator.ValidateJSON(JSONDocument(rawText)); validationErr != nil {
		return nil, a.outputError(validationErr, classifyStructuredFailure(validationErr, ErrSchemaJSONDecode))
	}
	result, err := decodeStructuredOutput[T](rawText)
	if err != nil {
		return nil, a.invalid(err, validationFeedbackText)
	}
	if err := validateStructuredValue(result); err != nil {
		return nil, a.invalid(err, semanticFeedbackText(err))
	}
	return result, nil
}

func prepareStructuredExecution[T any](exec *PromptExecution) (*PromptExecution, error) {
	if exec == nil {
		return nil, errors.New("structured output: execution is nil")
	}

	workExec := clonePromptExecution(exec)
	if scopeErr := ValidateExecutionToolScope(workExec); scopeErr != nil {
		return nil, scopeErr
	}
	if workExec.Validator == nil {
		workExec.Validator = NewJSONSchemaValidator(nil)
	}
	if workExec.ResponseFormat != nil {
		return workExec, nil
	}

	schema, err := schemaForStructuredType[T]()
	if err != nil {
		return nil, fmt.Errorf("structured output: %w", err)
	}
	schemaDoc, err := MapToJSONDocument(schema)
	if err != nil {
		return nil, fmt.Errorf("structured output: %w", err)
	}
	workExec.ResponseFormat = &SchemaDefinition{Name: "", Description: "",
		Schema:  schemaDoc,
		Dialect: schemaDeclaredDialect(schema),
	}
	return workExec, nil
}

func schemaForStructuredType[T any]() (map[string]any, error) {
	return extractSchemaFromType(reflect.TypeFor[T]())
}

func decodeStructuredOutput[T any](raw string) (*T, error) {
	var result T
	rawText := strings.TrimSpace(raw)
	dec := json.NewDecoder(bytes.NewReader([]byte(rawText)))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		if strings.HasPrefix(rawText, "```") {
			return nil, fmt.Errorf("structured output: markdown code fences are not supported (JSON-only): %w", err)
		}
		return nil, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return nil, errors.New("structured output: trailing JSON after document")
		}
		return nil, err
	}
	if isNilStructuredValue(result) {
		return nil, errors.New("structured output: decoded nil result")
	}
	return &result, nil
}

func isNilStructuredValue[T any](value T) bool {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	case reflect.Invalid,
		reflect.Bool,
		reflect.Int,
		reflect.Int8,
		reflect.Int16,
		reflect.Int32,
		reflect.Int64,
		reflect.Uint,
		reflect.Uint8,
		reflect.Uint16,
		reflect.Uint32,
		reflect.Uint64,
		reflect.Uintptr,
		reflect.Float32,
		reflect.Float64,
		reflect.Complex64,
		reflect.Complex128,
		reflect.Array,
		reflect.Chan,
		reflect.Func,
		reflect.String,
		reflect.Struct,
		reflect.UnsafePointer:
		fallthrough
	default:
		return false
	}
}

func validateStructuredValue[T any](result *T) error {
	if result == nil {
		return errors.New("structured output: decoded nil result")
	}
	value := reflect.ValueOf(result).Elem()
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return errors.New("structured output: decoded nil result")
	}
	if validatable, ok := validatableFromValue(value); ok {
		return validatable.Validate()
	}
	return nil
}

func validatableFromValue(value reflect.Value) (Validatable, bool) {
	if !value.IsValid() {
		return nil, false
	}
	if value.CanInterface() {
		if validatable, ok := reflect.TypeAssert[Validatable](value); ok {
			return validatable, true
		}
	}
	if value.Kind() != reflect.Pointer && value.CanAddr() && value.Addr().CanInterface() {
		if validatable, ok := reflect.TypeAssert[Validatable](value.Addr()); ok {
			return validatable, true
		}
	}
	return nil, false
}

// Both stream and synchronous domain checks retain the cause only on the host.
func semanticFeedbackText(_ error) string { return semanticGuidance }
