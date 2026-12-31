// Package config reads the configuration file. Unknown and missing settings are
// errors: there are no hidden defaults.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Duration reads values such as "30s".
type Duration time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = Duration(v)
	return nil
}

// Config is the configuration file.
type Config struct {
	Log             Log           `yaml:"log"`
	NFInstanceID    *string       `yaml:"nf_instance_id"` // "": made once and kept in the state file
	StateFile       string        `yaml:"state_file"`
	ShutdownTimeout Duration      `yaml:"shutdown_timeout"`
	SBI             SBI           `yaml:"sbi"`
	NFManagement    NFManagement  `yaml:"nf_management"`
	Discovery       Discovery     `yaml:"discovery"`
	Subscriptions   Subscriptions `yaml:"subscriptions"`
	AccessTokens    AccessTokens  `yaml:"access_tokens"`
	Management      Management    `yaml:"management"`
}

// Log is the "log" section.
type Log struct {
	Level  string  `yaml:"level"`
	File   *string `yaml:"file"` // "" for standard error
	Recent int     `yaml:"recent"`
}

// SBI is the "sbi" section: the server the other NFs use.
type SBI struct {
	Listen         string   `yaml:"listen"`
	APIRoot        string   `yaml:"api_root"`
	MaxConnections int      `yaml:"max_connections"`
	MaxStreams     int      `yaml:"max_streams"`
	MaxHeaderBytes int      `yaml:"max_header_bytes"`
	MaxBodyBytes   int64    `yaml:"max_body_bytes"`
	MaxAllBodies   int64    `yaml:"max_all_bodies_bytes"`
	ReadTimeout    Duration `yaml:"read_timeout"`
	WriteTimeout   Duration `yaml:"write_timeout"`
	IdleTimeout    Duration `yaml:"idle_timeout"`
	TLS            TLS      `yaml:"tls"`
}

// TLS is the "sbi.tls" section.
type TLS struct {
	CertFile    *string `yaml:"cert_file"` // "" for no TLS
	KeyFile     *string `yaml:"key_file"`
	CAFile      *string `yaml:"ca_file"`
	ClientCerts *bool   `yaml:"client_certificates"`
	Identity    string  `yaml:"identity"`
}

// NFManagement is the "nf_management" section: the registered NFs.
type NFManagement struct {
	PLMNs              []PLMN   `yaml:"plmns"`
	Heartbeat          Duration `yaml:"heartbeat"`
	HeartbeatMin       Duration `yaml:"heartbeat_min"`
	HeartbeatMax       Duration `yaml:"heartbeat_max"`
	HeartbeatMargin    Duration `yaml:"heartbeat_margin"`
	SuspendedRemoval   Duration `yaml:"suspended_removal"`
	MaxInstances       int      `yaml:"max_instances"`
	MaxAllProfiles     int64    `yaml:"max_all_profiles_bytes"`
	MaxServices        int      `yaml:"max_services"`
	MaxPatchOperations int      `yaml:"max_patch_operations"`
	MaxJSONDepth       int      `yaml:"max_json_depth"`
}

// Discovery is the "discovery" section.
type Discovery struct {
	Validity Duration `yaml:"validity"`
}

// Subscriptions is the "subscriptions" section.
type Subscriptions struct {
	Validity      Duration `yaml:"validity"`
	RestartGrace  Duration `yaml:"restart_grace"`
	LoadChange    int      `yaml:"load_change"`
	AllowAll      *bool    `yaml:"allow_all"`
	Max           int      `yaml:"max"`
	MaxBytes      int      `yaml:"max_bytes"`
	NotifyTimeout Duration `yaml:"notify_timeout"`
	RetryMax      Duration `yaml:"retry_max"`
	PingInterval  Duration `yaml:"ping_interval"`
}

// AccessTokens is the "access_tokens" section.
type AccessTokens struct {
	KeyFile  *string  `yaml:"key_file"` // "" for no tokens
	Validity Duration `yaml:"validity"`
}

// PLMN is one PLMN of the network.
type PLMN struct {
	MCC string `yaml:"mcc"`
	MNC string `yaml:"mnc"`
}

// Management is the "management" section: the server for the operator.
type Management struct {
	Listen       string   `yaml:"listen"`
	RecentEvents int      `yaml:"recent_events"`
	ReadTimeout  Duration `yaml:"read_timeout"`
	WriteTimeout Duration `yaml:"write_timeout"`
	IdleTimeout  Duration `yaml:"idle_timeout"`
}

// Upper bounds, against typing errors. Local choices.
const (
	maxConnections = 100_000
	maxStreams     = 10_000
	maxHeaderBytes = 1 << 20
	maxBodyBytes   = 64 << 20
	maxTotalBytes  = 16 << 30
	maxInstances   = 100_000
	maxPLMNs       = 100
	maxTimeout     = Duration(24 * time.Hour)
)

// NfInstanceId, TS 29.571 §5.3.2.
var uuid4 = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-4[0-9A-Fa-f]{3}-[89ABab][0-9A-Fa-f]{3}-[0-9A-Fa-f]{12}$`)

// TS 29.571 §5.4.2.
var mcc, mnc = regexp.MustCompile(`^[0-9]{3}$`), regexp.MustCompile(`^[0-9]{2,3}$`)

// Load reads and checks the file at path.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse reads and checks a configuration.
func Parse(b []byte) (*Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	c := new(Config)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	// A second document would otherwise be ignored without a word.
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errors.New("only one YAML document is allowed")
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// LevelValue returns the level of a checked section.
func (l Log) LevelValue() slog.Level {
	return map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}[l.Level]
}

func (c *Config) validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	number := func(name string, v, lo, hi int64) {
		if v < lo || v > hi {
			add("%s must be %d-%d", name, lo, hi)
		}
	}
	timeout := func(name string, d Duration) {
		if d <= 0 || d > maxTimeout {
			add("%s must be more than 0 and at most %s", name, time.Duration(maxTimeout))
		}
	}
	listen := func(name, v string) {
		if a, err := netip.ParseAddrPort(v); err != nil {
			add("%s: %w", name, err)
		} else if a.Port() == 0 {
			add("%s: port 0 is not allowed", name)
		}
	}

	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		add("log.level must be debug, info, warn or error")
	}
	if c.Log.File == nil {
		add(`log.file must be a path, or "" for none`)
	}
	timeout("shutdown_timeout", c.ShutdownTimeout)
	if c.NFInstanceID == nil || *c.NFInstanceID != "" && !uuid4.MatchString(*c.NFInstanceID) {
		add(`nf_instance_id must be a UUID version 4, or "" to have one made`)
	}
	if c.StateFile == "" {
		add("state_file must be a path")
	}

	listen("sbi.listen", c.SBI.Listen)
	// TS 29.501 §4.4.1. A prefix would need a proxy that removes it.
	if u, err := url.Parse(c.SBI.APIRoot); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		c.SBI.APIRoot != u.Scheme+"://"+u.Host {
		add("sbi.api_root must be http:// or https:// with a host and nothing behind it")
	}
	number("sbi.max_connections", int64(c.SBI.MaxConnections), 1, maxConnections)
	number("sbi.max_streams", int64(c.SBI.MaxStreams), 1, maxStreams)
	number("sbi.max_header_bytes", int64(c.SBI.MaxHeaderBytes), 4096, maxHeaderBytes)
	number("sbi.max_body_bytes", c.SBI.MaxBodyBytes, 1024, maxBodyBytes)
	number("sbi.max_all_bodies_bytes", c.SBI.MaxAllBodies, max(1, c.SBI.MaxBodyBytes), maxTotalBytes)
	timeout("sbi.read_timeout", c.SBI.ReadTimeout)
	timeout("sbi.write_timeout", c.SBI.WriteTimeout)
	timeout("sbi.idle_timeout", c.SBI.IdleTimeout)
	switch t := c.SBI.TLS; {
	case t.CertFile == nil || t.KeyFile == nil || t.CAFile == nil || t.ClientCerts == nil || t.Identity == "":
		add(`sbi.tls needs cert_file, key_file, ca_file ("" for no TLS), client_certificates (true or false) and identity`)
	case t.Identity != "instance" && t.Identity != "type" && t.Identity != "none":
		add("sbi.tls.identity must be instance, type or none")
	case *t.CertFile == "" && *t.KeyFile == "" && *t.CAFile == "":
	case *t.CertFile == "" || *t.KeyFile == "" || *t.CAFile == "":
		add("sbi.tls needs all of cert_file, key_file and ca_file, or none")
	case !strings.HasPrefix(c.SBI.APIRoot, "https://"):
		add("sbi.api_root must be https:// with sbi.tls")
	}

	n := c.NFManagement
	if len(n.PLMNs) < 1 || len(n.PLMNs) > maxPLMNs {
		add("nf_management.plmns must have 1-%d entries", maxPLMNs)
	}
	for _, p := range n.PLMNs {
		if !mcc.MatchString(p.MCC) || !mnc.MatchString(p.MNC) {
			add("nf_management.plmns: mcc must have 3 digits and mnc 2 or 3, in quotes")
		}
	}
	for _, x := range []struct {
		name string
		d    Duration
	}{{"heartbeat", n.Heartbeat}, {"heartbeat_min", n.HeartbeatMin}, {"heartbeat_max", n.HeartbeatMax}} {
		timeout("nf_management."+x.name, x.d)
		if time.Duration(x.d)%time.Second != 0 {
			add("nf_management.%s must be whole seconds", x.name)
		}
	}
	if n.Heartbeat < n.HeartbeatMin || n.Heartbeat > n.HeartbeatMax {
		add("nf_management.heartbeat must be from heartbeat_min to heartbeat_max")
	}
	timeout("nf_management.heartbeat_margin", n.HeartbeatMargin)
	timeout("nf_management.suspended_removal", n.SuspendedRemoval)
	number("nf_management.max_instances", int64(n.MaxInstances), 1, maxInstances)
	number("nf_management.max_all_profiles_bytes", n.MaxAllProfiles, max(1, c.SBI.MaxBodyBytes), maxTotalBytes)
	number("nf_management.max_services", int64(n.MaxServices), 1, 1000)
	number("nf_management.max_patch_operations", int64(n.MaxPatchOperations), 1, 1000)
	number("nf_management.max_json_depth", int64(n.MaxJSONDepth), 10, 100)

	// In whole seconds, and never 0: an Open5GS NF then stops (assert in
	// ogs_nnrf_disc_handle_nf_discover_search_result, lib/sbi/nnrf-handler.c, 157f611).
	timeout("discovery.validity", c.Discovery.Validity)
	if c.Discovery.Validity%Duration(time.Second) != 0 {
		add("discovery.validity must be whole seconds")
	}
	s := c.Subscriptions
	timeout("subscriptions.validity", s.Validity)
	if s.Validity > 0 && s.Validity < Duration(time.Minute) {
		add("subscriptions.validity must be at least 1m")
	}
	timeout("subscriptions.restart_grace", s.RestartGrace)
	number("subscriptions.load_change", int64(s.LoadChange), 1, 100)
	if s.AllowAll == nil {
		add("subscriptions.allow_all must be true or false")
	}
	number("subscriptions.max", int64(s.Max), 1, 1_000_000)
	number("subscriptions.max_bytes", int64(s.MaxBytes), 1024, 1<<20)
	timeout("subscriptions.notify_timeout", s.NotifyTimeout)
	timeout("subscriptions.retry_max", s.RetryMax)
	timeout("subscriptions.ping_interval", s.PingInterval)
	if s.RetryMax > 0 && s.RetryMax < Duration(time.Second) {
		add("subscriptions.retry_max must be at least 1s")
	}
	if s.PingInterval < Duration(time.Minute) { // TS 29.500 §5.2.6
		add("subscriptions.ping_interval must be at least 60s")
	}

	if c.AccessTokens.KeyFile == nil {
		add(`access_tokens.key_file must be a path, or "" for no access tokens`)
	}
	timeout("access_tokens.validity", c.AccessTokens.Validity)
	if v := c.AccessTokens.Validity; v > 0 && v < Duration(time.Minute) || v%Duration(time.Second) != 0 {
		add("access_tokens.validity must be at least 1m, in whole seconds")
	}

	listen("management.listen", c.Management.Listen)
	number("log.recent", int64(c.Log.Recent), 1, 1000)
	number("management.recent_events", int64(c.Management.RecentEvents), 1, 10000)
	timeout("management.read_timeout", c.Management.ReadTimeout)
	timeout("management.write_timeout", c.Management.WriteTimeout)
	timeout("management.idle_timeout", c.Management.IdleTimeout)
	return errors.Join(errs...)
}
