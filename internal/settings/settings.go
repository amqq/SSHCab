// Package settings manages runtime settings edited in the admin panel.
//
// Settings are stored in the database as one JSON value per key, kept in
// memory, and applied immediately after saving. Work that is already running
// keeps the values it started with because callers take a copy with Get.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
)

// Host key checking modes.
const (
	HostKeyTOFU     = "trust-on-first-use"
	HostKeyDisabled = "disabled"
)

// On-error behaviours.
const (
	OnErrorContinue = "continue"
	OnErrorStop     = "stop"
)

// Settings holds every panel setting. JSON names are the database keys.
type Settings struct {
	// General
	DefaultGroupName string `json:"default_group_name"`

	// SSH defaults
	DefaultSSHPort       int      `json:"default_ssh_port"`
	DefaultSSHUsername   string   `json:"default_ssh_username"`
	DefaultSSHPassword   string   `json:"default_ssh_password"`
	DefaultPrivateKey    string   `json:"default_private_key"`
	DefaultKeyPassphrase string   `json:"default_key_passphrase"`
	ConnectTimeout       Duration `json:"connect_timeout"`
	KeepaliveInterval    Duration `json:"keepalive_interval"`
	HostKeyChecking      string   `json:"host_key_checking"`
	IPInfoCommand        string   `json:"ip_info_command"`

	// Processes
	DefaultConcurrency      int      `json:"default_concurrency"`
	MaxConcurrency          int      `json:"max_concurrency"`
	DefaultOnError          string   `json:"default_on_error"`
	StepTimeout             Duration `json:"step_timeout"`
	ScriptInactivityTimeout Duration `json:"script_inactivity_timeout"`
	OutputLimit             Size     `json:"output_limit"`

	// File transfer
	HTTPDownloadTimeout Duration `json:"http_download_timeout"`
	HTTPDownloadMaxSize Size     `json:"http_download_max_size"`

	// Monitoring
	MonitoringInterval Duration `json:"monitoring_interval"`
	DashboardInterval  Duration `json:"dashboard_interval"`

	// Terminal
	TerminalIdleTimeout Duration `json:"terminal_idle_timeout"`
	TerminalScrollback  int      `json:"terminal_scrollback"`
	ClusterMaxServers   int      `json:"cluster_max_servers"`

	// Security
	SessionLifetime      Duration `json:"session_lifetime"`
	FailedRequestsLimit  int      `json:"failed_requests_limit"`
	FailedRequestsWindow Duration `json:"failed_requests_window"`
	BlockDuration        Duration `json:"block_duration"`

	// History
	HistoryRetentionDays int `json:"history_retention_days"`

	// Telegram bot
	TelegramBotToken       string `json:"telegram_bot_token"`
	TelegramAllowedUsers   string `json:"telegram_allowed_users"` // Telegram user IDs, comma separated
	TelegramNotify         string `json:"telegram_notify"`        // all | failed | off
	TelegramNotifySecurity bool   `json:"telegram_notify_security"`
	TelegramPanelURL       string `json:"telegram_panel_url"`
}

// Telegram notification modes.
const (
	NotifyAll    = "all"
	NotifyFailed = "failed"
	NotifyOff    = "off"
)

const maxTelegramUsers = 50

var telegramTokenRE = regexp.MustCompile(`^[0-9]{5,16}:[A-Za-z0-9_-]{30,64}$`)

// TelegramUsers returns the allowed Telegram user IDs. Invalid entries are
// skipped (Validate rejects them).
func (s Settings) TelegramUsers() []int64 {
	ids, _ := parseUserIDs(s.TelegramAllowedUsers)
	return ids
}

func parseUserIDs(v string) ([]int64, error) {
	var ids []int64
	seen := map[int64]bool{}
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == ';' }) {
		id, err := strconv.ParseInt(f, 10, 64)
		if err != nil || id <= 0 {
			return ids, fmt.Errorf("%q is not a Telegram user ID (a positive number)", f)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Defaults returns the built-in default settings.
func Defaults() Settings {
	return Settings{
		DefaultGroupName:        "default",
		DefaultSSHPort:          22,
		DefaultSSHUsername:      "root",
		ConnectTimeout:          Duration(10 * time.Second),
		KeepaliveInterval:       Duration(30 * time.Second),
		HostKeyChecking:         HostKeyTOFU,
		IPInfoCommand:           "curl -s ipinfo.io/json",
		DefaultConcurrency:      10,
		MaxConcurrency:          100,
		DefaultOnError:          OnErrorContinue,
		StepTimeout:             0,
		ScriptInactivityTimeout: Duration(10 * time.Minute),
		OutputLimit:             1 << 20,
		HTTPDownloadTimeout:     Duration(10 * time.Minute),
		HTTPDownloadMaxSize:     2 << 30,
		MonitoringInterval:      Duration(5 * time.Second),
		DashboardInterval:       Duration(5 * time.Second),
		TerminalIdleTimeout:     Duration(30 * time.Minute),
		TerminalScrollback:      5000,
		ClusterMaxServers:       50,
		SessionLifetime:         Duration(24 * time.Hour),
		FailedRequestsLimit:     5,
		FailedRequestsWindow:    Duration(time.Minute),
		BlockDuration:           Duration(15 * time.Minute),
		HistoryRetentionDays:    0,
		TelegramNotify:          NotifyFailed,
		TelegramNotifySecurity:  true,
	}
}

// ValidationError maps setting keys to problems.
type ValidationError struct{ Fields map[string]string }

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+e.Fields[k])
	}
	return "invalid settings: " + strings.Join(parts, "; ")
}

// Validate checks every field. maxConnections is ssh.max_connections from config.yaml.
func (s *Settings) Validate(maxConnections int) error {
	f := map[string]string{}
	str := func(key, v string, minLen, maxLen int) {
		if n := len(strings.TrimSpace(v)); n < minLen || len(v) > maxLen {
			f[key] = fmt.Sprintf("must be %d-%d characters", minLen, maxLen)
		}
	}
	intRange := func(key string, v, lo, hi int) {
		if v < lo || v > hi {
			f[key] = fmt.Sprintf("must be between %d and %d", lo, hi)
		}
	}
	durRange := func(key string, d Duration, lo, hi time.Duration, allowZero bool) {
		if allowZero && d == 0 {
			return
		}
		if d.D() < lo || d.D() > hi {
			msg := fmt.Sprintf("must be between %s and %s", formatDuration(lo), formatDuration(hi))
			if allowZero {
				msg = "must be 0 (off) or between " + formatDuration(lo) + " and " + formatDuration(hi)
			}
			f[key] = msg
		}
	}
	sizeRange := func(key string, v Size, lo, hi int64) {
		if int64(v) < lo || int64(v) > hi {
			f[key] = fmt.Sprintf("must be between %s and %s", Size(lo).str(), Size(hi).str())
		}
	}

	str("default_group_name", s.DefaultGroupName, 1, 64)
	intRange("default_ssh_port", s.DefaultSSHPort, 1, 65535)
	str("default_ssh_username", s.DefaultSSHUsername, 1, 64)
	if len(s.DefaultSSHPassword) > 1024 {
		f["default_ssh_password"] = "must be at most 1024 characters"
	}
	if s.DefaultPrivateKey != "" {
		if _, err := sshx.ParseSigner(s.DefaultPrivateKey, s.DefaultKeyPassphrase); err != nil {
			if errors.Is(err, sshx.ErrPassphraseRequired) {
				f["default_key_passphrase"] = err.Error()
			} else {
				f["default_private_key"] = err.Error()
			}
		}
	}
	durRange("connect_timeout", s.ConnectTimeout, time.Second, 2*time.Minute, false)
	durRange("keepalive_interval", s.KeepaliveInterval, 5*time.Second, 10*time.Minute, true)
	if s.HostKeyChecking != HostKeyTOFU && s.HostKeyChecking != HostKeyDisabled {
		f["host_key_checking"] = "must be " + HostKeyTOFU + " or " + HostKeyDisabled
	}
	str("ip_info_command", s.IPInfoCommand, 1, 1024)

	intRange("max_concurrency", s.MaxConcurrency, 1, maxConnections)
	if s.MaxConcurrency >= 1 {
		intRange("default_concurrency", s.DefaultConcurrency, 1, s.MaxConcurrency)
	}
	if s.DefaultOnError != OnErrorContinue && s.DefaultOnError != OnErrorStop {
		f["default_on_error"] = "must be continue or stop"
	}
	durRange("step_timeout", s.StepTimeout, time.Second, 24*time.Hour, true)
	durRange("script_inactivity_timeout", s.ScriptInactivityTimeout, 10*time.Second, 24*time.Hour, true)
	sizeRange("output_limit", s.OutputLimit, 64<<10, 64<<20)

	durRange("http_download_timeout", s.HTTPDownloadTimeout, 10*time.Second, 24*time.Hour, false)
	sizeRange("http_download_max_size", s.HTTPDownloadMaxSize, 1<<20, 100<<30)

	durRange("monitoring_interval", s.MonitoringInterval, 2*time.Second, 5*time.Minute, false)
	durRange("dashboard_interval", s.DashboardInterval, 2*time.Second, 5*time.Minute, false)

	durRange("terminal_idle_timeout", s.TerminalIdleTimeout, time.Minute, 24*time.Hour, true)
	intRange("terminal_scrollback", s.TerminalScrollback, 100, 100000)
	intRange("cluster_max_servers", s.ClusterMaxServers, 1, min(500, maxConnections))

	durRange("session_lifetime", s.SessionLifetime, 5*time.Minute, 720*time.Hour, false)
	intRange("failed_requests_limit", s.FailedRequestsLimit, 1, 1000)
	durRange("failed_requests_window", s.FailedRequestsWindow, 10*time.Second, 24*time.Hour, false)
	durRange("block_duration", s.BlockDuration, time.Minute, 720*time.Hour, false)

	if s.HistoryRetentionDays != 0 {
		intRange("history_retention_days", s.HistoryRetentionDays, 1, 3650)
	}

	if s.TelegramBotToken != "" && !telegramTokenRE.MatchString(s.TelegramBotToken) {
		f["telegram_bot_token"] = "must be a bot token from @BotFather, like 123456789:AA…"
	}
	if ids, err := parseUserIDs(s.TelegramAllowedUsers); err != nil {
		f["telegram_allowed_users"] = err.Error()
	} else if len(ids) > maxTelegramUsers {
		f["telegram_allowed_users"] = fmt.Sprintf("at most %d users", maxTelegramUsers)
	}
	if s.TelegramNotify != NotifyAll && s.TelegramNotify != NotifyFailed && s.TelegramNotify != NotifyOff {
		f["telegram_notify"] = "must be all, failed or off"
	}
	if s.TelegramPanelURL != "" {
		u, err := url.Parse(s.TelegramPanelURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s.TelegramPanelURL) > 512 {
			f["telegram_panel_url"] = "must be an http:// or https:// address, like https://sshcab.example.com"
		}
	}

	if len(f) > 0 {
		return &ValidationError{Fields: f}
	}
	return nil
}

func (s Size) str() string { b, _ := s.MarshalJSON(); return strings.Trim(string(b), `"`) }

// Service loads, caches and updates settings.
type Service struct {
	settings store.SettingRepo
	groups   store.GroupRepo
	maxConns int
	log      *slog.Logger

	mu  sync.Mutex // serialises updates
	cur atomic.Pointer[Settings]
}

// NewService loads settings from the database, filling missing keys with
// defaults. Stored values that are no longer valid (for example after
// ssh.max_connections was lowered) are reset to defaults with a warning.
func NewService(ctx context.Context, st store.Store, maxConnections int, log *slog.Logger) (*Service, error) {
	svc := &Service{settings: st.Settings(), groups: st.Groups(), maxConns: maxConnections, log: log}

	stored, err := svc.settings.All(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: load: %w", err)
	}
	s := Defaults()
	base, _ := toMap(s)
	for k, v := range stored {
		if _, ok := base[k]; ok {
			base[k] = json.RawMessage(v)
		}
	}
	if err := fromMap(base, &s); err != nil {
		log.Warn("stored settings could not be decoded, using defaults", "error", err)
		s = Defaults()
	}

	g, err := svc.groups.GetDefault(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: load default group: %w", err)
	}
	s.DefaultGroupName = g.Name

	if err := s.Validate(maxConnections); err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			def := Defaults()
			defMap, _ := toMap(def)
			curMap, _ := toMap(s)
			for k, msg := range ve.Fields {
				log.Warn("stored setting is invalid, using default", "setting", k, "problem", msg)
				curMap[k] = defMap[k]
			}
			_ = fromMap(curMap, &s)
			if s.MaxConcurrency > maxConnections {
				s.MaxConcurrency = maxConnections
			}
			if s.DefaultConcurrency > s.MaxConcurrency {
				s.DefaultConcurrency = s.MaxConcurrency
			}
			if s.ClusterMaxServers > maxConnections {
				s.ClusterMaxServers = maxConnections
			}
		}
	}
	svc.cur.Store(&s)
	return svc, nil
}

// Get returns a copy of the current settings.
func (svc *Service) Get() Settings { return *svc.cur.Load() }

// MaxConnections returns ssh.max_connections from config.yaml.
func (svc *Service) MaxConnections() int { return svc.maxConns }

// Update applies a partial update. Unknown keys and invalid values are
// rejected with a *ValidationError; nothing is saved in that case.
func (svc *Service) Update(ctx context.Context, patch map[string]json.RawMessage) (Settings, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()

	cur := svc.Get()
	m, err := toMap(cur)
	if err != nil {
		return cur, err
	}
	fields := map[string]string{}
	for k, v := range patch {
		if _, ok := m[k]; !ok {
			fields[k] = "unknown setting"
			continue
		}
		m[k] = v
	}
	if len(fields) > 0 {
		return cur, &ValidationError{Fields: fields}
	}

	next := cur
	// Decode field by field so a bad value names its key.
	for k := range patch {
		if err := fromMap(map[string]json.RawMessage{k: m[k]}, &next); err != nil {
			fields[k] = cleanJSONErr(err)
		}
	}
	if len(fields) > 0 {
		return cur, &ValidationError{Fields: fields}
	}
	next.DefaultGroupName = strings.TrimSpace(next.DefaultGroupName)
	next.TelegramBotToken = strings.TrimSpace(next.TelegramBotToken)
	next.TelegramAllowedUsers = strings.TrimSpace(next.TelegramAllowedUsers)
	next.TelegramPanelURL = strings.TrimRight(strings.TrimSpace(next.TelegramPanelURL), "/")
	next.DefaultSSHUsername = strings.TrimSpace(next.DefaultSSHUsername)
	if strings.TrimSpace(next.DefaultPrivateKey) == "" {
		next.DefaultPrivateKey = ""
		next.DefaultKeyPassphrase = ""
	} else if next.DefaultPrivateKey != cur.DefaultPrivateKey {
		// PuTTY keys are stored in OpenSSH format; Validate reports errors.
		if key, err := sshx.NormalizeKey(next.DefaultPrivateKey, next.DefaultKeyPassphrase); err == nil {
			next.DefaultPrivateKey = key
		}
	}
	if err := next.Validate(svc.maxConns); err != nil {
		return cur, err
	}

	if next.DefaultGroupName != cur.DefaultGroupName {
		g, err := svc.groups.GetDefault(ctx)
		if err != nil {
			return cur, err
		}
		g.Name = next.DefaultGroupName
		if err := svc.groups.Update(ctx, &g); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return cur, &ValidationError{Fields: map[string]string{"default_group_name": "a group with this name already exists"}}
			}
			return cur, err
		}
	}

	nextMap, _ := toMap(next)
	curMap, _ := toMap(cur)
	changed := map[string]string{}
	for k, v := range nextMap {
		if k == "default_group_name" {
			continue // stored in the groups table
		}
		if string(curMap[k]) != string(v) {
			changed[k] = string(v)
		}
	}
	if len(changed) > 0 {
		if err := svc.settings.Put(ctx, changed); err != nil {
			return cur, fmt.Errorf("settings: save: %w", err)
		}
	}
	svc.cur.Store(&next)
	return next, nil
}

// SyncDefaultGroupName updates the cached default group name after the
// default group was renamed elsewhere (e.g. through the groups API).
func (svc *Service) SyncDefaultGroupName(name string) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	s := svc.Get()
	s.DefaultGroupName = name
	svc.cur.Store(&s)
}

func toMap(s Settings) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	return m, json.Unmarshal(b, &m)
}

func fromMap(m map[string]json.RawMessage, s *Settings) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, s)
}

func cleanJSONErr(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return "must be a " + te.Type.String()
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && strings.HasPrefix(msg, "json:") {
		msg = msg[i+2:]
	}
	return msg
}
