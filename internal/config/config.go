// Package config loads and validates the startup configuration (config.yaml).
//
// Only settings that need a restart live here. Runtime settings are stored in
// the database and edited in the admin panel (see internal/settings).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// Config is the full startup configuration.
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Auth     AuthConfig     `yaml:"auth"`
	CDN      CDNConfig      `yaml:"cdn"`
	Database DatabaseConfig `yaml:"database"`
	Cache    CacheConfig    `yaml:"cache"`
	Storage  StorageConfig  `yaml:"storage"`
	SSH      SSHConfig      `yaml:"ssh"`
	Logging  LoggingConfig  `yaml:"logging"`

	// Path is the absolute path of the loaded file. Not read from YAML.
	Path string `yaml:"-"`
}

type ServerConfig struct {
	Listen       string        `yaml:"listen"`
	TLS          TLSConfig     `yaml:"tls"`
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`
	IdleTimeout  time.Duration `yaml:"idle_timeout"`
	BodyLimit    ByteSize      `yaml:"body_limit"`
}

type TLSConfig struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// Enabled reports whether HTTPS is configured.
func (t TLSConfig) Enabled() bool { return t.CertFile != "" && t.KeyFile != "" }

type AuthConfig struct {
	Username string        `yaml:"username"`
	Password string        `yaml:"password"`
	Session  SessionConfig `yaml:"session"`
}

type SessionConfig struct {
	CookieName   string       `yaml:"cookie_name"`
	SecureCookie SecureCookie `yaml:"secure_cookie"`
}

// SecureCookie is "auto", "true" or "false".
type SecureCookie string

const (
	SecureAuto   SecureCookie = "auto"
	SecureAlways SecureCookie = "true"
	SecureNever  SecureCookie = "false"
)

// UnmarshalYAML accepts auto/true/false (unquoted booleans included).
func (s *SecureCookie) UnmarshalYAML(node *yaml.Node) error {
	switch v := SecureCookie(strings.ToLower(strings.TrimSpace(node.Value))); v {
	case SecureAuto, SecureAlways, SecureNever:
		*s = v
		return nil
	default:
		return fmt.Errorf("must be auto, true or false, got %q", node.Value)
	}
}

type CDNConfig struct {
	Enabled       bool     `yaml:"enabled"`
	TrustedRanges []string `yaml:"trusted_ranges"`
	IPHeaders     []string `yaml:"ip_headers"`
	ProtoHeader   string   `yaml:"proto_header"`

	// Prefixes holds the parsed TrustedRanges. Filled by Validate.
	Prefixes []netip.Prefix `yaml:"-"`
}

type DatabaseConfig struct {
	Driver string       `yaml:"driver"`
	SQLite SQLiteConfig `yaml:"sqlite"`
}

type SQLiteConfig struct {
	Path               string        `yaml:"path"`
	BusyTimeout        time.Duration `yaml:"busy_timeout"`
	JournalMode        string        `yaml:"journal_mode"`
	Synchronous        string        `yaml:"synchronous"`
	MaxReadConnections int           `yaml:"max_read_connections"`
}

type CacheConfig struct {
	MaxEntries int `yaml:"max_entries"`
}

type StorageConfig struct {
	FilesDir   string `yaml:"files_dir"`
	TempDir    string `yaml:"temp_dir"`
	BackupsDir string `yaml:"backups_dir"`
}

type SSHConfig struct {
	MaxConnections int `yaml:"max_connections"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Output string `yaml:"output"`
}

// File returns the log file path, or "" when logs go to stdout/stderr.
func (l LoggingConfig) File() string {
	if l.Output == "stdout" || l.Output == "stderr" {
		return ""
	}
	return l.Output
}

// Default returns the configuration used for keys missing from the file.
// Required keys (server.listen, auth.username, auth.password) have no default.
func Default() Config {
	return Config{
		Server: ServerConfig{
			ReadTimeout:  60 * time.Second,
			WriteTimeout: 60 * time.Second,
			IdleTimeout:  120 * time.Second,
			BodyLimit:    2 << 30,
		},
		Auth: AuthConfig{
			Session: SessionConfig{CookieName: "sshcab_session", SecureCookie: SecureAuto},
		},
		CDN: CDNConfig{
			// X-Forwarded-For is read right to left past trusted proxies, so a
			// client cannot spoof it. Single-value headers such as
			// CF-Connecting-IP are trusted as-is and must be opted into.
			IPHeaders:   []string{"X-Forwarded-For"},
			ProtoHeader: "X-Forwarded-Proto",
		},
		Database: DatabaseConfig{
			Driver: "sqlite",
			SQLite: SQLiteConfig{
				Path:               "./data/sshcab.db",
				BusyTimeout:        5 * time.Second,
				JournalMode:        "WAL",
				Synchronous:        "NORMAL",
				MaxReadConnections: 8,
			},
		},
		Cache:   CacheConfig{MaxEntries: 100000},
		Storage: StorageConfig{FilesDir: "./data/files", TempDir: "./data/tmp", BackupsDir: "./data/backups"},
		SSH:     SSHConfig{MaxConnections: 500},
		Logging: LoggingConfig{Level: "info", Output: "./data/sshcab.log"},
	}
}

// Load reads, parses and validates the configuration file at path.
func Load(path string) (*Config, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("config: resolve path %q: %w", path, err)
	}
	data, err := os.ReadFile(abs) //nolint:gosec // the path is the admin's --config flag
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("config: file %s not found (pass --config or copy docs/config.yaml)", abs)
		}
		return nil, fmt.Errorf("config: read %s: %w", abs, err)
	}
	cfg, err := Parse(data, filepath.Dir(abs))
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", abs, err)
	}
	cfg.Path = abs
	return cfg, nil
}

// Parse decodes YAML data and validates it. Relative paths are resolved
// against baseDir.
func Parse(data []byte, baseDir string) (*Config, error) {
	cfg := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if err := cfg.validate(baseDir); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ValidationError lists every problem found in the configuration.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "invalid configuration:\n  - " + strings.Join(e.Problems, "\n  - ")
}

func (c *Config) validate(baseDir string) error {
	var p []string
	add := func(format string, args ...any) { p = append(p, fmt.Sprintf(format, args...)) }

	// server
	if c.Server.Listen == "" {
		add("server.listen is required")
	} else if _, port, err := net.SplitHostPort(c.Server.Listen); err != nil || port == "" {
		add("server.listen must be host:port, got %q", c.Server.Listen)
	}
	if (c.Server.TLS.CertFile == "") != (c.Server.TLS.KeyFile == "") {
		add("server.tls.cert_file and server.tls.key_file must both be set or both be empty")
	}
	if c.Server.TLS.Enabled() {
		c.Server.TLS.CertFile = resolve(baseDir, c.Server.TLS.CertFile)
		c.Server.TLS.KeyFile = resolve(baseDir, c.Server.TLS.KeyFile)
		for name, f := range map[string]string{"cert_file": c.Server.TLS.CertFile, "key_file": c.Server.TLS.KeyFile} {
			if _, err := os.Stat(f); err != nil {
				add("server.tls.%s: %v", name, err)
			}
		}
	}
	for name, d := range map[string]time.Duration{
		"read_timeout": c.Server.ReadTimeout, "write_timeout": c.Server.WriteTimeout, "idle_timeout": c.Server.IdleTimeout,
	} {
		if d <= 0 {
			add("server.%s must be greater than 0", name)
		}
	}
	if c.Server.BodyLimit < 1<<20 {
		add("server.body_limit must be at least 1MiB")
	}
	if int64(c.Server.BodyLimit) > int64(^uint(0)>>1) {
		add("server.body_limit is too large for this platform")
	}

	// auth
	if strings.TrimSpace(c.Auth.Username) == "" {
		add("auth.username is required")
	}
	if c.Auth.Password == "" {
		add("auth.password is required")
	}
	if c.Auth.Session.CookieName == "" || strings.ContainsAny(c.Auth.Session.CookieName, " ;,=\t\r\n") {
		add("auth.session.cookie_name must be a non-empty token without spaces, ';', ',' or '='")
	}

	// cdn
	c.CDN.Prefixes = c.CDN.Prefixes[:0]
	for _, r := range c.CDN.TrustedRanges {
		pfx, err := netip.ParsePrefix(strings.TrimSpace(r))
		if err != nil {
			add("cdn.trusted_ranges: %q is not a valid CIDR range", r)
			continue
		}
		if pfx.Bits() == 0 {
			add("cdn.trusted_ranges: %q trusts every address, so any client could set its own IP; list the proxy's ranges", r)
			continue
		}
		c.CDN.Prefixes = append(c.CDN.Prefixes, pfx.Masked())
	}
	if c.CDN.Enabled {
		if len(c.CDN.TrustedRanges) == 0 {
			add("cdn.trusted_ranges must not be empty when cdn.enabled is true")
		}
		if len(c.CDN.IPHeaders) == 0 {
			add("cdn.ip_headers must not be empty when cdn.enabled is true")
		}
	}
	for _, h := range c.CDN.IPHeaders {
		if strings.TrimSpace(h) == "" {
			add("cdn.ip_headers must not contain empty values")
		}
	}

	// database
	if c.Database.Driver != "sqlite" {
		add("database.driver %q is not supported (supported: sqlite)", c.Database.Driver)
	}
	s := &c.Database.SQLite
	if s.Path == "" {
		add("database.sqlite.path is required")
	} else {
		s.Path = resolve(baseDir, s.Path)
		if err := ensureDir(filepath.Dir(s.Path)); err != nil {
			add("database.sqlite.path: %v", err)
		}
	}
	if s.BusyTimeout < 0 {
		add("database.sqlite.busy_timeout must not be negative")
	}
	s.JournalMode = strings.ToUpper(s.JournalMode)
	if s.JournalMode != "WAL" && s.JournalMode != "DELETE" {
		add("database.sqlite.journal_mode must be WAL or DELETE")
	}
	s.Synchronous = strings.ToUpper(s.Synchronous)
	if s.Synchronous != "NORMAL" && s.Synchronous != "FULL" {
		add("database.sqlite.synchronous must be NORMAL or FULL")
	}
	if s.MaxReadConnections < 1 || s.MaxReadConnections > 256 {
		add("database.sqlite.max_read_connections must be between 1 and 256")
	}

	// cache
	if c.Cache.MaxEntries < 1000 {
		add("cache.max_entries must be at least 1000")
	}

	// storage
	for name, dir := range map[string]*string{
		"files_dir": &c.Storage.FilesDir, "temp_dir": &c.Storage.TempDir, "backups_dir": &c.Storage.BackupsDir,
	} {
		if *dir == "" {
			add("storage.%s is required", name)
			continue
		}
		*dir = resolve(baseDir, *dir)
		if err := ensureDir(*dir); err != nil {
			add("storage.%s: %v", name, err)
		}
	}

	// ssh
	if c.SSH.MaxConnections < 1 || c.SSH.MaxConnections > 100000 {
		add("ssh.max_connections must be between 1 and 100000")
	}

	// logging
	switch strings.ToLower(c.Logging.Level) {
	case "debug", "info", "warn", "error":
		c.Logging.Level = strings.ToLower(c.Logging.Level)
	default:
		add("logging.level must be debug, info, warn or error")
	}
	switch c.Logging.Output {
	case "":
		add("logging.output is required (stdout, stderr or a file path)")
	case "stdout", "stderr":
	default:
		c.Logging.Output = resolve(baseDir, c.Logging.Output)
		if err := ensureDir(filepath.Dir(c.Logging.Output)); err != nil {
			add("logging.output: %v", err)
		}
	}

	if len(p) > 0 {
		return &ValidationError{Problems: p}
	}
	return nil
}

func resolve(baseDir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(baseDir, p)
}

// ensureDir creates dir if needed and checks that it is writable.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("cannot create directory %s: %w", dir, err)
	}
	f, err := os.CreateTemp(dir, ".sshcab-write-test-*")
	if err != nil {
		return fmt.Errorf("directory %s is not writable: %w", dir, err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}
