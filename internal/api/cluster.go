package api

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/cluster"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
)

// Cluster Terminal protocol over one WebSocket (/api/cluster/ws):
//
//	browser -> SSHCab: binary frames = 4-byte big-endian target server id
//	                   (0 = reference and attached terminals) + keystrokes;
//	                   text frames = JSON requests: start, add, remove,
//	                   attach, reference, watch, resize, reconnect,
//	                   clear_warnings, close_all
//	SSHCab -> browser: binary frames = 4-byte server id + terminal output
//	                   of the reference or the watched terminal;
//	                   text frames = JSON: session, state, size, reset,
//	                   previews, warnings, warning, error, closed
//
// "?resume=<id>" reattaches to a running session of the same login.

const localOwner = "cluster_owner"

type clusterRequest struct {
	Type        string  `json:"type"`
	ID          int64   `json:"id"`
	IDs         []int64 `json:"server_ids"`
	ReferenceID int64   `json:"reference_id"`
	On          bool    `json:"on"`
	Cols        int     `json:"cols"`
	Rows        int     `json:"rows"`
}

// clusterOwner identifies the login that owns cluster sessions by a hash
// of its session cookie.
func (s *server) clusterOwner(c fiber.Ctx) error {
	id := "cookie:" + c.Cookies(s.Config.Auth.Session.CookieName)
	if tok, ok := c.Locals(localToken).(store.APIToken); ok {
		id = fmt.Sprintf("token:%d", tok.ID)
	}
	sum := sha256.Sum256([]byte(id))
	c.Locals(localOwner, hex.EncodeToString(sum[:]))
	return c.Next()
}

func (s *server) clusterStream() fiber.Handler {
	return websocket.New(func(conn *websocket.Conn) {
		defer s.trackWS(conn)()
		extend := wsKeepalive(conn)
		w := &wsWriter{conn: conn}
		fail := func(msg string) { _ = w.json(map[string]string{"type": "error", "message": msg}) }
		owner, _ := conn.Locals(localOwner).(string)
		clientIP, _ := conn.Locals(localIP).(string)

		var sess *cluster.Session
		if id := conn.Query("resume"); id != "" {
			var err error
			if sess, err = s.Cluster.Get(id, owner); err != nil {
				_ = w.json(map[string]string{"type": "closed", "reason": "The cluster terminal session has ended"})
				return
			}
		} else {
			_ = conn.SetReadDeadline(time.Now().Add(time.Minute))
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var req clusterRequest
			if kind != websocket.TextMessage || json.Unmarshal(msg, &req) != nil || req.Type != "start" {
				fail("expected a start request")
				return
			}
			sess, err = s.Cluster.Create(context.Background(), owner, req.IDs, req.ReferenceID, req.Cols, req.Rows)
			if err != nil {
				fail(err.Error())
				return
			}
			extend()
		}
		s.Log.Info("cluster terminal connected", "cluster_session", sess.ID[:8], "ip", clientIP)

		st := sess.Attach()
		writerDone := make(chan struct{})
		defer func() {
			// Let the writer send what is queued (such as "closed") before
			// the deferred conn.Close.
			sess.Detach(st)
			<-writerDone
		}()

		// Session events -> browser. A failed write closes the socket, which
		// ends the read loop below.
		go func() {
			defer close(writerDone)
			defer conn.Close()
			for ev := range st.C {
				var err error
				if ev.Data != nil {
					frame := make([]byte, 4+len(ev.Data))
					binary.BigEndian.PutUint32(frame, uint32(ev.Server)) //nolint:gosec // server ids are small positive integers
					copy(frame[4:], ev.Data)
					err = w.write(websocket.BinaryMessage, frame)
				} else {
					err = w.json(ev.Msg)
				}
				if err != nil {
					return
				}
			}
		}()

		stopPing := make(chan struct{})
		defer close(stopPing)
		go w.pingLoop(stopPing)

		// Browser -> session.
		for {
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			extend()
			if kind == websocket.BinaryMessage {
				if len(msg) > 4 {
					sess.Input(int64(binary.BigEndian.Uint32(msg)), msg[4:])
				}
				continue
			}
			var req clusterRequest
			if json.Unmarshal(msg, &req) != nil {
				continue
			}
			if err := s.clusterRequest(sess, req); err != nil {
				if errors.Is(err, cluster.ErrNotFound) {
					err = errors.New("that terminal is no longer in the session")
				}
				fail(err.Error())
			}
			if req.Type == "close_all" {
				return
			}
		}
	}, websocket.Config{Origins: []string{"*"}}) // origin checked by wsGuard
}

func (s *server) clusterRequest(sess *cluster.Session, req clusterRequest) error {
	switch req.Type {
	case "add":
		return sess.Add(context.Background(), req.IDs)
	case "remove":
		return sess.Remove(req.ID)
	case "attach":
		return sess.SetAttached(req.ID, req.On)
	case "reference":
		return sess.SetReference(req.ID)
	case "watch":
		return sess.Watch(req.ID)
	case "resize":
		sess.Resize(req.Cols, req.Rows)
	case "reconnect":
		return sess.Reconnect(req.ID)
	case "clear_warnings":
		sess.ClearWarnings()
	case "close_all":
		sess.Close("All terminals were closed")
	}
	return nil
}

// ClusterBackend connects cluster sessions to the server inventory.
func ClusterBackend(st store.Store, srv *servers.Service, ssh *sshx.Manager) cluster.Backend {
	return &clusterBackend{st: st, srv: srv, ssh: ssh}
}

type clusterBackend struct {
	st  store.Store
	srv *servers.Service
	ssh *sshx.Manager
}

func (b *clusterBackend) get(ctx context.Context, id int64) (store.Server, error) {
	srv, err := b.st.Servers().Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return srv, cluster.ErrNotFound
	}
	return srv, err
}

func (b *clusterBackend) Lookup(ctx context.Context, id int64) (cluster.Info, error) {
	srv, err := b.get(ctx, id)
	if err != nil {
		return cluster.Info{}, err
	}
	name := srv.Name
	if name == "" {
		name = srv.Host
	}
	return cluster.Info{Name: name, Host: srv.Host}, nil
}

func (b *clusterBackend) Dial(ctx context.Context, id int64) (*sshx.Client, error) {
	srv, err := b.get(ctx, id)
	if err != nil {
		return nil, err
	}
	return b.srv.Connect(ctx, srv, b.srv.Options())
}
