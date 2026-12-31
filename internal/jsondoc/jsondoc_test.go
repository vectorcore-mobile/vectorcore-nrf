package jsondoc

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var limits = Limits{MaxDepth: 10, MaxOps: 20, MaxCopied: 1000}

func decoded(t testing.TB, s string) any {
	t.Helper()
	v, err := Decode([]byte(s), 100)
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return v
}

func patch(t testing.TB, doc, ops string, l Limits) (string, error) {
	t.Helper()
	before := decoded(t, doc)
	p, err := ParsePatch([]byte(ops), l)
	if err != nil {
		return "", err
	}
	after, err := Apply(before, p, l)
	if !reflect.DeepEqual(before, decoded(t, doc)) {
		t.Errorf("%s changed the document it was given", ops)
	}
	if err != nil {
		return "", err
	}
	b, err := Encode(after)
	return string(b), err
}

// The examples of RFC 6902 appendix A, in order. want "" is an error.
func TestRFC6902Examples(t *testing.T) {
	for i, tt := range []struct{ doc, patch, want string }{
		{`{"foo":"bar"}`, `[{"op":"add","path":"/baz","value":"qux"}]`, `{"baz":"qux","foo":"bar"}`},
		{`{"foo":["bar","baz"]}`, `[{"op":"add","path":"/foo/1","value":"qux"}]`, `{"foo":["bar","qux","baz"]}`},
		{`{"baz":"qux","foo":"bar"}`, `[{"op":"remove","path":"/baz"}]`, `{"foo":"bar"}`},
		{`{"foo":["bar","qux","baz"]}`, `[{"op":"remove","path":"/foo/1"}]`, `{"foo":["bar","baz"]}`},
		{`{"baz":"qux","foo":"bar"}`, `[{"op":"replace","path":"/baz","value":"boo"}]`, `{"baz":"boo","foo":"bar"}`},
		{`{"foo":{"bar":"baz","waldo":"fred"},"qux":{"corge":"grault"}}`, `[{"op":"move","from":"/foo/waldo","path":"/qux/thud"}]`,
			`{"foo":{"bar":"baz"},"qux":{"corge":"grault","thud":"fred"}}`},
		{`{"foo":["all","grass","cows","eat"]}`, `[{"op":"move","from":"/foo/1","path":"/foo/3"}]`, `{"foo":["all","cows","eat","grass"]}`},
		{`{"baz":"qux","foo":["a",2,"c"]}`, `[{"op":"test","path":"/baz","value":"qux"},{"op":"test","path":"/foo/1","value":2}]`,
			`{"baz":"qux","foo":["a",2,"c"]}`},
		{`{"baz":"qux"}`, `[{"op":"test","path":"/baz","value":"bar"}]`, ""},
		{`{"foo":"bar"}`, `[{"op":"add","path":"/child","value":{"grandchild":{}}}]`, `{"child":{"grandchild":{}},"foo":"bar"}`},
		{`{"foo":"bar"}`, `[{"op":"add","path":"/baz","value":"qux","xyz":123}]`, `{"baz":"qux","foo":"bar"}`},
		{`{"foo":"bar"}`, `[{"op":"add","path":"/baz/bat","value":"qux"}]`, ""},
		{`{"foo":"bar"}`, `[{"op":"add","path":"/baz","value":"qux","op":"remove"}]`, ""},
		{`{"/":9,"~1":10}`, `[{"op":"test","path":"/~01","value":10}]`, `{"/":9,"~1":10}`},
		{`{"/":9,"~1":10}`, `[{"op":"test","path":"/~01","value":"10"}]`, ""},
		{`{"foo":["bar"]}`, `[{"op":"add","path":"/foo/-","value":["abc","def"]}]`, `{"foo":["bar",["abc","def"]]}`},
	} {
		got, err := patch(t, tt.doc, tt.patch, limits)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("A.%d: %q, %v", i+1, got, err)
		}
	}
}

func TestPatchRules(t *testing.T) {
	const doc = `{"a":{"b":[1,2,3]},"s":"x"}`
	for _, tt := range []struct{ patch, want string }{ // want "": cannot be done; "-": no JSON Patch
		{`[{"op":"add","path":"/s","value":"y"}]`, `{"a":{"b":[1,2,3]},"s":"y"}`}, // §4.1: an existing member is replaced
		{`[{"op":"add","path":"/a/b/3","value":4}]`, `{"a":{"b":[1,2,3,4]},"s":"x"}`},
		{`[{"op":"add","path":"/a/b/4","value":4}]`, ""}, // "MUST NOT be greater than the number of elements"
		{`[{"op":"add","path":"/n","value":null}]`, `{"a":{"b":[1,2,3]},"n":null,"s":"x"}`},
		{`[{"op":"add","path":"","value":7}]`, `7`},
		{`[{"op":"replace","path":"/n","value":1}]`, ""}, // §4.3: must exist
		{`[{"op":"replace","path":"/a/b/-","value":1}]`, ""},
		{`[{"op":"replace","path":"/a/b/01","value":1}]`, ""}, // RFC 6901 §4: no leading zeros
		{`[{"op":"replace","path":"/a/b/+1","value":1}]`, ""},
		{`[{"op":"replace","path":"/a/b/99999999999999999999","value":1}]`, ""},
		{`[{"op":"remove","path":"/a/b/3"}]`, ""},
		{`[{"op":"remove","path":"/s/x"}]`, ""},
		{`[{"op":"remove","path":""}]`, ""},
		{`[{"op":"copy","from":"/a","path":"/a/c"}]`, `{"a":{"b":[1,2,3],"c":{"b":[1,2,3]}},"s":"x"}`},
		{`[{"op":"copy","from":"/a","path":"/c"},{"op":"remove","path":"/a/b/0"}]`, `{"a":{"b":[2,3]},"c":{"b":[1,2,3]},"s":"x"}`},
		{`[{"op":"move","from":"/s","path":"/s"}]`, doc},
		{`[{"op":"move","from":"/x","path":"/x"}]`, ""},
		{`[{"op":"replace","path":"/s","value":1},{"op":"remove","path":"/x"}]`, ""}, // all or nothing

		{`[{"op":"move","from":"/a","path":"/a/b"}]`, "-"}, // §4.4: into one of its children
		{`[{"op":"add","path":"/s"}]`, "-"},
		{`[{"op":"copy","path":"/s"}]`, "-"},
		{`[{"op":"remove"}]`, "-"},
		{`[{"op":"Remove","path":"/s"}]`, "-"},
		{`[{"path":"/s"}]`, "-"},
		{`[{"op":"remove","path":"s"}]`, "-"},
		{`[{"op":"remove","path":"/~2"}]`, "-"},
		{`[{"op":"remove","path":"/~"}]`, "-"},
		{`[1]`, "-"}, {`{}`, "-"}, {`[]`, "-"}, {``, "-"}, {`[] []`, "-"},
	} {
		got, err := patch(t, doc, tt.patch, limits)
		var failed *OpError
		switch tt.want {
		case "":
			if !errors.As(err, &failed) {
				t.Errorf("%s: %q, %v", tt.patch, got, err)
			}
		case "-":
			if !errors.Is(err, ErrMalformed) {
				t.Errorf("%s: %q, %v", tt.patch, got, err)
			}
		default:
			if err != nil || got != tt.want {
				t.Errorf("%s: %q, %v", tt.patch, got, err)
			}
		}
	}
}

func TestFailedOperationIsNamed(t *testing.T) {
	_, err := patch(t, `{"a":1}`, `[{"op":"test","path":"/a","value":1},{"op":"remove","path":"/b"}]`, limits)
	var failed *OpError
	if !errors.As(err, &failed) || failed.Index != 1 || failed.Path != "/b" {
		t.Error(err)
	}
}

func TestDecode(t *testing.T) {
	nested := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	if _, err := Decode([]byte(nested(10)), 10); err != nil {
		t.Error("at the limit:", err)
	}
	for _, s := range []string{nested(11), strings.Repeat(`{"a":`, 11) + "1" + strings.Repeat("}", 11), nested(100_000),
		`{"a":1,"a":2}`, `{"a":1,"\u0061":2}`, `{"x":{"a":1,"a":1}}`, "\"\xff\"", ``, `{`, `[1,]`, `[1 2]`, `{"a" 1}`, `01`, `1 2`, `NaN`} {
		if v, err := Decode([]byte(s), 10); err == nil {
			t.Errorf("%.40q accepted: %v", s, v)
		}
	}
	const same = `{"big":123456789012345678901234567890,"e":1E+2,"html":"<&>","n":null,"z":1.0}`
	if b, err := Encode(decoded(t, same)); err != nil || string(b) != same {
		t.Errorf("%s, %v", b, err)
	}
}

func TestEqual(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{`1`, `1.0`, true}, {`100`, `1e2`, true}, {`-0`, `0`, true}, {`0.10`, `1E-1`, true}, {`0e99999999999`, `0`, true},
		{`1`, `-1`, false}, {`10`, `1`, false}, {`9007199254740993`, `9007199254740992`, false},
		{`1e999999999`, `1e999999998`, false}, {`1e99999999999`, `1e99999999998`, false},
		{`1`, `"1"`, false}, {`null`, `false`, false}, {`null`, `null`, true}, {`[]`, `{}`, false}, {`1`, `[1]`, false},
		{`{"a":[1,{"b":2}]}`, `{"a":[1.0,{"b":2}]}`, true}, {`{"a":1}`, `{"b":1}`, false}, {`[1,2]`, `[2,1]`, false}, {`[1]`, `[1,1]`, false},
	} {
		a, b := decoded(t, tt.a), decoded(t, tt.b)
		if Equal(a, b) != tt.want || Equal(b, a) != tt.want {
			t.Errorf("%s and %s: want %v", tt.a, tt.b, tt.want)
		}
	}
}

func TestPatchLimits(t *testing.T) {
	ops := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(`{"op":"test","path":"","value":{}},`, n), ",") + "]"
	}
	if _, err := patch(t, `{}`, ops(limits.MaxOps), limits); err != nil {
		t.Error("operations at the limit:", err)
	}
	if _, err := patch(t, `{}`, ops(limits.MaxOps+1), limits); !errors.Is(err, ErrMalformed) {
		t.Error("too many operations:", err)
	}
	// Depth: the root object and the value make MaxDepth.
	value := func(n int) string {
		return `[{"op":"add","path":"/a","value":` + strings.Repeat("[", n) + strings.Repeat("]", n) + `}]`
	}
	if _, err := patch(t, `{}`, value(limits.MaxDepth-1), limits); err != nil {
		t.Error("depth at the limit:", err)
	}
	if _, err := patch(t, `{}`, value(limits.MaxDepth), limits); err == nil {
		t.Error("too deep a value accepted")
	}
	// Each step puts the document into itself, so it doubles.
	l := Limits{MaxDepth: 1 << 30, MaxOps: 100, MaxCopied: 1 << 20}
	double := `[` + strings.TrimSuffix(strings.Repeat(`{"op":"copy","from":"","path":"/a/-"},`, 100), ",") + `]`
	begin := time.Now()
	if _, err := patch(t, `{"a":[]}`, double, l); !errors.Is(err, ErrTooLarge) {
		t.Error("doubling:", err)
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Error("doubling took", d)
	}
}

// RFC 6901 §5, also for a document whose names need escapes.
func TestPointer(t *testing.T) {
	doc := decoded(t, `{"foo":["bar","baz"],"":0,"a/b":1,"c%d":2,"e^f":3,"g|h":4,"i\\j":5,"k\"l":6," ":7,"m~n":8}`)
	for p, want := range map[string]string{"/foo": `["bar","baz"]`, "/foo/0": `"bar"`, "/": "0", "/a~1b": "1", "/c%d": "2", "/e^f": "3",
		"/g|h": "4", `/i\j`: "5", `/k"l`: "6", "/ ": "7", "/m~0n": "8"} {
		tokens, err := ParsePointer(p)
		v, ok := get(doc, tokens)
		if err != nil || !ok || !Equal(v, decoded(t, want)) {
			t.Errorf("%s: %v, %v", p, v, err)
		}
	}
}

func FuzzPointer(f *testing.F) {
	for _, s := range []string{"", "/", "/a/0", "/~01~1", "/~", "a"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tokens, err := ParsePointer(s)
		if err != nil {
			return
		}
		back := ""
		for _, k := range tokens {
			back += "/" + Escape(k)
		}
		if back != s {
			t.Fatalf("%q became %q", s, back)
		}
		get(map[string]any{"a": []any{"b"}}, tokens)
	})
}

func FuzzPatch(f *testing.F) {
	f.Add(`{"a":{"b":[1,2,3]}}`, `[{"op":"copy","from":"/a","path":"/a/b/0"},{"op":"remove","path":"/a/b/1"}]`)
	f.Add(`[1,[2]]`, `[{"op":"move","from":"/0","path":"/1/-"},{"op":"test","path":"/0/1","value":1.0}]`)
	f.Add(`{}`, `[{"op":"add","path":"","value":[]},{"op":"replace","path":"","value":{"x":null}}]`)
	f.Fuzz(func(t *testing.T, doc, ops string) {
		before, err := Decode([]byte(doc), limits.MaxDepth)
		if err != nil {
			return
		}
		text, err := Encode(before)
		if err != nil {
			t.Fatal(err)
		}
		p, err := ParsePatch([]byte(ops), limits)
		if err != nil {
			return
		}
		after, err := Apply(before, p, limits)
		if again, _ := Encode(before); string(again) != string(text) {
			t.Fatalf("the document changed from %s to %s", text, again)
		}
		if err != nil {
			return
		}
		b, err := Encode(after)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Decode(b, limits.MaxDepth)
		if err != nil || !reflect.DeepEqual(back, after) {
			t.Fatalf("%s cannot be read back: %v", b, err)
		}
		// The same patch gives the same result again.
		if second, err := Apply(before, p, limits); err != nil || !reflect.DeepEqual(second, after) {
			t.Fatalf("a second time: %v, %v", second, err)
		}
	})
}
