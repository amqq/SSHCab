// Checking a process specification and resolving its target servers.

package process

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/files"
	"github.com/amqq/SSHCab/internal/settings"
	"github.com/amqq/SSHCab/internal/store"
)

// resolveTargets expands groups and servers into a de-duplicated list.
func (e *Engine) resolveTargets(ctx context.Context, serverIDs, groupIDs []int64) ([]store.Server, TargetSelection, error) {
	var sel TargetSelection
	seen := map[int64]bool{}
	var out []store.Server
	for _, gid := range uniq(groupIDs) {
		g, err := e.Store.Groups().Get(ctx, gid)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, sel, apperr.Field("targets", fmt.Sprintf("group %d does not exist", gid))
			}
			return nil, sel, err
		}
		sel.Groups = append(sel.Groups, NamedID{ID: g.ID, Name: g.Name})
		list, err := e.Store.Servers().List(ctx, gid)
		if err != nil {
			return nil, sel, err
		}
		for _, s := range list {
			if !seen[s.ID] {
				seen[s.ID] = true
				out = append(out, s)
			}
		}
	}
	for _, sid := range uniq(serverIDs) {
		s, err := e.Store.Servers().Get(ctx, sid)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, sel, apperr.Field("targets", fmt.Sprintf("server %d does not exist", sid))
			}
			return nil, sel, err
		}
		sel.Servers = append(sel.Servers, NamedID{ID: s.ID, Name: s.Name})
		if !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, sel, apperr.Field("targets", "select at least one server or a group with servers")
	}
	return out, sel, nil
}

func uniq(ids []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// targetLabel is shown in process lists: the server IP for a single server,
// otherwise the selected group names.
func targetLabel(srvs []store.Server, sel TargetSelection) string {
	if len(srvs) == 1 {
		return srvs[0].Host
	}
	var names []string
	for _, g := range sel.Groups {
		names = append(names, g.Name)
	}
	label := ""
	switch {
	case len(names) > 3:
		label = strings.Join(names[:3], ", ") + fmt.Sprintf(" +%d groups", len(names)-3)
	case len(names) > 0:
		label = strings.Join(names, ", ")
	}
	if len(sel.Servers) > 0 {
		s := fmt.Sprintf("%d servers", len(sel.Servers))
		if len(sel.Servers) == 1 {
			s = sel.Servers[0].Name
		}
		if label == "" {
			return s
		}
		return label + ", " + s
	}
	return label
}

// validateSpec checks the common fields and fills defaults.
func (e *Engine) validateSpec(spec *Spec) *apperr.Validation {
	cur := e.Settings.Get()
	f := map[string]string{}
	spec.Name = strings.TrimSpace(spec.Name)
	if len(spec.Name) > maxNameLen { // empty is allowed: the panel shows "Process #<id>"
		f["name"] = fmt.Sprintf("must be at most %d characters", maxNameLen)
	}
	if spec.Concurrency == 0 {
		spec.Concurrency = cur.DefaultConcurrency
	}
	if spec.Concurrency < 1 || spec.Concurrency > cur.MaxConcurrency {
		f["concurrency"] = fmt.Sprintf("must be between 1 and %d", cur.MaxConcurrency)
	}
	if spec.OnError == "" {
		spec.OnError = cur.DefaultOnError
	}
	if spec.OnError != settings.OnErrorContinue && spec.OnError != settings.OnErrorStop {
		f["on_error"] = "must be continue or stop"
	}
	switch spec.Type {
	case TypeCommand:
		if spec.Command == nil || strings.TrimSpace(spec.Command.Commands) == "" {
			f["commands"] = "enter at least one command"
		} else if len(spec.Command.Commands) > maxCommands {
			f["commands"] = "commands must be at most 1 MiB"
		}
	case TypeScript:
		if spec.Script == nil || spec.Script.ScriptID == 0 {
			f["script_id"] = "select a script"
		}
	case TypeUpload:
		if spec.Upload == nil {
			f["upload"] = "configure the upload"
		} else if msg := validateUpload(spec.Upload); msg != nil {
			for k, v := range msg {
				f[k] = v
			}
		}
	case TypeTemplate:
		if spec.Template == nil || spec.Template.TemplateID == 0 {
			f["template_id"] = "select a template"
		}
	default:
		f["type"] = "must be command, script, template or upload"
	}
	if len(f) > 0 {
		return &apperr.Validation{Fields: f}
	}
	return nil
}

func validateUpload(u *UploadConfig) map[string]string {
	f := map[string]string{}
	switch u.Source {
	case SourceLibrary:
		u.URL = ""
		if u.FileID == 0 {
			f["file_id"] = "select or upload a file"
		}
	case SourceURL:
		u.FileID = 0
		u.URL = strings.TrimSpace(u.URL)
		pu, err := url.Parse(u.URL)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
			f["url"] = "enter an http:// or https:// URL"
		}
	default:
		f["source"] = "must be library or url"
	}
	u.DestDir = strings.TrimSpace(u.DestDir)
	if u.DestDir == "" {
		f["dest_dir"] = "enter the destination directory"
	} else if strings.ContainsAny(u.DestDir, "\x00\r\n") {
		f["dest_dir"] = "invalid path"
	}
	if u.FileName != "" {
		name, err := files.CleanName(u.FileName)
		if err != nil || name != strings.TrimSpace(u.FileName) {
			f["file_name"] = "must be a plain file name without directories"
		}
		u.FileName = name
	}
	if len(f) == 0 {
		return nil
	}
	return f
}

// urlFileName is the last path element of a URL, without the query.
func urlFileName(raw string) string {
	pu, err := url.Parse(raw)
	if err != nil {
		return "download"
	}
	name := path.Base(pu.Path)
	if name == "/" || name == "." || name == "" {
		return "download"
	}
	return name
}
