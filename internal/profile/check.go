package profile

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"time"

	"vectorcore-nrf/internal/jsondoc"
	"vectorcore-nrf/internal/sbi"
)

const (
	// maxParams bounds the wrong attributes listed in one answer.
	maxParams = 10
	// maxPatternSize bounds all regular expressions of one profile together, in
	// instructions: "a{1000}" is short but needs a thousand.
	maxPatternSize = 20_000
)

// check collects what is wrong with one profile or subscription.
type check struct {
	what     string // for the answer
	cause    string // of the first
	params   []sbi.InvalidParam
	patterns int // instructions so far
}

func (c *check) add(cause, path, reason string) {
	if c.cause == "" {
		c.cause = cause
	}
	if len(c.params) < maxParams {
		c.params = append(c.params, sbi.InvalidParam{Param: path, Reason: reason})
	}
}

// problem returns the answer, or nil if nothing is wrong. The causes are those
// of TS 29.500 table 5.2.7.2-1; NOTE 1 asks for invalidParams.
func (c *check) problem() error {
	if c.cause == "" {
		return nil
	}
	return &sbi.Problem{Status: http.StatusBadRequest, Cause: c.cause, Detail: c.what + " is not valid", InvalidParams: c.params}
}

// at is the place of a value. must is false inside optional attributes.
type at struct {
	c    *check
	path string
	must bool
}

func (a at) bad(format string, v ...any) {
	cause := "OPTIONAL_IE_INCORRECT"
	if a.must {
		cause = "MANDATORY_IE_INCORRECT"
	}
	a.c.add(cause, a.path, fmt.Sprintf(format, v...))
}

func (a at) child(name string, must bool) at {
	return at{a.c, a.path + "/" + jsondoc.Escape(name), must}
}

// A reader checks one value and returns it in a typed form. If it is wrong the
// reader reports it, and what it returns is not used.
type reader[T any] func(a at, v any) T

// object is a JSON object and its place.
type object struct {
	at
	m map[string]any
}

func readObject(a at, v any) (object, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		a.bad("must be an object")
	}
	return object{a, m}, ok
}

// required reads an attribute with presence M.
func required[T any](o object, name string, read reader[T]) (out T) {
	v, ok := o.m[name]
	if !ok {
		a := o.child(name, true)
		a.c.add("MANDATORY_IE_MISSING", a.path, "is missing")
		return out
	}
	return read(o.child(name, true), v)
}

// optional reads an attribute with presence O or C; the zero value if absent.
func optional[T any](o object, name string, read reader[T]) (out T) {
	if v, ok := o.m[name]; ok {
		out = read(o.child(name, false), v)
	}
	return out
}

// present is optional, with nil for absent.
func present[T any](o object, name string, read reader[T]) *T {
	if _, ok := o.m[name]; !ok {
		return nil
	}
	v := optional(o, name, read)
	return &v
}

// list reads array(T) with cardinality 1..N.
func list[T any](read reader[T]) reader[[]T] {
	return func(a at, v any) []T {
		l, ok := v.([]any)
		if !ok || len(l) == 0 {
			a.bad("must be an array with at least one element")
			return nil
		}
		out := make([]T, len(l))
		for i, e := range l {
			out[i] = read(a.child(strconv.Itoa(i), a.must), e)
		}
		return out
	}
}

// entry is one entry of a map.
type entry[T any] struct {
	key   string
	value T
}

// entries reads map(T) with cardinality 1..N, in the order of the keys. A key
// longer than maxKey characters is refused, unless maxKey is 0.
func entries[T any](read reader[T], maxKey int) reader[[]entry[T]] {
	return func(a at, v any) []entry[T] {
		m, ok := v.(map[string]any)
		if !ok || len(m) == 0 {
			a.bad("must be an object with at least one member")
			return nil
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]entry[T], len(m))
		for i, k := range keys {
			if maxKey > 0 && len(k) > maxKey && len([]rune(k)) > maxKey {
				a.bad("has a key with more than %d characters", maxKey)
			}
			out[i] = entry[T]{k, read(a.child(k, a.must), m[k])}
		}
		return out
	}
}

// text reads a string that is not empty.
func text(a at, v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		a.bad("must be a string that is not empty")
	}
	return s
}

func boolean(a at, v any) bool {
	b, ok := v.(bool)
	if !ok {
		a.bad("must be true or false")
	}
	return b
}

// integer reads an integer from lo to hi. JSON Schema, and so OpenAPI, also
// calls 5.0 an integer.
func integer(lo, hi int) reader[int] {
	return func(a at, v any) int {
		n, ok := v.(json.Number)
		f, err := strconv.ParseFloat(string(n), 64)
		if !ok || err != nil || f != math.Trunc(f) || f < float64(lo) || f > float64(hi) {
			a.bad("must be an integer from %d to %d", lo, hi)
			return 0
		}
		return int(f)
	}
}

// matching reads a string of a fixed form.
func matching(expr, what string) reader[string] {
	re := regexp.MustCompile(`^(?:` + expr + `)$`)
	return func(a at, v any) string {
		s, ok := v.(string)
		if !ok || !re.MatchString(s) {
			a.bad("must be %s", what)
		}
		return s
	}
}

// The simple types of TS 29.571 that are strings.
var (
	mcc         = matching(`[0-9]{3}`, "3 digits")                                        // §5.4.2
	mnc         = matching(`[0-9]{2,3}`, "2 or 3 digits")                                 // §5.4.2
	nid         = matching(`[A-Fa-f0-9]{11}`, "11 hexadecimal digits")                    // §5.4.2
	tac         = matching(`[A-Fa-f0-9]{4}|[A-Fa-f0-9]{6}`, "4 or 6 hexadecimal digits")  // §5.4.2
	sd          = matching(`[A-Fa-f0-9]{6}`, "6 hexadecimal digits")                      // §5.4.4.2
	amfID       = matching(`[A-Fa-f0-9]{6}`, "6 hexadecimal digits")                      // §5.3.2
	amfRegionID = matching(`[A-Fa-f0-9]{2}`, "2 hexadecimal digits")                      // §5.3.2
	amfSetID    = matching(`[0-3][A-Fa-f0-9]{2}`, "3 hexadecimal digits from 000 to 3FF") // §5.3.2
	digits      = matching(`[0-9]+`, "digits")                                            // TS 29.510 §6.1.6.2.9
	routingInd  = matching(`[0-9]{1,4}`, "1 to 4 digits")                                 // TS 29.510 §6.1.6.2.7

	// TS 29.510 §5.2.2.2.2: "shall be a Universally Unique Identifier (UUID)
	// version 4".
	uuid4 = matching(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-4[0-9A-Fa-f]{3}-[89ABab][0-9A-Fa-f]{3}-[0-9A-Fa-f]{12}`, "a UUID version 4")

	// The pattern of Fqdn wants a dot and a last label of letters. We also take
	// names such as "amf" or "amf.site1": TS 29.500 §5.2.7.2 only says that a value
	// off the schema "should" be refused, and small networks use them.
	fqdn = matching(`(?:[0-9A-Za-z](?:[-0-9A-Za-z]{0,61}[0-9A-Za-z])?\.)*[0-9A-Za-z](?:[-0-9A-Za-z]{0,61}[0-9A-Za-z])?\.?`, "a domain name")
)

func ipv4(a at, v any) netip.Addr {
	s, _ := v.(string)
	ip, err := netip.ParseAddr(s)
	if err != nil || !ip.Is4() {
		a.bad("must be an IPv4 address")
	}
	return ip
}

// ipv6: TS 29.571 §5.2.2, "The mixed IPv4 IPv6 notation [...] shall not be used".
func ipv6(a at, v any) netip.Addr {
	s, _ := v.(string)
	ip, err := netip.ParseAddr(s)
	if err != nil || !ip.Is6() || ip.Zone() != "" || strings.Contains(s, ".") {
		a.bad("must be an IPv6 address")
	}
	return ip
}

func dateTime(a at, v any) time.Time {
	s, _ := v.(string)
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		a.bad("must be a date and time such as 2026-01-31T12:00:00Z")
	}
	return t
}

// Pattern is a regular expression of an NF. The specifications use the ECMA-262
// dialect; Go has no look-around and no back-references, but cannot be made to
// run for very long. An expression that Go does not know matches nothing, so
// that it never lets in more than the NF meant.
type Pattern struct {
	Source string
	re     *regexp.Regexp
}

// Known is false if we cannot read the expression.
func (p Pattern) Known() bool { return p.re != nil }

// Match: "if and only if the [...] string fully matches the regular expression"
// (TS 29.510 §6.1.6.2.9).
func (p Pattern) Match(s string) bool { return p.re != nil && p.re.MatchString(s) }

func pattern(a at, v any) Pattern {
	p := Pattern{Source: text(a, v)}
	if a.c.patterns > maxPatternSize {
		return p
	}
	// By itself first: "a)|(b" is only valid between our brackets.
	tree, err := syntax.Parse(p.Source, syntax.Perl)
	if err != nil {
		return p
	}
	prog, err := syntax.Compile(tree.Simplify())
	if err != nil {
		return p
	}
	if a.c.patterns += len(prog.Inst); a.c.patterns > maxPatternSize {
		a.bad("the regular expressions of the profile are too large")
		return p
	}
	p.re, _ = regexp.Compile(`^(?:` + p.Source + `)$`)
	return p
}
