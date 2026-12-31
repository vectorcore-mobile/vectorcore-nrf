package sbi

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync/atomic"
)

// Bodies reads request bodies, and limits what all of them take together: with
// many connections and streams, a limit for each body alone is not enough.
type Bodies struct {
	Max      int64 // bytes of one body, after decompression
	MaxTotal int64 // bytes of all bodies that are being read or handled

	used atomic.Int64
}

var errBusy = errors.New("too many request bodies at the same time")

// Read returns the body if it has the media type. If not, it has answered with
// the error and ok is false. The caller calls release when done with the request.
func (b *Bodies) Read(w http.ResponseWriter, r *http.Request, mediaType string) (body []byte, release func(), ok bool) {
	body, release, p := b.Load(w, r, mediaType)
	if p != nil {
		WriteProblem(w, *p)
		return nil, nil, false
	}
	return body, release, true
}

// Load is Read for a caller that answers the errors itself. It only sets the
// headers that go with them.
func (b *Bodies) Load(w http.ResponseWriter, r *http.Request, mediaType string) (body []byte, release func(), p *Problem) {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != mediaType {
		// TS 29.500 §5.2.7.2, also for Accept-Patch.
		if r.Method == http.MethodPatch {
			w.Header().Set("Accept-Patch", mediaType)
		}
		return nil, nil, &Problem{Status: http.StatusUnsupportedMediaType, Detail: "the body must be " + mediaType}
	}
	in := io.Reader(r.Body)
	switch e := strings.ToLower(strings.Join(r.Header.Values("Content-Encoding"), ",")); e {
	case "", "identity":
	case "gzip", "x-gzip":
		in = &gunzip{from: r.Body}
	default:
		// TS 29.500 §6.9.2.1.
		w.Header().Set("Accept-Encoding", "gzip")
		return nil, nil, &Problem{Status: http.StatusUnsupportedMediaType, Detail: "the content encoding is not supported"}
	}
	count := &countingReader{b: b, r: in}
	body, err := io.ReadAll(count)
	release = func() { b.used.Add(-count.n) }
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		return body, release, nil
	case errors.As(err, &tooLarge) || errors.Is(err, errTooLarge):
		p = &Problem{Status: http.StatusRequestEntityTooLarge, Detail: fmt.Sprintf("the limit is %d bytes", b.Max)}
	case errors.Is(err, errBusy):
		// TS 29.500 table 5.2.7.2-1.
		p = &Problem{Status: http.StatusServiceUnavailable, Cause: "NF_CONGESTION", Detail: err.Error()}
	default:
		p = &Problem{Status: http.StatusBadRequest, Cause: "INVALID_MSG_FORMAT", Detail: "the body cannot be read"}
	}
	release()
	return nil, nil, p
}

var errTooLarge = errors.New("body too large")

// countingReader applies the limits of b to what is read from r.
type countingReader struct {
	b *Bodies
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	total := c.b.used.Add(int64(n))
	switch {
	case c.n > c.b.Max:
		return n, errTooLarge
	case total > c.b.MaxTotal:
		return n, errBusy
	}
	return n, err
}

// gunzip opens the gzip stream at the first Read.
type gunzip struct {
	from io.Reader
	z    *gzip.Reader
}

func (g *gunzip) Read(p []byte) (int, error) {
	if g.z == nil {
		z, err := gzip.NewReader(g.from)
		if err != nil {
			return 0, err
		}
		g.z = z
	}
	return g.z.Read(p)
}
