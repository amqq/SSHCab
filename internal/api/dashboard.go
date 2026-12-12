package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/hostmetrics"
)

type dashboardResponse struct {
	Servers           int                  `json:"servers"`
	Groups            int                  `json:"groups"`
	Processes         int                  `json:"processes"`
	Templates         int                  `json:"templates"`
	Scripts           int                  `json:"scripts"`
	Host              hostmetrics.Snapshot `json:"host"`
	SSHConnections    int                  `json:"ssh_connections"`
	SSHMaxConnections int                  `json:"ssh_max_connections"`
	RefreshSeconds    float64              `json:"refresh_seconds"`
}

func (s *server) dashboard(c fiber.Ctx) error {
	ctx := c.Context()
	nServers, err := s.Store.Servers().Count(ctx)
	if err != nil {
		return err
	}
	nGroups, err := s.Store.Groups().Count(ctx)
	if err != nil {
		return err
	}
	nProcs, err := s.Store.Processes().Count(ctx)
	if err != nil {
		return err
	}
	nScripts, err := s.Store.Scripts().Count(ctx)
	if err != nil {
		return err
	}
	nTemplates, err := s.Store.Templates().Count(ctx)
	if err != nil {
		return err
	}
	return c.JSON(dashboardResponse{
		Servers:           nServers,
		Groups:            nGroups,
		Processes:         nProcs,
		Scripts:           nScripts,
		Templates:         nTemplates,
		Host:              s.Metrics.Latest(),
		SSHConnections:    s.SSH.Active(),
		SSHMaxConnections: s.SSH.Max(),
		RefreshSeconds:    s.Settings.Get().DashboardInterval.D().Seconds(),
	})
}
