// Package mgmt is the management server, on its own port: a read-only API under
// /api/v1 and Prometheus text at /metrics.
package mgmt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"vectorcore-nrf/internal/sbi"
)

// BasePath is the API prefix.
const BasePath = "/api/v1"

// Limits bounds HTTP clients. Every field is required.
type Limits struct {
	ReadTimeout, WriteTimeout, IdleTimeout time.Duration
}

// Source is what the management server shows.
type Source struct {
	Version, BuildDate string
	StartedAt          time.Time
	SBI                *sbi.Server
}

// Health is the answer of /health.
type Health struct {
	Status string `json:"status" enum:"ok"`
}

// Status is the state of the NRF. Counters are totals since start.
type Status struct {
	Version   string    `json:"version"`
	BuildDate string    `json:"build_date"`
	StartedAt time.Time `json:"started_at"`
	SBI       SBIStatus `json:"sbi"`
}

// SBIStatus is the state of the service based interface.
type SBIStatus struct {
	Listen             string `json:"listen"`
	Requests           uint64 `json:"requests" doc:"Requests received."`
	ConnectionsOpen    int64  `json:"connections_open"`
	ConnectionsRefused uint64 `json:"connections_refused" doc:"Connections closed because of sbi.max_connections."`
}

func (s Source) status() Status {
	c := &s.SBI.Counters
	return Status{s.Version, s.BuildDate, s.StartedAt,
		SBIStatus{s.SBI.Addr(), c.Requests.Load(), c.Open.Load(), c.Refused.Load()}}
}

func (s Source) metrics(w io.Writer) {
	st := s.status()
	one := func(name, kind, help, labels string, v any) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s%s %v\n", name, help, name, kind, name, labels, v)
	}
	one("nrf_build_info", "gauge", "Build information.", fmt.Sprintf("{version=%q}", st.Version), 1)
	one("nrf_sbi_requests_total", "counter", "Requests received.", "", st.SBI.Requests)
	one("nrf_sbi_connections_open", "gauge", "Open connections.", "", st.SBI.ConnectionsOpen)
	one("nrf_sbi_connections_refused_total", "counter", "Connections over the limit.", "", st.SBI.ConnectionsRefused)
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
	huma.Get(api, BasePath+"/health", func(context.Context, *struct{}) (*struct{ Body Health }, error) {
		return &struct{ Body Health }{Health{"ok"}}, nil
	})
	huma.Get(api, BasePath+"/status", func(context.Context, *struct{}) (*struct{ Body Status }, error) {
		return &struct{ Body Status }{s.status()}, nil
	})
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
