package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/templates"
)

type templateRequest struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Steps       []templates.Step `json:"steps"`
}

// listTemplates leaves out the step trees.
func (s *server) listTemplates(c fiber.Ctx) error {
	list, err := s.Templates.List(c.Context())
	if err != nil {
		return err
	}
	out := make([]fiber.Map, 0, len(list))
	for _, t := range list {
		n := 0
		templates.Walk(t.Steps, func(*templates.Step) { n++ })
		out = append(out, fiber.Map{
			"id": t.ID, "name": t.Name, "description": t.Description, "step_count": n,
			"created_at": t.CreatedAt, "updated_at": t.UpdatedAt, "last_used_at": t.LastUsedAt,
		})
	}
	return c.JSON(out)
}

func (s *server) getTemplate(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	t, err := s.Templates.Get(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(t)
}

func (s *server) createTemplate(c fiber.Ctx) error {
	var req templateRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	t, err := s.Templates.Create(c.Context(), templates.Template{Name: req.Name, Description: req.Description, Steps: req.Steps})
	if err != nil {
		return err
	}
	s.Log.Info("template created", "id", t.ID, "name", t.Name)
	return c.Status(fiber.StatusCreated).JSON(t)
}

func (s *server) updateTemplate(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req templateRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	t, err := s.Templates.Update(c.Context(), id, templates.Template{Name: req.Name, Description: req.Description, Steps: req.Steps})
	if err != nil {
		return err
	}
	return c.JSON(t)
}

func (s *server) deleteTemplate(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Templates.Delete(c.Context(), id); err != nil {
		return err
	}
	s.Log.Info("template deleted", "id", id)
	return c.JSON(fiber.Map{"ok": true})
}
