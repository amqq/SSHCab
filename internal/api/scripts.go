package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/scripts"
)

// scriptRequest is the create/edit form. Pre- and post-install commands are
// accepted as text (one command per line).
type scriptRequest struct {
	Name           string          `json:"name"`
	PreInstall     string          `json:"pre_install"`
	SourceType     string          `json:"source_type"`
	Body           string          `json:"body"`
	InstallCommand string          `json:"install_command"`
	PostInstall    string          `json:"post_install"`
	Inputs         []scripts.Input `json:"inputs"`
}

func (r scriptRequest) toScript() scripts.Script {
	return scripts.Script{
		Name: r.Name, PreInstall: scripts.SplitLines(r.PreInstall), SourceType: r.SourceType, Body: r.Body,
		InstallCommand: r.InstallCommand, PostInstall: scripts.SplitLines(r.PostInstall), Inputs: r.Inputs,
	}
}

// listScripts leaves out bodies and input values.
func (s *server) listScripts(c fiber.Ctx) error {
	list, err := s.Scripts.List(c.Context())
	if err != nil {
		return err
	}
	out := make([]fiber.Map, 0, len(list))
	for _, sc := range list {
		out = append(out, fiber.Map{
			"id": sc.ID, "name": sc.Name, "source_type": sc.SourceType, "inputs": len(sc.Inputs),
			"created_at": sc.CreatedAt, "updated_at": sc.UpdatedAt, "last_used_at": sc.LastUsedAt,
		})
	}
	return c.JSON(out)
}

func (s *server) getScript(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	sc, err := s.Scripts.Get(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(sc)
}

func (s *server) createScript(c fiber.Ctx) error {
	var req scriptRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	sc, err := s.Scripts.Create(c.Context(), req.toScript())
	if err != nil {
		return err
	}
	s.Log.Info("script created", "id", sc.ID, "name", sc.Name)
	return c.Status(fiber.StatusCreated).JSON(sc)
}

func (s *server) updateScript(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req scriptRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if _, err := s.Scripts.Get(c.Context(), id); err != nil {
		return err
	}
	sc, err := s.Scripts.Update(c.Context(), id, req.toScript())
	if err != nil {
		return err
	}
	return c.JSON(sc)
}

func (s *server) deleteScript(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Scripts.Delete(c.Context(), id); err != nil {
		return err
	}
	s.Log.Info("script deleted", "id", id)
	return c.JSON(fiber.Map{"ok": true})
}
