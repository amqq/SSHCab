package api

import (
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/logview"
)

// logs returns entries of the log file (logging.output), newest first.
func (s *server) logs(c fiber.Ctx) error {
	file := s.Config.Logging.File()
	if file == "" {
		return c.JSON(fiber.Map{"available": false, "output": s.Config.Logging.Output, "entries": []any{}, "next": -1})
	}
	before, err := strconv.ParseInt(c.Query("before", "-1"), 10, 64)
	if err != nil {
		before = -1
	}
	limit, _ := strconv.Atoi(c.Query("limit", "500"))
	if limit < 1 || limit > 2000 {
		limit = 500
	}
	page, err := logview.Read(file, logview.Query{Before: before, Limit: limit, MinLevel: c.Query("level"), Search: c.Query("q")})
	if err != nil && !errors.Is(err, logview.ErrNoFile) {
		return err
	}
	return c.JSON(fiber.Map{"available": true, "file": file, "size": page.Size, "entries": page.Entries, "next": page.Next})
}
