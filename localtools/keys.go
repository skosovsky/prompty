package localtools

import (
	"encoding"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"

	"github.com/skosovsky/prompty/internal/jsonfield"
)

// Check names before any application or generated decoder gets to normalize
// them. The schema sees wire names, whereas a decoder can fold case or map
// multiple numeric spellings to a single key.
func checkArgumentKeys(t reflect.Type, value any) error {
	seen := make(map[reflect.Type]bool)
	for t.Kind() == reflect.Pointer {
		if seen[t] {
			return errors.New("typed tool: recursive pointer type")
		}
		seen[t] = true
		t = t.Elem()
	}
	if t == reflect.TypeFor[json.RawMessage]() {
		return nil
	}
	switch x := value.(type) {
	case map[string]any:
		if t.Kind() == reflect.Struct {
			return checkObjectFields(t, x)
		}
		if t.Kind() == reflect.Map {
			return checkMapFields(t, x)
		}
	case []any:
		if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
			for _, v := range x {
				if err := checkArgumentKeys(t.Elem(), v); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkObjectFields(t reflect.Type, object map[string]any) error {
	selected, err := jsonfield.Select(t, 0)
	if err != nil {
		return err
	}
	fields := make(map[string]reflect.Type, len(selected))
	for _, f := range selected {
		if f.Tagged && !jsonfield.ValidTagName(f.Name) {
			return errors.New("typed tool: invalid JSON field name")
		}
		fields[f.Name] = f.Field.Type
	}
	for key, v := range object {
		field, ok := fields[key]
		if !ok {
			return errors.New("typed tool: unknown JSON field")
		}
		if err := checkArgumentKeys(field, v); err != nil {
			return err
		}
	}
	return nil
}

func checkMapFields(t reflect.Type, object map[string]any) error {
	keys := make(map[any]bool, len(object))
	for key, v := range object {
		if reflect.PointerTo(t.Key()).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
			if err := checkTextKey(t.Key(), key, keys); err != nil {
				return err
			}
		} else if !canonicalKey(t.Key(), key) {
			return errors.New("typed tool: noncanonical map key")
		}
		if err := checkArgumentKeys(t.Elem(), v); err != nil {
			return err
		}
	}
	return nil
}

func canonicalKey(t reflect.Type, key string) bool {
	k := t.Kind()
	if k == reflect.String {
		return true
	}
	if k >= reflect.Int && k <= reflect.Int64 {
		n, err := strconv.ParseInt(key, 10, t.Bits())
		return err == nil && strconv.FormatInt(n, 10) == key
	}
	if k >= reflect.Uint && k <= reflect.Uintptr {
		n, err := strconv.ParseUint(key, 10, t.Bits())
		return err == nil && strconv.FormatUint(n, 10) == key
	}
	return false
}

// A text key may represent a non-numeric domain (for example an IP address).
// Reject colliding spellings and, when available, require the codec's canonical form.
func checkTextKey(t reflect.Type, raw string, seen map[any]bool) error {
	ptr := reflect.New(t)
	decoder, ok := reflect.TypeAssert[encoding.TextUnmarshaler](ptr)
	if !ok {
		return errors.New("typed tool: missing map key decoder")
	}
	if err := decoder.UnmarshalText([]byte(raw)); err != nil {
		return err
	}
	if !ptr.Elem().Comparable() {
		return errors.New("typed tool: incomparable text key")
	}
	key := ptr.Elem().Interface()
	if seen[key] {
		return errors.New("typed tool: duplicate decoded map key")
	}
	seen[key] = true
	if encoder, ok := decoder.(encoding.TextMarshaler); ok {
		encoded, err := encoder.MarshalText()
		if err != nil {
			return err
		}
		if string(encoded) != raw {
			return errors.New("typed tool: noncanonical text key")
		}
	}
	return nil
}
