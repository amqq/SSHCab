package api

import (
	"bytes"
	"io"
	"os"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/store"
)

func (s *server) listFiles(c fiber.Ctx) error {
	list, err := s.Files.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(list)
}

// uploadFile stores the raw request body in the library. The file name is
// passed as ?name=. The body is streamed to disk, never held in memory.
func (s *server) uploadFile(c fiber.Ctx) error {
	limit := int64(s.Config.Server.BodyLimit)
	if cl := c.Request().Header.ContentLength(); cl > 0 && int64(cl) > limit {
		return errBodyTooLarge
	}
	var body io.Reader
	if bs := c.Request().BodyStream(); bs != nil {
		body = bs
	} else {
		body = bytes.NewReader(c.Body())
	}
	timeout := s.Config.Server.ReadTimeout
	dr := &deadlineReader{r: body, max: limit, extend: func() {
		_ = c.RequestCtx().SetReadDeadline(time.Now().Add(timeout))
	}}
	f, err := s.Files.Upload(c.Context(), c.Query("name"), dr)
	if dr.tooBig {
		return errBodyTooLarge
	}
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(f)
}

func (s *server) deleteFile(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Files.Delete(c.Context(), id); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

type fileUseProcess struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	Status    string     `json:"status"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
}

type fileUsage struct {
	Running   []fileUseProcess `json:"running"`
	History   []fileUseProcess `json:"history"`
	Templates any              `json:"templates"`
}

// fileUsage lists where a library file is used: running processes,
// process history and templates.
func (s *server) fileUsage(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if _, err := s.Files.Get(c.Context(), id); err != nil {
		return err
	}
	procs, err := s.Store.Processes().ListWithFile(c.Context(), id)
	if err != nil {
		return err
	}
	tpls, err := s.Templates.FileRefs(c.Context(), id)
	if err != nil {
		return err
	}
	u := fileUsage{Running: []fileUseProcess{}, History: []fileUseProcess{}, Templates: tpls}
	for _, p := range procs {
		v := fileUseProcess{ID: p.ID, Name: p.Name, Type: p.Type, Status: p.Status, StartedAt: p.StartedAt, EndedAt: p.EndedAt}
		if p.Status == store.ProcessRunning {
			u.Running = append(u.Running, v)
		} else {
			u.History = append(u.History, v)
		}
	}
	return c.JSON(u)
}

// downloadFile sends a library file.
func (s *server) downloadFile(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	f, err := s.Files.Get(c.Context(), id)
	if err != nil {
		return err
	}
	fh, err := os.Open(s.Files.Path(f))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "the file is missing on disk")
	}
	return s.streamDownload(c, f.Name, f.Size, fh, fh.Close)
}
