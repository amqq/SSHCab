package api

import (
	"github.com/gofiber/fiber/v3"
)

type createTokenRequest struct {
	Name string `json:"name"`
	Days int    `json:"days"`
}

func (s *server) listTokens(c fiber.Ctx) error {
	list, err := s.Tokens.List(c.Context())
	if err != nil {
		return err
	}
	return c.JSON(list)
}

// createToken returns the new token in plain text; it is not shown again.
func (s *server) createToken(c fiber.Ctx) error {
	var req createTokenRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	plain, tok, err := s.Tokens.Create(c.Context(), req.Name, req.Days)
	if err != nil {
		return err
	}
	s.Log.Info("API token created", "token", tok.ID, "name", tok.Name, "expires", tok.ExpiresAt, "ip", ip(c))
	s.Telegram.TokenCreated(tok.Name, ip(c))
	c.Set("Cache-Control", "no-store")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"token": plain, "info": tok})
}

func (s *server) deleteToken(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Tokens.Delete(c.Context(), id); err != nil {
		return err
	}
	s.Log.Info("API token deleted", "token", id, "ip", ip(c))
	return c.JSON(fiber.Map{"ok": true})
}
