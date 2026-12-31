package config

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const example = "../../config/nrf.example.yaml"

func read(t testing.TB) string {
	b, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExample(t *testing.T) {
	c, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	if c.SBI.Listen != "192.0.2.10:7777" || time.Duration(c.SBI.IdleTimeout) != 5*time.Minute || *c.Log.File != "" {
		t.Errorf("%+v", c)
	}
}

// Every setting is required: leaving out any one line of the example is an error.
func TestEverySettingIsRequired(t *testing.T) {
	lines := strings.Split(read(t), "\n")
	n := 0
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if s == "" || s[0] == '#' || strings.HasSuffix(s, ":") {
			continue
		}
		n++
		without := strings.Join(append(append([]string{}, lines[:i]...), lines[i+1:]...), "\n")
		name := strings.Split(s, ":")[0]
		if _, err := Parse([]byte(without)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("without %q: %v", s, err)
		}
	}
	if n < 15 {
		t.Errorf("only %d settings found", n)
	}
}

func TestRefused(t *testing.T) {
	ok := read(t)
	for _, tt := range []struct{ name, old, new, want string }{
		{"unknown setting", "shutdown_timeout:", "shutdown_timeouts:", "not found"},
		{"level", "level: info", "level: loud", "log.level"},
		{"host name", "192.0.2.10:7777", "nrf.example:7777", "sbi.listen"},
		{"port 0", "192.0.2.10:7777", "192.0.2.10:0", "port 0"},
		{"no port", "127.0.0.1:8080", "127.0.0.1", "management.listen"},
		{"no unit", "idle_timeout: 5m", "idle_timeout: 5", "missing unit"},
		{"zero time", "idle_timeout: 5m", "idle_timeout: 0s", "sbi.idle_timeout"},
		{"negative time", "idle_timeout: 60s", "idle_timeout: -1s", "management.idle_timeout"},
		{"below limit", "max_connections: 1000 ", "max_connections: 0 ", "sbi.max_connections"},
		{"above limit", "max_body_bytes: 1048576", "max_body_bytes: 67108865", "sbi.max_body_bytes"},
		{"API root with a path", "api_root: http://192.0.2.10:7777", "api_root: http://192.0.2.10:7777/", "sbi.api_root"},
		{"API root of another scheme", "api_root: http:", "api_root: ftp:", "sbi.api_root"},
		{"API root with a user", "api_root: http://", "api_root: http://a@", "sbi.api_root"},
		{"all bodies less than one", "max_all_bodies_bytes: 67108864", "max_all_bodies_bytes: 1048575", "sbi.max_all_bodies_bytes"},
		{"all profiles less than one", "max_all_profiles_bytes: 16777216", "max_all_profiles_bytes: 1048575", "nf_management.max_all_profiles_bytes"},
		{"MCC", `mcc: "001"`, `mcc: "1"`, "nf_management.plmns"},
		{"no PLMN", `[{mcc: "001", mnc: "01"}]`, "[]", "nf_management.plmns"},
		{"part of a second", "heartbeat: 10s", "heartbeat: 10500ms", "whole seconds"},
		{"heartbeat over its limit", "heartbeat: 10s", "heartbeat: 301s", "nf_management.heartbeat "},
		{"instance ID of version 1", `nf_instance_id: ""`, "nf_instance_id: 4947a69a-f61b-1bc1-b9da-47c9c5d14b64", "nf_instance_id"},
		{"PING too often", "ping_interval: 60s", "ping_interval: 59s", "subscriptions.ping_interval"},
		{"no records", "recent: 200", "recent: 0", "log.recent"},
		{"too many events", "recent_events: 500", "recent_events: 10001", "management.recent_events"},
		{"discovery without validity", "validity: 30s", "validity: 0s", "discovery.validity"},
		{"half a second", "validity: 30s", "validity: 1500ms", "discovery.validity"},
		{"short validity", "validity: 1h", "validity: 59s", "subscriptions.validity"},
		{"load change", "load_change: 10 ", "load_change: 0 ", "subscriptions.load_change"},
		{"short tokens", "validity: 15m", "validity: 59s", "access_tokens.validity"},
		{"tokens for part of a second", "validity: 15m", "validity: 90500ms", "access_tokens.validity"},
		{"long tokens", "validity: 15m", "validity: 25h", "access_tokens.validity"},
		{"no key file", "\n  key_file: \"\"", "\n  key_file:", "access_tokens.key_file"},
		{"TLS setting left out", "    identity: instance\n", "", "sbi.tls needs cert_file"},
		{"identity", "identity: instance", "identity: yes", "sbi.tls.identity"},
		{"part of TLS", `ca_file: ""`, "ca_file: x", "or none"},
		{"TLS without https", "cert_file: \"\"          # ours, with the intermediate ones; \"\" (all three) for no TLS\n    key_file: \"\"           # we do not start if other users can read it\n    ca_file: \"\"", "cert_file: x\n    key_file: x\n    ca_file: x", "https:// with sbi.tls"},
		{"second document", "\nmanagement:", "\n---\nmanagement:", "one YAML document"},
	} {
		text := strings.Replace(ok, tt.old, tt.new, 1)
		if text == ok {
			t.Fatalf("%s: nothing replaced", tt.name)
		}
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	if _, err := Parse(nil); err == nil {
		t.Error("empty file accepted")
	}
	if _, err := Load(t.TempDir() + "/none.yaml"); err == nil {
		t.Error("missing file accepted")
	}
}

// The manual has every setting of the example with its value, and no other.
func TestManual(t *testing.T) {
	b, err := os.ReadFile("../../docs/manual.md")
	if err != nil {
		t.Fatal(err)
	}
	manual := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_.]+)` \\| `(.+?)` \\| .+ \\|$").FindAllStringSubmatch(string(b), -1) {
		manual[m[1]] = m[2]
	}
	var sections []string // the names above, by indentation
	for _, l := range strings.Split(read(t), "\n") {
		text, _, _ := strings.Cut(l, " #")
		name, value, ok := strings.Cut(strings.TrimSpace(text), ":")
		if !ok || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if value = strings.TrimSpace(value); value == "" {
			sections = append(sections[:(len(l)-len(strings.TrimLeft(l, " ")))/2], name)
			continue
		}
		depth := (len(l) - len(strings.TrimLeft(l, " "))) / 2
		name = strings.Join(append(slices.Clone(sections[:depth]), name), ".")
		if manual[name] != value {
			t.Errorf("%s: the manual has %q, the example %q", name, manual[name], value)
		}
		delete(manual, name)
	}
	if len(manual) != 0 {
		t.Errorf("in the manual only: %v", manual)
	}
}

func FuzzConfig(f *testing.F) {
	f.Add([]byte(read(f)))
	f.Add([]byte("log: {level: info, file: x}\n---\n"))
	f.Add([]byte("a: &a [*a]"))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := Parse(b)
		if (c == nil) == (err == nil) {
			t.Fatal("want either a configuration or an error")
		}
		if err == nil && c.validate() != nil {
			t.Fatal("accepted a configuration that is not valid")
		}
	})
}
