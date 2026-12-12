package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/store"
)

// Terminal protocol over one WebSocket:
//
//	browser -> SSHCab: binary frames = keystrokes; text frames = JSON
//	                   {"type":"resize","cols":N,"rows":N}
//	SSHCab -> browser: binary frames = terminal output; text frames = JSON
//	                   {"type":"ready"|"error"|"closed","message":"..."}
//
// The SSH session is opened by SSHCab with the server's stored credentials;
// credentials never reach the browser.

type termControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type wsMessage struct {
	kind int
	data []byte
}

func (s *server) terminalStream() fiber.Handler {
	return websocket.New(func(conn *websocket.Conn) {
		defer s.trackWS(conn)()
		extend := wsKeepalive(conn)
		w := &wsWriter{conn: conn}
		fail := func(msg string) { _ = w.json(map[string]string{"type": "error", "message": msg}) }

		id, _ := strconv.ParseInt(conn.Params("id"), 10, 64)
		cols, _ := strconv.Atoi(conn.Query("cols", "120"))
		rows, _ := strconv.Atoi(conn.Query("rows", "32"))

		srv, err := s.Store.Servers().Get(context.Background(), id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				fail("server not found")
			} else {
				fail("could not load the server")
			}
			return
		}

		// Browser -> channel. Started before dialing so that closing the tab
		// cancels a connection that is waiting for a free SSH slot.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		in := make(chan wsMessage, 64)
		go func() {
			defer close(in)
			defer cancel()
			for {
				kind, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				extend()
				select {
				case in <- wsMessage{kind, msg}:
				case <-ctx.Done():
					return
				}
			}
		}()

		client, err := s.Servers.Connect(ctx, srv, s.Servers.Options())
		if err != nil {
			if ctx.Err() == nil {
				fail("SSH connection failed: " + err.Error())
			}
			return
		}
		defer client.Close()

		sh, err := client.OpenShell(cols, rows)
		if err != nil {
			fail(err.Error())
			return
		}
		defer sh.Close()

		clientIP, _ := conn.Locals(localIP).(string)
		s.Log.Info("terminal opened", "server", srv.ID, "host", srv.Host, "ip", clientIP)
		started := time.Now()
		defer func() {
			s.Log.Info("terminal closed", "server", srv.ID, "duration", time.Since(started).Round(time.Second).String())
		}()
		if err := w.json(map[string]string{"type": "ready", "message": fmt.Sprintf("Connected to %s (%s)", srv.Name, srv.Host)}); err != nil {
			return
		}

		// The first reason wins; later senders never block.
		done := make(chan string, 1)
		end := func(reason string) {
			select {
			case done <- reason:
			default:
			}
		}
		// Idle timeout (Settings > Terminal), reset by every keystroke.
		idle := s.Settings.Get().TerminalIdleTimeout.D()
		var idleTimer *time.Timer
		if idle > 0 {
			idleTimer = time.AfterFunc(idle, func() {
				end(fmt.Sprintf("Session closed after %s without input", idle))
			})
			defer idleTimer.Stop()
		}

		// Shell output -> browser.
		go func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := sh.Output.Read(buf)
				if n > 0 {
					if werr := w.write(websocket.BinaryMessage, buf[:n]); werr != nil {
						end("")
						return
					}
				}
				if err != nil {
					if errors.Is(err, io.EOF) {
						end("The shell exited")
					} else {
						end("Connection to the server lost")
					}
					return
				}
			}
		}()

		// Browser -> shell.
		go func() {
			for m := range in {
				if idleTimer != nil {
					idleTimer.Reset(idle)
				}
				switch m.kind {
				case websocket.BinaryMessage:
					if _, err := sh.Stdin.Write(m.data); err != nil {
						end("Connection to the server lost")
						return
					}
				case websocket.TextMessage:
					var ctl termControl
					if json.Unmarshal(m.data, &ctl) == nil && ctl.Type == "resize" && ctl.Cols > 0 && ctl.Rows > 0 {
						_ = sh.Resize(ctl.Cols, ctl.Rows)
					}
				}
			}
			end("") // the browser went away
		}()

		stopPing := make(chan struct{})
		defer close(stopPing)
		go w.pingLoop(stopPing)
		if reason := <-done; reason != "" {
			_ = w.json(map[string]string{"type": "closed", "message": reason})
		}
	}, websocket.Config{Origins: []string{"*"}}) // origin checked by wsGuard
}
