// Package localtools binds pure, in-process functions to application DTOs.
package localtools

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/internal/errclass"
	"github.com/skosovsky/prompty/internal/toolcheck"
)

// TypedTool binds a handler to JSON Schema derived from TArgs.
type TypedTool[TArgs any, TResult any] struct {
	name      string
	handler   func(context.Context, TArgs) (TResult, error)
	schema    prompty.JSONDocument
	dialect   string
	validator prompty.ValueValidator
}

// NewTypedTool constructs a tool with schema inferred from TArgs.
func NewTypedTool[TArgs any, TResult any](
	name string,
	handler func(context.Context, TArgs) (TResult, error),
) (*TypedTool[TArgs, TResult], error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("typed tool: name is required")
	}
	if handler == nil {
		return nil, errors.New("typed tool: handler is nil")
	}
	var zero TArgs
	schemaMap, err := prompty.ExtractSchema(zero)
	if err != nil {
		return nil, fmt.Errorf("typed tool %q: %w", name, err)
	}
	if !isObjectOnlySchemaType(schemaMap["type"]) {
		return nil, fmt.Errorf("typed tool %q: arguments require an object-root schema", name)
	}
	schemaDoc, err := prompty.MapToJSONDocument(schemaMap)
	if err != nil {
		return nil, fmt.Errorf("typed tool %q: %w", name, err)
	}
	dialect, _ := schemaMap["$schema"].(string)
	compiled, err := prompty.NewJSONSchemaValidator(nil).CompileSchema(schemaDoc, dialect)
	if err != nil {
		return nil, fmt.Errorf("typed tool %q: %w", name, err)
	}
	return &TypedTool[TArgs, TResult]{
		name:      name,
		handler:   handler,
		schema:    schemaDoc,
		dialect:   dialect,
		validator: compiled,
	}, nil
}

func isObjectOnlySchemaType(value any) bool {
	const objectType = "object"
	switch typed := value.(type) {
	case string:
		return typed == objectType
	case []any:
		return len(typed) == 1 && typed[0] == objectType
	case []string:
		return len(typed) == 1 && typed[0] == objectType
	default:
		return false
	}
}

// Name returns the tool name exposed to the model.
func (t *TypedTool[TArgs, TResult]) Name() string {
	if t == nil {
		return ""
	}
	return t.name
}

// Definition returns the tool definition for PromptExecution.
func (t *TypedTool[TArgs, TResult]) Definition() prompty.ToolDefinition {
	if t == nil {
		return prompty.ToolDefinition{}
	}
	return prompty.ToolDefinition{
		Name:         t.name,
		Description:  "",
		Dialect:      t.dialect,
		Parameters:   prompty.CloneJSONDocument(t.schema),
		Capabilities: nil,
	}
}

// ValidateArgs parses tool call JSON into TArgs without invoking the handler.
func (t *TypedTool[TArgs, TResult]) ValidateArgs(argsJSON string) error {
	_, err := t.decode(argsJSON)
	return err
}
func (t *TypedTool[TArgs, TResult]) decode(raw string) (TArgs, error) {
	var zero TArgs
	if t == nil || t.validator == nil || t.handler == nil {
		return zero, errors.New("typed tool: uninitialized")
	}
	if err := t.validator.ValidateJSON(prompty.JSONDocument(raw)); err != nil {
		return zero, err
	}
	return DecodeToolArgs[TArgs](raw)
}

// DecodeToolArgs parses tool call JSON into TArgs with unknown-field rejection.
// Dynamic interface/map values retain [json.Number]; explicit numeric DTO fields
// retain the caller's selected Go conversion semantics.
func DecodeToolArgs[TArgs any](argsJSON string) (TArgs, error) {
	var out TArgs
	if !jsontext.Value(argsJSON).IsValid() {
		return out, errors.New("typed tool args: expected one unambiguous JSON value")
	}
	var value any
	dec := json.NewDecoder(strings.NewReader(argsJSON))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return out, err
	}
	if err := checkArgumentKeys(reflect.TypeFor[TArgs](), value); err != nil {
		return out, err
	}
	dec = json.NewDecoder(strings.NewReader(argsJSON))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, fmt.Errorf("typed tool args: %w", err)
	}
	return out, nil
}

// Invoke decodes args and runs the handler (fail-closed on unknown JSON fields).
func (t *TypedTool[TArgs, TResult]) Invoke(ctx context.Context, argsJSON string) (TResult, error) {
	var zero TResult
	if err := toolcheck.Err(ctx); err != nil {
		return zero, err
	}
	args, err := t.decode(argsJSON)
	if err != nil {
		return zero, errclass.JoinIndependent(err, toolcheck.Err(ctx))
	}
	return t.run(ctx, args)
}

func (t *TypedTool[TArgs, TResult]) run(ctx context.Context, args TArgs) (TResult, error) {
	if err := toolcheck.Err(ctx); err != nil {
		var zero TResult
		return zero, err
	}
	result, err := t.handler(ctx, args)
	return result, errclass.JoinIndependent(err, toolcheck.Err(ctx))
}

type boundCall func(context.Context) (json.RawMessage, error)
type prepareCall func(string) (boundCall, error)

// TypedToolRegistry supports concurrent reads after registration is complete.
type TypedToolRegistry struct {
	byName      map[string]prepareCall
	definitions []prompty.ToolDefinition
}

// NewTypedToolRegistry creates an empty registry.
func NewTypedToolRegistry() *TypedToolRegistry {
	return &TypedToolRegistry{
		byName:      make(map[string]prepareCall),
		definitions: make([]prompty.ToolDefinition, 0),
	}
}

// RegisterTool adds a typed tool to the registry.
func RegisterTool[TArgs any, TResult any](r *TypedToolRegistry, tool *TypedTool[TArgs, TResult]) error {
	if r == nil {
		return errors.New("typed tool registry: nil")
	}
	if tool == nil || tool.handler == nil || tool.validator == nil {
		return errors.New("typed tool registry: nil tool")
	}
	if r.byName == nil {
		r.byName = make(map[string]prepareCall)
	}
	if _, exists := r.byName[tool.Name()]; exists {
		return fmt.Errorf("typed tool registry: duplicate tool %q", tool.Name())
	}
	bound := *tool
	r.byName[bound.Name()] = func(raw string) (boundCall, error) {
		args, err := bound.decode(raw)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (json.RawMessage, error) {
			result, runErr := bound.run(ctx, args)
			if runErr != nil {
				return nil, runErr
			}
			return encodeToolResult(result)
		}, nil
	}
	r.definitions = append(r.definitions, bound.Definition())
	return nil
}

// ValidateToolCall implements ToolValidator with strict JSON decoding (no handler execution).
func (r *TypedToolRegistry) ValidateToolCall(name string, argsJSON string) error {
	_, err := r.prepare(name, argsJSON)
	return err
}
func (r *TypedToolRegistry) prepare(name, raw string) (boundCall, error) {
	if r == nil {
		return nil, errors.New("typed tool registry: nil")
	}
	prepare, ok := r.byName[name]
	if !ok {
		return nil, fmt.Errorf("typed tool registry: unknown tool %q", name)
	}
	return prepare(raw)
}

func encodeToolResult[T any](result T) (json.RawMessage, error) {
	switch v := any(result).(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		if !v.IsValid() {
			return nil, errors.New("typed tool: tool result JSON is invalid")
		}
		return bytes.Clone(v), nil
	case []byte:
		if !jsontext.Value(v).IsValid() {
			return nil, errors.New("typed tool: tool result bytes are not valid JSON")
		}
		return json.RawMessage(bytes.Clone(v)), nil
	default:
		data, err := jsonv2.Marshal(
			v,
			json.DefaultOptionsV1(),
			jsontext.AllowDuplicateNames(false),
			jsontext.AllowInvalidUTF8(false),
		)
		if err != nil {
			return nil, fmt.Errorf("typed tool: marshal result: %w", err)
		}
		if !jsontext.Value(data).IsValid() {
			return nil, errors.New("typed tool: ambiguous result JSON")
		}
		return data, nil
	}
}

// Definitions returns tool definitions for all registered tools.
func (r *TypedToolRegistry) Definitions() []prompty.ToolDefinition {
	if r == nil {
		return nil
	}
	var exec prompty.PromptExecution
	exec.Tools = r.definitions
	return exec.Clone().Tools
}
