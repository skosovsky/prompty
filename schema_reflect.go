package prompty

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/skosovsky/prompty/internal/jsonfield"
)

const maxSchemaDepth = jsonfield.MaxDepth

const schemaTypeArray = "array"

const schemaKeywordItems = "items"

const schemaKeywordType = "type"
const schemaKeywordRef = "$ref"
const schemaKeywordDynamicRef = "$dynamicRef"
const schemaKeywordAnyOf = "anyOf"

type schemaBuilder struct {
	active map[reflect.Type]int
}

const schemaTypeString = "string"

func newSchemaBuilder() *schemaBuilder {
	return &schemaBuilder{
		active: make(map[reflect.Type]int),
	}
}

func (b *schemaBuilder) schemaForType(t reflect.Type, depth int) (map[string]any, error) {
	if depth >= maxSchemaDepth {
		return nil, fmt.Errorf("%w: recursive or excessive-depth type %s", ErrSchemaUnsupported, t)
	}

	if t.Kind() == reflect.Pointer {
		schema, err := b.schemaForType(t.Elem(), depth+1)
		if err != nil {
			return nil, err
		}
		return nullableInferredSchema(schema), nil
	}
	base, err := normalizedSchemaType(t)
	if err != nil {
		return nil, err
	}
	if schema, ok, providerErr := schemaFromProvider(base); ok {
		return schema, providerErr
	}
	if base == reflect.TypeFor[json.Number]() {
		return map[string]any{schemaKeywordType: "number"}, nil
	}
	if hasCustomJSONCodec(base) {
		return nil, fmt.Errorf("%w: type %s has a custom codec; provide JSONSchema", ErrSchemaUnsupported, base)
	}

	switch base.Kind() {
	case reflect.Struct:
		return b.schemaForStructType(base, depth)
	case reflect.Slice:
		if base.Elem().Kind() == reflect.Uint8 {
			if hasCustomJSONCodec(base.Elem()) {
				return nil, fmt.Errorf("%w: byte element has a custom JSON codec", ErrSchemaUnsupported)
			}
			return nullableInferredSchema(map[string]any{schemaKeywordType: schemaTypeString}), nil
		}
		items, err := b.schemaForType(base.Elem(), depth+1)
		if err != nil {
			return nil, fmt.Errorf("items: %w", err)
		}
		return nullableInferredSchema(map[string]any{
			schemaKeywordType: schemaTypeArray, schemaKeywordItems: items,
		}), nil
	case reflect.Array:
		items, err := b.schemaForType(base.Elem(), depth+1)
		if err != nil {
			return nil, fmt.Errorf("items: %w", err)
		}
		return map[string]any{
			schemaKeywordType: schemaTypeArray,
			"items":           items,
			"minItems":        base.Len(), "maxItems": base.Len(),
		}, nil
	case reflect.String:
		return map[string]any{schemaKeywordType: schemaTypeString}, nil
	case reflect.Bool:
		return map[string]any{schemaKeywordType: "boolean"}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return map[string]any{schemaKeywordType: "integer"}, nil
	case reflect.Float32, reflect.Float64:
		return map[string]any{schemaKeywordType: "number"}, nil
	case reflect.Invalid,
		reflect.Complex64,
		reflect.Complex128,
		reflect.Chan,
		reflect.Func,
		reflect.Interface,
		reflect.Map,
		reflect.Pointer,
		reflect.UnsafePointer:
		fallthrough
	default:
		return nil, fmt.Errorf("schema: unsupported type %s", base)
	}
}

func (b *schemaBuilder) schemaForStructType(t reflect.Type, depth int) (map[string]any, error) {
	if depth >= maxSchemaDepth || b.active[t] > 0 {
		return nil, fmt.Errorf("%w: recursive or excessive-depth type %s", ErrSchemaUnsupported, t)
	}

	b.active[t]++
	defer func() {
		b.active[t]--
		if b.active[t] == 0 {
			delete(b.active, t)
		}
	}()

	fields, err := jsonfield.Select(t, depth)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSchemaUnsupported, err)
	}

	properties := make(map[string]any, len(fields))
	required := make([]string, 0, len(fields))
	for _, field := range fields {
		schema, err := b.schemaForSelectedField(field)
		if err != nil {
			return nil, err
		}
		properties[field.Name] = schema
		if !field.Optional {
			required = append(required, field.Name)
		}
	}

	schema := map[string]any{
		schemaKeywordType:      "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema, nil
}

func (b *schemaBuilder) schemaForSelectedField(candidate jsonfield.Field) (map[string]any, error) {
	field, t := candidate.Field, candidate.Owner
	if candidate.Tagged && !jsonfield.ValidTagName(candidate.Name) {
		return nil, fmt.Errorf(
			"%w: field %s.%s has unsupported JSON tag name %q",
			ErrSchemaUnsupported,
			t,
			field.Name,
			candidate.Name,
		)
	}
	baseFieldType, err := normalizedSchemaType(field.Type)
	if err != nil {
		return nil, fmt.Errorf("schema: field %s.%s: %w", t, field.Name, err)
	}

	schema, err := b.schemaForType(field.Type, candidate.Depth+1)
	if err != nil {
		return nil, fmt.Errorf("schema: field %s.%s: %w", t, field.Name, err)
	}

	if jsonTagOption(field.Tag.Get("json"), schemaTypeString) {
		if baseFieldType.Implements(schemaProviderType) ||
			reflect.PointerTo(baseFieldType).Implements(schemaProviderType) {
			return nil, fmt.Errorf(
				"%w: field %s.%s combines JSONSchema with json string option; provide schema for enclosing type",
				ErrSchemaUnsupported,
				t,
				field.Name,
			)
		}
		schema, err = quotedJSONSchema(baseFieldType)
		if err != nil {
			return nil, fmt.Errorf("schema: field %s.%s: %w", t, field.Name, err)
		}
	}
	if isPointerType(field.Type) && jsonTagOption(field.Tag.Get("json"), schemaTypeString) {
		schema = nullableInferredSchema(schema)
	}

	return schema, nil
}

func isPointerType(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Pointer
}

func jsonTagOption(tag, option string) bool {
	_, options, _ := strings.Cut(tag, ",")
	for value := range strings.SplitSeq(options, ",") {
		if value == option {
			return true
		}
	}
	return false
}

func hasCustomJSONCodec(t reflect.Type) bool {
	for _, candidate := range []reflect.Type{t, reflect.PointerTo(t)} {
		if candidate.Implements(reflect.TypeFor[json.Marshaler]()) ||
			candidate.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
			candidate.Implements(reflect.TypeFor[encoding.TextMarshaler]()) ||
			candidate.Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
			return true
		}
	}
	return false
}

func quotedJSONSchema(t reflect.Type) (map[string]any, error) {
	const numericPattern = `^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`
	if t == reflect.TypeFor[json.Number]() {
		return map[string]any{schemaKeywordType: schemaTypeString, "pattern": numericPattern}, nil
	}
	var pattern string
	switch t.Kind() {
	case reflect.Bool:
		pattern = "^(true|false)$"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		pattern = "^-?(0|[1-9][0-9]*)$"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		pattern = "^(0|[1-9][0-9]*)$"
	case reflect.Float32, reflect.Float64:
		pattern = numericPattern
	case reflect.String:
		pattern = `^"([^"\\\x00-\x1f]|\\(["\\/bfnrt]|u[0-9a-fA-F]{4}))*"$`
	case reflect.Invalid,
		reflect.Complex64,
		reflect.Complex128,
		reflect.Array,
		reflect.Chan,
		reflect.Func,
		reflect.Interface,
		reflect.Map,
		reflect.Pointer,
		reflect.Slice,
		reflect.Struct,
		reflect.UnsafePointer:
		fallthrough
	default:
		return nil, fmt.Errorf("%w: string option on %s", ErrSchemaUnsupported, t)
	}
	return map[string]any{schemaKeywordType: schemaTypeString, "pattern": pattern}, nil
}

func nullableInferredSchema(schema map[string]any) map[string]any {
	return map[string]any{schemaKeywordAnyOf: []any{schema, map[string]any{schemaKeywordType: "null"}}}
}
