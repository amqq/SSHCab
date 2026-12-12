package api

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/amqq/SSHCab/internal/process"
	"github.com/amqq/SSHCab/internal/servers"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
)

// serverView is a server without secrets.
type serverView struct {
	ID                 int64           `json:"id"`
	Name               string          `json:"name"`
	GroupID            int64           `json:"group_id"`
	GroupName          string          `json:"group_name"`
	Host               string          `json:"host"`
	Port               int             `json:"port"`
	Username           string          `json:"username"`
	HasPassword        bool            `json:"has_password"`
	HasPrivateKey      bool            `json:"has_private_key"`
	KeyFingerprint     string          `json:"key_fingerprint,omitempty"`
	Hostname           string          `json:"hostname"`
	Datacenter         string          `json:"datacenter"`
	Country            string          `json:"country"`
	City               string          `json:"city"`
	Location           string          `json:"location"`
	HostKeyFingerprint string          `json:"host_key_fingerprint"`
	LastConnectedAt    *time.Time      `json:"last_connected_at"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
	SystemInfo         json.RawMessage `json:"system_info,omitempty"`
	SystemInfoAt       *time.Time      `json:"system_info_at,omitempty"`
}

func toServerView(s store.Server, withFingerprints bool) serverView {
	v := serverView{
		ID: s.ID, Name: s.Name, GroupID: s.GroupID, GroupName: s.GroupName, Host: s.Host, Port: s.Port,
		Username: s.Username, HasPassword: s.Password != "", HasPrivateKey: s.PrivateKey != "",
		Hostname: s.Hostname, Datacenter: s.Datacenter, Country: s.Country, City: s.City,
		Location: location(s.City, s.Country), LastConnectedAt: timePtr(s.LastConnectedAt),
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	if withFingerprints {
		if s.SystemInfo != "" {
			v.SystemInfo, v.SystemInfoAt = json.RawMessage(s.SystemInfo), s.SystemInfoAt
		}
		v.HostKeyFingerprint = sshx.HostKeyFingerprint(s.HostKey)
		if s.PrivateKey != "" {
			v.KeyFingerprint = sshx.KeyFingerprint(s.PrivateKey, s.KeyPassphrase)
		}
	}
	return v
}

func location(city, country string) string {
	var parts []string
	for _, p := range []string{city, country} {
		if p != "" && p != servers.NA {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return servers.NA
	}
	return strings.Join(parts, ", ")
}

func (s *server) listServers(c fiber.Ctx) error {
	var groupID int64
	if g := c.Query("group"); g != "" && g != "all" {
		id, err := strconv.ParseInt(g, 10, 64)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid group")
		}
		groupID = id
	}
	list, err := s.Store.Servers().List(c.Context(), groupID)
	if err != nil {
		return err
	}
	out := make([]serverView, 0, len(list))
	for _, srv := range list {
		out = append(out, toServerView(srv, false))
	}
	return c.JSON(out)
}

func (s *server) getServer(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	srv, err := s.Store.Servers().Get(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(toServerView(srv, true))
}

type createServerRequest struct {
	Name       string `json:"name"`
	GroupID    int64  `json:"group_id"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
}

func (s *server) createServer(c fiber.Ctx) error {
	var req createServerRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	srv, err := s.Servers.Add(c.Context(), servers.AddInput{
		Name: req.Name, GroupID: req.GroupID,
		Conn: servers.Conn{Host: req.Host, Port: req.Port, Username: req.Username, Password: req.Password,
			PrivateKey: req.PrivateKey, Passphrase: req.Passphrase},
	})
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(toServerView(srv, true))
}

type updateServerRequest struct {
	Name       string  `json:"name"`
	GroupID    int64   `json:"group_id"`
	Host       string  `json:"host"`
	Port       int     `json:"port"`
	Username   string  `json:"username"`
	Password   string  `json:"password"`
	PrivateKey *string `json:"private_key"`
	Passphrase *string `json:"passphrase"`
	Datacenter string  `json:"datacenter"`
	Country    string  `json:"country"`
	City       string  `json:"city"`
}

func (s *server) updateServer(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var req updateServerRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	srv, err := s.Servers.Update(c.Context(), id, servers.UpdateInput{
		Name: req.Name, GroupID: req.GroupID, Host: req.Host, Port: req.Port, Username: req.Username,
		Password: req.Password, PrivateKey: req.PrivateKey, Passphrase: req.Passphrase,
		Datacenter: req.Datacenter, Country: req.Country, City: req.City,
	})
	if err != nil {
		return err
	}
	return c.JSON(toServerView(srv, true))
}

func (s *server) deleteServer(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Servers.Delete(c.Context(), id); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ok": true})
}

// serverCredentials returns the connection details shown in the
// "Connection details" dialog.
func (s *server) serverCredentials(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	srv, err := s.Store.Servers().Get(c.Context(), id)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"host": srv.Host, "port": srv.Port, "username": srv.Username, "password": srv.Password})
}

func (s *server) resetHostKey(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.Servers.ResetHostKey(c.Context(), id); err != nil {
		return err
	}
	s.Log.Info("host key reset", "server", id)
	return c.JSON(fiber.Map{"ok": true})
}

func (s *server) importFormat(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"help": servers.ImportFormatHelp})
}

type importRequest struct {
	GroupID    int64  `json:"group_id"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
	Content    string `json:"content"`
}

func (s *server) importServers(c fiber.Ctx) error {
	var req importRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	res, err := s.Servers.Import(c.Context(), servers.ImportInput{
		GroupID: req.GroupID, Port: req.Port, Username: req.Username, Password: req.Password,
		PrivateKey: req.PrivateKey, Passphrase: req.Passphrase, Content: req.Content,
	})
	if err != nil {
		return err
	}
	return c.JSON(res)
}

// refreshSystemInfo collects the Server Info box contents again.
func (s *server) refreshSystemInfo(c fiber.Ctx) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	srv, err := s.Servers.RefreshInfo(c.Context(), id)
	if err != nil {
		return err
	}
	return c.JSON(toServerView(srv, true))
}

type bulkServersRequest struct {
	IDs     []int64 `json:"ids"`
	GroupID int64   `json:"group_id"`
}

// deleteServers removes several servers at once.
func (s *server) deleteServers(c fiber.Ctx) error {
	var req bulkServersRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	n, err := s.Servers.DeleteMany(c.Context(), req.IDs)
	if err != nil {
		return err
	}
	s.Log.Info("servers deleted in bulk", "count", n, "ip", ip(c))
	return c.JSON(fiber.Map{"deleted": n})
}

// moveServers moves several servers to another group.
func (s *server) moveServers(c fiber.Ctx) error {
	var req bulkServersRequest
	if err := readJSON(c, &req); err != nil {
		return err
	}
	n, err := s.Servers.MoveToGroup(c.Context(), req.IDs, req.GroupID)
	if err != nil {
		return err
	}
	return c.JSON(fiber.Map{"moved": n})
}

type operationView struct {
	process.TargetView
	ProcessName string `json:"process_name"`
	ProcessType string `json:"process_type"`
}

func (s *server) serverOperations(c fiber.Ctx, active bool) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var ops []operationView
	repo := s.Store.Processes()
	var list []store.ServerOperation
	if active {
		list, err = repo.ServerActive(c.Context(), id)
	} else {
		list, err = repo.ServerOperations(c.Context(), id, 200)
	}
	if err != nil {
		return err
	}
	for _, op := range list {
		v := operationView{ProcessName: op.ProcessName, ProcessType: op.ProcessType}
		v.TargetView = process.TargetView{ID: op.ID, ProcessID: op.ProcessID, ServerID: op.ServerID,
			ServerName: op.ServerName, Host: op.Host, Status: op.Status, ExitCode: op.ExitCode, Error: op.Error,
			Combined: op.Combined, Truncated: op.Truncated, StartedAt: op.StartedAt, EndedAt: op.EndedAt}
		ops = append(ops, v)
	}
	if ops == nil {
		ops = []operationView{}
	}
	return c.JSON(ops)
}

func (s *server) serverCompleted(c fiber.Ctx) error { return s.serverOperations(c, false) }

func (s *server) serverActive(c fiber.Ctx) error { return s.serverOperations(c, true) }
