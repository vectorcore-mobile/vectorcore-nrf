package sbi

import (
	"net/http"
	"strings"
)

// ListHeader returns a list header that may come in several lines (RFC 9110
// §5.3).
func ListHeader(r *http.Request, name string) string { return strings.Join(r.Header.Values(name), ",") }

// NoneMatch tells if If-None-Match has the entity tag, by the weak comparison of
// RFC 9110 §13.1.2. The answer is then 304.
func NoneMatch(r *http.Request, etag string) bool {
	for t := range strings.SplitSeq(ListHeader(r, "If-None-Match"), ",") {
		if t = strings.TrimSpace(t); t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}
