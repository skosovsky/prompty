package manifest

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"strings"

	"github.com/skosovsky/prompty"
)

// JSONParser implements Unmarshaler for JSON manifests (no YAML dependency).
type JSONParser struct{}

// NewJSONParser returns a parser for JSON manifests.
func NewJSONParser() *JSONParser {
	return &JSONParser{}
}

// Unmarshal parses JSON into RawManifest.
func (JSONParser) Unmarshal(in []byte, out any) error {
	raw, ok := out.(*RawManifest)
	if !ok {
		return errors.New("manifest: out must be *RawManifest")
	}
	// Preserve exact numbers with the decoder below, but reject duplicate
	// keys, malformed Unicode and case aliases before it can merge selectors.
	var fields map[string]json.RawMessage
	if err := jsonv2.Unmarshal(in, &fields); err != nil {
		return err
	}
	for name := range fields {
		if name != "model_options" && strings.EqualFold(name, "model_options") {
			return errors.New("manifest: invalid model_options spelling")
		}
	}
	var wire struct {
		ID              string                    `json:"id"`
		Version         string                    `json:"version"`
		Description     string                    `json:"description"`
		LayerKind       prompty.LayerKind         `json:"layer_kind,omitempty"`
		RequiredTools   []string                  `json:"required_tools"`
		ModelOptionsRaw json.RawMessage           `json:"model_options"`
		Metadata        map[string]any            `json:"metadata"`
		InputsRaw       map[string]any            `json:"inputs"`
		Tools           []prompty.ToolDefinition  `json:"tools"`
		ResponseFormat  *prompty.SchemaDefinition `json:"response_format"`
		Messages        []RawMessage              `json:"messages"`
		Imports         []RawImport               `json:"imports,omitempty"`
		Layers          []RawLayer                `json:"layers,omitempty"`
		LegacyModelRaw  map[string]any            `json:"model_config"`
		LegacyInputs    *prompty.SchemaDefinition `json:"input_schema"`
	}
	dec := json.NewDecoder(bytes.NewReader(in))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return err
	}
	// Reject trailing JSON values after the manifest object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("manifest: multiple JSON values are not allowed")
		}
		return err
	}

	raw.ID = wire.ID
	raw.Version = wire.Version
	raw.Description = wire.Description
	raw.LayerKind = wire.LayerKind
	raw.RequiredTools = wire.RequiredTools
	raw.Metadata = wire.Metadata
	raw.Tools = wire.Tools
	raw.ResponseFormat = wire.ResponseFormat
	raw.Messages = wire.Messages
	raw.Imports = wire.Imports
	raw.Layers = wire.Layers
	raw.LegacyModelConfig = wire.LegacyModelRaw
	raw.LegacyInputSchema = wire.LegacyInputs

	inputs, err := DecodeInputs(wire.InputsRaw)
	if err != nil {
		return err
	}
	raw.InputSchema = inputs

	if len(wire.ModelOptionsRaw) == 0 || string(wire.ModelOptionsRaw) == "null" {
		raw.ModelOptions = nil
		return nil
	}

	cfg, cfgErr := prompty.JSONDocumentAsMap(wire.ModelOptionsRaw)
	if cfgErr != nil {
		return cfgErr
	}
	opts, err := DecodeModelOptions(cfg)
	if err != nil {
		return err
	}
	raw.ModelOptions = opts
	return nil
}
