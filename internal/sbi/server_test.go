package sbi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

var quiet = slog.New(slog.DiscardHandler)

var limits = Limits{MaxConnections: 10, MaxStreams: 10, MaxHeaderBytes: 8192, MaxBodyBytes: 1024,
	ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second}

func start(t *testing.T, h http.HandlerFunc, l Limits) *Server {
	t.Helper()
	s, err := Start("127.0.0.1:0", "NRF-test", h, l, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.http.Close() })
	return s
}

// h2c is a client that starts with HTTP/2, as the NFs do.
func h2c(t *testing.T) *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	tr := &http.Transport{Protocols: &p}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func ok(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

// closed waits until the server closes c.
func closed(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err := io.Copy(io.Discard, c)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Error("the server did not close the connection")
	}
}

func dial(t *testing.T, s *Server) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", s.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// TS 29.500 §5.2.1: HTTP/2 shall be used.
func TestHTTP2Only(t *testing.T) {
	s := start(t, ok, limits)
	r, err := h2c(t).Get("http://" + s.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.ProtoMajor != 2 || r.StatusCode != 204 {
		t.Errorf("%s %s", r.Proto, r.Status)
	}
	n := s.Counters.Requests.Load()
	if r, err := new(http.Client).Get("http://" + s.Addr() + "/"); err == nil {
		r.Body.Close()
		if r.StatusCode < 400 {
			t.Errorf("HTTP/1.1 was served: %s", r.Status)
		}
	}
	if s.Counters.Requests.Load() != n {
		t.Error("an HTTP/1.1 request reached the handler")
	}
}

func TestBodyLimit(t *testing.T) {
	s := start(t, func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusTeapot) // stopped while reading
		}
	}, limits)
	for _, tt := range []struct {
		size, status int
		chunked      bool
	}{{1024, 200, false}, {1025, 413, false}, {1024, 200, true}, {1025, http.StatusTeapot, true}} {
		var body io.Reader = strings.NewReader(strings.Repeat("x", tt.size))
		if tt.chunked {
			body = io.MultiReader(body) // hides the length: no Content-Length
		}
		r, err := h2c(t).Post("http://"+s.Addr()+"/", "application/json", body)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != tt.status {
			t.Errorf("%+v: %s", tt, r.Status)
		}
	}
}

func TestHeaderLimit(t *testing.T) {
	s := start(t, ok, limits)
	req, _ := http.NewRequest("GET", "http://"+s.Addr()+"/", nil)
	req.Header.Set("X-Big", strings.Repeat("x", 64<<10))
	r, err := h2c(t).Do(req)
	if err == nil {
		r.Body.Close()
		if r.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("%s", r.Status)
		}
	}
	if s.Counters.Requests.Load() != 0 {
		t.Error("the request reached the handler")
	}
}

// Just under the limit is served. Go adds some room of its own (4096 bytes).
func TestHeaderUnderLimit(t *testing.T) {
	s := start(t, ok, limits)
	req, _ := http.NewRequest("GET", "http://"+s.Addr()+"/", nil)
	req.Header.Set("X-Big", strings.Repeat("x", limits.MaxHeaderBytes-500))
	r, err := h2c(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNoContent {
		t.Error(r.Status)
	}
}

// A peer that ignores our limit of streams gets RST_STREAM for those over it.
func TestStreamLimit(t *testing.T) {
	l := limits
	l.MaxStreams = 2
	in, release := make(chan struct{}, 10), make(chan struct{})
	s := start(t, func(http.ResponseWriter, *http.Request) {
		in <- struct{}{}
		<-release
	}, l)
	defer close(release)
	c := dial(t, s)
	sent := preface + settings
	for _, id := range []string{"\x01", "\x03", "\x05"} {
		sent += "\x00\x00\x06\x01\x05\x00\x00\x00" + id + "\x82\x86\x84\x41\x01a" // HEADERS: GET http://a/
	}
	if _, err := c.Write([]byte(sent)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for head := make([]byte, 9); ; {
		if _, err := io.ReadFull(c, head); err != nil {
			t.Fatal("no RST_STREAM:", err)
		}
		if _, err := io.CopyN(io.Discard, c, int64(head[0])<<16|int64(head[1])<<8|int64(head[2])); err != nil {
			t.Fatal(err)
		}
		if head[3] == 3 { // RST_STREAM
			if head[8] != 5 {
				t.Errorf("stream %d was refused", head[8])
			}
			break
		}
	}
	<-in
	<-in
	select {
	case <-in:
		t.Error("the third request reached the handler")
	default:
	}
}

func TestConnectionLimit(t *testing.T) {
	l := limits
	l.MaxConnections = 2
	s := start(t, ok, l)
	first := h2c(t)
	get := func(c *http.Client) error {
		r, err := c.Get("http://" + s.Addr() + "/")
		if err == nil {
			r.Body.Close()
		}
		return err
	}
	if err := get(first); err != nil {
		t.Fatal(err)
	}
	if err := get(h2c(t)); err != nil {
		t.Fatal(err)
	}
	closed(t, dial(t, s))
	if s.Counters.Refused.Load() != 1 || s.Counters.Open.Load() != 2 {
		t.Errorf("refused %d, open %d", s.Counters.Refused.Load(), s.Counters.Open.Load())
	}
	// A place comes free when a connection ends.
	first.CloseIdleConnections()
	waitOpen(t, s, 1)
	if err := get(h2c(t)); err != nil {
		t.Error("after a connection ended:", err)
	}
}

const (
	preface  = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"
	settings = "\x00\x00\x00\x04\x00\x00\x00\x00\x00"
)

// The deadline for the preface must not end a connection that is not used at once:
// from then on idle_timeout counts.
func TestConnectionOutlivesReadTimeout(t *testing.T) {
	t.Parallel()
	l := limits
	l.ReadTimeout = 50 * time.Millisecond
	s := start(t, ok, l)
	c := dial(t, s)
	if _, err := c.Write([]byte(preface + settings)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond)) // real time: these are socket timeouts
	_, err := io.Copy(io.Discard, c)
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("the server closed the connection: %v", err)
	}
}

// A peer that asks for data and does not read it must not keep a connection.
func TestPeerThatDoesNotRead(t *testing.T) {
	t.Parallel()
	l := limits
	l.WriteTimeout, l.IdleTimeout = 100*time.Millisecond, 200*time.Millisecond
	handler := make(chan struct{})
	s := start(t, func(w http.ResponseWriter, _ *http.Request) {
		defer close(handler)
		for b := make([]byte, 1<<20); ; {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}, l)
	c := dial(t, s)
	_, err := c.Write([]byte(preface +
		"\x00\x00\x06\x04\x00\x00\x00\x00\x00\x00\x04\x7f\xff\xff\xff" + // SETTINGS: largest stream window
		"\x00\x00\x04\x08\x00\x00\x00\x00\x00\x7f\xff\x00\x00" + // WINDOW_UPDATE: the same for the connection
		"\x00\x00\x06\x01\x05\x00\x00\x00\x01\x82\x86\x84\x41\x01a")) // HEADERS: GET http://a/
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-handler:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler is still writing")
	}
	waitOpen(t, s, 0)
}

func waitOpen(t *testing.T, s *Server, n int64) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); s.Counters.Open.Load() != n; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d connections open, want %d", s.Counters.Open.Load(), n)
		}
	}
}

// Peers that send nothing, or stop halfway, must not keep a connection.
func TestSilentPeers(t *testing.T) {
	t.Parallel()
	l := limits
	l.ReadTimeout, l.IdleTimeout = 50*time.Millisecond, 50*time.Millisecond
	s := start(t, ok, l)
	for name, sent := range map[string]string{
		"nothing":            "",
		"half the preface":   preface[:10],
		"the preface":        preface,
		"preface, SETTINGS":  preface + settings,
		"half a frame":       preface + settings + "\x00\x00",
		"an HTTP/1.1 header": "GET / HTTP/1.1\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := dial(t, s)
			if _, err := c.Write([]byte(sent)); err != nil {
				t.Fatal(err)
			}
			closed(t, c)
		})
	}
}

// Stop lets a request in progress finish.
func TestStop(t *testing.T) {
	in, release := make(chan struct{}), make(chan struct{})
	s := start(t, func(w http.ResponseWriter, _ *http.Request) {
		close(in)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}, limits)
	answer := make(chan error, 1)
	go func() {
		r, err := h2c(t).Get("http://" + s.Addr() + "/")
		if err == nil {
			r.Body.Close()
		}
		answer <- err
	}()
	<-in
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background()) }()
	close(release)
	if err := <-answer; err != nil {
		t.Error("request in progress:", err)
	}
	if err := <-stopped; err != nil {
		t.Error("stop:", err)
	}
	select {
	case err := <-s.Failed():
		t.Error("a normal stop is not a failure:", err)
	default:
	}
}

func TestAddressInUse(t *testing.T) {
	s := start(t, ok, limits)
	if _, err := Start(s.Addr(), "", http.HandlerFunc(ok), limits, nil, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("no error")
	}
}

// TS 29.500 §6.10.8.2.
func TestServerHeader(t *testing.T) {
	s := start(t, NewRouter().ServeHTTP, limits)
	r, err := h2c(t).Get("http://" + s.Addr() + "/none")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode < 400 || r.Header.Get("Server") != "NRF-test" {
		t.Error(r.StatusCode, r.Header)
	}
}
