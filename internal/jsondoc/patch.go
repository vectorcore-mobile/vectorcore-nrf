package jsondoc

import (
	"errors"
	"fmt"
	"slices"
)

// Limits bounds what a patch can do. Every field is required.
type Limits struct {
	MaxDepth  int // objects and arrays inside each other, in the patch and in the result
	MaxOps    int // operations in one patch
	MaxCopied int // bytes, roughly, that all "copy" and "move" operations together may handle
}

// ErrMalformed is matched by the errors of ParsePatch: the text is no JSON Patch.
var ErrMalformed = errors.New("not a JSON Patch document")

// OpError says which operation could not be done.
type OpError struct {
	Index  int // place in the patch, from 0
	Path   string
	Reason string
}

func (e *OpError) Error() string {
	return fmt.Sprintf("%s [failed operation index: %d]", e.Reason, e.Index)
}

// ErrTooLarge is returned by Apply at MaxCopied: a few copies of copies can make
// a small document very large.
var ErrTooLarge = errors.New("the patch copies or moves too much")

// Op is one operation (RFC 6902 §4).
type Op struct {
	Op, Path   string
	path, from []string
	value      any
}

// Value returns the value of an add, replace or test. It must not be written to.
func (o Op) Value() any { return o.value }

// ParsePatch reads a JSON Patch document.
func ParsePatch(b []byte, l Limits) ([]Op, error) {
	malformed := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, a...))
	}
	// The value of an operation is two levels down.
	doc, err := Decode(b, l.MaxDepth+2)
	if err != nil {
		return nil, malformed("%s", err)
	}
	list, ok := doc.([]any)
	if !ok {
		return nil, malformed("an array is expected")
	}
	if len(list) == 0 || len(list) > l.MaxOps {
		return nil, malformed("1 to %d operations are allowed", l.MaxOps)
	}
	ops := make([]Op, len(list))
	for i, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, malformed("operation %d is not an object", i)
		}
		pointer := func(name string) (string, []string, error) {
			s, ok := m[name].(string)
			if !ok {
				return "", nil, malformed("operation %d needs %q", i, name)
			}
			t, err := ParsePointer(s)
			if err != nil {
				return "", nil, malformed("operation %d, %q: %s", i, name, err)
			}
			return s, t, nil
		}
		o := &ops[i]
		o.Op, _ = m["op"].(string)
		if o.Path, o.path, err = pointer("path"); err != nil {
			return nil, err
		}
		switch o.Op {
		case "add", "replace", "test":
			if o.value, ok = m["value"]; !ok { // null is a value
				return nil, malformed("operation %d needs \"value\"", i)
			}
		case "move", "copy":
			if _, o.from, err = pointer("from"); err != nil {
				return nil, err
			}
			// §4.4: "a location cannot be moved into one of its children".
			if o.Op == "move" && len(o.from) < len(o.path) && slices.Equal(o.from, o.path[:len(o.from)]) {
				return nil, malformed("operation %d moves a value into itself", i)
			}
		case "remove":
		default:
			return nil, malformed("operation %d has no known \"op\"", i)
		}
	}
	return ops, nil
}

// Apply does all operations on a copy of doc, or none (RFC 6902 §5). doc and
// ops do not change.
func Apply(doc any, ops []Op, l Limits) (any, error) {
	doc = clone(doc)
	left := l.MaxCopied
	for i, o := range ops {
		fail := func(reason string) error { return &OpError{i, o.Path, reason} }
		value := o.value
		if o.Op == "move" || o.Op == "copy" {
			var ok bool
			if value, ok = get(doc, o.from); !ok {
				return nil, fail(`the "from" location does not exist`)
			}
			if left -= size(value, left); left < 0 {
				return nil, ErrTooLarge
			}
		}
		switch o.Op {
		case "test":
			if at, ok := get(doc, o.path); !ok || !Equal(at, value) {
				return nil, fail("the value is not equal")
			}
			continue
		case "remove", "move":
			at := o.path
			if o.Op == "move" {
				at = o.from
				if slices.Equal(o.from, o.path) {
					continue
				}
			}
			var ok bool
			if doc, ok = change(doc, at, remove, nil); !ok {
				return nil, fail("the location does not exist")
			}
			if o.Op == "remove" {
				continue
			}
		}
		if len(o.path)+height(value) > l.MaxDepth {
			return nil, fail("nested too deeply")
		}
		how := add
		if o.Op == "replace" {
			how = replace
		}
		if o.Op != "move" {
			value = clone(value) // a later operation may change it
		}
		var ok bool
		if doc, ok = change(doc, o.path, how, value); !ok {
			return nil, fail("the location does not exist")
		}
	}
	return doc, nil
}

type action int

const (
	add action = iota
	replace
	remove
)

// change does one action at a location and returns the new value for v, which
// can be another slice.
func change(v any, tokens []string, how action, value any) (any, bool) {
	if len(tokens) == 0 {
		return value, how != remove // the whole document cannot be removed
	}
	t, last := tokens[0], len(tokens) == 1
	switch c := v.(type) {
	case map[string]any:
		old, ok := c[t]
		switch {
		case !ok && !(last && how == add):
			return nil, false
		case last && how == remove:
			delete(c, t)
		case last:
			c[t] = value
		default:
			n, ok := change(old, tokens[1:], how, value)
			if !ok {
				return nil, false
			}
			c[t] = n
		}
		return c, true
	case []any:
		if last && how == add {
			i, ok := len(c), t == "-" // §4.1: "-" appends
			if !ok {
				i, ok = index(t, len(c)+1)
			}
			if !ok {
				return nil, false
			}
			return slices.Insert(c, i, value), true
		}
		i, ok := index(t, len(c))
		switch {
		case !ok:
			return nil, false
		case last && how == remove:
			return slices.Delete(c, i, i+1), true
		case last:
			c[i] = value
		default:
			if c[i], ok = change(c[i], tokens[1:], how, value); !ok {
				return nil, false
			}
		}
		return c, true
	}
	return nil, false
}

func clone(v any) any {
	switch c := v.(type) {
	case map[string]any:
		n := make(map[string]any, len(c))
		for k, e := range c {
			n[k] = clone(e)
		}
		return n
	case []any:
		n := make([]any, len(c))
		for i, e := range c {
			n[i] = clone(e)
		}
		return n
	}
	return v
}

// size is about the length of v as text. It stops counting above limit.
func size(v any, limit int) int {
	n := 1
	switch c := v.(type) {
	case map[string]any:
		for k, e := range c {
			if n += len(k) + 3 + size(e, limit-n); n > limit {
				break
			}
		}
	case []any:
		for _, e := range c {
			if n += 1 + size(e, limit-n); n > limit {
				break
			}
		}
	default:
		if s, ok := v.(interface{ String() string }); ok {
			return len(s.String())
		}
		if s, ok := v.(string); ok {
			return len(s) + 2
		}
		return 4
	}
	return n
}

// height is the number of objects and arrays inside each other in v.
func height(v any) int {
	n := 0
	switch c := v.(type) {
	case map[string]any:
		for _, e := range c {
			n = max(n, height(e))
		}
	case []any:
		for _, e := range c {
			n = max(n, height(e))
		}
	default:
		return 0
	}
	return n + 1
}
