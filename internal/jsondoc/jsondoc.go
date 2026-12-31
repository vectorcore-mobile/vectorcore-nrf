// Package jsondoc holds JSON documents as trees, so that attributes we do not
// know are kept, and changes them with JSON Patch.
//
// A tree is made of map[string]any, []any, string, json.Number, bool and nil.
// Numbers keep the text they came with.
package jsondoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Decode reads one JSON value. It refuses more than maxDepth objects and arrays
// inside each other, text that is not UTF-8, and an object with two members of
// the same name: RFC 6901 §4 cannot point into it, and TS 29.500 §6.6.3 calls
// member names unique. Two readers could take a different one of the two.
func Decode(b []byte, maxDepth int) (any, error) {
	if !utf8.Valid(b) {
		return nil, errors.New("not UTF-8")
	}
	// The scanner gives better errors than Token, and is stricter.
	if err := json.Unmarshal(b, new(json.RawMessage)); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return decode(d, maxDepth)
}

func decode(d *json.Decoder, depth int) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	if depth == 0 {
		return nil, errors.New("nested too deeply")
	}
	if delim == '[' {
		a := []any{}
		for d.More() {
			v, err := decode(d, depth-1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = d.Token()
		return a, err
	}
	m := map[string]any{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		k := t.(string) // checked by the scanner
		if _, ok := m[k]; ok {
			return nil, fmt.Errorf("two members with the name %.40q", k)
		}
		if m[k], err = decode(d, depth-1); err != nil {
			return nil, err
		}
	}
	_, err = d.Token()
	return m, err
}

// Encode writes a tree. Members are sorted, so equal trees give equal text as
// long as their numbers are written the same.
func Encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Equal compares two values by the rules of RFC 6902 §4.6.
func Equal(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || !Equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !Equal(a[i], b[i]) {
				return false
			}
		}
		return true
	case json.Number:
		b, ok := b.(json.Number)
		return ok && equalNumbers(string(a), string(b))
	}
	switch b.(type) {
	case map[string]any, []any: // cannot be compared with ==
		return false
	}
	return a == b
}

// equalNumbers: "numerically equal", without working out the value: a peer can
// send 1e999999999.
func equalNumbers(a, b string) bool {
	if a == b {
		return true
	}
	an, ad, ae, aok := splitNumber(a)
	bn, bd, be, bok := splitNumber(b)
	return aok && bok && ad == bd && (ad == "" || an == bn && ae == be)
}

// splitNumber returns a number as sign, digits without zeros at either end (""
// for 0) and power of ten.
func splitNumber(s string) (negative bool, digits string, exp int64, ok bool) {
	s, negative = strings.CutPrefix(s, "-")
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		var err error
		if exp, err = strconv.ParseInt(s[i+1:], 10, 32); err != nil {
			return false, "", 0, strings.Trim(s[:i], "0.") == "" // 0e99999999999 is 0
		}
		s = s[:i]
	}
	whole, fraction, _ := strings.Cut(s, ".")
	exp -= int64(len(fraction))
	digits = strings.TrimLeft(whole+fraction, "0")
	n := len(digits)
	digits = strings.TrimRight(digits, "0")
	return negative, digits, exp + int64(n-len(digits)), true
}

// ParsePointer returns the reference tokens of a JSON Pointer (RFC 6901 §3, §4);
// none for the whole document.
func ParsePointer(s string) ([]string, error) {
	if s == "" {
		return nil, nil
	}
	if s[0] != '/' {
		return nil, errors.New("a JSON Pointer starts with /")
	}
	tokens := strings.Split(s[1:], "/")
	for i, t := range tokens {
		for j := 0; j < len(t); j++ {
			if t[j] == '~' && (j+1 == len(t) || t[j+1] != '0' && t[j+1] != '1') {
				return nil, errors.New("~ in a JSON Pointer must be written as ~0")
			}
		}
		// §4: first ~1, then ~0.
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return tokens, nil
}

// Escape writes a member name as a reference token.
func Escape(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
}

// index reads an array index: no sign and no leading zeros (RFC 6901 §4), and
// less than n.
func index(t string, n int) (int, bool) {
	if t == "" || len(t) > 1 && t[0] == '0' || strings.Trim(t, "0123456789") != "" {
		return 0, false
	}
	i, err := strconv.Atoi(t)
	return i, err == nil && i < n
}

func get(v any, tokens []string) (any, bool) {
	for _, t := range tokens {
		switch c := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = c[t]; !ok {
				return nil, false
			}
		case []any:
			i, ok := index(t, len(c))
			if !ok {
				return nil, false
			}
			v = c[i]
		default:
			return nil, false
		}
	}
	return v, true
}
