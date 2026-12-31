package sbi

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zipped(s string) string {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = io.WriteString(z, s)
	_ = z.Close()
	return b.String()
}

func TestBodies(t *testing.T) {
	b := &Bodies{Max: 100, MaxTotal: 150}
	read := func(method, mediaType, encoding, body string) (*httptest.ResponseRecorder, string, func()) {
		r := httptest.NewRequest(method, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", mediaType)
		if encoding != "" {
			r.Header.Set("Content-Encoding", encoding)
		}
		w := httptest.NewRecorder()
		got, release, ok := b.Read(w, r, "application/json")
		if ok != (release != nil) || ok && w.Body.Len() != 0 || !ok && w.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: ok %v, %v", body, ok, w)
		}
		return w, string(got), release
	}
	full := strings.Repeat("x", 100)
	for _, tt := range []struct {
		mediaType, encoding, body string
		status                    int // 200: read
	}{
		{"application/json", "", full, 200},
		{"Application/JSON; charset=utf-8", "identity", "{}", 200},
		{"application/json", "gzip", zipped(full), 200},
		{"application/json", "GZIP", zipped(""), 200},
		{"application/json", "", full + "x", 413},
		{"application/json", "gzip", zipped(full + "x"), 413},
		{"application/json", "gzip", zipped(strings.Repeat("x", 10_000_000)), 413}, // about 10 kB on the wire
		{"application/json", "gzip", "{}", 400},
		{"application/json", "gzip", zipped(full)[:20], 400},
		{"application/json", "br", "{}", 415},
		{"application/json", "gzip, gzip", zipped(zipped("{}")), 415},
		{"text/plain", "", "{}", 415},
		{"", "", "{}", 415},
	} {
		w, got, release := read("PUT", tt.mediaType, tt.encoding, tt.body)
		if w.Code != tt.status {
			t.Errorf("%s %s %.20q: %d, want %d", tt.mediaType, tt.encoding, tt.body, w.Code, tt.status)
		}
		// TS 29.500 §6.9.2.1.
		if tt.status == 415 && strings.HasPrefix(tt.mediaType, "app") && w.Header().Get("Accept-Encoding") != "gzip" {
			t.Error("no Accept-Encoding")
		}
		if release != nil {
			if tt.encoding == "" && got != tt.body {
				t.Errorf("read %q", got)
			}
			release()
		}
		if n := b.used.Load(); n != 0 {
			t.Fatalf("%d bytes still counted", n)
		}
	}
	// TS 29.500 §5.2.7.2.
	if w, _, _ := read("PATCH", "text/plain", "", ""); w.Header().Get("Accept-Patch") != "application/json" {
		t.Error("no Accept-Patch")
	}

	_, _, release := read("PUT", "application/json", "", full)
	if w, _, _ := read("PUT", "application/json", "", full[:51]); w.Code != http.StatusServiceUnavailable {
		t.Error("over the limit of all bodies:", w.Code)
	}
	if _, _, second := read("PUT", "application/json", "", full[:50]); second == nil {
		t.Error("refused at the limit of all bodies")
	} else {
		second()
	}
	release()
	if n := b.used.Load(); n != 0 {
		t.Errorf("%d bytes still counted", n)
	}
}
