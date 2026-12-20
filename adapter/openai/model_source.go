package openai

import (
	"encoding/json"
	"strings"

	"github.com/skosovsky/prompty/adapter"
)

// observedModel checks the consumed source field before trusting SDK string
// coercion. Raw-free caller-owned SDK values remain valid low-level inputs.
func observedModel(source, model string) (string, error) {
	if source == "" {
		return model, nil
	}
	return checkedSourceString(source, "model", model)
}

// Check the original field independently of other members. In particular a
// malformed model must not erase a unique resource ID used for reconciliation.
func checkedSourceString(source, field, expected string) (string, error) {
	value, err := sourceField(source, field)
	if err != nil || value == nil {
		return "", err
	}
	var reported string
	if !value.IsValid() || len(value) == 0 || value[0] != '"' || json.Unmarshal(value, &reported) != nil ||
		reported != expected {
		return "", adapter.ErrInvalidResponse
	}
	return expected, nil
}

func sourceField(source, field string) (json.RawMessage, error) {
	decoder := json.NewDecoder(strings.NewReader(source))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, adapter.ErrInvalidResponse
	}
	var found json.RawMessage
	for decoder.More() {
		key, keyErr := decoder.Token()
		var value json.RawMessage
		if keyErr != nil || decoder.Decode(&value) != nil {
			return nil, adapter.ErrInvalidResponse
		}
		if key != field {
			if name, ok := key.(string); ok && strings.EqualFold(name, field) {
				return nil, adapter.ErrInvalidResponse
			}
			continue
		}
		if found != nil {
			return nil, adapter.ErrInvalidResponse
		}
		found = value
	}
	if _, err = decoder.Token(); err != nil {
		return nil, adapter.ErrInvalidResponse
	}
	return found, nil
}

func verifiedID(source, field, expected string) bool {
	value, err := checkedSourceString(source, field, expected)
	return err == nil && value != ""
}
