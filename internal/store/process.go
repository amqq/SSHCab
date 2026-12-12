package store

import (
	"context"
	"time"
)

// Process statuses.
const (
	ProcessRunning   = "running"
	ProcessSucceeded = "succeeded"
	ProcessFailed    = "failed"
	ProcessCancelled = "cancelled"
)

// Target statuses.
const (
	TargetPending   = "pending"
	TargetRunning   = "running"
	TargetSucceeded = "succeeded"
	TargetFailed    = "failed"
	TargetSkipped   = "skipped"
)

// Process is one execution task over one or more servers.
type Process struct {
	ID          int64
	Name        string
	Type        string
	Status      string
	HasErrors   bool
	Concurrency int
	OnError     string
	TargetLabel string
	Targets     string // JSON
	Config      string // JSON
	Total       int
	Done        int
	Failed      int
	Error       string
	StartedAt   time.Time
	EndedAt     *time.Time
}

// Target is one server's part of a process.
type Target struct {
	ID         int64
	ProcessID  int64
	ServerID   int64
	ServerName string
	Host       string
	Status     string
	ExitCode   *int
	Error      string
	Stdout     string
	Stderr     string
	Combined   bool
	Truncated  bool
	OutHash    string
	ErrText    string
	ErrHash    string
	BytesDone  int64
	BytesTotal int64
	Steps      string // JSON step results (Template Runner)
	StartedAt  *time.Time
	EndedAt    *time.Time
}

// OutputGroup is a set of targets that produced the same output or error.
type OutputGroup struct {
	Hash      string  `json:"hash"`
	Text      string  `json:"text"`
	Count     int     `json:"count"`
	TargetIDs []int64 `json:"target_ids"`
}

// ServerOperation is a finished target joined with its process, for the
// server detail page.
type ServerOperation struct {
	Target
	ProcessName string
	ProcessType string
}

// ProcessRepo persists processes and their targets.
type ProcessRepo interface {
	// Create inserts the process and its targets in one transaction.
	Create(ctx context.Context, p *Process, targets []Target) error
	Get(ctx context.Context, id int64) (Process, error)
	// List returns active (running) or finished processes, newest first.
	List(ctx context.Context, active bool) ([]Process, error)
	UpdateProgress(ctx context.Context, id int64, done, failed int, hasErrors bool) error
	Finish(ctx context.Context, id int64, status, errMsg string, hasErrors bool, done, failed int, at time.Time) error
	Count(ctx context.Context) (int, error)

	Targets(ctx context.Context, processID int64) ([]Target, error) // without output columns
	Target(ctx context.Context, processID, targetID int64) (Target, error)
	SaveTarget(ctx context.Context, t *Target) error // status, output and timing
	// Groups returns unique outputs (errors=false) or errors of finished targets.
	Groups(ctx context.Context, processID int64, errors bool) ([]OutputGroup, error)

	ServerOperations(ctx context.Context, serverID int64, limit int) ([]ServerOperation, error)
	ServerActive(ctx context.Context, serverID int64) ([]ServerOperation, error)

	// DeleteFinished removes finished processes by id and returns how many
	// were removed. Running processes are never removed.
	DeleteFinished(ctx context.Context, ids []int64) (int, error)
	// DeleteFinishedBefore removes finished processes (and their targets)
	// that ended before t. It returns the number of processes removed.
	DeleteFinishedBefore(ctx context.Context, t time.Time) (int, error)
	// Interrupt marks everything still running as failed (SSHCab restart).
	// Failed targets get reason as their error and errHash as its hash, so
	// they are grouped like other errors; pending targets are skipped.
	Interrupt(ctx context.Context, reason, errHash string, at time.Time) (int, error)
	// CountRunningWithFile returns how many running processes upload the file.
	CountRunningWithFile(ctx context.Context, fileID int64) (int, error)
	// ListWithFile returns every process (running or finished) whose
	// configuration uploads the library file, newest first.
	ListWithFile(ctx context.Context, fileID int64) ([]Process, error)
}
