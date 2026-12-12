// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/juju/juju/internal/errors"
)

// decodeRows binds native YAML values directly into the export row types.
// Every exported column is required, including nullable columns.
func decodeRows[T any](rows []row, binaryColumns ...string) ([]T, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	type column struct {
		index  int
		binary bool
	}
	t := reflect.TypeFor[T]()
	columns := make(map[string]column, t.NumField())
	for i := range t.NumField() {
		name := t.Field(i).Tag.Get("yaml")
		columns[name] = column{index: i, binary: slices.Contains(binaryColumns, name)}
	}

	result := make([]T, len(rows))
	for i, source := range rows {
		target := reflect.ValueOf(&result[i]).Elem()
		for name, value := range source {
			field, ok := columns[name]
			if !ok {
				return nil, errors.Errorf("row %d: field %s not found in %s", i, name, t)
			}
			dest := target.Field(field.index)
			if value == nil {
				switch dest.Kind() {
				case reflect.Pointer, reflect.Slice, reflect.Interface:
					continue
				}
				return nil, errors.Errorf("row %d column %q cannot be null", i, name)
			}
			if err := decodeColumn(dest, value, field.binary); err != nil {
				return nil, errors.Errorf("row %d column %q: %w", i, name, err)
			}
		}
		if len(source) != len(columns) {
			for field := range t.Fields() {
				name := field.Tag.Get("yaml")
				if _, ok := source[name]; !ok {
					return nil, errors.Errorf("row %d is missing column %q", i, name)
				}
			}
		}
	}
	return result, nil
}

func decodeColumn(target reflect.Value, value any, binary bool) error {
	if target.Kind() == reflect.Pointer {
		target.Set(reflect.New(target.Type().Elem()))
		target = target.Elem()
	}
	resolved := reflect.ValueOf(value)
	if resolved.Type().AssignableTo(target.Type()) {
		target.Set(resolved)
		return nil
	}
	if binary {
		data, err := decodeBinaryValue(value)
		if err != nil {
			return err
		}
		if target.Kind() == reflect.String {
			// Legacy TEXT columns bind their binary contents in the state layer.
			target.SetString(string(data))
		} else {
			target.SetBytes(data)
		}
		return nil
	}
	// The YAML decoder resolves most SQLite integers to Go ints.
	if n, ok := value.(int); ok && target.Kind() == reflect.Int64 {
		target.SetInt(int64(n))
		return nil
	}
	// Keep YAML's scalar conversions for other accepted representations,
	// such as a quoted timestamp. Only the individual value is re-encoded.
	var node yaml.Node
	if err := node.Encode(value); err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(node.Decode(target.Addr().Interface()))
}

// decodeBinaryValue accepts the byte representations emitted by native
// exporters. YAML decodes !!binary scalars as strings and byte sequences as
// slices of integers; valid UTF-8 binary values can also be plain strings.
func decodeBinaryValue(value any) ([]byte, error) {
	switch value := value.(type) {
	case string:
		return []byte(value), nil
	case []byte:
		return value, nil
	case []any:
		result := make([]byte, len(value))
		for i, element := range value {
			n, ok := element.(int)
			if !ok || n < 0 || n > 255 {
				return nil, errors.Errorf("byte sequence element %d is not a byte (%T)", i, element)
			}
			result[i] = byte(n)
		}
		return result, nil
	default:
		return nil, errors.Errorf("invalid binary value type %T", value)
	}
}
