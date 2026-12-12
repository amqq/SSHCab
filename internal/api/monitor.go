package api

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/monitor"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/textutil"
)

const monitorCommandTimeout = 20 * time.Second

// monitorStream polls one server over a single SSH connection while the
// Monitoring tab is open, at Settings > Monitoring > Server monitoring
// interval (re-read on every tick).
func (s *server) monitorStream() fiber.Handler {
	return websocket.New(func(conn *websocket.Conn) {
		defer s.trackWS(conn)()
		extend := wsKeepalive(conn)
		w := &wsWriter{conn: conn}
		fail := func(msg string) { _ = w.json(map[string]string{"type": "error", "message": msg}) }

		id, _ := strconv.ParseInt(conn.Params("id"), 10, 64)
		srv, err := s.Store.Servers().Get(context.Background(), id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				fail("server not found")
			} else {
				fail("could not load the server")
			}
			return
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// Stop when the browser goes away.
		go func() {
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					cancel()
					return
				}
				extend()
			}
		}()
		go w.pingLoop(ctx.Done())

		client, err := s.Servers.Connect(ctx, srv, s.Servers.Options())
		if err != nil {
			if ctx.Err() == nil {
				fail("SSH connection failed: " + err.Error())
			}
			return
		}
		defer client.Close()

		var prev *monitor.Sample
		for {
			rctx, rcancel := context.WithTimeout(ctx, monitorCommandTimeout)
			res, err := client.RunScript(rctx, monitor.Command, 512<<10)
			rcancel()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				fail("Lost the connection to the server: " + err.Error())
				return
			}
			if res.Truncated {
				fail("the server's monitoring output is too large")
				return
			}
			sample, err := monitor.Parse(res.Stdout, time.Now().UTC(), prev)
			if err != nil {
				msg := err.Error()
				if e := strings.TrimSpace(res.Stderr); e != "" {
					msg += " (" + textutil.Cut(e, 200) + ")"
				}
				fail(msg)
				return
			}
			first := prev == nil
			prev = &sample
			if !first { // the first sample has no CPU and network rates yet
				if err := w.json(map[string]any{"type": "sample", "sample": sample}); err != nil {
					return
				}
			}
			wait := s.Settings.Get().MonitoringInterval.D()
			if first {
				wait = time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}, websocket.Config{Origins: []string{"*"}}) // origin checked by wsGuard
}
