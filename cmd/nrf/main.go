// Command nrf runs the VectorCore NRF.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vectorcore-nrf/internal/config"
	"vectorcore-nrf/internal/disc"
	"vectorcore-nrf/internal/logs"
	"vectorcore-nrf/internal/mgmt"
	"vectorcore-nrf/internal/nfm"
	"vectorcore-nrf/internal/profile"
	"vectorcore-nrf/internal/sbi"
	"vectorcore-nrf/internal/store"
	"vectorcore-nrf/internal/subs"
	"vectorcore-nrf/internal/token"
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

// logEvent writes what happened to an NF. Changes other than of the status can
// come with every heartbeat, so they are only for debugging.
func logEvent(log *slog.Logger, e store.Event) {
	p := e.New
	if p == nil {
		p = e.Old
	}
	log = log.With("nf", p.ID, "type", p.Type)
	switch {
	case e.Kind == store.Registered:
		log.Info("NF registered", "status", p.Status)
		if bad := p.Unreadable(); bad != nil {
			log.Warn("patterns in allowedNfDomains cannot be read: they allow nobody", "patterns", bad)
		}
	case e.Kind == store.Deregistered:
		log.Info("NF deregistered")
	case e.Kind == store.Expired:
		log.Warn("NF removed: no heartbeat")
	case e.Old.Status != e.New.Status:
		log.Warn("NF status changed", "from", e.Old.Status, "to", e.New.Status)
	default:
		log.Debug("NF profile changed")
	}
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
	records := logs.NewRing[logs.Entry](cfg.Log.Recent)
	handlers = append(handlers, logs.Handler(records, options.Level))
	log := slog.New(slog.NewMultiHandler(handlers...))

	var key *token.Key
	if path := *cfg.AccessTokens.KeyFile; path != "" {
		if key, err = token.LoadKey(path); err != nil {
			return fmt.Errorf("access_tokens.key_file: %w", err)
		}
	}

	var secure *sbi.TLS
	var client *tls.Config
	if x := cfg.SBI.TLS; *x.CertFile != "" {
		if secure, err = sbi.LoadTLS(sbi.TLSFiles{Cert: *x.CertFile, Key: *x.KeyFile, CA: *x.CAFile, ClientCerts: *x.ClientCerts,
			Need: map[string]sbi.Need{"none": sbi.NeedNothing, "type": sbi.NeedType, "instance": sbi.NeedInstance}[x.Identity]}); err != nil {
			return fmt.Errorf("sbi.tls: %w", err)
		}
		client = secure.Client
		log.Info("TLS is on", "client_certificates", *x.ClientCerts, "identity", x.Identity, "certificate_expires", secure.Leaf.NotAfter)
		if root, err := url.Parse(cfg.SBI.APIRoot); err == nil {
			if err := secure.Leaf.VerifyHostname(root.Hostname()); err != nil {
				log.Warn("our certificate does not fit sbi.api_root: other NFs will refuse it", "err", err)
			}
		}
		if !*x.ClientCerts {
			log.Warn("NFs need no certificate (sbi.tls.client_certificates): an NF is only who it claims to be")
		}
	}

	started := time.Now()
	n := cfg.NFManagement
	limits := profile.Limits{MaxBytes: int(cfg.SBI.MaxBodyBytes), MaxDepth: n.MaxJSONDepth, MaxServices: n.MaxServices, MaxPatchOps: n.MaxPatchOperations}
	plmns := make([]profile.PLMN, len(n.PLMNs))
	for i, p := range n.PLMNs {
		plmns[i] = profile.PLMN{MCC: p.MCC, MNC: p.MNC}
	}
	seconds := func(d config.Duration) int { return int(time.Duration(d) / time.Second) }
	events := make(chan store.Event, 1000)
	recent := logs.NewRing[mgmt.Event](cfg.Management.RecentEvents)
	x := cfg.Subscriptions
	var instances *store.Store
	manager, err := subs.New(subs.Config{
		APIRoot: cfg.SBI.APIRoot, PLMNs: plmns,
		Validity: time.Duration(x.Validity), MaxSubscriptions: x.Max, MaxBytes: x.MaxBytes, MaxDepth: n.MaxJSONDepth, AllowAll: *x.AllowAll,
		LoadChange: x.LoadChange, Grace: time.Duration(x.RestartGrace),
		Timeout: time.Duration(x.NotifyTimeout), RetryMax: time.Duration(x.RetryMax), PingInterval: time.Duration(x.PingInterval),
		StateFile: cfg.StateFile, InstanceID: strings.ToLower(*cfg.NFInstanceID),
		Find: func(id string) (*profile.Profile, bool) {
			i, ok := instances.Get(id)
			return i.Profile, ok
		},
		TLS: client, Log: log})
	if err != nil {
		return err
	}
	defer manager.Close()
	discovery := disc.New(disc.Config{All: func() []store.Instance { return instances.All() }, PLMNs: plmns,
		Validity: seconds(cfg.Discovery.Validity), Log: log})
	instances = store.New(store.Config{
		Heartbeat: seconds(n.Heartbeat), MinHeartbeat: seconds(n.HeartbeatMin), MaxHeartbeat: seconds(n.HeartbeatMax),
		Margin: time.Duration(n.HeartbeatMargin), RemoveAfter: time.Duration(n.SuspendedRemoval), PLMNs: plmns,
		Profile: limits, MaxInstances: n.MaxInstances, MaxBytes: int(n.MaxAllProfiles),
		OnEvent: func(e store.Event) {
			manager.Event(e)
			discovery.Event(e)
			select {
			case events <- e:
			default: // only a line in the log and in /events is lost; the store must not wait for it
			}
		}})
	defer instances.Close()
	go func() {
		for {
			select {
			case e := <-events:
				logEvent(log, e)
				if x, ok := mgmt.NewEvent(e); ok {
					recent.Add(x)
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	bodies := &sbi.Bodies{Max: cfg.SBI.MaxBodyBytes, MaxTotal: cfg.SBI.MaxAllBodies}
	own, err := token.OwnProfile(manager.InstanceID(), plmns, limits)
	if err != nil {
		return err
	}
	tokens := token.New(token.Config{Key: key, Issuer: manager.InstanceID(), APIRoot: cfg.SBI.APIRoot, Own: own, Validity: time.Duration(cfg.AccessTokens.Validity),
		Get: instances.Get, All: instances.All, Bodies: bodies, Log: log})
	apis := []sbi.API{tokens.Protect(nfm.API(nfm.Config{Store: instances, Subs: manager, Bodies: bodies, Profile: limits, APIRoot: cfg.SBI.APIRoot, Log: log})),
		tokens.Protect(discovery.API())}
	if key != nil {
		apis = append(apis, tokens.API())
		log.Info("access tokens are on", "key", key.ID, "algorithm", token.Algorithm)
	}
	router := sbi.NewRouter(apis...)
	sbiServer, err := sbi.Start(cfg.SBI.Listen, "NRF-"+manager.InstanceID(), router, sbi.Limits{
		MaxConnections: cfg.SBI.MaxConnections, MaxStreams: cfg.SBI.MaxStreams,
		MaxHeaderBytes: cfg.SBI.MaxHeaderBytes, MaxBodyBytes: cfg.SBI.MaxBodyBytes,
		ReadTimeout: time.Duration(cfg.SBI.ReadTimeout), WriteTimeout: time.Duration(cfg.SBI.WriteTimeout),
		IdleTimeout: time.Duration(cfg.SBI.IdleTimeout)}, secure, log)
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
		mgmt.Handler(mgmt.Source{Version: version, BuildDate: buildDate, StartedAt: started, SBI: sbiServer, TLS: secure,
			Store: instances, Subs: manager, Discovery: discovery, Tokens: tokens, Events: recent, Logs: records}),
		mgmt.Limits{ReadTimeout: time.Duration(cfg.Management.ReadTimeout), WriteTimeout: time.Duration(cfg.Management.WriteTimeout),
			IdleTimeout: time.Duration(cfg.Management.IdleTimeout)}, log)
	if err != nil {
		return err
	}
	defer stop("management", mgmtServer.Stop)

	log.Info("nrf started", "version", version, "id", manager.InstanceID(), "sbi", sbiServer.Addr(), "management", mgmtServer.Addr())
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
