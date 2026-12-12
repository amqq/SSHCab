// WebSocket plumbing shared by the terminal, monitor, cluster and process
// streams: the origin check, serialised writes, pings and read deadlines.

package api

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"
)

const (
	wsWriteTimeout = 10 * time.Second
	wsPingEvery    = 30 * time.Second
	// wsReadTimeout closes a connection whose browser answers neither
	// messages nor pings for two ping intervals.
	wsReadTimeout = 2*wsPingEvery + wsWriteTimeout
	wsReadLimit   = 1 << 20 // largest accepted frame
)

// wsGuard runs before the WebSocket upgrade: it requires an upgrade request
// from the panel's own origin (the session cookie was checked already).
func (s *server) wsGuard(c fiber.Ctx) error {
	if !websocket.IsWebSocketUpgrade(c) {
		return fiber.NewError(fiber.StatusUpgradeRequired, "WebSocket upgrade required")
	}
	if viaToken(c) {
		return c.Next() // API clients are not browsers; the token authenticates them
	}
	if !sameOrigin(c, c.Get("Origin")) {
		// Not counted as a failed request: any web page can make a browser
		// send this, and it must not get the admin's IP blocked.
		c.Locals(localNoFailCount, true)
		return fiber.NewError(fiber.StatusForbidden, "cross-origin WebSocket rejected")
	}
	return c.Next()
}

// wsWriter serialises writes to a WebSocket connection.
type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (w *wsWriter) json(v any) error {
	b, _ := json.Marshal(v)
	return w.write(websocket.TextMessage, b)
}

func (w *wsWriter) write(kind int, b []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return w.conn.WriteMessage(kind, b)
}

func (w *wsWriter) ping() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteTimeout))
}

// pingLoop pings the browser until stop is closed or a ping fails.
func (w *wsWriter) pingLoop(stop <-chan struct{}) {
	t := time.NewTicker(wsPingEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if w.ping() != nil {
				return
			}
		}
	}
}

// trackWS ties a WebSocket to the server's lifetime: the socket is closed
// when the server stops (the websocket middleware keeps hijacked
// connections open), and Conns counts the handler. Call the result when
// the handler returns.
func (s *server) trackWS(conn *websocket.Conn) (done func()) {
	if s.Conns != nil {
		s.Conns.Add(1)
	}
	stop := func() bool { return false }
	if s.Context != nil {
		stop = context.AfterFunc(s.Context, func() { _ = conn.Close() })
	}
	return func() {
		stop()
		_ = conn.Close()
		if s.Conns != nil {
			s.Conns.Done()
		}
	}
}

// wsKeepalive caps incoming frames and makes reads fail when the browser
// stops answering pings, so handlers notice dead connections. The returned
// function extends the deadline; call it after every message read.
func wsKeepalive(conn *websocket.Conn) func() {
	conn.SetReadLimit(wsReadLimit)
	extend := func() { _ = conn.SetReadDeadline(time.Now().Add(wsReadTimeout)) }
	extend()
	conn.SetPongHandler(func(string) error { extend(); return nil })
	return extend
}
