package jsonfield

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// MaxDepth bounds schema traversal and promoted fields.
const MaxDepth = 32

type collector struct{ order int }

// Select resolves JSON names by embedding depth and explicit tag priority.
func Select(t reflect.Type, depth int) ([]Field, error) {
	var c collector
	fields, err := c.collectStructFields(t, depth, false, map[reflect.Type]bool{t: true})
	if err != nil {
		return nil, err
	}
	return resolve(fields), nil
}

// Field is a selected JSON member with its declaring type and schema metadata.
type Field struct {
	Name     string
	Field    reflect.StructField
	Owner    reflect.Type
	Optional bool
	Tagged   bool
	Depth    int
	order    int
}

func (b *collector) collectStructFields(
	t reflect.Type,
	depth int,
	inheritedOptional bool,
	embeddingPath map[reflect.Type]bool,
) ([]Field, error) {
	candidates := make([]Field, 0, t.NumField())
	for field := range t.Fields() {
		if shouldSkipSchemaField(field) {
			continue
		}

		name, hasName, omitEmpty, ignore := parseJSONSchemaTag(field.Tag.Get("json"))
		if ignore {
			continue
		}
		baseFieldType := indirectSchemaType(field.Type)
		if field.Anonymous && !hasName && baseFieldType.Kind() == reflect.Struct {
			embedded, err := b.collectEmbeddedFields(baseFieldType, field.Type, depth, inheritedOptional, embeddingPath)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, embedded...)
			continue
		}

		fieldName := name
		if fieldName == "" {
			fieldName = field.Name
		}

		candidates = append(candidates, Field{
			Name:     fieldName,
			Field:    field,
			Owner:    t,
			Optional: inheritedOptional || omitEmpty,
			Tagged:   hasName,
			Depth:    depth,
			order:    b.nextOrder(),
		})
	}
	return candidates, nil
}

func (b *collector) nextOrder() int {
	order := b.order
	b.order++
	return order
}

func shouldSkipSchemaField(field reflect.StructField) bool {
	if field.Tag.Get("json") == "-" {
		return true
	}
	if field.IsExported() {
		return false
	}
	if !field.Anonymous {
		return true
	}
	return indirectSchemaType(field.Type).Kind() != reflect.Struct
}

func parseJSONSchemaTag(tag string) (string, bool, bool, bool) {
	if tag == "" {
		return "", false, false, false
	}
	if tag == "-" {
		return "", false, false, true
	}
	head, tail, _ := strings.Cut(tag, ",")
	var name string
	hasName := false
	if head != "" {
		name = head
		hasName = true
	}
	if tail == "" {
		return name, hasName, false, false
	}
	omitEmpty := false
	for opt := range strings.SplitSeq(tail, ",") {
		if opt == "omitempty" || opt == "omitzero" {
			omitEmpty = true
		}
	}
	return name, hasName, omitEmpty, false
}

func resolve(candidates []Field) []Field {
	grouped := make(map[string][]Field)
	order := make([]string, 0, len(candidates))
	seen := make(map[string]bool, len(candidates))

	for _, candidate := range candidates {
		grouped[candidate.Name] = append(grouped[candidate.Name], candidate)
		if !seen[candidate.Name] {
			order = append(order, candidate.Name)
			seen[candidate.Name] = true
		}
	}

	resolved := make([]Field, 0, len(grouped))
	for _, name := range order {
		group := grouped[name]
		if winner, ok := resolveGroup(group); ok {
			resolved = append(resolved, winner)
		}
	}

	sort.Slice(resolved, func(i, j int) bool {
		return resolved[i].order < resolved[j].order
	})
	return resolved
}

func resolveGroup(group []Field) (Field, bool) {
	if len(group) == 0 {
		return Field{}, false
	}

	minDepth := group[0].Depth
	for _, candidate := range group[1:] {
		if candidate.Depth < minDepth {
			minDepth = candidate.Depth
		}
	}

	filtered := make([]Field, 0, len(group))
	tagged := make([]Field, 0, len(group))
	for _, candidate := range group {
		if candidate.Depth != minDepth {
			continue
		}
		filtered = append(filtered, candidate)
		if candidate.Tagged {
			tagged = append(tagged, candidate)
		}
	}

	if len(tagged) > 0 {
		filtered = tagged
	}
	if len(filtered) != 1 {
		return Field{}, false
	}
	return filtered[0], true
}

func indirectSchemaType(t reflect.Type) reflect.Type {
	for range MaxDepth {
		if t.Kind() != reflect.Pointer {
			break
		}
		t = t.Elem()
	}
	return t
}

func (b *collector) collectEmbeddedFields(
	base, field reflect.Type,
	depth int,
	optional bool,
	path map[reflect.Type]bool,
) ([]Field, error) {
	if path[base] {
		return nil, nil
	}
	if depth+1 >= MaxDepth {
		return nil, fmt.Errorf("recursive embedded type %s", base)
	}
	path[base] = true
	fields, err := b.collectStructFields(base, depth+1, optional || field.Kind() == reflect.Pointer, path)
	delete(path, base)
	return fields, err
}
