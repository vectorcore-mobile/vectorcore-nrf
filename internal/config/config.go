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
	"os"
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
	Log             Log        `yaml:"log"`
	ShutdownTimeout Duration   `yaml:"shutdown_timeout"`
	SBI             SBI        `yaml:"sbi"`
	Management      Management `yaml:"management"`
}

// Log is the "log" section.
type Log struct {
	Level string  `yaml:"level"`
	File  *string `yaml:"file"` // "" for standard error
}

// SBI is the "sbi" section: the server the other NFs use.
type SBI struct {
	Listen         string   `yaml:"listen"`
	MaxConnections int      `yaml:"max_connections"`
	MaxStreams     int      `yaml:"max_streams"`
	MaxHeaderBytes int      `yaml:"max_header_bytes"`
	MaxBodyBytes   int64    `yaml:"max_body_bytes"`
	ReadTimeout    Duration `yaml:"read_timeout"`
	WriteTimeout   Duration `yaml:"write_timeout"`
	IdleTimeout    Duration `yaml:"idle_timeout"`
}

// Management is the "management" section: the server for the operator.
type Management struct {
	Listen       string   `yaml:"listen"`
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
	maxTimeout     = Duration(24 * time.Hour)
)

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

	listen("sbi.listen", c.SBI.Listen)
	number("sbi.max_connections", int64(c.SBI.MaxConnections), 1, maxConnections)
	number("sbi.max_streams", int64(c.SBI.MaxStreams), 1, maxStreams)
	number("sbi.max_header_bytes", int64(c.SBI.MaxHeaderBytes), 4096, maxHeaderBytes)
	number("sbi.max_body_bytes", c.SBI.MaxBodyBytes, 1024, maxBodyBytes)
	timeout("sbi.read_timeout", c.SBI.ReadTimeout)
	timeout("sbi.write_timeout", c.SBI.WriteTimeout)
	timeout("sbi.idle_timeout", c.SBI.IdleTimeout)

	listen("management.listen", c.Management.Listen)
	timeout("management.read_timeout", c.Management.ReadTimeout)
	timeout("management.write_timeout", c.Management.WriteTimeout)
	timeout("management.idle_timeout", c.Management.IdleTimeout)
	return errors.Join(errs...)
}
