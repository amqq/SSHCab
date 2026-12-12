package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/scripts"
	"github.com/amqq/SSHCab/internal/sshx"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/templates"
	"github.com/amqq/SSHCab/internal/textutil"
)

// snapshotTemplate loads a template with the scripts and files it uses.
func (e *Engine) snapshotTemplate(ctx context.Context, id int64) (*TemplateSnapshot, error) {
	tpl, err := e.Templates.Get(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, apperr.Field("template_id", "the template does not exist")
		}
		return nil, err
	}
	snap := &TemplateSnapshot{ID: tpl.ID, Name: tpl.Name, Steps: tpl.Steps, Scripts: map[int64]scripts.Script{}, Files: map[int64]FileInfo{}}
	for _, sid := range templates.ScriptIDs(tpl.Steps) {
		if _, ok := snap.Scripts[sid]; ok {
			continue
		}
		sc, err := e.Scripts.Get(ctx, sid)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, apperr.Field("template_id", "the template uses a script that no longer exists; edit the template")
			}
			return nil, err
		}
		snap.Scripts[sid] = sc
	}
	for _, fid := range templates.FileIDs(tpl.Steps) {
		f, err := e.Files.Get(ctx, fid)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, apperr.Field("template_id", "the template uses a file that no longer exists; edit the template")
			}
			return nil, err
		}
		snap.Files[fid] = FileInfo{Name: f.Name, Size: f.Size, SHA256: f.SHA256}
	}
	return snap, nil
}

// prepareTemplate resolves the local source of every upload step. HTTP
// sources are downloaded once per URL for all servers.
func (r *run) prepareTemplate() error {
	r.stepSrc = map[string]string{}
	byURL := map[string]string{}
	var firstErr error
	templates.Walk(r.cfg.Template.Steps, func(s *templates.Step) {
		if firstErr != nil || s.Upload == nil {
			return
		}
		u := s.Upload
		if u.Source == SourceLibrary {
			f, err := r.e.Files.Get(r.ctx, u.FileID)
			if err != nil {
				firstErr = fmt.Errorf("the library file of step %q no longer exists", stepName(s, r.cfg.Template))
				return
			}
			p := r.e.Files.Path(f)
			if _, err := os.Stat(p); err != nil {
				firstErr = fmt.Errorf("the library file %s is missing on disk", f.Name)
				return
			}
			r.stepSrc[s.ID] = p
			return
		}
		if p, ok := byURL[u.URL]; ok {
			r.stepSrc[s.ID] = p
			return
		}
		cur := r.e.Settings.Get()
		p, _, err := download(r.ctx, u.URL, r.e.TempDir, cur.HTTPDownloadTimeout.D(), cur.HTTPDownloadMaxSize.Int64())
		if err != nil {
			if r.ctx.Err() != nil {
				firstErr = context.Cause(r.ctx)
			} else {
				firstErr = fmt.Errorf("Download for step %q failed: %w", stepName(s, r.cfg.Template), err) //nolint:staticcheck // shown to users
			}
			return
		}
		byURL[u.URL] = p
		r.downloads = append(r.downloads, p)
		r.stepSrc[s.ID] = p
	})
	return firstErr
}

// stepName is the display name of a step.
func stepName(s *templates.Step, snap *TemplateSnapshot) string {
	if s.Name != "" {
		return s.Name
	}
	switch s.Type {
	case templates.StepCommand:
		// Same default as the editor: the first command line.
		for _, l := range strings.Split(s.Command.Commands, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				return textutil.Cut(l, 80)
			}
		}
		return "Run commands"
	case templates.StepScript:
		if sc, ok := snap.Scripts[s.Script.ScriptID]; ok {
			return "Run script " + sc.Name
		}
		return "Run script"
	case templates.StepUpload:
		name := s.Upload.FileName
		return "Upload " + name + " to " + s.Upload.DestDir
	case templates.StepCondition:
		return "Condition"
	}
	return s.Type
}

type stepOutcome struct {
	output string
	exit   int
}

func (r *run) startStep(lt *liveTarget, res StepResult) int {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	lt.steps = append(lt.steps, res)
	lt.dirty, lt.viewDirty = true, true
	return len(lt.steps) - 1
}

func (r *run) endStep(lt *liveTarget, i int, status string, code *int, msg, branch string) {
	now := time.Now().UTC()
	lt.mu.Lock()
	defer lt.mu.Unlock()
	s := &lt.steps[i]
	s.Status, s.ExitCode, s.Error, s.Branch, s.Ended = status, code, msg, branch, &now
	lt.dirty, lt.viewDirty = true, true
}

const (
	headerStart = "\x1b[1;36m"
	headerEnd   = "\x1b[0m\n"
)

// runTemplate executes the template's steps on one server. It stops at
// the first failing step.
func (r *run) runTemplate(tctx context.Context, c *sshx.Client, lt *liveTarget) (*int, string) {
	snap := r.cfg.Template
	results := map[string]stepOutcome{}
	n := 0

	var walk func(steps []templates.Step) (*int, string, bool)
	walk = func(steps []templates.Step) (*int, string, bool) {
		for i := range steps {
			s := &steps[i]
			if tctx.Err() != nil {
				return nil, context.Cause(tctx).Error(), true
			}
			n++
			name := stepName(s, snap)
			idx := r.startStep(lt, StepResult{ID: s.ID, Name: name, Type: s.Type, Status: store.TargetRunning, Started: time.Now().UTC()})

			if s.Type == templates.StepCondition {
				var (
					taken []templates.Step
					label = "no branch matched"
					found bool
				)
				for _, b := range s.Condition.Branches {
					o, ran := results[b.When.StepID]
					// A step that did not run (it is in a branch that was not
					// taken) matches no condition.
					if ran && b.When.Eval(o.output, o.exit) {
						taken, found = b.Steps, true
						label = b.Label
						if label == "" {
							label = "if " + b.When.Describe()
						}
						break
					}
				}
				if !found && len(s.Condition.Else) > 0 {
					taken, label = s.Condition.Else, "else"
				}
				r.write(lt, "stdout", []byte(fmt.Sprintf("%s◆ Step %d: %s → %s%s", headerStart, n, name, label, headerEnd)))
				r.endStep(lt, idx, store.TargetSucceeded, nil, "", label)
				if code, msg, stop := walk(taken); stop {
					return code, msg, true
				}
				continue
			}

			r.write(lt, "stdout", []byte(fmt.Sprintf("%s▶ Step %d: %s%s", headerStart, n, name, headerEnd)))
			capture := &outBuf{limit: int(r.cfg.OutputLimit)}
			var (
				code *int
				msg  string
			)
			ctx, cancel := r.stepContext(tctx) // the step timeout applies to each step
			switch s.Type {
			case templates.StepCommand:
				res := r.runCommands(ctx, c, lt, s.Command.Commands, capture)
				code, msg = res.exit(), commandMessage(res, s.Command.Commands)
			case templates.StepScript:
				res, w := r.runScript(ctx, c, lt, snap.Scripts[s.Script.ScriptID], capture)
				code, msg = res.exit(), scriptMessage(res, w)
			case templates.StepUpload:
				u := s.Upload
				cfg := &UploadConfig{Source: u.Source, FileID: u.FileID, URL: u.URL, DestDir: u.DestDir,
					FileName: u.FileName, CreateDir: u.CreateDir, Overwrite: u.Overwrite, SourceName: u.FileName}
				if f, ok := snap.Files[u.FileID]; ok {
					cfg.SourceName = f.Name
				} else if u.URL != "" {
					cfg.SourceName = urlFileName(u.URL)
				}
				if err := r.upload(ctx, c, lt, cfg, r.stepSrc[s.ID]); err != nil {
					msg = err.Error()
				} else {
					zero := 0
					code = &zero
				}
				r.setProgress(lt, 0, 0)
			}
			if msg != "" && ctx.Err() != nil {
				msg = context.Cause(ctx).Error()
			}
			cancel()
			exit := -1
			if code != nil {
				exit = *code
			}
			results[s.ID] = stepOutcome{output: capture.String(), exit: exit}
			if msg != "" {
				r.endStep(lt, idx, store.TargetFailed, code, msg, "")
				return code, fmt.Sprintf("Step %d (%s) failed: %s", n, name, msg), true
			}
			r.endStep(lt, idx, store.TargetSucceeded, code, "", "")
		}
		return nil, "", false
	}

	code, msg, _ := walk(snap.Steps)
	return code, msg
}
