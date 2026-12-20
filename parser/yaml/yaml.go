// Package yaml implements manifest.Unmarshaler for YAML manifests.
package yaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"

	"go.yaml.in/yaml/v4"

	"github.com/skosovsky/prompty"
	"github.com/skosovsky/prompty/manifest"
)

type rawContentPart struct {
	Type        string               `yaml:"type"`
	Text        string               `yaml:"text,omitempty"`
	MediaType   string               `yaml:"media_type,omitempty"`
	MIMEType    string               `yaml:"mime_type,omitempty"`
	URL         string               `yaml:"url,omitempty"`
	CachePolicy *prompty.CachePolicy `yaml:"cache_policy,omitempty"`
}

type rawContentSlice []rawContentPart

//nolint:gochecknoglobals // Immutable set of accepted YAML wire keys.
var rawContentPartAllowedFields = map[string]struct{}{
	"type":         {},
	"text":         {},
	"media_type":   {},
	"mime_type":    {},
	"url":          {},
	"cache_policy": {},
}

func (r *rawContentSlice) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		*r = rawContentSlice{{MediaType: "", MIMEType: "", URL: "", CachePolicy: nil, Type: "text", Text: value.Value}}
		return nil
	}
	if value.Kind == yaml.SequenceNode {
		var parts []rawContentPart
		for _, n := range value.Content {
			if err := validateRawContentPartFields(n); err != nil {
				return err
			}
			var p rawContentPart
			if err := n.Decode(&p); err != nil {
				return err
			}
			parts = append(parts, p)
		}
		*r = parts
		return nil
	}
	return fmt.Errorf("%w: content must be a string or array of parts", prompty.ErrInvalidManifest)
}

func validateRawContentPartFields(node *yaml.Node) error {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := node.Content[i]
		key := keyNode.Value
		if _, ok := rawContentPartAllowedFields[key]; !ok {
			return fmt.Errorf("field %s not found in type rawContentPart", key)
		}
	}
	return nil
}

type rawMessage struct {
	Role        string               `yaml:"role"`
	LayerKind   prompty.LayerKind    `yaml:"layer_kind,omitempty"`
	LayerID     string               `yaml:"layer_id,omitempty"`
	Content     rawContentSlice      `yaml:"content"`
	Optional    bool                 `yaml:"optional"`
	CachePolicy *prompty.CachePolicy `yaml:"cache_policy,omitempty"`
	Metadata    exactMap             `yaml:"metadata,omitempty"`
}

type rawTool struct {
	Dialect      string   `yaml:"dialect,omitempty"`
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description"`
	Parameters   exactMap `yaml:"parameters"`
	Capabilities []string `yaml:"capabilities"`
}

type rawCondition struct {
	Match exactMap `yaml:"match,omitempty"`
}

type rawImport struct {
	ID        string        `yaml:"id"`
	Condition *rawCondition `yaml:"condition,omitempty"`
}

type rawLayer struct {
	ID          string               `yaml:"id"`
	Role        string               `yaml:"role,omitempty"`
	LayerKind   prompty.LayerKind    `yaml:"layer_kind,omitempty"`
	ImportRef   string               `yaml:"import_ref,omitempty"`
	Content     rawContentSlice      `yaml:"content,omitempty"`
	Optional    bool                 `yaml:"optional,omitempty"`
	CachePolicy *prompty.CachePolicy `yaml:"cache_policy,omitempty"`
	Metadata    exactMap             `yaml:"metadata,omitempty"`
}

type fileManifest struct {
	ID              string            `yaml:"id"`
	Version         string            `yaml:"version"`
	Description     string            `yaml:"description"`
	LayerKind       prompty.LayerKind `yaml:"layer_kind,omitempty"`
	RequiredTools   []string          `yaml:"required_tools"`
	ModelOptionsRaw exactMap          `yaml:"model_options"`
	Metadata        exactMap          `yaml:"metadata"`
	InputSchema     exactMap          `yaml:"inputs"`
	Tools           []rawTool         `yaml:"tools"`
	ResponseFormat  exactMap          `yaml:"response_format"`
	Messages        []rawMessage      `yaml:"messages"`
	Imports         []rawImport       `yaml:"imports,omitempty"`
	Layers          []rawLayer        `yaml:"layers,omitempty"`
	LegacyModelRaw  exactMap          `yaml:"model_config"`
	LegacyInputsRaw exactMap          `yaml:"input_schema"`
}

// Parser implements manifest.Unmarshaler for YAML manifests.
type Parser struct{}

// New returns a parser for YAML manifests.
func New() *Parser {
	return &Parser{}
}

// normalizeMap clones the decoded JSON-compatible object.
func normalizeMap(m map[string]any) map[string]any { return maps.Clone(m) }

// rawToSchemaDefinition builds SchemaDefinition from a raw map, supporting both flat and nested formats.
// Nested: {name, description, schema: {type, properties}} -> extracts name/desc, Schema from inner.
// Flat: {type, properties, required, ...} -> whole map is the JSON schema.
func rawToSchemaDefinition(raw map[string]any) (*prompty.SchemaDefinition, error) {
	if raw == nil {
		return nil, nil //nolint:nilnil // absent schema is valid.
	}

	normalized := normalizeMap(raw)
	if value, exists := normalized["schema"]; exists {
		if _, ok := value.(map[string]any); !ok {
			return nil, errors.New("schema wrapper requires an object schema")
		}
	}
	inner, hasSchema := normalized["schema"].(map[string]any)
	if hasSchema && inner != nil {
		name, _ := normalized["name"].(string)
		desc, _ := normalized["description"].(string)
		dialect, _ := normalized["dialect"].(string)
		innerDoc, err := prompty.MapToJSONDocument(inner)
		if err != nil {
			return nil, err
		}
		return &prompty.SchemaDefinition{Name: name, Description: desc, Dialect: dialect, Schema: innerDoc}, nil
	}
	normDoc, err := prompty.MapToJSONDocument(normalized)
	if err != nil {
		return nil, err
	}
	return &prompty.SchemaDefinition{Name: "", Description: "", Dialect: "", Schema: normDoc}, nil
}

// Unmarshal parses YAML into manifest.RawManifest.
//
//nolint:gocognit,funlen // maps fileManifest wire fields into RawManifest
func (p *Parser) Unmarshal(in []byte, out any) error {
	var fm fileManifest
	dec := yaml.NewDecoder(bytes.NewReader(in))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil {
		return fmt.Errorf("%w: %w", prompty.ErrInvalidManifest, err)
	}
	// Reject extra YAML documents in a single manifest file.
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("%w: unexpected extra YAML document", prompty.ErrInvalidManifest)
		}
		return fmt.Errorf("%w: %w", prompty.ErrInvalidManifest, err)
	}
	// Direct normalization (no casts needed; fileManifest fields are already map[string]any)
	fm.ModelOptionsRaw = normalizeMap(fm.ModelOptionsRaw)
	fm.Metadata = normalizeMap(fm.Metadata)
	for i := range fm.Messages {
		fm.Messages[i].Metadata = normalizeMap(fm.Messages[i].Metadata)
	}
	raw, ok := out.(*manifest.RawManifest)
	if !ok {
		return fmt.Errorf("%w: out must be *manifest.RawManifest", prompty.ErrInvalidManifest)
	}
	raw.ID = fm.ID
	raw.Version = fm.Version
	raw.Description = fm.Description
	raw.RequiredTools = fm.RequiredTools
	modelOptions, err := manifest.DecodeModelOptions(fm.ModelOptionsRaw)
	if err != nil {
		return fmt.Errorf("%w: model_options: %w", prompty.ErrInvalidManifest, err)
	}
	raw.ModelOptions = modelOptions
	raw.Metadata = fm.Metadata
	inputs, err := manifest.DecodeInputs(fm.InputSchema)
	if err != nil {
		return fmt.Errorf("%w: inputs: %w", prompty.ErrInvalidManifest, err)
	}
	raw.InputSchema = inputs
	if _, nested := fm.ResponseFormat["schema"]; nested {
		if dialect, exists := fm.ResponseFormat["dialect"]; exists {
			if _, valid := dialect.(string); !valid {
				return fmt.Errorf("%w: response_format.dialect must be a string", prompty.ErrInvalidManifest)
			}
		}
	}
	raw.ResponseFormat, err = rawToSchemaDefinition(fm.ResponseFormat)
	if err != nil {
		return fmt.Errorf("%w: response_format: %w", prompty.ErrInvalidManifest, err)
	}
	raw.Tools = make([]prompty.ToolDefinition, len(fm.Tools))
	for i, tool := range fm.Tools {
		paramsDoc, docErr := prompty.MapToJSONDocument(normalizeMap(tool.Parameters))
		if docErr != nil {
			return fmt.Errorf("%w: tools[%d].parameters: %w", prompty.ErrInvalidManifest, i, docErr)
		}
		raw.Tools[i] = prompty.ToolDefinition{
			Name:         tool.Name,
			Description:  tool.Description,
			Dialect:      tool.Dialect,
			Parameters:   paramsDoc,
			Capabilities: append([]string(nil), tool.Capabilities...),
		}
	}
	raw.LayerKind = fm.LayerKind
	raw.LegacyModelConfig = fm.LegacyModelRaw
	if fm.LegacyInputsRaw != nil {
		raw.LegacyInputSchema, err = rawToSchemaDefinition(fm.LegacyInputsRaw)
		if err != nil {
			return fmt.Errorf("%w: input_schema: %w", prompty.ErrInvalidManifest, err)
		}
	}
	raw.Imports = make([]manifest.RawImport, len(fm.Imports))
	for i := range fm.Imports {
		imp := &fm.Imports[i]
		entry := manifest.RawImport{ID: imp.ID, Condition: nil}
		if imp.Condition != nil {
			entry.Condition = &manifest.RawCondition{Match: normalizeMap(imp.Condition.Match)}
		}
		raw.Imports[i] = entry
	}
	raw.Layers = make([]manifest.RawLayer, len(fm.Layers))
	for i := range fm.Layers {
		layer := &fm.Layers[i]
		raw.Layers[i] = manifest.RawLayer{
			ID: layer.ID, Role: layer.Role, LayerKind: layer.LayerKind, ImportRef: layer.ImportRef,
			Content: make([]manifest.RawContentPart, len(layer.Content)), Optional: layer.Optional,
			CachePolicy: copyCachePolicy(layer.CachePolicy), Metadata: normalizeMap(layer.Metadata),
		}
		for j := range layer.Content {
			c := &layer.Content[j]
			raw.Layers[i].Content[j] = manifest.RawContentPart{
				Type:        c.Type,
				Text:        c.Text,
				MediaType:   c.MediaType,
				MIMEType:    c.MIMEType,
				URL:         c.URL,
				CachePolicy: copyCachePolicy(c.CachePolicy),
			}
		}
	}
	raw.Messages = make([]manifest.RawMessage, len(fm.Messages))
	for i := range fm.Messages {
		m := &fm.Messages[i]
		raw.Messages[i] = manifest.RawMessage{LegacySourceID: "", Content: nil,
			Role:        m.Role,
			LayerKind:   m.LayerKind,
			LayerID:     m.LayerID,
			Optional:    m.Optional,
			CachePolicy: copyCachePolicy(m.CachePolicy),
			Metadata:    m.Metadata,
		}
		raw.Messages[i].Content = make([]manifest.RawContentPart, len(m.Content))
		for j := range m.Content {
			c := &m.Content[j]
			raw.Messages[i].Content[j] = manifest.RawContentPart{
				Type:        c.Type,
				Text:        c.Text,
				MediaType:   c.MediaType,
				MIMEType:    c.MIMEType,
				URL:         c.URL,
				CachePolicy: copyCachePolicy(c.CachePolicy),
			}
		}
	}
	return nil
}

func copyCachePolicy(in *prompty.CachePolicy) *prompty.CachePolicy {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}
