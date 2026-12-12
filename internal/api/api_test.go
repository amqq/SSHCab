//go:build !windows

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/kayrus/putty"
	"golang.org/x/crypto/ssh"

	"github.com/amqq/SSHCab/internal/api"
	"github.com/amqq/SSHCab/internal/auth"
	"github.com/amqq/SSHCab/internal/clientip"
	"github.com/amqq/SSHCab/internal/cluster"
	"github.com/amqq/SSHCab/internal/config"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/hostmetrics"
	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/sshx/sshtest"
	"github.com/amqq/SSHCab/internal/store/sqlite"
	"github.com/amqq/SSHCab/internal/templates"
)

type env struct {
	t      *testing.T
	app    *fiber.App
	cookie string
	ssh    *sshtest.Server
	cfg    *config.Config
	db     *sqlite.DB
	bearer string // API token sent instead of the cookie
}

func newEnv(t *testing.T) *env {
	t.Helper()
	cfg, err := config.Parse([]byte(`
server: {listen: "127.0.0.1:0"}
auth: {username: admin, password: secret}
`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := sqlite.Open(context.Background(), cfg.Database.SQLite)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	set, err := settings.NewService(context.Background(), db, cfg.SSH.MaxConnections, log)
	if err != nil {
		t.Fatal(err)
	}
	mgr := sshx.NewManager(10)
	// The test SSH server has no ipinfo; make the command fail fast.
	if _, err := set.Update(context.Background(), map[string]json.RawMessage{"ip_info_command": json.RawMessage(`"false"`)}); err != nil {
		t.Fatal(err)
	}
	srvSvc := servers.NewService(db, mgr, set, log)
	scriptSvc := scripts.NewService(db.Scripts())
	fileSvc := files.NewService(db.Files(), db.Processes(), cfg.Storage.FilesDir, log)
	tplSvc := templates.NewService(db)
	engine := process.New(process.Deps{Store: db, SSH: mgr, Servers: srvSvc, Settings: set, Files: fileSvc,
		Scripts: scriptSvc, Templates: tplSvc, TempDir: cfg.Storage.TempDir, Log: log})
	app := api.New(api.Deps{
		Config: cfg, Store: db, Settings: set, Servers: srvSvc, Scripts: scriptSvc, Templates: tplSvc, Files: fileSvc,
		Processes: engine, SSH: mgr,
		Cluster: cluster.NewManager(api.ClusterBackend(db, srvSvc, mgr), cluster.Config{
			MaxServers: func() int { return set.Get().ClusterMaxServers }, Log: log}),
		Sessions: auth.NewSessions(1000), Limiter: auth.NewFailureLimiter(1000), Tokens: auth.NewTokens(db.APITokens()),
		Metrics:  hostmetrics.NewSampler(func() time.Duration { return time.Hour }, log),
		ClientIP: &clientip.Resolver{}, Log: log,
		UI: fstest.MapFS{"index.html": {Data: []byte("<html>panel</html>")}, "assets/app.js": {Data: []byte("js")}},
	})
	sshd, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sshd.Close)
	return &env{t: t, app: app, ssh: sshd, cfg: cfg, db: db}
}

func (e *env) do(method, path string, body any, csrf bool) (int, map[string]any, *http.Response) {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf {
		req.Header.Set("X-Requested-With", "SSHCab")
	}
	if e.cookie != "" {
		req.Header.Set("Cookie", e.cookie)
	}
	if e.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+e.bearer)
	}
	resp, err := e.app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	out := map[string]any{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	} else if len(raw) > 0 && raw[0] == '[' {
		var list []any
		_ = json.Unmarshal(raw, &list)
		out["list"] = list
	} else {
		out["raw"] = string(raw)
	}
	return resp.StatusCode, out, resp
}

func (e *env) login() {
	e.t.Helper()
	code, _, resp := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "secret"}, true)
	if code != 200 {
		e.t.Fatalf("login failed: %d", code)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "sshcab_session" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				e.t.Fatalf("cookie flags: %+v", c)
			}
			e.cookie = c.Name + "=" + c.Value
		}
	}
	if e.cookie == "" {
		e.t.Fatal("no session cookie")
	}
}

func TestAuthFlow(t *testing.T) {
	e := newEnv(t)
	if code, body, _ := e.do("GET", "/api/auth/me", nil, false); code != 200 || body["authenticated"] != false {
		t.Fatalf("me before login: %d %v", code, body)
	}
	if code, _, _ := e.do("GET", "/api/servers", nil, false); code != 401 {
		t.Fatalf("unauthenticated list: %d", code)
	}
	if code, _, _ := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "secret"}, false); code != 403 {
		t.Fatalf("login without CSRF header: %d", code)
	}
	e.login()
	if code, body, _ := e.do("GET", "/api/auth/me", nil, false); code != 200 || body["authenticated"] != true {
		t.Fatalf("me after login: %d %v", code, body)
	}
	if code, _, _ := e.do("POST", "/api/groups", map[string]string{"name": "x"}, false); code != 403 {
		t.Fatalf("POST without CSRF header: %d", code)
	}
	if code, _, _ := e.do("POST", "/api/auth/logout", nil, true); code != 200 {
		t.Fatalf("logout: %d", code)
	}
	if code, _, _ := e.do("GET", "/api/servers", nil, false); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestFailedLoginsAreRateLimited(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 5; i++ {
		code, _, _ := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "bad"}, true)
		if code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	code, _, resp := e.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "secret"}, true)
	if code != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", code)
	}
}

func TestUnauthenticatedRequestsAreNotCounted(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 20; i++ {
		e.do("GET", "/api/dashboard", nil, false)
	}
	e.login() // must not be blocked
}

func TestGroupsAndServers(t *testing.T) {
	e := newEnv(t)
	e.login()

	code, g, _ := e.do("POST", "/api/groups", map[string]string{"name": "web", "description": "Web servers"}, true)
	if code != 201 {
		t.Fatalf("create group: %d %v", code, g)
	}
	groupID := g["id"].(float64)
	if code, _, _ := e.do("POST", "/api/groups", map[string]string{"name": "WEB"}, true); code != 400 {
		t.Fatalf("duplicate group (case-insensitive): %d", code)
	}

	// Wrong password: connection fails, nothing is stored.
	code, body, _ := e.do("POST", "/api/servers", map[string]any{
		"host": e.ssh.Host, "port": e.ssh.Port, "username": "tester", "password": "nope"}, true)
	if code != 422 || !strings.Contains(body["error"].(string), "authentication failed") {
		t.Fatalf("bad password: %d %v", code, body)
	}

	code, srv, _ := e.do("POST", "/api/servers", map[string]any{
		"group_id": groupID, "host": e.ssh.Host, "port": e.ssh.Port, "username": "tester", "password": "pw"}, true)
	if code != 201 {
		t.Fatalf("add server: %d %v", code, srv)
	}
	if srv["name"] == "" || srv["name"] != srv["hostname"] {
		t.Fatalf("name should default to hostname: %v", srv)
	}
	if srv["datacenter"] != "NA" || srv["location"] != "NA" {
		t.Fatalf("ip info should be NA: %v", srv)
	}
	if srv["host_key_fingerprint"] == "" || srv["last_connected_at"] == nil {
		t.Fatalf("host key / last connection missing: %v", srv)
	}
	if _, leaked := srv["password"]; leaked {
		t.Fatal("password must not be in the server view")
	}
	id := int(srv["id"].(float64))

	if code, _, _ := e.do("POST", "/api/servers", map[string]any{
		"host": e.ssh.Host, "port": e.ssh.Port, "username": "tester", "password": "pw"}, true); code != 400 {
		t.Fatalf("duplicate server: %d", code)
	}

	code, cred, _ := e.do("GET", fmt.Sprintf("/api/servers/%d/credentials", id), nil, false)
	if code != 200 || cred["password"] != "pw" {
		t.Fatalf("credentials: %d %v", code, cred)
	}

	code, list, _ := e.do("GET", fmt.Sprintf("/api/servers?group=%d", int(groupID)), nil, false)
	if code != 200 || len(list["list"].([]any)) != 1 {
		t.Fatalf("filtered list: %d %v", code, list)
	}

	// Edit location without touching connection details.
	code, upd, _ := e.do("PUT", fmt.Sprintf("/api/servers/%d", id), map[string]any{
		"name": "web-1", "group_id": groupID, "host": e.ssh.Host, "port": e.ssh.Port, "username": "tester",
		"password": "pw", "datacenter": "Hetzner", "country": "DE", "city": "Falkenstein"}, true)
	if code != 200 || upd["location"] != "Falkenstein, DE" || upd["name"] != "web-1" {
		t.Fatalf("update: %d %v", code, upd)
	}

	// Deleting the group moves the server to the default group.
	code, del, _ := e.do("DELETE", fmt.Sprintf("/api/groups/%d", int(groupID)), nil, true)
	if code != 200 || del["servers_moved"].(float64) != 1 {
		t.Fatalf("delete group: %d %v", code, del)
	}
	_, after, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", id), nil, false)
	if after["group_name"] != "default" {
		t.Fatalf("server not moved to default: %v", after)
	}

	if code, _, _ := e.do("DELETE", fmt.Sprintf("/api/servers/%d", id), nil, true); code != 200 {
		t.Fatalf("delete server: %d", code)
	}
	if code, _, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", id), nil, false); code != 404 {
		t.Fatalf("deleted server still exists: %d", code)
	}
}

func TestImport(t *testing.T) {
	e := newEnv(t)
	e.login()
	content := fmt.Sprintf("# test\n%s,%d\n%s,%d,tester,wrong\n127.0.0.1,1\nbad host\n%s,%d\n",
		e.ssh.Host, e.ssh.Port, e.ssh.Host, e.ssh.Port+0, e.ssh.Host, e.ssh.Port)
	code, res, _ := e.do("POST", "/api/servers/import", map[string]any{
		"username": "tester", "password": "pw", "content": content}, true)
	if code != 200 {
		t.Fatalf("import: %d %v", code, res)
	}
	added := res["added"].([]any)
	failed := res["failed"].([]any)
	if len(added) != 1 {
		t.Fatalf("added = %v", added)
	}
	// line 3: duplicate in file, line 4: connection refused, line 5: bad host, line 6: duplicate
	if len(failed) != 4 {
		t.Fatalf("failed = %v", failed)
	}
}

func TestImportWithPuTTYKey(t *testing.T) {
	e := newEnv(t)
	e.login()
	ppk, err := os.ReadFile("../sshx/testdata/rsa-v3-pass.ppk")
	if err != nil {
		t.Fatal(err)
	}
	pk, _ := putty.New(ppk)
	raw, _ := pk.ParseRawPublicKey()
	pub, _ := ssh.NewPublicKey(raw)
	e.ssh.AuthorizedKey = pub

	body := map[string]any{"username": "tester", "private_key": string(ppk), "content": fmt.Sprintf("%s,%d,,,via-key\n", e.ssh.Host, e.ssh.Port)}
	if code, res, _ := e.do("POST", "/api/servers/import", body, true); code != 400 || res["fields"].(map[string]any)["passphrase"] == nil {
		t.Fatalf("encrypted key without passphrase: %d %v", code, res)
	}
	body["passphrase"] = "testkey"
	code, res, _ := e.do("POST", "/api/servers/import", body, true)
	if code != 200 || len(res["added"].([]any)) != 1 {
		t.Fatalf("import with key: %d %v", code, res)
	}
	id := int64(res["added"].([]any)[0].(map[string]any)["id"].(float64))
	srv, err := e.db.Servers().Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(srv.PrivateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") || srv.KeyPassphrase != "testkey" || srv.Password != "" {
		t.Fatalf("stored key %.40q passphrase %q password %q", srv.PrivateKey, srv.KeyPassphrase, srv.Password)
	}
	if _, sv, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", id), nil, false); sv["key_fingerprint"] != ssh.FingerprintSHA256(pub) {
		t.Fatalf("fingerprint %v, want %s", sv["key_fingerprint"], ssh.FingerprintSHA256(pub))
	}
}

func TestSettingsAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	code, s, _ := e.do("GET", "/api/settings", nil, false)
	if code != 200 || s["default_ssh_port"].(float64) != 22 || s["default_private_key_set"] != false {
		t.Fatalf("get: %d %v", code, s)
	}
	if _, leaked := s["default_private_key"]; leaked {
		t.Fatal("private key must not be returned")
	}
	code, body, _ := e.do("PUT", "/api/settings", map[string]any{"default_ssh_port": 70000}, true)
	if code != 400 || body["fields"].(map[string]any)["default_ssh_port"] == nil {
		t.Fatalf("invalid port: %d %v", code, body)
	}
	code, s, _ = e.do("PUT", "/api/settings", map[string]any{"default_ssh_port": 2222, "session_lifetime": "1h"}, true)
	if code != 200 || s["default_ssh_port"].(float64) != 2222 || s["session_lifetime"] != "1h" {
		t.Fatalf("update: %d %v", code, s)
	}
	// The bot token is write-only.
	code, s, _ = e.do("PUT", "/api/settings", map[string]any{"telegram_bot_token": "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, true)
	if _, leaked := s["telegram_bot_token"]; code != 200 || leaked || s["telegram_bot_token_set"] != true {
		t.Fatalf("token: %d %v", code, s)
	}
	if code, st, _ := e.do("GET", "/api/telegram/status", nil, false); code != 200 || st["running"] != false {
		t.Fatalf("telegram status without a bot: %d %v", code, st)
	}
}

func TestUIFallback(t *testing.T) {
	e := newEnv(t)
	if code, b, _ := e.do("GET", "/servers/12", nil, false); code != 200 || !strings.Contains(b["raw"].(string), "panel") {
		t.Fatalf("SPA fallback: %d %v", code, b)
	}
	if code, _, resp := e.do("GET", "/assets/app.js", nil, false); code != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d", code)
	}
	if code, _, _ := e.do("GET", "/assets/missing.js", nil, false); code != 404 {
		t.Fatalf("missing asset: %d", code)
	}
	if code, _, _ := e.do("GET", "/api/nope", nil, false); code != 401 && code != 404 {
		t.Fatalf("unknown api: %d", code)
	}
}

func TestBulkMoveAndDelete(t *testing.T) {
	e := newEnv(t)
	e.login()
	var ids []int64
	for i := 0; i < 3; i++ {
		sshd, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sshd.Close)
		code, srv, _ := e.do("POST", "/api/servers", map[string]any{"host": sshd.Host, "port": sshd.Port, "username": "tester", "password": "pw"}, true)
		if code != 201 {
			t.Fatalf("add: %d %v", code, srv)
		}
		ids = append(ids, int64(srv["id"].(float64)))
	}
	_, g, _ := e.do("POST", "/api/groups", map[string]any{"name": "web"}, true)
	gid := g["id"]

	if code, res, _ := e.do("POST", "/api/servers/move", map[string]any{"ids": ids[:2], "group_id": 999}, true); code != 400 {
		t.Fatalf("unknown group: %d %v", code, res)
	}
	if code, res, _ := e.do("POST", "/api/servers/move", map[string]any{"ids": []int64{}, "group_id": gid}, true); code != 400 {
		t.Fatalf("no ids: %d %v", code, res)
	}
	code, res, _ := e.do("POST", "/api/servers/move", map[string]any{"ids": []int64{ids[0], ids[1], ids[1], 9999}, "group_id": gid}, true)
	if code != 200 || res["moved"].(float64) != 2 {
		t.Fatalf("move: %d %v", code, res)
	}
	if _, sv, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", ids[0]), nil, false); sv["group_name"] != "web" {
		t.Fatalf("not moved: %v", sv)
	}
	code, res, _ = e.do("POST", "/api/servers/delete", map[string]any{"ids": []int64{ids[0], ids[2], 9999}}, true)
	if code != 200 || res["deleted"].(float64) != 2 {
		t.Fatalf("delete: %d %v", code, res)
	}
	if code, _, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", ids[1]), nil, false); code != 200 {
		t.Fatal("unselected server deleted")
	}
	if code, _, _ := e.do("POST", "/api/servers/delete", map[string]any{"ids": ids}, false); code != 403 {
		t.Fatalf("bulk delete without CSRF header: %d", code)
	}
}

func TestAPITokens(t *testing.T) {
	e := newEnv(t)
	e.login()
	if code, res, _ := e.do("POST", "/api/tokens", map[string]any{"name": "", "days": 0}, true); code != 400 ||
		res["fields"].(map[string]any)["name"] == nil || res["fields"].(map[string]any)["days"] == nil {
		t.Fatalf("validation: %d %v", code, res)
	}
	code, res, resp := e.do("POST", "/api/tokens", map[string]any{"name": "CI deploy", "days": 30}, true)
	if code != 201 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create: %d %v", code, res)
	}
	plain := res["token"].(string)
	info := res["info"].(map[string]any)
	if !strings.HasPrefix(plain, "sshcab_") || !strings.HasPrefix(plain, info["prefix"].(string)) {
		t.Fatalf("token %q info %v", plain, info)
	}
	exp, _ := time.Parse(time.RFC3339, info["expires_at"].(string))
	if d := time.Until(exp); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("expires in %s", d)
	}
	_, list, _ := e.do("GET", "/api/tokens", nil, false)
	if l := list["list"].([]any); len(l) != 1 || strings.Contains(fmt.Sprint(l), plain) {
		t.Fatalf("list %v", l)
	}

	// The token works without the cookie and without the CSRF header.
	panel := e.cookie
	e.cookie, e.bearer = "", plain
	if code, _, _ := e.do("GET", "/api/dashboard", nil, false); code != 200 {
		t.Fatalf("GET with token: %d", code)
	}
	if code, g, _ := e.do("POST", "/api/groups", map[string]any{"name": "via-token"}, false); code != 201 {
		t.Fatalf("POST with token: %d %v", code, g)
	}
	// Tokens cannot manage tokens.
	if code, _, _ := e.do("POST", "/api/tokens", map[string]any{"name": "x", "days": 1}, false); code != 403 {
		t.Fatalf("token creating a token: %d", code)
	}
	if code, _, _ := e.do("GET", "/api/tokens", nil, false); code != 403 {
		t.Fatalf("token listing tokens: %d", code)
	}
	e.bearer = "sshcab_wrong"
	if code, _, _ := e.do("GET", "/api/dashboard", nil, false); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	// Revoke: the token stops working at once.
	e.cookie, e.bearer = panel, ""
	id := int64(info["id"].(float64))
	if code, _, _ := e.do("DELETE", fmt.Sprintf("/api/tokens/%d", id), nil, true); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	e.cookie, e.bearer = "", plain
	if code, _, _ := e.do("GET", "/api/dashboard", nil, false); code != 401 {
		t.Fatalf("revoked token still works: %d", code)
	}
}

func TestBadAPITokensAreBlocked(t *testing.T) {
	e := newEnv(t)
	// Repeated bad tokens block the client like failed logins.
	e.bearer = "sshcab_guess"
	last := 0
	for i := 0; i < 8; i++ {
		last, _, _ = e.do("GET", "/api/servers", nil, false)
	}
	if last != 429 {
		t.Fatalf("bad tokens not blocked: %d", last)
	}
}
