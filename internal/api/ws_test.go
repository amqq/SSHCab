//go:build !windows

package api_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	ws "github.com/fasthttp/websocket"
	"github.com/gofiber/fiber/v3"
)

// serve runs the app on a real listener (WebSockets need one) and returns
// its base URL and a logged-in session cookie.
func (e *env) serve() (string, string) {
	e.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		e.t.Fatal(err)
	}
	go func() { _ = e.app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	e.t.Cleanup(func() { _ = e.app.Shutdown() })
	base := "http://" + ln.Addr().String()

	req, _ := http.NewRequest("POST", base+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "SSHCab")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == "sshcab_session" {
			e.cookie = c.Name + "=" + c.Value
		}
	}
	if e.cookie == "" {
		e.t.Fatal("login failed")
	}
	return base, e.cookie
}

func dialWS(t *testing.T, base, path, cookie, origin string) (*ws.Conn, int) {
	t.Helper()
	h := http.Header{}
	h.Set("Cookie", cookie)
	h.Set("Origin", origin)
	c, resp, err := ws.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+path, h)
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode
		}
		t.Fatal(err)
	}
	return c, 101
}

func TestTerminalWebSocket(t *testing.T) {
	e := newEnv(t)
	base, cookie := e.serve()
	e.login()
	id := e.addServer()

	if _, code := dialWS(t, base, fmt.Sprintf("/api/servers/%d/terminal", id), cookie, "http://evil.example"); code != 403 {
		t.Fatalf("cross-origin terminal: %d", code)
	}
	if _, code := dialWS(t, base, fmt.Sprintf("/api/servers/%d/terminal", id), "", base); code != 401 {
		t.Fatalf("terminal without session: %d", code)
	}

	c, _ := dialWS(t, base, fmt.Sprintf("/api/servers/%d/terminal?cols=100&rows=30", id), cookie, base)
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))

	kind, msg, err := c.ReadMessage()
	if err != nil || kind != ws.TextMessage || !strings.Contains(string(msg), `"ready"`) {
		t.Fatalf("ready: %d %s %v", kind, msg, err)
	}
	_ = c.WriteMessage(ws.TextMessage, []byte(`{"type":"resize","cols":90,"rows":20}`))
	_ = c.WriteMessage(ws.BinaryMessage, []byte("echo sum=$((40+2)); stty size\r"))

	var out strings.Builder
	for !strings.Contains(out.String(), "sum=42") || !strings.Contains(out.String(), "20 90") {
		kind, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v (output so far %q)", err, out.String())
		}
		if kind == ws.BinaryMessage {
			out.Write(msg)
		}
	}

	// Ctrl+C interrupts a running command; the shell stays usable.
	_ = c.WriteMessage(ws.BinaryMessage, []byte("sleep 30\r"))
	time.Sleep(300 * time.Millisecond)
	_ = c.WriteMessage(ws.BinaryMessage, []byte{3})
	_ = c.WriteMessage(ws.BinaryMessage, []byte("echo after-interrupt\r"))
	out.Reset()
	for !strings.Contains(out.String(), "after-interrupt\r\n") {
		kind, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("after ctrl+c: %v (%q)", err, out.String())
		}
		if kind == ws.BinaryMessage {
			out.Write(msg)
		}
	}

	_ = c.WriteMessage(ws.BinaryMessage, []byte("exit\r"))
	for {
		kind, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("waiting for close message: %v", err)
		}
		if kind == ws.TextMessage && strings.Contains(string(msg), "The shell exited") {
			break
		}
	}
}

func TestMonitorWebSocket(t *testing.T) {
	e := newEnv(t)
	base, cookie := e.serve()
	e.login()
	id := e.addServer()
	if code, _, _ := e.do("PUT", "/api/settings", map[string]any{"monitoring_interval": "2s"}, true); code != 200 {
		t.Fatalf("settings: %d", code)
	}

	c, _ := dialWS(t, base, fmt.Sprintf("/api/servers/%d/monitor", id), cookie, base)
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	for i := 0; i < 2; i++ {
		_, msg, err := c.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		var ev struct {
			Type   string `json:"type"`
			Sample struct {
				CPUs        int    `json:"cpus"`
				MemoryTotal uint64 `json:"memory_total"`
			} `json:"sample"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(msg, &ev)
		if ev.Type != "sample" || ev.Sample.CPUs == 0 || ev.Sample.MemoryTotal == 0 {
			t.Fatalf("sample %d: %s", i, msg)
		}
	}
}
