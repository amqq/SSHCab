package templates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
)

// Template is the API form of a stored template.
type Template struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Steps       []Step     `json:"steps"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

func fromStore(t store.Template) Template {
	out := Template{ID: t.ID, Name: t.Name, Description: t.Description, CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt, LastUsedAt: t.LastUsedAt}
	_ = json.Unmarshal([]byte(t.Steps), &out.Steps)
	if out.Steps == nil {
		out.Steps = []Step{}
	}
	return out
}

// Service stores templates and checks that the scripts and files they use exist.
type Service struct {
	repo    store.TemplateRepo
	scripts store.ScriptRepo
	files   store.FileRepo
}

// NewService creates the template service.
func NewService(st store.Store) *Service {
	return &Service{repo: st.Templates(), scripts: st.Scripts(), files: st.Files()}
}

func (s *Service) validate(ctx context.Context, t *Template) error {
	f := ValidateSteps(t.Steps)
	t.Name = strings.TrimSpace(t.Name)
	t.Description = strings.TrimSpace(t.Description)
	if t.Name == "" || len(t.Name) > 128 {
		f["name"] = "must be 1-128 characters"
	}
	if len(t.Description) > 1000 {
		f["description"] = "must be at most 1000 characters"
	}
	// References must exist.
	var lookupErr error
	Walk(t.Steps, func(st *Step) {
		check := func(err error, msg string) {
			switch {
			case errors.Is(err, store.ErrNotFound):
				f[st.ID] = msg
			case err != nil && lookupErr == nil:
				lookupErr = err
			}
		}
		if st.Script != nil && st.Script.ScriptID > 0 {
			_, err := s.scripts.Get(ctx, st.Script.ScriptID)
			check(err, "the selected script no longer exists")
		}
		if st.Upload != nil && st.Upload.FileID > 0 {
			_, err := s.files.Get(ctx, st.Upload.FileID)
			check(err, "the selected file no longer exists")
		}
	})
	if lookupErr != nil {
		return lookupErr
	}
	if len(f) > 0 {
		return &apperr.Validation{Msg: "please correct the highlighted steps", Fields: f}
	}
	return nil
}

func conflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return apperr.Field("name", "a template with this name already exists")
	}
	return err
}

func toStore(t Template) store.Template {
	b, _ := json.Marshal(t.Steps)
	return store.Template{ID: t.ID, Name: t.Name, Description: t.Description, Steps: string(b)}
}

func (s *Service) List(ctx context.Context) ([]Template, error) {
	list, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(list))
	for _, t := range list {
		out = append(out, fromStore(t))
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id int64) (Template, error) {
	t, err := s.repo.Get(ctx, id)
	if err != nil {
		return Template{}, err
	}
	return fromStore(t), nil
}

func (s *Service) Create(ctx context.Context, t Template) (Template, error) {
	if err := s.validate(ctx, &t); err != nil {
		return t, err
	}
	st := toStore(t)
	if err := s.repo.Create(ctx, &st); err != nil {
		return t, conflict(err)
	}
	return s.Get(ctx, st.ID)
}

func (s *Service) Update(ctx context.Context, id int64, t Template) (Template, error) {
	if _, err := s.repo.Get(ctx, id); err != nil {
		return t, err
	}
	t.ID = id
	if err := s.validate(ctx, &t); err != nil {
		return t, err
	}
	st := toStore(t)
	if err := s.repo.Update(ctx, &st); err != nil {
		return t, conflict(err)
	}
	return s.Get(ctx, id)
}

func (s *Service) Delete(ctx context.Context, id int64) error { return s.repo.Delete(ctx, id) }

// Ref is a template id and name.
type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// FileRefs returns the templates that upload the library file.
func (s *Service) FileRefs(ctx context.Context, fileID int64) ([]Ref, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []Ref{}
	for _, t := range list {
		if slices.Contains(FileIDs(t.Steps), fileID) {
			out = append(out, Ref{ID: t.ID, Name: t.Name})
		}
	}
	return out, nil
}

// UsingFile returns the names of templates that upload the library file.
func (s *Service) UsingFile(ctx context.Context, fileID int64) ([]string, error) {
	refs, err := s.FileRefs(ctx, fileID)
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}
	return names, err
}

// UsingScript returns the names of templates that run the script.
func (s *Service) UsingScript(ctx context.Context, scriptID int64) ([]string, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, t := range list {
		if slices.Contains(ScriptIDs(t.Steps), scriptID) {
			names = append(names, t.Name)
		}
	}
	return names, nil
}

// InUseError lists templates that block a deletion.
func InUseError(what string, names []string) error {
	return &apperr.Unprocessable{Msg: fmt.Sprintf("this %s is used by the template(s) %s; remove it from them first",
		what, strings.Join(names, ", "))}
}
