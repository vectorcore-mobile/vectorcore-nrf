package sbi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// testAPI has the shape of Nnrf_NFManagement (TS 29.510 table 6.1.3.1-1).
func testAPI() http.Handler {
	h := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(name + ":" + r.PathValue("id")))
		}
	}
	return NewRouter(API{Name: "nnrf-nfm", Version: "v1", Routes: []Route{
		{"GET", "/nf-instances", h("list")},
		{"GET", "/nf-instances/{id}", h("get")},
		{"PUT", "/nf-instances/{id}", h("put")},
		{"POST", "/subscriptions", h("subscribe")},
		{"PATCH", "/subscriptions/{id}", h("extend")},
	}})
}

// The status codes and causes are those of TS 29.500 §5.2.7.2.
func TestRouter(t *testing.T) {
	const base = "/nnrf-nfm/v1"
	for _, tt := range []struct {
		method, path string
		status       int
		want         string // the body when 200, else the cause
		allow        string
	}{
		{"GET", base + "/nf-instances", 200, "list:", ""},
		{"GET", base + "/nf-instances?nf-type=UDM", 200, "list:", ""},
		{"GET", base + "/nf-instances/a", 200, "get:a", ""},
		{"PATCH", base + "/subscriptions/a", 200, "extend:a", ""},
		{"GET", base + "/nf-instances/a%2Fb%20c", 200, "get:a/b c", ""}, // decoded once, after splitting
		{"GET", base + "/nf-instances/%252F", 200, "get:%2F", ""},

		{"GET", "/", 400, "INVALID_API", ""},
		{"GET", "/nnrf-nfm", 400, "INVALID_API", ""},
		{"GET", "/nnrf-nfm/v2/nf-instances", 400, "INVALID_API", ""},
		{"GET", "/namf-comm/v1/ue-contexts", 400, "INVALID_API", ""},
		{"TRACE", "/namf-comm/v1/ue-contexts", 400, "INVALID_API", ""},

		{"TRACE", base + "/nf-instances", 501, "", ""},
		{"HEAD", base + "/nf-instances", 501, "", ""},
		{"DELETE", base + "/nothing", 501, "", ""},
		{"PATCH", base + "/nf-instances/a", 405, "", "GET, PUT"},
		{"GET", base + "/subscriptions", 405, "", "POST"},

		{"GET", base, 404, "", ""},
		{"GET", base + "/", 404, "", ""},
		{"GET", base + "/nothing", 404, "", ""},
		{"GET", base + "/nf-instances/", 404, "", ""},
		{"GET", base + "//nf-instances", 404, "", ""},
		{"GET", base + "/NF-instances", 404, "", ""},
		{"GET", base + "/nf-instances/a/b", 404, "RESOURCE_URI_STRUCTURE_NOT_FOUND", ""},
	} {
		w := httptest.NewRecorder()
		testAPI().ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
		got := w.Body.String()
		if tt.status != 200 {
			var p Problem
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.Status != tt.status || w.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("%s %s: not problem details: %q", tt.method, tt.path, got)
			}
			got = p.Cause
		}
		if w.Code != tt.status || got != tt.want || w.Header().Get("Allow") != tt.allow {
			t.Errorf("%s %s: %d %q Allow %q, want %d %q %q", tt.method, tt.path, w.Code, got, w.Header().Get("Allow"), tt.status, tt.want, tt.allow)
		}
	}
}

func FuzzRouter(f *testing.F) {
	for _, s := range []string{"/", "*", "", "/nnrf-nfm/v1/nf-instances/a", "/nnrf-nfm/v1/nf-instances/%2F/x", "/%6enrf-nfm/v1/"} {
		f.Add("GET", s)
	}
	h := testAPI()
	f.Fuzz(func(t *testing.T, method, path string) {
		u, err := url.ParseRequestURI(path)
		if err != nil {
			return
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, &http.Request{Method: method, URL: u})
		switch w.Code {
		case 200:
			if !strings.HasPrefix(u.Path, "/nnrf-nfm/v1/") {
				t.Fatalf("%q was served", path)
			}
		case 400, 404, 405, 501:
			if !json.Valid(w.Body.Bytes()) {
				t.Fatalf("%q: body %q", path, w.Body)
			}
		default:
			t.Fatalf("%q: status %d", path, w.Code)
		}
	})
}
