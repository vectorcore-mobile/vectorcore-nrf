// Package sbi is the HTTP/2 server of the service based interface.
package sbi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Limits bounds what the peers can use. Every field is required.
type Limits struct {
	MaxConnections, MaxStreams, MaxHeaderBytes int
	MaxBodyBytes                               int64
	ReadTimeout, WriteTimeout, IdleTimeout     time.Duration
}

// Counters are totals since start, except Open.
type Counters struct {
	Requests atomic.Uint64
	Refused  atomic.Uint64 // connections over the limit
	Open     atomic.Int64  // connections now
}

// Server is a running SBI server.
type Server struct {
	Counters Counters
	http     *http.Server
	addr     string
	failed   chan error
}

// Start listens on addr and serves h, with TLS if t is not nil. name is for the
// Server header.
func Start(addr, name string, h http.Handler, l Limits, t *TLS, log *slog.Logger) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("sbi: %w", err)
	}
	s := &Server{addr: ln.Addr().String(), failed: make(chan error, 1)}
	// TS 29.500 §5.2.1: HTTP/2 "shall be used". Without TLS the client starts with
	// it at once (prior knowledge, RFC 9113 §3.3); HTTP/1.1 is not served.
	var p http.Protocols
	p.SetUnencryptedHTTP2(t == nil)
	p.SetHTTP2(t != nil)
	if t != nil {
		h = t.identify(h)
	}
	s.http = &http.Server{
		Handler:   s.count(name, limitBody(h, l.MaxBodyBytes), log),
		Protocols: &p,
		// WriteByteTimeout: a peer that does not read must not hold the connection.
		HTTP2:             &http.HTTP2Config{MaxConcurrentStreams: l.MaxStreams, WriteByteTimeout: l.WriteTimeout},
		MaxHeaderBytes:    l.MaxHeaderBytes,
		ReadHeaderTimeout: l.ReadTimeout,
		ReadTimeout:       l.ReadTimeout,
		WriteTimeout:      l.WriteTimeout,
		IdleTimeout:       l.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	limited := &limitListener{Listener: ln, max: int64(l.MaxConnections), timeout: l.ReadTimeout, c: &s.Counters}
	serve := s.http.Serve
	if t != nil {
		// net/http has a time limit for the handshake, and HTTP/2 for the preface.
		limited.timeout = 0
		s.http.TLSConfig = t.server.Clone()
		serve = func(l net.Listener) error { return s.http.ServeTLS(l, "", "") }
	}
	go func() {
		if err := serve(limited); !errors.Is(err, http.ErrServerClosed) {
			s.failed <- fmt.Errorf("sbi: %w", err)
		}
	}()
	return s, nil
}

// Addr returns the bound address.
func (s *Server) Addr() string { return s.addr }

// Failed gives the error if the server stops by itself.
func (s *Server) Failed() <-chan error { return s.failed }

// Stop takes no new requests and waits for those in progress (GOAWAY, TS 29.500
// §5.2.6). When ctx ends it closes the connections.
func (s *Server) Stop(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if err != nil {
		_ = s.http.Close()
	}
	return err
}

// count counts the requests and logs them at debug level, without the query: it
// can hold subscriber identities.
// count is for every request. TS 29.500 §6.10.8.2: an error answer should have a
// Server header with the type and ID of the NF.
func (s *Server) count(name string, next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Counters.Requests.Add(1)
		w.Header().Set("Server", name)
		log.Debug("sbi request", "from", r.RemoteAddr, "method", r.Method, "path", r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

// limitBody refuses a body that says it is too large with 413 (TS 29.500
// §5.2.7.2), and stops reading any other at the limit with http.MaxBytesError.
func limitBody(next http.Handler, limit int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			WriteProblem(w, Problem{Status: http.StatusRequestEntityTooLarge, Detail: fmt.Sprintf("the limit is %d bytes", limit)})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

// limitListener closes connections over the limit at once, so that the peer
// knows and can try elsewhere.
type limitListener struct {
	net.Listener
	max     int64
	timeout time.Duration // to receive the connection preface, or 0
	c       *Counters
}

func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.c.Open.Add(1) <= l.max {
			x := &conn{Conn: c, open: &l.c.Open}
			if l.timeout > 0 {
				_ = c.SetReadDeadline(time.Now().Add(l.timeout))
				x.preface = prefaceLen
			}
			return x, nil
		}
		l.c.Open.Add(-1)
		l.c.Refused.Add(1)
		_ = c.Close()
	}
}

// prefaceLen is the length of the client's connection preface (RFC 9113 §3.4).
const prefaceLen = len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")

// conn has a read deadline until the preface is there: net/http (Go 1.26) waits
// for it without one, and a silent peer would keep its place for ever. After
// that the timeouts of the HTTP/2 server apply.
type conn struct {
	net.Conn
	once    sync.Once
	open    *atomic.Int64
	preface int // bytes still to come; used only by the one reader
}

func (c *conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.preface > 0 {
		if c.preface -= n; c.preface <= 0 {
			_ = c.SetReadDeadline(time.Time{})
		}
	}
	return n, err
}

func (c *conn) Close() error {
	c.once.Do(func() { c.open.Add(-1) })
	return c.Conn.Close()
}
