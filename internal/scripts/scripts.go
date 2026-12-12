// Package scripts manages saved scripts: validation, storage and the
// input definitions used to answer interactive prompts.
package scripts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
)

// Input types.
const (
	InputSequential = "sequential"
	InputMatch      = "match"
)

// Limits.
const (
	MaxBodySize  = 1 << 20
	MaxInputs    = 50
	maxNameLen   = 128
	maxLines     = 500
	maxLineLen   = 8192
	maxValueLen  = 4096
	maxPatternLn = 1024
)

// Input is a predefined answer to an interactive prompt.
type Input struct {
	Type    string `json:"type"`              // sequential | match
	Pattern string `json:"pattern,omitempty"` // match only
	Regex   bool   `json:"regex,omitempty"`   // pattern is a RE2 regular expression
	Value   string `json:"value"`
	Timeout string `json:"timeout,omitempty"` // match only: fail if the prompt has not appeared in time
	Repeat  bool   `json:"repeat,omitempty"`  // match only: answer every time the prompt appears
}

// TimeoutDuration returns the parsed timeout (0 = none).
func (in Input) TimeoutDuration() time.Duration {
	if in.Timeout == "" {
		return 0
	}
	d, _ := time.ParseDuration(in.Timeout)
	return d
}

// Script is the validated form of a saved script.
type Script struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	PreInstall     []string   `json:"pre_install"`
	SourceType     string     `json:"source_type"`
	Body           string     `json:"body"`
	InstallCommand string     `json:"install_command"`
	PostInstall    []string   `json:"post_install"`
	Inputs         []Input    `json:"inputs"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	LastUsedAt     *time.Time `json:"last_used_at"`
}

// FromStore converts a stored script.
func FromStore(s store.Script) Script {
	out := Script{
		ID: s.ID, Name: s.Name, SourceType: s.SourceType, Body: s.Body, InstallCommand: s.InstallCommand,
		PreInstall: SplitLines(s.PreInstall), PostInstall: SplitLines(s.PostInstall),
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt, LastUsedAt: s.LastUsedAt,
	}
	_ = json.Unmarshal([]byte(s.Inputs), &out.Inputs)
	if out.Inputs == nil {
		out.Inputs = []Input{}
	}
	return out
}

// SplitLines returns the non-empty, trimmed lines of s.
func SplitLines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Validate normalises and checks a script.
func (s *Script) Validate() error {
	f := map[string]string{}
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len(s.Name) > maxNameLen {
		f["name"] = fmt.Sprintf("must be 1-%d characters", maxNameLen)
	}
	s.PreInstall = cleanLines(s.PreInstall)
	s.PostInstall = cleanLines(s.PostInstall)
	if msg := checkLines(s.PreInstall); msg != "" {
		f["pre_install"] = msg
	}
	if msg := checkLines(s.PostInstall); msg != "" {
		f["post_install"] = msg
	}
	switch s.SourceType {
	case store.SourceBody:
		s.InstallCommand = ""
		s.Body = strings.ReplaceAll(s.Body, "\r\n", "\n")
		if strings.TrimSpace(s.Body) == "" {
			f["body"] = "the script body is empty"
		} else if len(s.Body) > MaxBodySize {
			f["body"] = "the script body must be at most 1 MiB"
		}
	case store.SourceCommand:
		s.Body = ""
		s.InstallCommand = strings.TrimSpace(s.InstallCommand)
		switch {
		case s.InstallCommand == "":
			f["install_command"] = "the installation command is required"
		case strings.ContainsAny(s.InstallCommand, "\r\n"):
			f["install_command"] = "must be a single line"
		case len(s.InstallCommand) > maxLineLen:
			f["install_command"] = "is too long"
		}
	default:
		f["source_type"] = "must be body or command"
	}
	if s.Inputs == nil {
		s.Inputs = []Input{}
	}
	if len(s.Inputs) > MaxInputs {
		f["inputs"] = fmt.Sprintf("at most %d inputs", MaxInputs)
	}
	for i := range s.Inputs {
		if msg := s.Inputs[i].validate(); msg != "" {
			f[fmt.Sprintf("inputs.%d", i)] = msg
		}
	}
	if len(f) > 0 {
		return &apperr.Validation{Fields: f}
	}
	return nil
}

func cleanLines(lines []string) []string {
	out := []string{}
	for _, l := range lines {
		out = append(out, SplitLines(l)...)
	}
	return out
}

func checkLines(lines []string) string {
	if len(lines) > maxLines {
		return fmt.Sprintf("at most %d commands", maxLines)
	}
	for _, l := range lines {
		if len(l) > maxLineLen {
			return "a command is too long"
		}
	}
	return ""
}

func (in *Input) validate() string {
	if len(in.Value) > maxValueLen {
		return "the value is too long"
	}
	if strings.ContainsAny(in.Value, "\r\n") {
		return "the value must be a single line (Enter is sent automatically)"
	}
	switch in.Type {
	case InputSequential:
		in.Pattern, in.Regex, in.Timeout, in.Repeat = "", false, "", false
		return ""
	case InputMatch:
		if in.Pattern == "" {
			return "a prompt pattern is required"
		}
		if len(in.Pattern) > maxPatternLn {
			return "the pattern is too long"
		}
		if in.Regex {
			if _, err := regexp.Compile(in.Pattern); err != nil {
				return "invalid regular expression: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")
			}
		}
		in.Timeout = strings.TrimSpace(in.Timeout)
		if in.Timeout == "0" || in.Timeout == "0s" {
			in.Timeout = ""
		}
		if in.Timeout != "" {
			d, err := time.ParseDuration(in.Timeout)
			if err != nil || d < time.Second || d > 24*time.Hour {
				return "timeout must be empty or between 1s and 24h"
			}
		}
		return ""
	default:
		return "type must be sequential or match"
	}
}

// ToStore converts a validated script for storage.
func (s Script) ToStore() store.Script {
	inputs, _ := json.Marshal(s.Inputs)
	return store.Script{
		ID: s.ID, Name: s.Name, PreInstall: strings.Join(s.PreInstall, "\n"), SourceType: s.SourceType,
		Body: s.Body, InstallCommand: s.InstallCommand, PostInstall: strings.Join(s.PostInstall, "\n"),
		Inputs: string(inputs),
	}
}

// Service stores scripts.
type Service struct {
	repo store.ScriptRepo

	// InUse, if set, returns an error when templates still run the script.
	InUse func(ctx context.Context, scriptID int64) error
}

// NewService creates the script service.
func NewService(repo store.ScriptRepo) *Service { return &Service{repo: repo} }

func conflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return apperr.Field("name", "a script with this name already exists")
	}
	return err
}

func (s *Service) List(ctx context.Context) ([]Script, error) {
	list, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Script, 0, len(list))
	for _, sc := range list {
		out = append(out, FromStore(sc))
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id int64) (Script, error) {
	sc, err := s.repo.Get(ctx, id)
	if err != nil {
		return Script{}, err
	}
	return FromStore(sc), nil
}

func (s *Service) Create(ctx context.Context, in Script) (Script, error) {
	if err := in.Validate(); err != nil {
		return in, err
	}
	st := in.ToStore()
	if err := s.repo.Create(ctx, &st); err != nil {
		return in, conflict(err)
	}
	return s.Get(ctx, st.ID)
}

func (s *Service) Update(ctx context.Context, id int64, in Script) (Script, error) {
	in.ID = id
	if err := in.Validate(); err != nil {
		return in, err
	}
	st := in.ToStore()
	if err := s.repo.Update(ctx, &st); err != nil {
		return in, conflict(err)
	}
	return s.Get(ctx, id)
}

// Delete removes a script unless a template still runs it.
func (s *Service) Delete(ctx context.Context, id int64) error {
	if _, err := s.repo.Get(ctx, id); err != nil {
		return err
	}
	if s.InUse != nil {
		if err := s.InUse(ctx, id); err != nil {
			return err
		}
	}
	return s.repo.Delete(ctx, id)
}
