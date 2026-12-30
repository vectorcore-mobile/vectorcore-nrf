// Package mgmt is the management server, on its own port: a read-only API under
// /api/v1 and Prometheus text at /metrics.
package mgmt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// BasePath is the API prefix.
const BasePath = "/api/v1"

// Limits bounds HTTP clients. Every field is required.
type Limits struct {
	ReadTimeout, WriteTimeout, IdleTimeout time.Duration
}

// Handler serves the API and the metrics.
func Handler(s Source) http.Handler {
	mux := http.NewServeMux()
	cfg := huma.DefaultConfig("VectorCore NRF", s.Version)
	cfg.OpenAPIPath = BasePath + "/openapi"
	cfg.SchemasPath = BasePath + "/schemas"
	// The docs page loads scripts from a CDN; isolated networks have none.
	cfg.DocsPath = ""
	api := humago.New(mux, cfg)
	s.register(api)
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		s.metrics(w)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

// Server is a running management server.
type Server struct {
	http   *http.Server
	addr   string
	failed chan error
}

// Start listens on addr and serves h.
func Start(addr string, h http.Handler, l Limits, log *slog.Logger) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("management: %w", err)
	}
	s := &Server{addr: ln.Addr().String(), failed: make(chan error, 1), http: &http.Server{Handler: h,
		ReadTimeout: l.ReadTimeout, WriteTimeout: l.WriteTimeout, IdleTimeout: l.IdleTimeout,
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}}
	go func() {
		if err := s.http.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			s.failed <- fmt.Errorf("management: %w", err)
		}
	}()
	return s, nil
}

// Addr returns the bound address.
func (s *Server) Addr() string { return s.addr }

// Failed gives the error if the server stops by itself.
func (s *Server) Failed() <-chan error { return s.failed }

// Stop shuts the server down; when ctx ends it closes the connections.
func (s *Server) Stop(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if err != nil {
		_ = s.http.Close()
	}
	return err
}
