// Package servers implements the server inventory: adding servers after a
// successful SSH connection, editing, deleting, and TXT imports.
package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/sysinfo"
	"github.com/amqq/SSHCab/internal/textutil"
)

// NA is stored when IP information is unavailable.
const NA = "NA"

const (
	hostnameCommand = "cat /etc/hostname 2>/dev/null || hostname"
	probeOutputMax  = 64 << 10
	ipInfoTimeout   = 15 * time.Second
	sysInfoTimeout  = 30 * time.Second
)

// Service manages the server inventory.
type Service struct {
	st       store.Store
	ssh      *sshx.Manager
	settings *settings.Service
	log      *slog.Logger
}

// NewService creates the inventory service.
func NewService(st store.Store, mgr *sshx.Manager, set *settings.Service, log *slog.Logger) *Service {
	return &Service{st: st, ssh: mgr, settings: set, log: log}
}

// Conn holds connection details entered by the admin.
type Conn struct {
	Host       string
	Port       int
	Username   string
	Password   string
	PrivateKey string
	Passphrase string
}

// AddInput is the Add Server form.
type AddInput struct {
	Name    string
	GroupID int64 // 0 = default group
	Conn
}

// NormalizeHost trims and lower-cases a host and strips IPv6 brackets.
func NormalizeHost(h string) (string, error) {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if h == "" {
		return "", errors.New("host is required")
	}
	if len(h) > 253 {
		return "", errors.New("host is too long")
	}
	if strings.Contains(h, ":") && net.ParseIP(h) == nil {
		return "", fmt.Errorf("invalid host %q (put the port in its own field)", h)
	}
	if strings.ContainsAny(h, " \t/\\@,") {
		return "", fmt.Errorf("invalid host %q", h)
	}
	return h, nil
}

func (s *Service) validateConn(c *Conn) *apperr.Validation {
	f := map[string]string{}
	host, err := NormalizeHost(c.Host)
	if err != nil {
		f["host"] = err.Error()
	}
	c.Host = host
	if c.Port == 0 {
		c.Port = s.settings.Get().DefaultSSHPort
	}
	if c.Port < 1 || c.Port > 65535 {
		f["port"] = "must be between 1 and 65535"
	}
	c.Username = strings.TrimSpace(c.Username)
	if c.Username == "" || len(c.Username) > 64 {
		f["username"] = "must be 1-64 characters"
	}
	if strings.TrimSpace(c.PrivateKey) == "" {
		c.PrivateKey, c.Passphrase = "", ""
	} else if key, err := sshx.NormalizeKey(c.PrivateKey, c.Passphrase); err != nil {
		if errors.Is(err, sshx.ErrPassphraseRequired) {
			f["passphrase"] = err.Error()
		} else {
			f["private_key"] = err.Error()
		}
	} else {
		c.PrivateKey = key // PuTTY keys are stored in OpenSSH format
	}
	if c.Password == "" && c.PrivateKey == "" && s.settings.Get().DefaultPrivateKey == "" {
		f["password"] = "enter a password or a private key (or set a default private key in Settings)"
	}
	if len(f) > 0 {
		return &apperr.Validation{Fields: f}
	}
	return nil
}

// Target builds the SSH target for a stored server, falling back to the
// default private key from Settings when the server has no key.
func (s *Service) Target(srv store.Server) sshx.Target {
	t := sshx.Target{Host: srv.Host, Port: srv.Port, User: srv.Username, Password: srv.Password,
		PrivateKey: srv.PrivateKey, Passphrase: srv.KeyPassphrase, KnownHostKey: srv.HostKey}
	if t.PrivateKey == "" {
		cur := s.settings.Get()
		t.PrivateKey, t.Passphrase = cur.DefaultPrivateKey, cur.DefaultKeyPassphrase
	}
	return t
}

// Options returns SSH options from the current settings.
func (s *Service) Options() sshx.Options {
	cur := s.settings.Get()
	return sshx.Options{
		ConnectTimeout:    cur.ConnectTimeout.D(),
		KeepaliveInterval: cur.KeepaliveInterval.D(),
		VerifyHostKey:     cur.HostKeyChecking == settings.HostKeyTOFU,
	}
}

// probeResult is what a successful test connection discovers.
type probeResult struct {
	Hostname   string
	Datacenter string
	Country    string
	City       string
	HostKey    string
	SystemInfo string // JSON; empty when collection failed
}

// probe connects, reads the hostname and IP information.
func (s *Service) probe(ctx context.Context, t sshx.Target) (probeResult, error) {
	c, err := s.ssh.Dial(ctx, t, s.Options())
	if err != nil {
		return probeResult{}, err
	}
	defer c.Close()

	res := probeResult{HostKey: c.HostKey, Datacenter: NA, Country: NA, City: NA}

	hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	out, err := c.Run(hctx, hostnameCommand, probeOutputMax)
	cancel()
	if err != nil {
		return res, fmt.Errorf("read hostname: %w", err)
	}
	res.Hostname = strings.TrimSpace(out.Stdout)
	if out.ExitCode != 0 || res.Hostname == "" {
		msg := strings.TrimSpace(out.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit code %d", out.ExitCode)
		}
		return res, fmt.Errorf("read hostname: %s", msg)
	}
	if i := strings.IndexAny(res.Hostname, "\r\n"); i >= 0 {
		res.Hostname = strings.TrimSpace(res.Hostname[:i])
	}
	res.Hostname = textutil.Clip(res.Hostname, 128) // it may become the server name

	res.SystemInfo = collectInfo(ctx, c)

	ictx, cancel := context.WithTimeout(ctx, ipInfoTimeout)
	defer cancel()
	info, err := c.Run(ictx, s.settings.Get().IPInfoCommand, probeOutputMax)
	if err == nil && info.ExitCode == 0 {
		var v struct {
			Org     string `json:"org"`
			Country string `json:"country"`
			City    string `json:"city"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(info.Stdout)), &v) == nil {
			res.Datacenter = orNA(stripASN(v.Org))
			res.Country = orNA(v.Country)
			res.City = orNA(v.City)
		}
	}
	return res, nil
}

// stripASN turns "AS24940 Hetzner Online GmbH" into "Hetzner Online GmbH".
func stripASN(org string) string {
	org = strings.TrimSpace(org)
	if strings.HasPrefix(org, "AS") {
		if i := strings.IndexByte(org, ' '); i > 2 {
			return strings.TrimSpace(org[i+1:])
		}
	}
	return org
}

func orNA(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return NA
	}
	return textutil.Clip(s, 128)
}

func (s *Service) resolveGroup(ctx context.Context, id int64) (int64, error) {
	if id == 0 {
		g, err := s.st.Groups().GetDefault(ctx)
		return g.ID, err
	}
	if _, err := s.st.Groups().Get(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, apperr.Field("group_id", "group does not exist")
		}
		return 0, err
	}
	return id, nil
}

func connectErr(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return &apperr.Unprocessable{Msg: "SSH connection failed: " + err.Error()}
}

// Add tests the connection and stores the server if it succeeds.
func (s *Service) Add(ctx context.Context, in AddInput) (store.Server, error) {
	if v := s.validateConn(&in.Conn); v != nil {
		return store.Server{}, v
	}
	in.Name = strings.TrimSpace(in.Name)
	if len(in.Name) > 128 {
		return store.Server{}, apperr.Field("name", "must be at most 128 characters")
	}
	groupID, err := s.resolveGroup(ctx, in.GroupID)
	if err != nil {
		return store.Server{}, err
	}
	if _, err := s.st.Servers().FindByHostPort(ctx, in.Host, in.Port); err == nil {
		return store.Server{}, apperr.Field("host", fmt.Sprintf("%s:%d is already in the inventory", in.Host, in.Port))
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Server{}, err
	}

	srv := store.Server{Name: in.Name, GroupID: groupID, Host: in.Host, Port: in.Port, Username: in.Username,
		Password: in.Password, PrivateKey: in.PrivateKey, KeyPassphrase: in.Passphrase}
	pr, err := s.probe(ctx, s.Target(srv))
	if err != nil {
		return store.Server{}, connectErr(err)
	}
	applyProbe(&srv, pr)
	if srv.Name == "" {
		srv.Name = pr.Hostname
	}
	if err := s.st.Servers().Create(ctx, &srv); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return store.Server{}, apperr.Field("host", fmt.Sprintf("%s:%d is already in the inventory", in.Host, in.Port))
		}
		return store.Server{}, err
	}
	s.log.Info("server added", "id", srv.ID, "host", srv.Host, "port", srv.Port)
	return s.st.Servers().Get(ctx, srv.ID)
}

func applyProbe(srv *store.Server, pr probeResult) {
	now := time.Now().UTC()
	srv.Hostname = pr.Hostname
	srv.Datacenter, srv.Country, srv.City = pr.Datacenter, pr.Country, pr.City
	srv.HostKey = pr.HostKey
	srv.LastConnectedAt = &now
	if pr.SystemInfo != "" {
		srv.SystemInfo, srv.SystemInfoAt = pr.SystemInfo, &now
	}
}

// collectInfo runs the sysinfo command on an open connection. It returns
// "" when the command fails; collection is best effort.
func collectInfo(ctx context.Context, c *sshx.Client) string {
	ctx, cancel := context.WithTimeout(ctx, sysInfoTimeout)
	defer cancel()
	out, err := c.RunScript(ctx, sysinfo.Command, 512<<10)
	if err != nil {
		return ""
	}
	b, _ := json.Marshal(sysinfo.Parse(out.Stdout, string(c.ServerVersion()), time.Now().UTC()))
	return string(b)
}

// RefreshInfo connects to a server and stores fresh Server Info.
func (s *Service) RefreshInfo(ctx context.Context, id int64) (store.Server, error) {
	srv, err := s.st.Servers().Get(ctx, id)
	if err != nil {
		return srv, err
	}
	c, err := s.Connect(ctx, srv, s.Options())
	if err != nil {
		return srv, connectErr(err)
	}
	defer c.Close()
	info := collectInfo(ctx, c)
	if info == "" {
		return srv, &apperr.Unprocessable{Msg: "could not read the server information"}
	}
	if err := s.st.Servers().SetSystemInfo(ctx, id, info, time.Now().UTC()); err != nil {
		return srv, err
	}
	return s.st.Servers().Get(ctx, id)
}

// UpdateInput is the Edit Server form. Nil pointers leave values unchanged.
type UpdateInput struct {
	Name       string
	GroupID    int64
	Host       string
	Port       int
	Username   string
	Password   string
	PrivateKey *string // "" removes the key
	Passphrase *string
	Datacenter string
	Country    string
	City       string
}

// Update edits a server. When connection details change, the connection is
// tested again before saving.
func (s *Service) Update(ctx context.Context, id int64, in UpdateInput) (store.Server, error) {
	srv, err := s.st.Servers().Get(ctx, id)
	if err != nil {
		return srv, err
	}
	c := Conn{Host: in.Host, Port: in.Port, Username: in.Username, Password: in.Password,
		PrivateKey: srv.PrivateKey, Passphrase: srv.KeyPassphrase}
	if in.PrivateKey != nil {
		c.PrivateKey = *in.PrivateKey
		c.Passphrase = ""
	}
	if in.Passphrase != nil {
		c.Passphrase = *in.Passphrase
	}
	if v := s.validateConn(&c); v != nil {
		return srv, v
	}
	groupID, err := s.resolveGroup(ctx, in.GroupID)
	if err != nil {
		return srv, err
	}
	name := strings.TrimSpace(in.Name)
	if len(name) > 128 {
		return srv, apperr.Field("name", "must be at most 128 characters")
	}

	addrChanged := c.Host != srv.Host || c.Port != srv.Port
	if addrChanged {
		if other, err := s.st.Servers().FindByHostPort(ctx, c.Host, c.Port); err == nil && other.ID != id {
			return srv, apperr.Field("host", fmt.Sprintf("%s:%d is already in the inventory", c.Host, c.Port))
		}
	}
	connChanged := addrChanged || c.Username != srv.Username || c.Password != srv.Password ||
		c.PrivateKey != srv.PrivateKey || c.Passphrase != srv.KeyPassphrase

	next := srv
	next.GroupID = groupID
	next.Host, next.Port, next.Username, next.Password = c.Host, c.Port, c.Username, c.Password
	next.PrivateKey, next.KeyPassphrase = c.PrivateKey, c.Passphrase
	next.Datacenter, next.Country, next.City = orNA(in.Datacenter), orNA(in.Country), orNA(in.City)

	if connChanged {
		if addrChanged {
			next.HostKey = "" // a different machine: learn its key again
		}
		pr, err := s.probe(ctx, s.Target(next))
		if err != nil {
			return srv, connectErr(err)
		}
		now := time.Now().UTC()
		next.Hostname, next.HostKey, next.LastConnectedAt = pr.Hostname, pr.HostKey, &now
		if pr.SystemInfo != "" {
			next.SystemInfo, next.SystemInfoAt = pr.SystemInfo, &now
		}
	}
	next.Name = name
	if next.Name == "" {
		next.Name = next.Hostname
	}
	if err := s.st.Servers().Update(ctx, &next); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return srv, apperr.Field("host", fmt.Sprintf("%s:%d is already in the inventory", c.Host, c.Port))
		}
		return srv, err
	}
	return s.st.Servers().Get(ctx, id)
}

// Delete removes a server.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.st.Servers().Delete(ctx, id); err != nil {
		return err
	}
	s.log.Info("server deleted", "id", id)
	return nil
}

// MaxBulk is the most servers one bulk request may change.
const MaxBulk = 10000

func bulkIDs(ids []int64) ([]int64, error) {
	ids = slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(ids))), func(id int64) bool { return id <= 0 })
	if len(ids) == 0 || len(ids) > MaxBulk {
		return nil, apperr.Field("ids", fmt.Sprintf("select 1 to %d servers", MaxBulk))
	}
	return ids, nil
}

// DeleteMany removes several servers and returns how many were deleted.
func (s *Service) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	ids, err := bulkIDs(ids)
	if err != nil {
		return 0, err
	}
	n, err := s.st.Servers().DeleteMany(ctx, ids)
	if err != nil {
		return 0, err
	}
	s.log.Info("servers deleted", "count", n)
	return n, nil
}

// MoveToGroup moves several servers to a group and returns how many moved.
func (s *Service) MoveToGroup(ctx context.Context, ids []int64, groupID int64) (int, error) {
	ids, err := bulkIDs(ids)
	if err != nil {
		return 0, err
	}
	if _, err := s.st.Groups().Get(ctx, groupID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, apperr.Field("group_id", "the group does not exist")
		}
		return 0, err
	}
	n, err := s.st.Servers().MoveToGroup(ctx, ids, groupID)
	if err != nil {
		return 0, err
	}
	s.log.Info("servers moved to group", "count", n, "group", groupID)
	return n, nil
}

// ResetHostKey forgets the stored host key; the next connection stores the new one.
func (s *Service) ResetHostKey(ctx context.Context, id int64) error {
	return s.st.Servers().SetHostKey(ctx, id, "")
}

// Connect opens an SSH connection to a stored server with options o and
// records it. On first use the presented host key is stored; if another
// connection stored a different key in the meantime (with host key
// checking on), the connection is closed and a HostKeyMismatchError is
// returned.
func (s *Service) Connect(ctx context.Context, srv store.Server, o sshx.Options) (*sshx.Client, error) {
	c, err := s.ssh.Dial(ctx, s.Target(srv), o)
	if err != nil {
		return nil, err
	}
	if err := s.markConnected(srv, c.HostKey, o.VerifyHostKey); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// markConnected records a successful connection and, on first use, the
// host key. It uses its own context so that a cancelled request still
// records the key of a connection that succeeded.
func (s *Service) markConnected(srv store.Server, hostKey string, verify bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.st.Servers().TouchConnected(ctx, srv.ID, time.Now()); err != nil {
		s.log.Warn("update last connection time", "server", srv.ID, "error", err)
	}
	if srv.HostKey != "" || hostKey == "" {
		return nil
	}
	stored, err := s.st.Servers().ClaimHostKey(ctx, srv.ID, hostKey)
	if err != nil {
		s.log.Warn("store host key", "server", srv.ID, "error", err)
		return nil
	}
	if verify && stored != hostKey {
		s.log.Warn("host key changed between two first connections; connection refused", "server", srv.ID)
		return &sshx.HostKeyMismatchError{Expected: sshx.HostKeyFingerprint(stored), Got: sshx.HostKeyFingerprint(hostKey)}
	}
	return nil
}

// ImportInput is the TXT import form.
type ImportInput struct {
	GroupID  int64
	Port     int
	Username string
	Password string
	// PrivateKey and Passphrase are used for every line; each server stores
	// its own copy, like a key given in Add Server.
	PrivateKey string
	Passphrase string
	Content    string
}

// ImportAdded is a server added by an import.
type ImportAdded struct {
	Line int    `json:"line"`
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

// ImportResult reports the outcome of every line.
type ImportResult struct {
	Added  []ImportAdded `json:"added"`
	Failed []RowError    `json:"failed"`
}

// Import parses a TXT file and adds every server whose connection succeeds.
func (s *Service) Import(ctx context.Context, in ImportInput) (ImportResult, error) {
	res := ImportResult{Added: []ImportAdded{}, Failed: []RowError{}}
	groupID, err := s.resolveGroup(ctx, in.GroupID)
	if err != nil {
		return res, err
	}
	cur := s.settings.Get()
	if in.Port == 0 {
		in.Port = cur.DefaultSSHPort
	}
	if in.Port < 1 || in.Port > 65535 {
		return res, apperr.Field("port", "must be between 1 and 65535")
	}
	in.Username = strings.TrimSpace(in.Username)
	if strings.TrimSpace(in.PrivateKey) == "" {
		in.PrivateKey, in.Passphrase = "", ""
	} else {
		// Checked once here instead of failing every line the same way.
		key, err := sshx.NormalizeKey(in.PrivateKey, in.Passphrase)
		if errors.Is(err, sshx.ErrPassphraseRequired) {
			return res, apperr.Field("passphrase", err.Error())
		}
		if err != nil {
			return res, apperr.Field("private_key", err.Error())
		}
		in.PrivateKey = key
	}
	if strings.TrimSpace(in.Content) == "" {
		return res, apperr.Field("file", "the file is empty")
	}

	rows, perrs := ParseImport(strings.NewReader(in.Content))
	res.Failed = append(res.Failed, perrs...)

	seen := map[string]int{}
	var todo []ImportRow
	for _, r := range rows {
		if r.Port == 0 {
			r.Port = in.Port
		}
		if r.Username == "" {
			r.Username = in.Username
		}
		if r.Password == "" {
			r.Password = in.Password
		}
		key := net.JoinHostPort(r.Host, fmt.Sprint(r.Port))
		if first, dup := seen[key]; dup {
			res.Failed = append(res.Failed, RowError{Line: r.Line, Text: r.Host, Reason: fmt.Sprintf("duplicate of line %d", first)})
			continue
		}
		seen[key] = r.Line
		todo = append(todo, r)
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		sem = make(chan struct{}, max(1, cur.DefaultConcurrency))
	)
	for _, r := range todo {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			mu.Lock()
			res.Failed = append(res.Failed, RowError{Line: r.Line, Text: r.Host, Reason: "import cancelled"})
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func(r ImportRow) {
			defer wg.Done()
			defer func() { <-sem }()
			srv, err := s.Add(ctx, AddInput{Name: r.Name, GroupID: groupID, Conn: Conn{
				Host: r.Host, Port: r.Port, Username: r.Username, Password: r.Password,
				PrivateKey: in.PrivateKey, Passphrase: in.Passphrase}})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.Failed = append(res.Failed, RowError{Line: r.Line, Text: r.Host, Reason: describe(err)})
				return
			}
			res.Added = append(res.Added, ImportAdded{Line: r.Line, ID: srv.ID, Name: srv.Name, Host: srv.Host, Port: srv.Port})
		}(r)
	}
	wg.Wait()
	sortByLine(res)
	s.log.Info("server import finished", "added", len(res.Added), "failed", len(res.Failed))
	return res, nil
}

func describe(err error) string {
	var v *apperr.Validation
	if errors.As(err, &v) {
		for _, msg := range v.Fields {
			return msg
		}
		return v.Msg
	}
	var u *apperr.Unprocessable
	if errors.As(err, &u) {
		return u.Msg
	}
	return err.Error()
}

func sortByLine(r ImportResult) {
	slices.SortFunc(r.Added, func(a, b ImportAdded) int { return a.Line - b.Line })
	slices.SortFunc(r.Failed, func(a, b RowError) int { return a.Line - b.Line })
}
