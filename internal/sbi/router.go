package sbi

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Route is one method of one resource. Path is relative to the API, with the
// variable parts in braces: "/nf-instances/{nfInstanceID}". The handler reads
// them with Request.PathValue. "" is the API itself: /oauth2/token has no more.
type Route struct {
	Method, Path string
	Handler      http.HandlerFunc
}

// API is one service based API and its resources.
type API struct {
	Name    string // "nnrf-nfm"
	Version string // "v1"
	Routes  []Route
}

type route struct {
	method   string
	parts    []string
	firstVar int // index of the first variable part, or -1
	handler  http.HandlerFunc
}

type router struct {
	apis map[string][]route // by "name/version"
}

// NewRouter serves the APIs at /{apiName}/{apiVersion}, with the errors of
// TS 29.500 §5.2.7.2 for everything they do not have.
func NewRouter(apis ...API) http.Handler {
	rt := &router{apis: map[string][]route{}}
	for _, a := range apis {
		var rs []route
		for _, r := range a.Routes {
			var parts []string
			if r.Path != "" {
				parts = strings.Split(strings.TrimPrefix(r.Path, "/"), "/")
			}
			rs = append(rs, route{r.Method, parts, slices.IndexFunc(parts, isVar), r.Handler})
		}
		rt.apis[a.Name+"/"+a.Version] = rs
	}
	return rt
}

func isVar(p string) bool { return strings.HasPrefix(p, "{") }

// splitPath returns the decoded parts of a path. The path is split before it is
// decoded, so an encoded slash stays inside its part.
func splitPath(u *url.URL) ([]string, bool) {
	rest, ok := strings.CutPrefix(u.EscapedPath(), "/")
	if !ok {
		return nil, false
	}
	parts := strings.Split(rest, "/")
	for i, p := range parts {
		var err error
		if parts[i], err = url.PathUnescape(p); err != nil {
			return nil, false
		}
	}
	return parts, true
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts, ok := splitPath(r.URL)
	var routes []route
	if ok = ok && len(parts) >= 2; ok {
		routes, ok = rt.apis[parts[0]+"/"+parts[1]]
	}
	if !ok {
		// TS 29.500 table 5.2.7.2-1, INVALID_API: "an unsupported API name or API
		// version in the URI".
		WriteProblem(w, Problem{Status: http.StatusBadRequest, Cause: "INVALID_API", Detail: "no such API name or version"})
		return
	}
	parts = parts[2:]

	// TS 29.500 §5.2.7.2: a method "not supported by any resource of a given 5GC
	// SBI API" is 501, whatever the resource.
	if !slices.ContainsFunc(routes, func(x route) bool { return x.method == r.Method }) {
		WriteProblem(w, Problem{Status: http.StatusNotImplemented, Detail: "no resource of this API has the method"})
		return
	}
	var allow []string
	cause := ""
	for _, x := range routes {
		if x.match(parts) {
			if x.method == r.Method {
				for i, p := range x.parts {
					if isVar(p) {
						r.SetPathValue(strings.Trim(p, "{}"), parts[i])
					}
				}
				x.handler(w, r)
				return
			}
			allow = append(allow, x.method)
		} else if x.firstVar >= 0 && len(parts) > x.firstVar+1 && matchParts(x.parts[:x.firstVar+1], parts[:x.firstVar+1]) {
			// Table 5.2.7.2-1: "a fixed part after the first variable part" is not
			// found. An error before it has no cause (NOTE 5).
			cause = "RESOURCE_URI_STRUCTURE_NOT_FOUND"
		}
	}
	if allow != nil {
		// §5.2.7.2: "shall include in the response an Allow header field containing
		// the supported method(s) for that resource".
		w.Header().Set("Allow", strings.Join(allow, ", "))
		WriteProblem(w, Problem{Status: http.StatusMethodNotAllowed, Detail: "this resource does not have the method"})
		return
	}
	WriteProblem(w, Problem{Status: http.StatusNotFound, Cause: cause, Detail: "no such resource"})
}

func (x route) match(parts []string) bool {
	return len(parts) == len(x.parts) && matchParts(x.parts, parts)
}

// matchParts compares two lists of the same length. A variable part matches
// anything but nothing.
func matchParts(pattern, parts []string) bool {
	for i, p := range pattern {
		if isVar(p) && parts[i] == "" || !isVar(p) && p != parts[i] {
			return false
		}
	}
	return true
}
