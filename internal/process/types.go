// Package process runs processes: one task (commands, a script, a file
// upload) on many servers with a concurrency limit, stop-on-error or
// continue-on-error behaviour, cancellation and live output.
package process

import (
	"encoding/json"
	"time"

	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/templates"
)

// Process types.
const (
	TypeCommand  = "command"
	TypeScript   = "script"
	TypeTemplate = "template"
	TypeUpload   = "upload"
)

// Upload sources.
const (
	SourceLibrary = "library"
	SourceURL     = "url"
)

// Spec is a request to start a process (the New Process wizard).
type Spec struct {
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	ServerIDs   []int64        `json:"server_ids"`
	GroupIDs    []int64        `json:"group_ids"`
	Concurrency int            `json:"concurrency"`
	OnError     string         `json:"on_error"`
	Command     *CommandConfig `json:"command,omitempty"`
	Script      *ScriptRef     `json:"script,omitempty"`
	Upload      *UploadConfig  `json:"upload,omitempty"`
	Template    *TemplateRef   `json:"template,omitempty"`
}

// TemplateRef selects a saved template.
type TemplateRef struct {
	TemplateID int64 `json:"template_id"`
}

// TemplateSnapshot is the template as it was when the process started,
// with the scripts and library files it uses.
type TemplateSnapshot struct {
	ID      int64                    `json:"id"`
	Name    string                   `json:"name"`
	Steps   []templates.Step         `json:"steps"`
	Scripts map[int64]scripts.Script `json:"scripts"`
	Files   map[int64]FileInfo       `json:"files"`
}

// FileInfo describes a library file used by a template.
type FileInfo struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// StepResult is the outcome of one template step on one server.
type StepResult struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Type     string     `json:"type"`
	Status   string     `json:"status"` // running | succeeded | failed
	ExitCode *int       `json:"exit_code"`
	Error    string     `json:"error,omitempty"`
	Branch   string     `json:"branch,omitempty"` // conditions: the branch taken
	Started  time.Time  `json:"started_at"`
	Ended    *time.Time `json:"ended_at"`
}

// ScriptRef selects a saved script.
type ScriptRef struct {
	ScriptID int64 `json:"script_id"`
}

// CommandConfig is the Command Runner configuration.
type CommandConfig struct {
	Commands string `json:"commands"`
}

// UploadConfig is the File Uploader configuration.
type UploadConfig struct {
	Source    string `json:"source"` // library | url
	FileID    int64  `json:"file_id,omitempty"`
	URL       string `json:"url,omitempty"`
	DestDir   string `json:"dest_dir"`
	FileName  string `json:"file_name"`
	CreateDir bool   `json:"create_dir"`
	Overwrite bool   `json:"overwrite"`

	// Filled when the process starts.
	SourceName string `json:"source_name,omitempty"`
	Size       int64  `json:"size,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

// Config is the snapshot stored with a process: exactly what runs, plus
// the settings in effect when it started.
type Config struct {
	Command  *CommandConfig    `json:"command,omitempty"`
	Script   *scripts.Script   `json:"script,omitempty"`
	Upload   *UploadConfig     `json:"upload,omitempty"`
	Template *TemplateSnapshot `json:"template,omitempty"`

	StepTimeout       time.Duration `json:"step_timeout"`
	InactivityTimeout time.Duration `json:"inactivity_timeout"`
	OutputLimit       int64         `json:"output_limit"`
}

// TargetSelection records what the admin selected (for the info tab).
type TargetSelection struct {
	Groups  []NamedID `json:"groups"`
	Servers []NamedID `json:"servers"`
}

// NamedID is an id with a display name.
type NamedID struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ProcessView is a process as shown in the panel.
type ProcessView struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	Status      string          `json:"status"`
	HasErrors   bool            `json:"has_errors"`
	Concurrency int             `json:"concurrency"`
	OnError     string          `json:"on_error"`
	TargetLabel string          `json:"target_label"`
	Targets     json.RawMessage `json:"targets,omitempty"`
	Config      json.RawMessage `json:"config,omitempty"`
	Total       int             `json:"total"`
	Done        int             `json:"done"`
	Failed      int             `json:"failed"`
	Succeeded   int             `json:"succeeded"`
	Running     int             `json:"running"`
	Skipped     int             `json:"skipped"`
	Percent     int             `json:"percent"`
	Error       string          `json:"error"`
	StartedAt   time.Time       `json:"started_at"`
	EndedAt     *time.Time      `json:"ended_at"`
}

// TargetView is one server's state in a process.
type TargetView struct {
	ID         int64        `json:"id"`
	ProcessID  int64        `json:"process_id"`
	ServerID   int64        `json:"server_id"`
	ServerName string       `json:"server_name"`
	Host       string       `json:"host"`
	Status     string       `json:"status"`
	ExitCode   *int         `json:"exit_code"`
	Error      string       `json:"error"`
	Combined   bool         `json:"combined"`
	Truncated  bool         `json:"truncated"`
	LastLine   string       `json:"last_line,omitempty"`
	BytesDone  int64        `json:"bytes_done"`
	BytesTotal int64        `json:"bytes_total"`
	Steps      []StepResult `json:"steps,omitempty"`
	StartedAt  *time.Time   `json:"started_at"`
	EndedAt    *time.Time   `json:"ended_at"`

	// Only for the full target view.
	Stdout *string `json:"stdout,omitempty"`
	Stderr *string `json:"stderr,omitempty"`
}

func targetView(t store.Target) TargetView {
	var steps []StepResult
	if t.Steps != "" && t.Steps != "[]" {
		_ = json.Unmarshal([]byte(t.Steps), &steps)
	}
	return TargetView{Steps: steps,
		ID: t.ID, ProcessID: t.ProcessID, ServerID: t.ServerID, ServerName: t.ServerName, Host: t.Host,
		Status: t.Status, ExitCode: t.ExitCode, Error: t.Error, Combined: t.Combined, Truncated: t.Truncated,
		BytesDone: t.BytesDone, BytesTotal: t.BytesTotal, StartedAt: t.StartedAt, EndedAt: t.EndedAt,
	}
}

// Event is sent to live subscribers.
type Event struct {
	Type     string       `json:"type"` // snapshot | process | target | output
	Process  *ProcessView `json:"process,omitempty"`
	Targets  []TargetView `json:"targets,omitempty"`
	Target   *TargetView  `json:"target,omitempty"`
	TargetID int64        `json:"target_id,omitempty"`
	Stream   string       `json:"stream,omitempty"` // stdout | stderr
	Data     string       `json:"data,omitempty"`
}

// maskConfig hides script input values before a config is sent to the panel.
func maskConfig(raw string) json.RawMessage {
	var c Config
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return json.RawMessage(`{}`) // never show a config whose secrets could not be masked
	}
	mask := func(sc *scripts.Script) {
		for i := range sc.Inputs {
			if sc.Inputs[i].Value != "" {
				sc.Inputs[i].Value = maskText
			}
		}
	}
	if c.Script != nil {
		mask(c.Script)
	}
	if c.Template != nil {
		for id, sc := range c.Template.Scripts {
			sc.Inputs = append([]scripts.Input(nil), sc.Inputs...)
			mask(&sc)
			c.Template.Scripts[id] = sc
		}
	}
	b, _ := json.Marshal(c)
	return b
}
