// Package templates defines templates: ordered steps (commands, scripts,
// file uploads) with conditional branches based on earlier steps' results.
package templates

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/amqq/SSHCab/internal/files"
)

// Step types.
const (
	StepCommand   = "command"
	StepScript    = "script"
	StepUpload    = "upload"
	StepCondition = "condition"
)

// Condition checks.
const (
	CheckContains      = "contains"
	CheckNotContains   = "not_contains"
	CheckRegex         = "regex"
	CheckExitEquals    = "exit_equals"
	CheckExitNotEquals = "exit_not_equals"
)

// Limits.
const (
	MaxSteps    = 200
	MaxDepth    = 6
	MaxBranches = 10
)

var idRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// Step is one node of a template. Exactly one of the type-specific fields
// is set, matching Type.
type Step struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	Name      string         `json:"name,omitempty"`
	Command   *CommandStep   `json:"command,omitempty"`
	Script    *ScriptStep    `json:"script,omitempty"`
	Upload    *UploadStep    `json:"upload,omitempty"`
	Condition *ConditionStep `json:"condition,omitempty"`
}

// CommandStep runs commands in one shell (like the Command Runner).
type CommandStep struct {
	Commands string `json:"commands"`
}

// ScriptStep runs a saved script.
type ScriptStep struct {
	ScriptID int64 `json:"script_id"`
}

// UploadStep sends a file over SFTP.
type UploadStep struct {
	Source    string `json:"source"` // library | url
	FileID    int64  `json:"file_id,omitempty"`
	URL       string `json:"url,omitempty"`
	DestDir   string `json:"dest_dir"`
	FileName  string `json:"file_name"`
	CreateDir bool   `json:"create_dir"`
	Overwrite bool   `json:"overwrite"`
}

// ConditionStep runs the first branch whose check passes, otherwise Else.
// With no match and no Else, execution continues after the condition.
type ConditionStep struct {
	Branches []Branch `json:"branches"`
	Else     []Step   `json:"else"`
}

// Branch is one if / else-if arm.
type Branch struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	When  Check  `json:"when"`
	Steps []Step `json:"steps"`
}

// Check tests the result of an earlier step.
type Check struct {
	StepID string `json:"step_id"`
	Check  string `json:"check"`
	Value  string `json:"value"`
}

// Describe returns a short human description, e.g. `output contains "Ubuntu"`.
func (c Check) Describe() string {
	switch c.Check {
	case CheckContains:
		return fmt.Sprintf("output contains %q", c.Value)
	case CheckNotContains:
		return fmt.Sprintf("output does not contain %q", c.Value)
	case CheckRegex:
		return fmt.Sprintf("output matches /%s/", c.Value)
	case CheckExitEquals:
		return "exit code is " + c.Value
	case CheckExitNotEquals:
		return "exit code is not " + c.Value
	}
	return c.Check
}

// Eval reports whether the check passes for a step's stdout and exit code.
func (c Check) Eval(output string, exitCode int) bool {
	switch c.Check {
	case CheckContains:
		return strings.Contains(output, c.Value)
	case CheckNotContains:
		return !strings.Contains(output, c.Value)
	case CheckRegex:
		re, err := regexp.Compile(c.Value)
		return err == nil && re.MatchString(output)
	case CheckExitEquals, CheckExitNotEquals:
		want, err := strconv.Atoi(strings.TrimSpace(c.Value))
		if err != nil {
			return false
		}
		return (exitCode == want) == (c.Check == CheckExitEquals)
	}
	return false
}

// Walk calls fn for every step in execution order (branches depth-first).
func Walk(steps []Step, fn func(s *Step)) {
	for i := range steps {
		s := &steps[i]
		fn(s)
		if s.Condition != nil {
			for b := range s.Condition.Branches {
				Walk(s.Condition.Branches[b].Steps, fn)
			}
			Walk(s.Condition.Else, fn)
		}
	}
}

// validator checks a step tree.
type validator struct {
	fields map[string]string
	ids    map[string]bool
	count  int
}

func (v *validator) add(path, msg string) {
	if _, ok := v.fields[path]; !ok {
		v.fields[path] = msg
	}
}

// ValidateSteps checks the tree and returns problems keyed by step id
// ("steps" for tree-wide problems).
func ValidateSteps(steps []Step) map[string]string {
	v := &validator{fields: map[string]string{}, ids: map[string]bool{}}
	if len(steps) == 0 {
		v.add("steps", "add at least one step")
	}
	v.list(steps, nil, 1)
	if v.count > MaxSteps {
		v.add("steps", fmt.Sprintf("a template can have at most %d steps", MaxSteps))
	}
	return v.fields
}

// list validates a sequence. avail holds the steps that always ran before
// this point on every path, which conditions may refer to.
func (v *validator) list(steps []Step, avail map[string]string, depth int) {
	if depth > MaxDepth {
		v.add("steps", fmt.Sprintf("conditions can be nested at most %d levels deep", MaxDepth-1))
		return
	}
	known := map[string]string{}
	for k, t := range avail {
		known[k] = t
	}
	for i := range steps {
		s := &steps[i]
		v.count++
		s.Name = strings.TrimSpace(s.Name)
		key := s.ID
		if !idRE.MatchString(s.ID) {
			key = fmt.Sprintf("steps.%d", v.count)
			v.add(key, "invalid step id")
		} else if v.ids[s.ID] {
			v.add(key, "duplicate step id")
		}
		v.ids[s.ID] = true
		if len(s.Name) > 128 {
			v.add(key, "the step name must be at most 128 characters")
		}
		switch s.Type {
		case StepCommand:
			if s.Command == nil || strings.TrimSpace(s.Command.Commands) == "" {
				v.add(key, "enter at least one command")
			} else if len(s.Command.Commands) > 1<<20 {
				v.add(key, "commands must be at most 1 MiB")
			} else {
				s.Command.Commands = strings.ReplaceAll(s.Command.Commands, "\r\n", "\n")
			}
			s.Script, s.Upload, s.Condition = nil, nil, nil
		case StepScript:
			if s.Script == nil || s.Script.ScriptID <= 0 {
				v.add(key, "select a script")
			}
			s.Command, s.Upload, s.Condition = nil, nil, nil
		case StepUpload:
			if msg := validateUpload(s.Upload); msg != "" {
				v.add(key, msg)
			}
			s.Command, s.Script, s.Condition = nil, nil, nil
		case StepCondition:
			s.Command, s.Script, s.Upload = nil, nil, nil
			v.condition(s, key, known, depth)
		default:
			v.add(key, "unknown step type")
		}
		if s.Type != StepCondition && idRE.MatchString(s.ID) {
			known[s.ID] = s.Type
		}
	}
}

func (v *validator) condition(s *Step, key string, known map[string]string, depth int) {
	c := s.Condition
	if c == nil || len(c.Branches) == 0 {
		v.add(key, "add at least one branch")
		return
	}
	if len(c.Branches) > MaxBranches {
		v.add(key, fmt.Sprintf("at most %d branches", MaxBranches))
	}
	for bi := range c.Branches {
		b := &c.Branches[bi]
		b.Label = strings.TrimSpace(b.Label)
		if !idRE.MatchString(b.ID) {
			v.add(key, "invalid branch id")
		}
		w := &b.When
		if _, ok := known[w.StepID]; !ok {
			v.add(key, fmt.Sprintf("branch %d: choose an earlier step to check (steps inside other branches cannot be used)", bi+1))
		}
		switch w.Check {
		case CheckContains, CheckNotContains:
			if w.Value == "" {
				v.add(key, fmt.Sprintf("branch %d: enter the text to look for", bi+1))
			}
		case CheckRegex:
			if _, err := regexp.Compile(w.Value); err != nil || w.Value == "" {
				v.add(key, fmt.Sprintf("branch %d: invalid regular expression", bi+1))
			}
		case CheckExitEquals, CheckExitNotEquals:
			w.Value = strings.TrimSpace(w.Value)
			if n, err := strconv.Atoi(w.Value); err != nil || n < 0 || n > 255 {
				v.add(key, fmt.Sprintf("branch %d: the exit code must be a number from 0 to 255", bi+1))
			}
		default:
			v.add(key, fmt.Sprintf("branch %d: choose a check", bi+1))
		}
		if b.Steps == nil {
			b.Steps = []Step{}
		}
		v.list(b.Steps, known, depth+1)
	}
	if c.Else == nil {
		c.Else = []Step{}
	}
	v.list(c.Else, known, depth+1)
}

func validateUpload(u *UploadStep) string {
	if u == nil {
		return "configure the upload"
	}
	switch u.Source {
	case "library":
		u.URL = ""
		if u.FileID <= 0 {
			return "select a file from the library"
		}
	case "url":
		u.FileID = 0
		u.URL = strings.TrimSpace(u.URL)
		pu, err := url.Parse(u.URL)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
			return "enter an http:// or https:// URL"
		}
	default:
		return "choose the file source"
	}
	u.DestDir = strings.TrimSpace(u.DestDir)
	if u.DestDir == "" || strings.ContainsAny(u.DestDir, "\x00\r\n") {
		return "enter the destination directory"
	}
	name, err := files.CleanName(u.FileName)
	if err != nil || name != strings.TrimSpace(u.FileName) {
		return "enter a plain destination file name"
	}
	u.FileName = name
	return ""
}

// FileIDs returns the library files used by the steps.
func FileIDs(steps []Step) []int64 {
	var out []int64
	Walk(steps, func(s *Step) {
		if s.Upload != nil && s.Upload.Source == "library" && s.Upload.FileID > 0 {
			out = append(out, s.Upload.FileID)
		}
	})
	return out
}

// ScriptIDs returns the scripts used by the steps.
func ScriptIDs(steps []Step) []int64 {
	var out []int64
	Walk(steps, func(s *Step) {
		if s.Script != nil {
			out = append(out, s.Script.ScriptID)
		}
	})
	return out
}
