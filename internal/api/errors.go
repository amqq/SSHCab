// Error responses: every /api error is JSON {"error": "...", "fields": {...}}.

package api

import (
	"errors"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/store"
)

type errorBody struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeError(c fiber.Ctx, status int, msg string, fields map[string]string) error {
	return c.Status(status).JSON(errorBody{Error: msg, Fields: fields})
}

// apiErrors turns handler errors into JSON responses inside the /api group,
// so later middleware (rate limiting) sees the final status code.
func (s *server) apiErrors(c fiber.Ctx) error {
	err := c.Next()
	if err == nil {
		return nil
	}
	return s.respondError(c, err)
}

func (s *server) respondError(c fiber.Ctx, err error) error {
	var (
		fe  *fiber.Error
		ve  *apperr.Validation
		sve *settings.ValidationError
		ue  *apperr.Unprocessable
	)
	switch {
	case errors.As(err, &ve):
		msg := ve.Msg
		if msg == "" {
			msg = "please correct the highlighted fields"
		}
		return writeError(c, fiber.StatusBadRequest, msg, ve.Fields)
	case errors.As(err, &sve):
		return writeError(c, fiber.StatusBadRequest, "please correct the highlighted settings", sve.Fields)
	case errors.As(err, &ue):
		return writeError(c, fiber.StatusUnprocessableEntity, ue.Msg, nil)
	case errors.Is(err, store.ErrNotFound):
		return writeError(c, fiber.StatusNotFound, "not found", nil)
	case errors.Is(err, store.ErrConflict):
		return writeError(c, fiber.StatusConflict, "already exists", nil)
	case errors.Is(err, store.ErrReferenced):
		return writeError(c, fiber.StatusConflict, store.ErrReferenced.Error(), nil)
	case errors.Is(err, store.ErrDefaultGroup):
		return writeError(c, fiber.StatusBadRequest, err.Error(), nil)
	case errors.As(err, &fe):
		return writeError(c, fe.Code, fe.Message, nil)
	default:
		s.Log.Error("request failed", "method", c.Method(), "path", c.Path(), "error", err)
		return writeError(c, fiber.StatusInternalServerError, "internal server error", nil)
	}
}

func (s *server) errorHandler(c fiber.Ctx, err error) error {
	var fe *fiber.Error
	if errors.As(err, &fe) {
		return c.Status(fe.Code).SendString(fe.Message)
	}
	s.Log.Error("request failed", "method", c.Method(), "path", c.Path(), "error", err)
	return c.Status(fiber.StatusInternalServerError).SendString("internal server error")
}
