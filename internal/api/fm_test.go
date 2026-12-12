//go:build !windows

package api_test

import (
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

// raw sends a request with a raw body and returns status and body.
func (e *env) raw(method, target, body string) (int, string, map[string]string) {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-Requested-With", "SSHCab")
	req.Header.Set("Cookie", e.cookie)
	resp, err := e.app.Test(req, fiber.TestConfig{Timeout: 20 * time.Second})
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	h := map[string]string{"disposition": resp.Header.Get("Content-Disposition")}
	return resp.StatusCode, string(b), h
}

func TestFileManager(t *testing.T) {
	e := newEnv(t)
	e.login()
	sid := e.addServer()
	root := t.TempDir() // the test SSH server uses this machine's file system
	base := fmt.Sprintf("/api/servers/%d/fs", sid)
	q := url.QueryEscape

	// Upload, then refuse to replace without overwrite=1.
	code, body, _ := e.raw("POST", base+"/upload?dir="+q(root)+"&name=hello.txt", "hello world\n")
	if code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "hello.txt")); string(b) != "hello world\n" {
		t.Fatalf("content %q", b)
	}
	if code, _, _ := e.raw("POST", base+"/upload?dir="+q(root)+"&name=hello.txt", "x"); code != 409 {
		t.Fatalf("replace without overwrite: %d", code)
	}
	if code, _, _ := e.raw("POST", base+"/upload?dir="+q(root)+"&name=hello.txt&overwrite=1", "v2"); code != 201 {
		t.Fatalf("overwrite: %d", code)
	}
	if code, _, _ := e.raw("POST", base+"/upload?dir="+q(root)+"&name="+q("../evil"), "x"); code != 400 {
		t.Fatalf("name with a slash: %d", code)
	}

	// Folder, rename, list.
	if code, _, _ := e.do("POST", base+"/mkdir", map[string]string{"path": root + "/sub"}, true); code != 201 {
		t.Fatalf("mkdir: %d", code)
	}
	_ = os.WriteFile(filepath.Join(root, "sub", "inner.txt"), []byte("x"), 0o600)
	if code, _, _ := e.do("POST", base+"/rename", map[string]string{"from": root + "/hello.txt", "to": root + "/greeting.txt"}, true); code != 200 {
		t.Fatalf("rename: %d", code)
	}
	code, list, _ := e.do("GET", base+"/list?path="+q(root), nil, false)
	entries := list["entries"].([]any)
	if code != 200 || len(entries) != 2 || entries[0].(map[string]any)["type"] != "dir" || entries[1].(map[string]any)["name"] != "greeting.txt" {
		t.Fatalf("list: %d %v", code, list)
	}
	if code, _, _ := e.do("GET", base+"/list?path=relative/dir", nil, false); code != 400 {
		t.Fatalf("relative path: %d", code)
	}
	if code, _, _ := e.do("GET", base+"/list?path="+q(root+"/missing"), nil, false); code != 422 {
		t.Fatalf("missing dir: %d", code)
	}
	code, home, _ := e.do("GET", base+"/list", nil, false)
	if code != 200 || home["path"] != home["home"] {
		t.Fatalf("home: %d %v", code, home["path"])
	}

	// Download a file; folders are refused.
	code, data, h := e.raw("GET", base+"/download?path="+q(root+"/greeting.txt"), "")
	if code != 200 || data != "v2" || !strings.Contains(h["disposition"], `filename="greeting.txt"`) {
		t.Fatalf("download: %d %q %v", code, data, h)
	}
	if code, _, _ := e.raw("GET", base+"/download?path="+q(root+"/sub"), ""); code != 422 {
		t.Fatalf("download folder: %d", code)
	}

	// Delete a non-empty folder and a file.
	if code, _, _ := e.do("POST", base+"/delete", map[string]string{"path": root + "/sub"}, true); code != 200 {
		t.Fatalf("delete folder: %d", code)
	}
	if code, _, _ := e.do("POST", base+"/delete", map[string]string{"path": "/"}, true); code != 422 {
		t.Fatalf("delete root: %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, "sub")); err == nil {
		t.Fatal("folder not deleted")
	}
}

func TestLogsAPI(t *testing.T) {
	e := newEnv(t)
	e.login()
	logFile := e.cfg.Logging.File()
	_ = os.MkdirAll(filepath.Dir(logFile), 0o750)
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, fmt.Sprintf(`{"time":"2026-12-06T10:00:%02dZ","level":"%s","msg":"entry %d"}`, i, map[bool]string{true: "WARN", false: "INFO"}[i%3 == 0], i))
	}
	_ = os.WriteFile(logFile, []byte(strings.Join(lines, "\n")+"\n"), 0o600)

	code, res, _ := e.do("GET", "/api/logs?limit=10", nil, false)
	entries := res["entries"].([]any)
	if code != 200 || res["available"] != true || len(entries) != 10 || entries[0].(map[string]any)["msg"] != "entry 29" {
		t.Fatalf("logs: %d %v", code, res)
	}
	next := int(res["next"].(float64))
	_, older, _ := e.do("GET", fmt.Sprintf("/api/logs?limit=10&before=%d", next), nil, false)
	if older["entries"].([]any)[0].(map[string]any)["msg"] != "entry 19" {
		t.Fatalf("older: %v", older)
	}
	_, warn, _ := e.do("GET", "/api/logs?level=WARN&q=entry%202", nil, false)
	// WARN entries are every third one; "entry 2" matches 2 and 20-29: WARN ones are 21, 24, 27.
	if n := len(warn["entries"].([]any)); n != 3 {
		t.Fatalf("warn+search returned %d: %v", n, warn)
	}
	for _, x := range warn["entries"].([]any) {
		m := x.(map[string]any)
		if m["level"] != "WARN" || !strings.Contains(m["msg"].(string), "entry 2") {
			t.Fatalf("filter: %v", m)
		}
	}
}

func TestLibraryUsageAndDownload(t *testing.T) {
	e := newEnv(t)
	e.login()
	sid := e.addServer()
	code, body, _ := e.raw("POST", "/api/files?name=site.conf", "server {}\n")
	if code != 201 {
		t.Fatalf("upload: %d %s", code, body)
	}
	_, files, _ := e.do("GET", "/api/files", nil, false)
	fid := int(files["list"].([]any)[0].(map[string]any)["id"].(float64))

	code, data, h := e.raw("GET", fmt.Sprintf("/api/files/%d/download", fid), "")
	if code != 200 || data != "server {}\n" || !strings.Contains(h["disposition"], "site.conf") {
		t.Fatalf("download: %d %q %v", code, data, h)
	}

	dest := t.TempDir()
	_, p, _ := e.do("POST", "/api/processes", map[string]any{"name": "ship", "type": "upload", "server_ids": []int{sid},
		"upload": map[string]any{"source": "library", "file_id": fid, "dest_dir": dest}}, true)
	e.waitProcess(int(p["id"].(float64)))
	code, tpl, _ := e.do("POST", "/api/templates", map[string]any{"name": "uses file", "steps": []map[string]any{
		{"id": "u", "type": "upload", "upload": map[string]any{"source": "library", "file_id": fid, "dest_dir": dest, "file_name": "x.conf"}}}}, true)
	if code != 201 {
		t.Fatalf("template: %d %v", code, tpl)
	}

	code, use, _ := e.do("GET", fmt.Sprintf("/api/files/%d/usage", fid), nil, false)
	if code != 200 || len(use["history"].([]any)) != 1 || len(use["running"].([]any)) != 0 || len(use["templates"].([]any)) != 1 {
		t.Fatalf("usage: %d %v", code, use)
	}
	if use["templates"].([]any)[0].(map[string]any)["name"] != "uses file" {
		t.Fatalf("template ref: %v", use)
	}
}
