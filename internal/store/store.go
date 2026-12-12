// Package store defines the persistence models and repository interfaces.
//
// Implementations live in sub-packages (store/sqlite). Code outside the
// storage layer depends only on these interfaces, so another database
// (PostgreSQL) can be added without touching the services.
package store

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a record does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned when a unique constraint would be violated.
	ErrConflict = errors.New("already exists")
	// ErrReferenced is returned when a referenced record (such as a server's
	// group) does not exist or is still in use.
	ErrReferenced = errors.New("a related record was changed or deleted at the same time; try again")
	// ErrDefaultGroup is returned when trying to delete the default group.
	ErrDefaultGroup = errors.New("the default group cannot be deleted")
)

// Store groups all repositories.
type Store interface {
	Groups() GroupRepo
	Servers() ServerRepo
	Settings() SettingRepo
	Scripts() ScriptRepo
	Templates() TemplateRepo
	Files() FileRepo
	Processes() ProcessRepo
	APITokens() APITokenRepo
	Close() error
}

// Group is a server group. Exactly one group has IsDefault set.
type Group struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsDefault   bool      `json:"is_default"`
	ServerCount int       `json:"server_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Server is a managed machine with its SSH connection details.
type Server struct {
	ID        int64
	Name      string
	GroupID   int64
	GroupName string // filled on reads

	Host          string
	Port          int
	Username      string
	Password      string
	PrivateKey    string // PEM/OpenSSH key contents; empty means "use default key"
	KeyPassphrase string

	Hostname   string
	Datacenter string // ISP / organisation reported by the IP info command
	Country    string
	City       string

	HostKey string // authorized_keys format; empty until first connection

	SystemInfo   string // JSON from the sysinfo package; empty until collected
	SystemInfoAt *time.Time

	LastConnectedAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// GroupRepo persists server groups.
type GroupRepo interface {
	List(ctx context.Context) ([]Group, error)
	Get(ctx context.Context, id int64) (Group, error)
	GetDefault(ctx context.Context) (Group, error)
	Create(ctx context.Context, g *Group) error
	Update(ctx context.Context, g *Group) error
	// Delete removes a non-default group and moves its servers to the
	// default group. It returns the number of servers moved.
	Delete(ctx context.Context, id int64) (moved int, err error)
	Count(ctx context.Context) (int, error)
}

// ServerRepo persists servers.
type ServerRepo interface {
	// List returns all servers, or the servers of one group when groupID > 0.
	List(ctx context.Context, groupID int64) ([]Server, error)
	Get(ctx context.Context, id int64) (Server, error)
	Create(ctx context.Context, s *Server) error
	Update(ctx context.Context, s *Server) error
	Delete(ctx context.Context, id int64) error
	// DeleteMany deletes servers in one transaction and returns how many
	// existed.
	DeleteMany(ctx context.Context, ids []int64) (int, error)
	// MoveToGroup moves servers to a group in one transaction and returns
	// how many existed.
	MoveToGroup(ctx context.Context, ids []int64, groupID int64) (int, error)
	SetHostKey(ctx context.Context, id int64, hostKey string) error
	// ClaimHostKey stores hostKey only if the server has none yet and
	// returns the key stored afterwards (trust on first use).
	ClaimHostKey(ctx context.Context, id int64, hostKey string) (string, error)
	TouchConnected(ctx context.Context, id int64, at time.Time) error
	SetSystemInfo(ctx context.Context, id int64, info string, at time.Time) error
	// FindByHostPort returns the server with the given address, or ErrNotFound.
	FindByHostPort(ctx context.Context, host string, port int) (Server, error)
	Count(ctx context.Context) (int, error)
}

// APIToken is an admin API token. Only the hash of the token is stored.
type APIToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Hash       string     `json:"-"`
	Prefix     string     `json:"prefix"` // the first characters, to recognise a token
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP string     `json:"last_used_ip"`
}

// APITokenRepo persists API tokens.
type APITokenRepo interface {
	List(ctx context.Context) ([]APIToken, error)
	Create(ctx context.Context, t *APIToken) error
	Delete(ctx context.Context, id int64) error
	// FindByHash returns the token with this hash, or ErrNotFound.
	FindByHash(ctx context.Context, hash string) (APIToken, error)
	TouchUsed(ctx context.Context, id int64, at time.Time, ip string) error
}

// SettingRepo stores panel settings as key/value pairs (values are JSON).
type SettingRepo interface {
	All(ctx context.Context) (map[string]string, error)
	Put(ctx context.Context, values map[string]string) error
}
