package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Unmarshal checks scalar types and rejects trailing documents, but accepts
// missing, repeated and case-folded keys and null in place of zero values.
func readDocument(data []byte) (Document, error) {
	var d Document
	if !utf8.Valid(data) {
		return d, fmt.Errorf("invalid UTF-8")
	}
	if err := checkSurrogates(data); err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, err
	}
	if d.Schema != SchemaVersion {
		return d, fmt.Errorf("unsupported schema %d", d.Schema)
	}
	if d.Status != Proven || d.Incomplete {
		return d, fmt.Errorf("status %s, incomplete=%t", d.Status, d.Incomplete)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	return d, checkShape(dec, reflect.TypeFor[Document](), "")
}

// encoding/json silently replaces unpaired UTF-16 surrogates with U+FFFD.
// Check the original escapes before decoding, leaving JSON syntax to Unmarshal.
func checkSurrogates(data []byte) error {
	unit := func(b []byte) rune {
		if len(b) < 6 || b[0] != '\\' || b[1] != 'u' {
			return -1
		}
		n, err := strconv.ParseUint(string(b[2:6]), 16, 16)
		if err != nil {
			return -1
		}
		return rune(n)
	}
	for i := 0; i < len(data); {
		if data[i] != '\\' {
			i++
			continue
		}
		first := unit(data[i:])
		if !utf16.IsSurrogate(first) {
			i += 2 // skip the escaped character, including a literal backslash
			continue
		}
		if utf16.DecodeRune(first, unit(data[i+6:])) == utf8.RuneError {
			return fmt.Errorf("unpaired UTF-16 surrogate at byte %d", i+1)
		}
		i += 12 // two adjacent \uXXXX escapes
	}
	return nil
}

// Walk the already type-checked input against the v1 tags. Only signature
// can be null in an eligible report. Diagnostics and witnesses must be empty.
func checkShape(dec *json.Decoder, t reflect.Type, key string) error {
	v, err := dec.Token()
	if err != nil {
		return err
	}
	if v == nil {
		if t == reflect.TypeFor[*JSONSignature]() {
			return nil
		}
		return fmt.Errorf("unexpected null")
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch v {
	case json.Delim('{'):
		fields := map[string]reflect.Type{}
		if t.Kind() == reflect.Struct {
			for _, f := range reflect.VisibleFields(t) {
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name != "" {
					fields[name] = f.Type
				}
			}
		}
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			if seen[name] {
				return fmt.Errorf("duplicate key %q", name)
			}
			seen[name] = true
			field := fields[name]
			if t.Kind() == reflect.Map {
				field = t.Elem()
			}
			if field == nil {
				return fmt.Errorf("unexpected key %q", name)
			}
			if err := checkShape(dec, field, name); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		if t == reflect.TypeFor[JSONSignature]() {
			if seen["result"] == seen["results"] {
				return fmt.Errorf("expected exactly one of result and results")
			}
			delete(fields, "result")
			delete(fields, "results")
		}
		for name := range fields {
			if name == "externalConstants" {
				if seen[name] {
					return fmt.Errorf("cannot compare directives with external constants")
				}
				continue
			}
			if !seen[name] && name != "receiver" && name != "kind" && name != "builtinBooleans" {
				return fmt.Errorf("missing key %q", name)
			}
		}
	case json.Delim('['):
		for i := 0; dec.More(); i++ {
			if t.Elem() == reflect.TypeFor[JSONDiagnostic]() || t.Elem() == reflect.TypeFor[JSONWitness]() {
				return fmt.Errorf("expected empty array")
			}
			if err := checkShape(dec, t.Elem(), ""); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	default:
		if key == "builtinBooleans" && v != true {
			return fmt.Errorf("invalid builtinBooleans confirmation")
		}
		if key == "kind" && v != "safe" {
			return fmt.Errorf("invalid goal kind %q", v)
		}
		if key == "receiver" && v == "" {
			return fmt.Errorf("empty receiver")
		}

		return nil
	}
	_, err = dec.Token()
	return err
}
