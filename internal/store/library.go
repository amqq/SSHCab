package store

import (
	"context"
	"time"
)

// Script source types.
const (
	SourceBody    = "body"
	SourceCommand = "command"
)

// Script is a reusable script. Body and commands are stored only here.
type Script struct {
	ID             int64
	Name           string
	PreInstall     string // one command per line
	SourceType     string // SourceBody or SourceCommand
	Body           string
	InstallCommand string
	PostInstall    string // one command per line
	Inputs         string // JSON array of inputs
	CreatedAt      time.Time
	UpdatedAt      time.Time
	LastUsedAt     *time.Time
}

// ScriptRepo persists scripts.
type ScriptRepo interface {
	List(ctx context.Context) ([]Script, error)
	Get(ctx context.Context, id int64) (Script, error)
	Create(ctx context.Context, s *Script) error
	Update(ctx context.Context, s *Script) error
	Delete(ctx context.Context, id int64) error
	TouchUsed(ctx context.Context, id int64, at time.Time) error
	Count(ctx context.Context) (int, error)
}

// Template is a stored template; Steps is the JSON step tree.
type Template struct {
	ID          int64
	Name        string
	Description string
	Steps       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastUsedAt  *time.Time
}

// TemplateRepo persists templates.
type TemplateRepo interface {
	List(ctx context.Context) ([]Template, error)
	Get(ctx context.Context, id int64) (Template, error)
	Create(ctx context.Context, t *Template) error
	Update(ctx context.Context, t *Template) error
	Delete(ctx context.Context, id int64) error
	TouchUsed(ctx context.Context, id int64, at time.Time) error
	Count(ctx context.Context) (int, error)
}

// File is an entry of the file library.
type File struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	StoredName string     `json:"-"`
	Size       int64      `json:"size"`
	SHA256     string     `json:"sha256"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// Missing is set by the file library when the contents are not on disk,
	// for example after restoring a backup made without files.
	Missing bool `json:"missing"`
}

// FileRepo persists file library metadata.
type FileRepo interface {
	List(ctx context.Context) ([]File, error)
	Get(ctx context.Context, id int64) (File, error)
	Create(ctx context.Context, f *File) error
	Delete(ctx context.Context, id int64) error
	TouchUsed(ctx context.Context, id int64, at time.Time) error
}
