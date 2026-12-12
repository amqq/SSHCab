package api

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/process"
)

func (s *server) startProcess(c fiber.Ctx) error {
	var spec process.Spec
	if err := readJSON(c, &spec); err != nil {
		return err
	}
	v, err := s.Processes.Start(c.Context(), spec)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(v)
}

func (s *server) listProcesses(c fiber.Ctx) error {
	active := c.Query("state", "active") != "history"
	list, err := s.Processes.List(c.Context(), active)
	if err != nil {
		return err
	}
	return c.JSON(list)
}

func (s *server) getProcess(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	v, err := s.Processes.Get(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(v)
}

func (s *server) processTargets(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	ts, err := s.Processes.Targets(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(ts)
}

func (s *server) processTarget(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	tid, err := strconv.ParseInt(c.Params("tid"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "not found")
	}
	v, err := s.Processes.Target(c.Context(), id, tid)
	if err != nil {
		return err
	}
	return c.JSON(v)
}

func (s *server) processGroups(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if _, err := s.Processes.Get(c.Context(), id); err != nil {
		return err
	}
	outputs, err := s.Processes.Groups(c.Context(), id, false)
	if err != nil {
		return err
	}
	errs, err := s.Processes.Groups(c.Context(), id, true)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"outputs": outputs, "errors": errs})
}

func (s *server) cancelProcess(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Processes.Cancel(id); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

type checkCommandRequest struct {
	ServerID int64  `json:"server_id"`
	Commands string `json:"commands"`
}

func (s *server) checkCommand(c fiber.Ctx) error {
	var req checkCommandRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	res, err := s.Processes.CheckCommand(c.Context(), req.ServerID, req.Commands)
	if err != nil {
		return err
	}
	return c.JSON(res)
}

type checkUploadRequest struct {
	ServerIDs []int64 `json:"server_ids"`
	GroupIDs  []int64 `json:"group_ids"`
	DestDir   string  `json:"dest_dir"`
	FileName  string  `json:"file_name"`
}

func (s *server) checkUpload(c fiber.Ctx) error {
	var req checkUploadRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	res, err := s.Processes.CheckUpload(c.Context(), req.ServerIDs, req.GroupIDs, req.DestDir, req.FileName)
	if err != nil {
		return err
	}
	return c.JSON(res)
}

// --- live stream -------------------------------------------------------------

func (s *server) processStream() fiber.Handler {
	return websocket.New(func(conn *websocket.Conn) {
		defer s.trackWS(conn)()
		extend := wsKeepalive(conn)
		pid, _ := strconv.ParseInt(conn.Params("id"), 10, 64)
		tid, _ := strconv.ParseInt(conn.Query("target"), 10, 64)

		write := func(v any) error {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
			return conn.WriteMessage(websocket.TextMessage, b)
		}

		sub, initial, err := s.Processes.Subscribe(context.Background(), pid, tid)
		if err != nil {
			_ = write(map[string]string{"type": "error", "error": "process not found"})
			return
		}
		if sub != nil {
			defer s.Processes.Hub().Unsubscribe(sub)
		}
		for _, ev := range initial {
			if write(ev) != nil {
				return
			}
		}
		if sub == nil {
			_ = write(map[string]string{"type": "end"})
			return
		}

		closed := make(chan struct{})
		go func() {
			defer close(closed)
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
				extend()
			}
		}()
		ping := time.NewTicker(wsPingEvery)
		defer ping.Stop()
		for {
			select {
			case ev, ok := <-sub.C:
				if !ok {
					if sub.Dropped() {
						// Too slow to keep up: the client reconnects and gets a
						// fresh snapshot. Not the end of the process.
						_ = write(map[string]string{"type": "lagged"})
					} else {
						_ = write(map[string]string{"type": "end"})
					}
					return
				}
				if err := write(ev); err != nil {
					return
				}
			case <-ping.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteTimeout)); err != nil {
					return
				}
			case <-closed:
				return
			}
		}
	}, websocket.Config{Origins: []string{"*"}}) // origin is checked by wsGuard
}

// --- history ------------------------------------------------------------------

type deleteProcessesRequest struct {
	IDs []int64 `json:"ids"`
}

// deleteProcesses removes finished processes from history (bulk).
func (s *server) deleteProcesses(c fiber.Ctx) error {
	var req deleteProcessesRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if len(req.IDs) == 0 || len(req.IDs) > 1000 {
		return fiber.NewError(fiber.StatusBadRequest, "select 1 to 1000 processes")
	}
	n, err := s.Processes.Delete(c.Context(), req.IDs)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"deleted": n})
}

// deleteProcess removes one finished process from history.
func (s *server) deleteProcess(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if _, err := s.Processes.Get(c.Context(), id); err != nil {
		return err
	}
	n, err := s.Processes.Delete(c.Context(), []int64{id})
	if err != nil {
		return err
	}
	if n == 0 {
		return &apperr.Unprocessable{Msg: "the process is still running; cancel it first"}
	}
	return c.JSON(fiber.Map{"deleted": n})
}
