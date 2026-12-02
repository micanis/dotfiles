package main

// Settings files belong to Claude and Codex, so decoding keeps key order and
// encoding matches Python's json.dump(ensure_ascii=False) byte for byte.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type member struct {
	key   string
	value any
}

// object is a JSON object that remembers key order like a Python dict.
type object struct{ members []member }

func newObject(pairs ...any) *object {
	o := &object{}
	for i := 0; i < len(pairs); i += 2 {
		o.set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func (o *object) get(key string) (any, bool) {
	for _, m := range o.members {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

func (o *object) set(key string, value any) {
	for i := range o.members {
		if o.members[i].key == key {
			o.members[i].value = value
			return
		}
	}
	o.members = append(o.members, member{key, value})
}

// setDefault mirrors dict.setdefault.
func (o *object) setDefault(key string, value any) any {
	if v, ok := o.get(key); ok {
		return v
	}
	o.set(key, value)
	return value
}

func decodeJSON(r io.Reader) (any, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("extra data after JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		o := &object{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			o.set(key.(string), v)
		}
		_, err := dec.Token()
		return o, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	return tok, nil
}

func readJSONFile(path string) (any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return decodeJSON(f)
}

// encodeJSON uses json.dump's separators: compact is ", "/": ", indent > 0 is ","/": ".
func encodeJSON(v any, indent int) []byte {
	var b bytes.Buffer
	encodeValue(&b, v, indent, 0)
	return b.Bytes()
}

func encodeValue(b *bytes.Buffer, v any, indent, level int) {
	newline := func(level int) {
		if indent > 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", indent*level))
		}
	}
	sep := ", "
	if indent > 0 {
		sep = ","
	}
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case string:
		encodeString(b, v)
	case int:
		b.WriteString(strconv.Itoa(v))
	case float64:
		b.WriteString(pyRepr(v))
	case json.Number:
		// Python keeps integer literals and re-renders floats with repr.
		if strings.ContainsAny(string(v), ".eE") {
			f, _ := strconv.ParseFloat(string(v), 64)
			b.WriteString(pyRepr(f))
		} else {
			b.WriteString(string(v))
		}
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				b.WriteString(sep)
			}
			newline(level + 1)
			encodeValue(b, item, indent, level+1)
		}
		newline(level)
		b.WriteByte(']')
	case *object:
		if len(v.members) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, m := range v.members {
			if i > 0 {
				b.WriteString(sep)
			}
			newline(level + 1)
			encodeString(b, m.key)
			b.WriteString(": ")
			encodeValue(b, m.value, indent, level+1)
		}
		newline(level)
		b.WriteByte('}')
	default:
		panic(fmt.Sprintf("unsupported JSON value %T", v))
	}
}

func encodeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// pyRepr formats a float like Python's repr (e.g. 1.0, 0.425, 1e-05).
func pyRepr(f float64) string {
	if math.IsInf(f, 0) {
		if f > 0 {
			return "Infinity"
		}
		return "-Infinity"
	}
	if a := math.Abs(f); a == 0 || (a >= 1e-4 && a < 1e16) {
		s := strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	return strconv.FormatFloat(f, 'e', -1, 64)
}

// pyG formats a number like Python's f"{x:g}".
func pyG(f float64) string {
	return strconv.FormatFloat(f, 'g', 6, 64)
}

// truthy mirrors Python truthiness for decoded JSON values.
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		f, _ := strconv.ParseFloat(string(v), 64)
		return f != 0
	case []any:
		return len(v) > 0
	case *object:
		return len(v.members) > 0
	}
	return true
}

// number mirrors isinstance(v, (int, float)); bool is an int in Python unless excluded.
func number(v any, allowBool bool) (float64, bool) {
	switch v := v.(type) {
	case float64:
		return v, true
	case json.Number:
		f, _ := strconv.ParseFloat(string(v), 64)
		return f, true
	case bool:
		if !allowBool {
			return 0, false
		}
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// field mirrors (o.get(key) or {}) and fails where Python would call .get on a non-dict.
func field(o *object, key string) (*object, error) {
	v, _ := o.get(key)
	if !truthy(v) {
		return &object{}, nil
	}
	if child, ok := v.(*object); ok {
		return child, nil
	}
	return nil, fmt.Errorf("%q is not an object", key)
}

// writeFileAtomic replaces path via a temp file in the same directory, as mkstemp + os.replace did.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".runcat-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func utcNow() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}
