package openshell

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// checkJSONKeys closes encoding/json's duplicate-field last-value-wins path
// before decoding root-owned authority records. Typed decoding still rejects
// unknown fields and enforces each record's actual schema.
func checkJSONKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 32 {
			return errors.New("OpenShell JSON exceeds nesting bound")
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delimiter, nested := token.(json.Delim)
		if !nested {
			return nil
		}
		switch delimiter {
		case '{':
			seen := map[string]bool{}
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok || seen[key] {
					return errors.New("duplicate or invalid OpenShell JSON object field")
				}
				seen[key] = true
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for decoder.More() {
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		default:
			return errors.New("unexpected OpenShell JSON closing delimiter")
		}
		closing, err := decoder.Token()
		if err != nil {
			return err
		}
		if delimiter == '{' && closing != json.Delim('}') || delimiter == '[' && closing != json.Delim(']') {
			return errors.New("mismatched OpenShell JSON closing delimiter")
		}
		return nil
	}
	if err := value(0); err != nil {
		return fmt.Errorf("OpenShell JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing OpenShell JSON data")
	}
	return nil
}

// Preserve the exact reviewed raw/pretty encoding while refusing case-folded
// aliases at every structured manifest field. No decode-and-rewrite occurs.
// Dynamic map keys retain their actual release schema validation in Load.
func checkManifestFields(raw []byte, kind reflect.Type, depth int) error {
	if depth > 32 {
		return errors.New("qualification manifest exceeds field depth")
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("null qualification manifest field")
	}
	switch kind.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		allowed := map[string]reflect.Type{}
		for _, field := range reflect.VisibleFields(kind) {
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if field.PkgPath != "" || name == "-" || (field.Anonymous && name == "") {
				continue
			}
			if name == "" {
				name = field.Name
			}
			allowed[name] = field.Type
		}
		for name, value := range fields {
			field, ok := allowed[name]
			if !ok {
				return errors.New("unknown or aliased qualification manifest field")
			}
			if err := checkManifestFields(value, field, depth+1); err != nil {
				return err
			}
		}
	case reflect.Map:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		for _, value := range fields {
			if err := checkManifestFields(value, kind.Elem(), depth+1); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
		for _, value := range values {
			if err := checkManifestFields(value, kind.Elem(), depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
