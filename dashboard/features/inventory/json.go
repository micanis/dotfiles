// Package inventory enriches the exported inventory: sizes and history audit.
//
// The inventory is handled as generic JSON so fields this package does not
// know about pass through unchanged.
package inventory

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
)

type object = map[string]any

// Decode keeps numbers exact so byte counts never round through float64.
func Decode(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(value)
}

func ReadJSON(path string) (object, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value object
	return value, Decode(data, &value)
}

func Encode(value any, indent bool) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	err := encoder.Encode(value)
	return buffer.Bytes(), err
}

// WriteJSON replaces path atomically so readers never see a partial file.
func WriteJSON(path string, value any, indent bool) error {
	data, err := Encode(value, indent)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	output, err := os.CreateTemp(filepath.Dir(path), "inventory.")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	if _, err := output.Write(data); err != nil {
		output.Close()
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	return os.Rename(output.Name(), path)
}

func DeepCopy[T any](value T) T {
	data, err := Encode(value, false)
	if err != nil {
		panic(err)
	}
	var result T
	if err := Decode(data, &result); err != nil {
		panic(err)
	}
	return result
}

// integer accepts whole JSON numbers only; booleans and fractions are not sizes.
func integer(value any) (int64, bool) {
	switch number := value.(type) {
	case json.Number:
		result, err := strconv.ParseInt(number.String(), 10, 64)
		return result, err == nil
	case int64:
		return number, true
	case int:
		return int64(number), true
	}
	return 0, false
}

func str(value any) string {
	text, _ := value.(string)
	return text
}

func list(value any) []any {
	items, _ := value.([]any)
	return items
}

func dict(value any) object {
	items, _ := value.(object)
	return items
}

// installations lists every installation object, in place.
func installations(inventory object) []object {
	var result []object
	for _, pkg := range list(inventory["packages"]) {
		for _, items := range dict(dict(pkg)["installations"]) {
			for _, item := range list(items) {
				if installation := dict(item); installation != nil {
					result = append(result, installation)
				}
			}
		}
	}
	return result
}
