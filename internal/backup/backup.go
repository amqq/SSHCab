// Package backup creates and restores encrypted SSHCab backups: a snapshot
// of the database and, optionally, the library files, in one
// password-protected archive (see crypt.go for the format).
//
// Backups are stored in storage.backups_dir. A restore is unpacked into a
// staging directory there and applied by ApplyPending when SSHCab starts,
// before the database is opened.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/amqq/SSHCab/internal/apperr"
	"github.com/amqq/SSHCab/internal/store"
	"github.com/amqq/SSHCab/internal/store/sqlite"
)

// Password length limits, in characters.
const (
	MinPassword = 8
	maxPassword = 1024
)

const (
	ext          = ".sshcab-backup"
	dbEntry      = "sshcab.db"
	manifestName = "manifest.json"
	filesPrefix  = "files/"
	stagingDir   = ".restore"
	previousDir  = ".previous"
	readyMarker  = "READY"
	applyMarker  = "APPLYING"
)

var (
	nameRe   = regexp.MustCompile(`^sshcab-\d{8}-\d{6}(-\d{1,3})?\` + ext + `$`)
	storedRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// DB is the part of the store a backup needs.
type DB interface {
	Snapshot(ctx context.Context, path string) error
	DataSize(ctx context.Context) (int64, error)
}

// Config holds the paths and hooks of the service.
type Config struct {
	Dir        string // storage.backups_dir
	FilesDir   string // storage.files_dir
	AppVersion string
	// Processes is held for the whole restore: it is refused while
	// processes run, and no new ones start until SSHCab restarts.
	Processes ProcessGate
}

// ProcessGate stops new processes from starting (process.Engine).
type ProcessGate interface {
	Hold(reason string) error
	Release()
}

// Info describes a stored backup.
type Info struct {
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	CreatedAt     time.Time `json:"created_at"`
	IncludesFiles bool      `json:"includes_files"`
	Files         int       `json:"files"`
	AppVersion    string    `json:"app_version"`
}

// Estimate is the expected content size of a new backup, before compression.
type Estimate struct {
	Database  int64 `json:"database"`
	Files     int64 `json:"files"`
	FileCount int   `json:"file_count"`
}

// Job states.
const (
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

// Job is the state of the latest backup being created.
type Job struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Stage     string    `json:"stage"`
	Percent   int       `json:"percent"`
	Error     string    `json:"error,omitempty"`
	Backup    *Info     `json:"backup,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type manifest struct {
	Format        int       `json:"format"`
	SchemaVersion int       `json:"schema_version"`
	AppVersion    string    `json:"app_version"`
	CreatedAt     time.Time `json:"created_at"`
	IncludesFiles bool      `json:"includes_files"`
	Files         int       `json:"files"`
}

// Service creates, lists and restores backups.
type Service struct {
	db    DB
	files store.FileRepo
	cfg   Config
	log   *slog.Logger
	ctx   context.Context // ends background jobs on shutdown

	mu        sync.Mutex
	job       *Job
	restoring bool
	wg        sync.WaitGroup
}

// NewService creates the service. Background jobs stop when ctx ends.
func NewService(ctx context.Context, db DB, files store.FileRepo, cfg Config, log *slog.Logger) *Service {
	s := &Service{db: db, files: files, cfg: cfg, log: log, ctx: ctx}
	s.cleanWork()
	return s
}

// Restoring reports whether a restore is being staged or waits for the
// restart that applies it. Changes made meanwhile would be lost.
func (s *Service) Restoring() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restoring
}

// Wait blocks until a running backup job has stopped.
func (s *Service) Wait() { s.wg.Wait() }

// cleanWork removes leftovers of backups interrupted by a shutdown.
func (s *Service) cleanWork() {
	entries, _ := os.ReadDir(s.cfg.Dir)
	for _, e := range entries {
		if n := e.Name(); len(n) > 6 && (n[:6] == ".work-" || filepath.Ext(n) == ".partial") {
			_ = os.RemoveAll(filepath.Join(s.cfg.Dir, n))
		}
	}
}

// Estimate returns the expected content size of a new backup.
func (s *Service) Estimate(ctx context.Context) (Estimate, error) {
	var e Estimate
	var err error
	if e.Database, err = s.db.DataSize(ctx); err != nil {
		return e, err
	}
	list, err := s.files.List(ctx)
	if err != nil {
		return e, err
	}
	for _, f := range list {
		e.Files += f.Size
	}
	e.FileCount = len(list)
	return e, nil
}

// ValidatePassword checks the password rules.
func ValidatePassword(p string) error {
	switch n := utf8.RuneCountInString(p); {
	case n < MinPassword:
		return apperr.Field("password", fmt.Sprintf("use at least %d characters", MinPassword))
	case n > maxPassword:
		return apperr.Field("password", fmt.Sprintf("use at most %d characters", maxPassword))
	}
	return nil
}

// Job returns the latest backup job, or nil.
func (s *Service) Job() *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return nil
	}
	j := *s.job
	return &j
}

func (s *Service) update(f func(j *Job)) {
	s.mu.Lock()
	f(s.job)
	s.mu.Unlock()
}

// Start begins creating a backup in the background.
func (s *Service) Start(password string, includeFiles bool) (*Job, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	s.mu.Lock()
	switch {
	case s.restoring:
		s.mu.Unlock()
		return nil, &apperr.Unprocessable{Msg: "a restore is in progress"}
	case s.job != nil && s.job.State == JobRunning:
		s.mu.Unlock()
		return nil, &apperr.Unprocessable{Msg: "a backup is already being created"}
	}
	s.job = &Job{ID: randomHex(8), State: JobRunning, Stage: "Starting", StartedAt: time.Now().UTC()}
	j := *s.job
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		info, err := s.create(s.ctx, password, includeFiles)
		s.update(func(j *Job) {
			if err != nil {
				j.State, j.Error = JobFailed, err.Error()
				return
			}
			j.State, j.Stage, j.Percent, j.Backup = JobDone, "Ready", 100, &info
		})
		if err != nil {
			s.log.Error("backup failed", "error", err)
		} else {
			s.log.Info("backup created", "name", info.Name, "size", info.Size, "includes_files", info.IncludesFiles)
		}
	}()
	return &j, nil
}

// progress counts bytes read and reports them to the job.
type progress struct {
	s           *Service
	done, total int64
	last        time.Time
}

func (p *progress) add(n int64) {
	p.done += n
	if time.Since(p.last) < 200*time.Millisecond {
		return
	}
	p.last = time.Now()
	pct := 99
	if p.total > 0 {
		pct = min(int(p.done*99/p.total), 99)
	}
	p.s.update(func(j *Job) { j.Percent = pct })
}

type countingReader struct {
	r io.Reader
	p *progress
}

func (c countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.p.add(int64(n))
	return n, err
}

func (s *Service) create(ctx context.Context, password string, includeFiles bool) (Info, error) {
	work := filepath.Join(s.cfg.Dir, ".work-"+randomHex(6))
	if err := os.Mkdir(work, 0o700); err != nil {
		return Info{}, fmt.Errorf("backup: %w", err)
	}
	defer os.RemoveAll(work)

	s.update(func(j *Job) { j.Stage = "Copying the database" })
	snap := filepath.Join(work, dbEntry)
	if err := s.db.Snapshot(ctx, snap); err != nil {
		return Info{}, err
	}
	dbInfo, err := sqlite.InspectFile(ctx, snap)
	if err != nil {
		return Info{}, fmt.Errorf("backup: check snapshot: %w", err)
	}
	st, err := os.Stat(snap)
	if err != nil {
		return Info{}, err
	}

	// The files to include are the ones the snapshot refers to.
	type entry struct {
		stored string
		size   int64
	}
	var files []entry
	total := st.Size()
	if includeFiles {
		for _, n := range dbInfo.StoredNames {
			fi, err := os.Stat(filepath.Join(s.cfg.FilesDir, n))
			if err != nil || !fi.Mode().IsRegular() {
				s.log.Warn("backup: library file missing on disk; skipped", "stored_name", n)
				continue
			}
			files = append(files, entry{n, fi.Size()})
			total += fi.Size()
		}
	}

	now := time.Now().UTC()
	name, err := s.freeName(now)
	if err != nil {
		return Info{}, err
	}
	meta := Meta{CreatedAt: now.Format(time.RFC3339), AppVersion: s.cfg.AppVersion, IncludesFiles: includeFiles, Files: len(files)}
	man := manifest{Format: formatV1, SchemaVersion: dbInfo.SchemaVersion, AppVersion: s.cfg.AppVersion, CreatedAt: now,
		IncludesFiles: includeFiles, Files: len(files)}

	partial := filepath.Join(s.cfg.Dir, "."+name+".partial")
	out, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // generated name in the backups dir
	if err != nil {
		return Info{}, fmt.Errorf("backup: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = out.Close()
			_ = os.Remove(partial)
		}
	}()

	s.update(func(j *Job) { j.Stage = "Deriving the encryption key" })
	enc, err := newEncWriter(out, password, meta)
	if err != nil {
		return Info{}, err
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	prog := &progress{s: s, total: total}

	mj, _ := json.MarshalIndent(man, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0o600, Size: int64(len(mj)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
		return Info{}, err
	}
	if _, err := tw.Write(mj); err != nil {
		return Info{}, err
	}
	s.update(func(j *Job) { j.Stage = "Archiving the database" })
	if err := addFile(ctx, tw, dbEntry, snap, prog); err != nil {
		return Info{}, err
	}
	if len(files) > 0 {
		s.update(func(j *Job) { j.Stage = "Archiving library files" })
	}
	for _, f := range files {
		if err := addFile(ctx, tw, filesPrefix+f.stored, filepath.Join(s.cfg.FilesDir, f.stored), prog); err != nil {
			return Info{}, err
		}
	}
	s.update(func(j *Job) { j.Stage = "Finishing" })
	if err := errors.Join(tw.Close(), gz.Close(), enc.Close()); err != nil {
		return Info{}, fmt.Errorf("backup: write: %w", err)
	}
	if err := out.Sync(); err != nil {
		return Info{}, fmt.Errorf("backup: write: %w", err)
	}
	if err := out.Close(); err != nil {
		return Info{}, fmt.Errorf("backup: write: %w", err)
	}
	final := filepath.Join(s.cfg.Dir, name)
	if err := os.Rename(partial, final); err != nil {
		return Info{}, fmt.Errorf("backup: %w", err)
	}
	keep = true
	return s.info(name)
}

func addFile(ctx context.Context, tw *tar.Writer, name, path string, p *progress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(path) //nolint:gosec // paths built from the backup and files dirs
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: fi.Size(), ModTime: fi.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	// The size is fixed in the header: copy exactly that much.
	if _, err := io.CopyN(tw, countingReader{ctxReader{ctx, f}, p}, fi.Size()); err != nil {
		return fmt.Errorf("backup: read %s: %w", name, err)
	}
	return nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

func (s *Service) freeName(t time.Time) (string, error) {
	base := "sshcab-" + t.Format("20060102-150405")
	for i := 1; i < 1000; i++ {
		n := base + ext
		if i > 1 {
			n = fmt.Sprintf("%s-%d%s", base, i, ext)
		}
		if _, err := os.Stat(filepath.Join(s.cfg.Dir, n)); errors.Is(err, os.ErrNotExist) {
			return n, nil
		}
	}
	return "", errors.New("backup: too many backups with the same time")
}

func (s *Service) info(name string) (Info, error) {
	p := filepath.Join(s.cfg.Dir, name)
	// Only regular files: a symlink named like a backup must not expose
	// another file for download.
	if lst, err := os.Lstat(p); err != nil || !lst.Mode().IsRegular() {
		return Info{}, store.ErrNotFound
	}
	f, err := os.Open(p) //nolint:gosec // name is validated by the callers
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Info{}, err
	}
	in := Info{Name: name, Size: fi.Size(), CreatedAt: fi.ModTime().UTC()}
	if m, err := ReadMeta(f); err == nil {
		in.IncludesFiles, in.Files, in.AppVersion = m.IncludesFiles, m.Files, m.AppVersion
		if t, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
			in.CreatedAt = t
		}
	}
	return in, nil
}

// List returns the stored backups, newest first.
func (s *Service) List() ([]Info, error) {
	entries, err := os.ReadDir(s.cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	list := []Info{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !nameRe.MatchString(e.Name()) {
			continue
		}
		in, err := s.info(e.Name())
		if err != nil {
			continue
		}
		list = append(list, in)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	return list, nil
}

// Open returns a stored backup for download.
func (s *Service) Open(name string) (*os.File, Info, error) {
	if !nameRe.MatchString(name) {
		return nil, Info{}, store.ErrNotFound
	}
	in, err := s.info(name)
	if err != nil {
		return nil, Info{}, store.ErrNotFound
	}
	f, err := os.Open(filepath.Join(s.cfg.Dir, name)) //nolint:gosec // validated name
	if err != nil {
		return nil, Info{}, store.ErrNotFound
	}
	return f, in, nil
}

// Delete removes a stored backup.
func (s *Service) Delete(name string) error {
	if !nameRe.MatchString(name) {
		return store.ErrNotFound
	}
	if err := os.Remove(filepath.Join(s.cfg.Dir, name)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store.ErrNotFound
		}
		return fmt.Errorf("backup: %w", err)
	}
	s.log.Info("backup deleted", "name", name)
	return nil
}

// Restore decrypts and unpacks a backup into the staging directory. The
// data is replaced when SSHCab restarts (see ApplyPending). After a
// successful Restore, further backups and restores are refused until then.
func (s *Service) Restore(ctx context.Context, r io.Reader, password string) (Meta, error) {
	if password == "" {
		return Meta{}, apperr.Field("password", "enter the backup's password")
	}
	s.mu.Lock()
	switch {
	case s.restoring:
		s.mu.Unlock()
		return Meta{}, &apperr.Unprocessable{Msg: "a restore is already in progress"}
	case s.job != nil && s.job.State == JobRunning:
		s.mu.Unlock()
		return Meta{}, &apperr.Unprocessable{Msg: "wait until the backup being created is ready"}
	}
	if s.cfg.Processes != nil {
		if err := s.cfg.Processes.Hold("a backup is being restored; SSHCab restarts shortly"); err != nil {
			s.mu.Unlock()
			return Meta{}, err
		}
	}
	s.restoring = true
	s.mu.Unlock()

	meta, err := s.stage(ctx, r, password)
	if err != nil {
		_ = os.RemoveAll(filepath.Join(s.cfg.Dir, stagingDir))
		s.mu.Lock()
		s.restoring = false
		if s.cfg.Processes != nil {
			s.cfg.Processes.Release()
		}
		s.mu.Unlock()
		return Meta{}, err
	}
	s.log.Warn("backup restored; SSHCab restarts to apply it", "created_at", meta.CreatedAt, "includes_files", meta.IncludesFiles)
	return meta, nil
}

func (s *Service) stage(ctx context.Context, r io.Reader, password string) (Meta, error) {
	dir := filepath.Join(s.cfg.Dir, stagingDir)
	if err := os.RemoveAll(dir); err != nil {
		return Meta{}, fmt.Errorf("backup: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return Meta{}, fmt.Errorf("backup: %w", err)
	}

	dec, meta, err := newDecReader(r, password)
	if err != nil {
		return Meta{}, apperr.Field("file", err.Error())
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return Meta{}, readErr(err)
	}
	tr := tar.NewReader(gz)
	var man *manifest
	haveDB := false
	for {
		if err := ctx.Err(); err != nil {
			return Meta{}, err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Meta{}, readErr(err)
		}
		if h.Typeflag != tar.TypeReg {
			return Meta{}, apperr.Field("file", ErrDamaged.Error())
		}
		switch {
		case h.Name == manifestName && man == nil:
			man = &manifest{}
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(man); err != nil {
				return Meta{}, apperr.Field("file", ErrDamaged.Error())
			}
		case h.Name == dbEntry && !haveDB:
			haveDB = true
			if err := extract(tr, filepath.Join(dir, dbEntry)); err != nil {
				return Meta{}, readErr(err)
			}
		case len(h.Name) > len(filesPrefix) && h.Name[:len(filesPrefix)] == filesPrefix && storedRe.MatchString(h.Name[len(filesPrefix):]):
			fd := filepath.Join(dir, "files")
			if err := os.MkdirAll(fd, 0o700); err != nil {
				return Meta{}, err
			}
			if err := extract(tr, filepath.Join(fd, h.Name[len(filesPrefix):])); err != nil {
				return Meta{}, readErr(err)
			}
		default:
			return Meta{}, apperr.Field("file", ErrDamaged.Error())
		}
	}
	// Read to the end so the last chunk is authenticated: a truncated
	// file must not be restored.
	const maxTrailing = 1 << 20 // tar end padding is a few KiB
	if n, err := io.Copy(io.Discard, io.LimitReader(gz, maxTrailing+1)); err != nil {
		return Meta{}, readErr(err)
	} else if n > maxTrailing {
		return Meta{}, apperr.Field("file", ErrDamaged.Error())
	}
	if _, err := io.Copy(io.Discard, dec); err != nil {
		return Meta{}, readErr(err)
	}
	if man == nil || !haveDB || man.Format != formatV1 {
		return Meta{}, apperr.Field("file", ErrDamaged.Error())
	}
	info, err := sqlite.InspectFile(ctx, filepath.Join(dir, dbEntry))
	if err != nil {
		return Meta{}, apperr.Field("file", err.Error())
	}
	if man.IncludesFiles {
		// A backup with files replaces the whole library directory.
		if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
			return Meta{}, err
		}
		missing := 0
		for _, n := range info.StoredNames {
			if _, err := os.Stat(filepath.Join(dir, "files", n)); err != nil {
				missing++
			}
		}
		if missing > 0 {
			s.log.Warn("restore: some library files are not in the backup; they are shown as missing", "count", missing)
		}
	}
	mj, _ := json.Marshal(man)
	if err := writeSync(filepath.Join(dir, readyMarker), mj); err != nil {
		return Meta{}, err
	}
	return meta, nil
}

func readErr(err error) error {
	if errors.Is(err, ErrWrongPassword) {
		return apperr.Field("password", ErrWrongPassword.Error())
	}
	if errors.Is(err, ErrDamaged) || errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) ||
		errors.Is(err, tar.ErrHeader) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, os.ErrExist) { // os.ErrExist: the same entry twice
		return apperr.Field("file", ErrDamaged.Error())
	}
	return err
}

func extract(r io.Reader, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path built from validated names
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func writeSync(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // fixed name
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
