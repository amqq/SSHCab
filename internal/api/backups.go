package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/apperr"
)

// backupPasswordHeader carries the password of a backup being restored,
// base64-encoded (UTF-8), because the request body is the backup file.
const backupPasswordHeader = "X-Backup-Password"

func (s *server) listBackups(c fiber.Ctx) error {
	list, err := s.Backups.List()
	if err != nil {
		return err
	}
	return c.JSON(list)
}

func (s *server) backupEstimate(c fiber.Ctx) error {
	e, err := s.Backups.Estimate(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(e)
}

type createBackupRequest struct {
	Password     string `json:"password"`
	IncludeFiles bool   `json:"include_files"`
}

func (s *server) createBackup(c fiber.Ctx) error {
	var req createBackupRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	job, err := s.Backups.Start(req.Password, req.IncludeFiles)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusAccepted).JSON(job)
}

// backupJob returns the latest backup job, or null.
func (s *server) backupJob(c fiber.Ctx) error {
	return c.JSON(s.Backups.Job())
}

func (s *server) downloadBackup(c fiber.Ctx) error {
	f, info, err := s.Backups.Open(c.Params("name"))
	if err != nil {
		return err
	}
	return s.streamDownload(c, info.Name, info.Size, f, f.Close)
}

func (s *server) deleteBackup(c fiber.Ctx) error {
	if err := s.Backups.Delete(c.Params("name")); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

// restoreBackup unpacks the uploaded backup (the raw request body), then
// restarts SSHCab, which replaces the data before opening the database.
func (s *server) restoreBackup(c fiber.Ctx) error {
	pw, err := base64.StdEncoding.DecodeString(c.Get(backupPasswordHeader))
	if err != nil {
		return apperr.Field("password", "send the password base64-encoded in the "+backupPasswordHeader+" header")
	}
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
	meta, err := s.Backups.Restore(c.Context(), dr, string(pw))
	if dr.tooBig {
		return errBodyTooLarge
	}
	if err != nil {
		return err
	}
	if s.Restart != nil {
		// Let the response reach the browser before the server stops.
		time.AfterFunc(time.Second, s.Restart)
	}
	return c.JSON(fiber.Map{"ok": true, "restarting": s.Restart != nil, "backup": meta})
}
