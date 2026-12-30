// Command nrf runs the VectorCore NRF.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"vectorcore-nrf/internal/config"
	"vectorcore-nrf/internal/mgmt"
	"vectorcore-nrf/internal/sbi"
)

var (
	version   = "dev"
	buildDate = "unknown"
)

func main() {
	path := flag.String("c", "", "configuration file")
	debug := flag.Bool("d", false, "log to the console as well")
	showVersion := flag.Bool("v", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("nrf %s (built %s)\n", version, buildDate)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *path, *debug); err != nil {
		fmt.Fprintln(os.Stderr, "nrf:", err)
		os.Exit(1)
	}
}

// openLog opens the log file for appending, and makes its directory if needed.
func openLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("log.file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640)
	if err != nil {
		return nil, fmt.Errorf("log.file: %w", err)
	}
	return f, nil
}

// run serves until ctx ends or a server fails.
func run(ctx context.Context, path string, debug bool) error {
	if path == "" {
		return errors.New("-c: a configuration file is required")
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	options := &slog.HandlerOptions{Level: cfg.Log.LevelValue()}
	var handlers []slog.Handler
	if *cfg.Log.File != "" {
		f, err := openLog(*cfg.Log.File)
		if err != nil {
			return err
		}
		defer f.Close()
		handlers = append(handlers, slog.NewJSONHandler(f, options))
	}
	if debug || *cfg.Log.File == "" {
		handlers = append(handlers, slog.NewTextHandler(os.Stderr, options))
	}
	log := slog.New(slog.NewMultiHandler(handlers...))

	started := time.Now()
	// No API is built yet: every request gets 400 INVALID_API.
	sbiServer, err := sbi.Start(cfg.SBI.Listen, sbi.NewRouter(), sbi.Limits{
		MaxConnections: cfg.SBI.MaxConnections, MaxStreams: cfg.SBI.MaxStreams,
		MaxHeaderBytes: cfg.SBI.MaxHeaderBytes, MaxBodyBytes: cfg.SBI.MaxBodyBytes,
		ReadTimeout: time.Duration(cfg.SBI.ReadTimeout), WriteTimeout: time.Duration(cfg.SBI.WriteTimeout),
		IdleTimeout: time.Duration(cfg.SBI.IdleTimeout)}, log)
	if err != nil {
		return err
	}
	stop := func(name string, f func(context.Context) error) {
		c, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.ShutdownTimeout))
		defer cancel()
		if err := f(c); err != nil {
			log.Warn("requests were cut off at the stop", "server", name, "err", err)
		}
	}
	defer stop("sbi", sbiServer.Stop)
	mgmtServer, err := mgmt.Start(cfg.Management.Listen,
		mgmt.Handler(mgmt.Source{Version: version, BuildDate: buildDate, StartedAt: started, SBI: sbiServer}),
		mgmt.Limits{ReadTimeout: time.Duration(cfg.Management.ReadTimeout), WriteTimeout: time.Duration(cfg.Management.WriteTimeout),
			IdleTimeout: time.Duration(cfg.Management.IdleTimeout)}, log)
	if err != nil {
		return err
	}
	defer stop("management", mgmtServer.Stop)

	log.Info("nrf started", "version", version, "sbi", sbiServer.Addr(), "management", mgmtServer.Addr())
	select {
	case <-ctx.Done():
		log.Info("nrf stopping")
		return nil
	case err = <-sbiServer.Failed():
	case err = <-mgmtServer.Failed():
	}
	log.Error("nrf stopping", "err", err)
	return err
}
