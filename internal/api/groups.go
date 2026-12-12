package api

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
)

type groupRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (r *groupRequest) validate() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Description = strings.TrimSpace(r.Description)
	f := map[string]string{}
	if r.Name == "" || len(r.Name) > 64 {
		f["name"] = "must be 1-64 characters"
	}
	if len(r.Description) > 500 {
		f["description"] = "must be at most 500 characters"
	}
	if len(f) > 0 {
		return &apperr.Validation{Fields: f}
	}
	return nil
}

func groupConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return apperr.Field("name", "a group with this name already exists")
	}
	return err
}

func (s *server) listGroups(c fiber.Ctx) error {
	groups, err := s.Store.Groups().List(c.Context())
	if err != nil {
		return err
	}
	if groups == nil {
		groups = []store.Group{}
	}
	return c.JSON(groups)
}

func (s *server) createGroup(c fiber.Ctx) error {
	var req groupRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if err := req.validate(); err != nil {
		return err
	}
	g := store.Group{Name: req.Name, Description: req.Description}
	if err := s.Store.Groups().Create(c.Context(), &g); err != nil {
		return groupConflict(err)
	}
	return c.Status(fiber.StatusCreated).JSON(g)
}

func (s *server) updateGroup(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req groupRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	if err := req.validate(); err != nil {
		return err
	}
	g, err := s.Store.Groups().Get(c.Context(), id)
	if err != nil {
		return err
	}
	g.Name, g.Description = req.Name, req.Description
	if err := s.Store.Groups().Update(c.Context(), &g); err != nil {
		return groupConflict(err)
	}
	if g.IsDefault {
		s.Settings.SyncDefaultGroupName(g.Name)
	}
	g, err = s.Store.Groups().Get(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(g)
}

func (s *server) deleteGroup(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	moved, err := s.Store.Groups().Delete(c.Context(), id)
	if err != nil {
		return err
	}
	s.Log.Info("group deleted", "id", id, "servers_moved", moved)
	return c.JSON(fiber.Map{"ok": true, "servers_moved": moved})
}
