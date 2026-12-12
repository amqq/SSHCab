// Package files manages the file library: files uploaded through the panel
// and stored in storage.files_dir under generated names.
package files

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
)

// Service stores and serves library files.
type Service struct {
	repo  store.FileRepo
	procs store.ProcessRepo
	dir   string
	log   *slog.Logger

	// InUse, if set, returns an error when other records (templates) still
	// use the file. Set by main to avoid an import cycle.
	InUse func(ctx context.Context, fileID int64) error
}

// NewService creates the file library rooted at dir. Uploads that were
// interrupted by a crash or restart are removed.
func NewService(repo store.FileRepo, procs store.ProcessRepo, dir string, log *slog.Logger) *Service {
	if leftovers, _ := filepath.Glob(filepath.Join(dir, uploadPrefix+"*")); len(leftovers) > 0 {
		for _, p := range leftovers {
			_ = os.Remove(p)
		}
		log.Info("removed unfinished library uploads", "count", len(leftovers))
	}
	return &Service{repo: repo, procs: procs, dir: dir, log: log}
}

// uploadPrefix names files being uploaded, before they get their final name.
const uploadPrefix = ".upload-"

// CleanName returns a safe file name (no directories, no control
// characters), or an error if nothing usable is left.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "", errors.New("file name is empty")
	}
	if len(name) > 255 {
		return "", errors.New("file name is too long (max 255 bytes)")
	}
	return name, nil
}

func randomName() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Upload streams r into the library under name.
func (s *Service) Upload(ctx context.Context, name string, r io.Reader) (store.File, error) {
	clean, err := CleanName(name)
	if err != nil {
		return store.File{}, apperr.Field("name", err.Error())
	}
	stored := randomName()
	tmp, err := os.CreateTemp(s.dir, uploadPrefix+"*")
	if err != nil {
		return store.File{}, fmt.Errorf("files: create: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err == nil {
		err = tmp.Sync() // the database row must not point at a file still in the page cache
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return store.File{}, fmt.Errorf("files: write upload: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return store.File{}, err
	}
	if err := os.Rename(tmpName, filepath.Join(s.dir, stored)); err != nil {
		return store.File{}, fmt.Errorf("files: store upload: %w", err)
	}
	tmpName = ""

	f := store.File{Name: clean, StoredName: stored, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	if err := s.repo.Create(ctx, &f); err != nil {
		_ = os.Remove(filepath.Join(s.dir, stored))
		return store.File{}, err
	}
	s.log.Info("file uploaded to library", "id", f.ID, "name", f.Name, "size", f.Size)
	return f, nil
}

// List returns all library files, newest first.
func (s *Service) List(ctx context.Context) ([]store.File, error) {
	list, err := s.repo.List(ctx)
	if list == nil {
		list = []store.File{}
	}
	for i := range list {
		if _, serr := os.Stat(s.Path(list[i])); serr != nil {
			list[i].Missing = true
		}
	}
	return list, err
}

// Get returns one file's metadata.
func (s *Service) Get(ctx context.Context, id int64) (store.File, error) { return s.repo.Get(ctx, id) }

// Path returns the on-disk path of a library file.
func (s *Service) Path(f store.File) string { return filepath.Join(s.dir, f.StoredName) }

// TouchUsed records that a file was used by a process.
func (s *Service) TouchUsed(ctx context.Context, id int64) {
	if err := s.repo.TouchUsed(ctx, id, time.Now()); err != nil {
		s.log.Warn("update file last used", "file", id, "error", err)
	}
}

// Delete removes a file unless a running process is uploading it.
func (s *Service) Delete(ctx context.Context, id int64) error {
	f, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	n, err := s.procs.CountRunningWithFile(ctx, id)
	if err != nil {
		return err
	}
	if n > 0 {
		return &apperr.Unprocessable{Msg: "this file is being uploaded by a running process; try again when it finishes"}
	}
	if s.InUse != nil {
		if err := s.InUse(ctx, id); err != nil {
			return err
		}
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if err := os.Remove(s.Path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("remove library file", "file", id, "error", err)
	}
	s.log.Info("file deleted from library", "id", id, "name", f.Name)
	return nil
}
