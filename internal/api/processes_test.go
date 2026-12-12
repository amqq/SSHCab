//go:build !windows

package api_test

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func (e *env) addServer() int {
	e.t.Helper()
	code, srv, _ := e.do("POST", "/api/servers", map[string]any{
		"host": e.ssh.Host, "port": e.ssh.Port, "username": "tester", "password": "pw"}, true)
	if code != 201 {
		e.t.Fatalf("add server: %d %v", code, srv)
	}
	return int(srv["id"].(float64))
}

func (e *env) waitProcess(id int) map[string]any {
	e.t.Helper()
	for i := 0; i < 200; i++ {
		_, p, _ := e.do("GET", fmt.Sprintf("/api/processes/%d", id), nil, false)
		if p["status"] != "running" {
			return p
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("process did not finish")
	return nil
}

func TestScriptsAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	code, body, _ := e.do("POST", "/api/scripts", map[string]any{"name": "x", "source_type": "body", "body": ""}, true)
	if code != 400 || body["fields"].(map[string]any)["body"] == nil {
		t.Fatalf("empty body: %d %v", code, body)
	}
	code, body, _ = e.do("POST", "/api/scripts", map[string]any{
		"name": "bad regex", "source_type": "command", "install_command": "true",
		"inputs": []map[string]any{{"type": "match", "pattern": "(", "regex": true, "value": "x"}}}, true)
	if code != 400 || body["fields"].(map[string]any)["inputs.0"] == nil {
		t.Fatalf("bad regex: %d %v", code, body)
	}
	code, sc, _ := e.do("POST", "/api/scripts", map[string]any{
		"name": "Install nginx", "pre_install": "export A=1\n\nB=2\n", "source_type": "command",
		"install_command": "echo install", "post_install": "systemctl restart nginx",
		"inputs": []map[string]any{{"type": "sequential", "value": "yes"}}}, true)
	if code != 201 {
		t.Fatalf("create: %d %v", code, sc)
	}
	if pre := sc["pre_install"].([]any); len(pre) != 2 || pre[1] != "B=2" {
		t.Fatalf("pre_install lines: %v", sc["pre_install"])
	}
	if code, _, _ := e.do("POST", "/api/scripts", map[string]any{"name": "install NGINX", "source_type": "command", "install_command": "x"}, true); code != 400 {
		t.Fatalf("duplicate name: %d", code)
	}
	code, list, _ := e.do("GET", "/api/scripts", nil, false)
	items := list["list"].([]any)
	if code != 200 || len(items) != 1 || items[0].(map[string]any)["inputs"].(float64) != 1 {
		t.Fatalf("list: %v", list)
	}
	if _, has := items[0].(map[string]any)["body"]; has {
		t.Fatal("list must not include bodies")
	}
	id := int(sc["id"].(float64))
	if code, _, _ := e.do("DELETE", fmt.Sprintf("/api/scripts/%d", id), nil, true); code != 200 {
		t.Fatalf("delete: %d", code)
	}
}

func TestFileUploadAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	req := httptest.NewRequest("POST", "/api/files?name=../../etc/app.conf", strings.NewReader("key=value\n"))
	req.Header.Set("X-Requested-With", "SSHCab")
	req.Header.Set("Cookie", e.cookie)
	resp, err := e.app.Test(req, fiber.TestConfig{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 201 || !strings.Contains(string(raw), `"name":"app.conf"`) || !strings.Contains(string(raw), `"size":10`) {
		t.Fatalf("upload: %d %s", resp.StatusCode, raw)
	}
	code, list, _ := e.do("GET", "/api/files", nil, false)
	if code != 200 || len(list["list"].([]any)) != 1 {
		t.Fatalf("list: %v", list)
	}
}

func TestProcessAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	sid := e.addServer()

	code, body, _ := e.do("POST", "/api/processes", map[string]any{"name": strings.Repeat("x", 200), "type": "command", "server_ids": []int{sid}}, true)
	if code != 400 || body["fields"].(map[string]any)["name"] == nil {
		t.Fatalf("validation: %d %v", code, body)
	}

	code, chk, _ := e.do("POST", "/api/processes/check/command", map[string]any{"server_id": sid, "commands": "echo sample"}, true)
	if code != 200 || chk["stdout"] != "sample\n" {
		t.Fatalf("check: %d %v", code, chk)
	}

	code, p, _ := e.do("POST", "/api/processes", map[string]any{
		"name": "uptime", "type": "command", "server_ids": []int{sid},
		"command": map[string]any{"commands": "echo hello"}}, true)
	if code != 201 || p["status"] != "running" {
		t.Fatalf("start: %d %v", code, p)
	}
	id := int(p["id"].(float64))
	final := e.waitProcess(id)
	if final["status"] != "succeeded" || final["percent"].(float64) != 100 {
		t.Fatalf("final: %v", final)
	}

	_, ts, _ := e.do("GET", fmt.Sprintf("/api/processes/%d/targets", id), nil, false)
	tid := int(ts["list"].([]any)[0].(map[string]any)["id"].(float64))
	_, full, _ := e.do("GET", fmt.Sprintf("/api/processes/%d/targets/%d", id, tid), nil, false)
	if full["stdout"] != "hello\n" {
		t.Fatalf("target: %v", full)
	}
	_, groups, _ := e.do("GET", fmt.Sprintf("/api/processes/%d/groups", id), nil, false)
	if len(groups["outputs"].([]any)) != 1 || len(groups["errors"].([]any)) != 0 {
		t.Fatalf("groups: %v", groups)
	}
	_, hist, _ := e.do("GET", "/api/processes?state=history", nil, false)
	if len(hist["list"].([]any)) != 1 {
		t.Fatalf("history: %v", hist)
	}
	if code, _, _ := e.do("POST", fmt.Sprintf("/api/processes/%d/cancel", id), nil, true); code != 422 {
		t.Fatalf("cancel finished: %d", code)
	}
	_, ops, _ := e.do("GET", fmt.Sprintf("/api/servers/%d/operations", sid), nil, false)
	if len(ops["list"].([]any)) != 1 {
		t.Fatalf("server operations: %v", ops)
	}
	_, dash, _ := e.do("GET", "/api/dashboard", nil, false)
	if dash["processes"].(float64) != 1 {
		t.Fatalf("dashboard: %v", dash)
	}
}

func TestStreamRejectsCrossOrigin(t *testing.T) {
	e := newEnv(t)
	e.login()
	req := httptest.NewRequest("GET", "/api/processes/1/stream", nil)
	req.Header.Set("Cookie", e.cookie)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := e.app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("cross-origin upgrade: %d", resp.StatusCode)
	}
}

func TestOptionalNameAndDeleteHistory(t *testing.T) {
	e := newEnv(t)
	e.login()
	sid := e.addServer()
	var ids []int
	for i := 0; i < 3; i++ {
		code, p, _ := e.do("POST", "/api/processes", map[string]any{
			"type": "command", "server_ids": []int{sid}, "command": map[string]any{"commands": "echo hi"}}, true)
		if code != 201 || p["name"] != "" {
			t.Fatalf("start without name: %d %v", code, p)
		}
		ids = append(ids, int(p["id"].(float64)))
		e.waitProcess(ids[i])
	}
	if code, _, _ := e.do("DELETE", fmt.Sprintf("/api/processes/%d", ids[0]), nil, true); code != 200 {
		t.Fatalf("delete one: %d", code)
	}
	code, res, _ := e.do("POST", "/api/processes/delete", map[string]any{"ids": []int{ids[1], ids[2], 9999}}, true)
	if code != 200 || res["deleted"].(float64) != 2 {
		t.Fatalf("bulk delete: %d %v", code, res)
	}
	_, hist, _ := e.do("GET", "/api/processes?state=history", nil, false)
	if len(hist["list"].([]any)) != 0 {
		t.Fatalf("history not empty: %v", hist)
	}
	if code, _, _ := e.do("DELETE", fmt.Sprintf("/api/processes/%d", ids[0]), nil, true); code != 404 {
		t.Fatalf("delete missing: %d", code)
	}
}

func TestServerInfo(t *testing.T) {
	e := newEnv(t)
	e.login()
	sid := e.addServer()
	_, srv, _ := e.do("GET", fmt.Sprintf("/api/servers/%d", sid), nil, false)
	info, ok := srv["system_info"].(map[string]any)
	if !ok || info["kernel"] == "" || info["cpu_cores"].(float64) < 1 || info["memory_total"].(float64) <= 0 {
		t.Fatalf("info collected on add: %v", srv["system_info"])
	}
	code, srv, _ := e.do("POST", fmt.Sprintf("/api/servers/%d/system-info", sid), nil, true)
	if code != 200 || srv["system_info_at"] == nil {
		t.Fatalf("refresh: %d %v", code, srv)
	}
	_, list, _ := e.do("GET", "/api/servers", nil, false)
	if _, has := list["list"].([]any)[0].(map[string]any)["system_info"]; has {
		t.Fatal("the server list should not include system info")
	}
}
