package adapter

import (
	"context"
	"fmt"
	"strings"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/internal/errclass"
)

type preparedSchemas struct {
	output *prompty.CompiledProviderSchema
	tools  map[string]*prompty.CompiledProviderSchema
	order  []string
}

func compilePreparedSchemas(
	adp any, exec *prompty.PromptExecution, profile prompty.ProfileIdentity,
) (preparedSchemas, error) {
	prepared := preparedSchemas{output: nil, tools: make(map[string]*prompty.CompiledProviderSchema), order: nil}
	if exec.ResponseFormat == nil && len(exec.Tools) == 0 {
		return prepared, nil
	}
	mapper, ok := adp.(prompty.ProviderSchemaMapper)
	if !ok {
		return prepared, fmt.Errorf("%w: adapter has no schema mapper", prompty.ErrSchemaUnsupported)
	}
	validator := exec.Validator
	if validator == nil {
		validator = prompty.NewJSONSchemaValidator(nil)
	}
	compile := func(source prompty.JSONDocument, dialect string, role prompty.SchemaRole, name string) (*prompty.CompiledProviderSchema, error) {
		return prompty.CompileProviderSchema(prompty.SchemaCompileRequest{
			Source: source, Dialect: dialect, Role: role, Name: name, Profile: profile,
			Policy: exec.Requirements.Schema, Validator: validator,
		}, mapper)
	}
	if exec.ResponseFormat != nil {
		compiled, err := compile(
			exec.ResponseFormat.Schema,
			exec.ResponseFormat.Dialect,
			prompty.SchemaOutput,
			exec.ResponseFormat.Name,
		)
		if err != nil {
			return prepared, err
		}
		prepared.output = compiled
		exec.ResponseFormat.Schema = compiled.Translated()
	}
	for i := range exec.Tools {
		tool := &exec.Tools[i]
		if tool.Name == "" || prepared.tools[tool.Name] != nil {
			return prepared, fmt.Errorf("%w: empty or duplicate tool schema name", prompty.ErrSchemaUnsupported)
		}
		source := tool.Parameters
		if len(source) == 0 {
			source = prompty.JSONDocument(`{"type":"object"}`)
		}
		compiled, err := compile(source, tool.Dialect, prompty.SchemaToolInput, tool.Name)
		if err != nil {
			return prepared, err
		}
		prepared.tools[tool.Name] = compiled
		prepared.order = append(prepared.order, tool.Name)
		tool.Parameters = compiled.Translated()
	}
	return prepared, nil
}

func (p preparedSchemas) reports() []prompty.SchemaCompilationReport {
	var reports []prompty.SchemaCompilationReport
	if p.output != nil {
		reports = append(reports, p.output.Report())
	}
	for _, name := range p.order {
		reports = append(reports, p.tools[name].Report())
	}
	return reports
}

func (p preparedSchemas) validate(response *prompty.Response) error {
	_, err := p.checkResponse(context.Background(), response)
	return err
}

// checkResponse reports whether validation reached the final output schema.
func (p preparedSchemas) checkResponse(ctx context.Context, response *prompty.Response) (bool, error) {
	if p.output == nil && len(p.tools) == 0 {
		return false, nil
	}
	calls, err := p.validateToolParts(ctx, response.Content)
	if response.Outcome != prompty.OutcomeCompleted {
		if response.Outcome == prompty.OutcomeToolCalls && calls == 0 && err == nil {
			err = ErrInvalidResponse
		}
		if err == nil && (response.Outcome == prompty.OutcomePaused || response.Outcome == prompty.OutcomeToolCalls) {
			return false, nil
		}
		// Local argument failures cannot hide the provider outcome.
		outcome := &prompty.OutcomeError{Outcome: response.Outcome, FinishReason: response.FinishReason}
		if err != nil {
			return false, errclass.Collect(outcome, err)
		}
		return false, outcome
	}
	if err != nil {
		return false, err
	}
	if calls != 0 {
		return false, ErrInvalidResponse
	}
	if p.output == nil {
		return false, nil
	}
	return true, validateCompiledOutput(ctx, p.output, response.Content)
}

func validateCompiledOutput(
	ctx context.Context,
	schema *prompty.CompiledProviderSchema,
	parts []prompty.ContentPart,
) error {
	var text strings.Builder
	for _, part := range parts {
		switch value := part.(type) {
		case prompty.ReasoningPart:
			continue
		case *prompty.ReasoningPart:
			if value != nil {
				continue
			}
		case prompty.TextPart:
			text.WriteString(value.Text)
			continue
		case *prompty.TextPart:
			if value != nil {
				text.WriteString(value.Text)
				continue
			}
		}
		return fmt.Errorf("%w: non-text structured output", prompty.ErrSchemaMismatch)
	}
	if text.Len() == 0 {
		return prompty.ErrEmptyTextResponse
	}
	raw := prompty.JSONDocument(text.String())
	if err := ctx.Err(); err != nil {
		return err
	}
	return schema.ValidateOriginal(raw)
}

func (p preparedSchemas) validateToolParts(ctx context.Context, parts []prompty.ContentPart) (int, error) {
	count := 0
	var failures []error
	for _, part := range parts {
		var call prompty.ToolCallPart
		switch value := part.(type) {
		case prompty.ToolCallPart:
			call = value
		case *prompty.ToolCallPart:
			if value == nil {
				failures = append(failures, ErrInvalidResponse)
				continue
			}
			call = *value
		default:
			continue
		}
		count++
		schema := p.tools[call.Name]
		if schema == nil {
			failures = append(
				failures,
				fmt.Errorf("%w: response tool has no compiled execution schema", prompty.ErrSchemaMismatch),
			)
			continue
		}
		raw := prompty.JSONDocument(call.Args)
		if err := ctx.Err(); err != nil {
			return count, errclass.Collect(errclass.Collect(failures...), err)
		}
		if err := schema.ValidateOriginal(raw); err != nil {
			failures = append(failures, err)
		}
	}
	return count, errclass.Collect(failures...)
}
