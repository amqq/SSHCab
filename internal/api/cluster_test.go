//go:build !windows

package api_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	ws "github.com/fasthttp/websocket"

	"github.com/amqq/SSHCab/internal/sshx/sshtest"
)

type clusterClient struct {
	t   *testing.T
	c   *ws.Conn
	out map[uint32]*strings.Builder
}

// next reads until a JSON message of the given type arrives, collecting
// terminal output on the way.
func (cc *clusterClient) next(typ string) map[string]any {
	cc.t.Helper()
	for {
		kind, msg, err := cc.c.ReadMessage()
		if err != nil {
			cc.t.Fatalf("waiting for %s: %v", typ, err)
		}
		if kind == ws.BinaryMessage {
			cc.output(msg)
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(msg, &m)
		if m["type"] == typ {
			return m
		}
		if m["type"] == "error" {
			cc.t.Fatalf("error while waiting for %s: %v", typ, m["message"])
		}
	}
}

func (cc *clusterClient) output(msg []byte) {
	id := binary.BigEndian.Uint32(msg)
	if cc.out[id] == nil {
		cc.out[id] = &strings.Builder{}
	}
	cc.out[id].Write(msg[4:])
}

func (cc *clusterClient) waitOutput(id uint32, text string) {
	cc.t.Helper()
	for cc.out[id] == nil || !strings.Contains(cc.out[id].String(), text) {
		kind, msg, err := cc.c.ReadMessage()
		if err != nil {
			cc.t.Fatalf("waiting for %q: %v", text, err)
		}
		if kind == ws.BinaryMessage {
			cc.output(msg)
		}
	}
}

func (cc *clusterClient) send(v any) {
	b, _ := json.Marshal(v)
	_ = cc.c.WriteMessage(ws.TextMessage, b)
}

func (cc *clusterClient) input(target uint32, s string) {
	frame := binary.BigEndian.AppendUint32(nil, target)
	_ = cc.c.WriteMessage(ws.BinaryMessage, append(frame, s...))
}

// loginCookie logs in again and returns the new session's cookie.
func loginCookie(t *testing.T, base string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", base+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "SSHCab")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == "sshcab_session" {
			return c.Name + "=" + c.Value
		}
	}
	t.Fatal("login failed")
	return ""
}

func TestClusterWebSocket(t *testing.T) {
	e := newEnv(t)
	base, cookie := e.serve()
	e.login()
	a := e.addServer()
	second, err := sshtest.Start("127.0.0.1:0", "tester", "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	code, srv, _ := e.do("POST", "/api/servers", map[string]any{
		"host": second.Host, "port": second.Port, "username": "tester", "password": "pw"}, true)
	if code != 201 {
		t.Fatalf("add server: %d %v", code, srv)
	}
	b := int(srv["id"].(float64))

	if _, code := dialWS(t, base, "/api/cluster/ws", cookie, "http://evil.example"); code != 403 {
		t.Fatalf("cross-origin: %d", code)
	}
	if _, code := dialWS(t, base, "/api/cluster/ws", "", base); code != 401 {
		t.Fatalf("without session: %d", code)
	}

	c, _ := dialWS(t, base, "/api/cluster/ws", cookie, base)
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
	cc := &clusterClient{t: t, c: c, out: map[uint32]*strings.Builder{}}
	cc.send(map[string]any{"type": "start", "server_ids": []int{a, b}, "reference_id": a, "cols": 100, "rows": 30})
	sid, _ := cc.next("session")["id"].(string)
	if sid == "" {
		t.Fatal("no session id")
	}
	for ready := false; !ready; {
		st := cc.next("state")
		if int(st["ref"].(float64)) != a || len(st["members"].([]any)) != 2 {
			t.Fatalf("state %v", st)
		}
		ready = true
		for _, m := range st["members"].([]any) {
			mm := m.(map[string]any)
			ready = ready && mm["state"] == "connected" && mm["compare"] != "pending"
		}
	}

	// Typed into the reference: runs on both, only the reference is streamed.
	cc.input(0, "echo ws-$((40+2))\r")
	cc.waitOutput(uint32(a), "ws-42")
	cc.send(map[string]any{"type": "watch", "id": b})
	cc.next("reset")
	cc.waitOutput(uint32(b), "ws-42")

	// "Type only here".
	cc.input(uint32(b), "echo solo-$((2*3))\r")
	cc.waitOutput(uint32(b), "solo-6")

	cc.send(map[string]any{"type": "reference", "id": b})
	for {
		st := cc.next("state")
		if int(st["ref"].(float64)) == b {
			break
		}
	}

	// Another login cannot resume the session.
	other := loginCookie(t, base)
	o, _ := dialWS(t, base, "/api/cluster/ws?resume="+sid, other, base)
	_ = o.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, msg, err := o.ReadMessage()
	if err != nil || !strings.Contains(string(msg), `"closed"`) {
		t.Fatalf("other owner: %s %v", msg, err)
	}
	_ = o.Close()

	// Resuming replaces the first connection and replays the reference.
	c2, _ := dialWS(t, base, "/api/cluster/ws?resume="+sid, cookie, base)
	defer c2.Close()
	_ = c2.SetReadDeadline(time.Now().Add(20 * time.Second))
	cc2 := &clusterClient{t: t, c: c2, out: map[uint32]*strings.Builder{}}
	if got, _ := cc2.next("session")["id"].(string); got != sid {
		t.Fatalf("resumed %q", got)
	}
	cc2.waitOutput(uint32(b), "solo-6")

	cc2.send(map[string]any{"type": "close_all"})
	if r := cc2.next("closed"); !strings.Contains(fmt.Sprint(r["reason"]), "closed") {
		t.Fatalf("closed %v", r)
	}
}
