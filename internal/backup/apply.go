package backup

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// Paths are the locations ApplyPending replaces.
type Paths struct {
	BackupsDir string
	FilesDir   string
	DBPath     string
}

// ApplyPending applies a staged restore, if there is one. It must run
// before the database is opened. The replaced database (and library files,
// if the backup included them) are moved to <backups_dir>/.previous.
func ApplyPending(p Paths, log *slog.Logger) error {
	staging := filepath.Join(p.BackupsDir, stagingDir)
	if _, err := os.Stat(filepath.Join(staging, applyMarker)); err == nil {
		return fmt.Errorf("restore: an earlier restore was interrupted while it replaced the data; "+
			"the replaced data is in %s. Check %s and %s, then delete %s to start",
			filepath.Join(p.BackupsDir, previousDir), p.DBPath, p.FilesDir, staging)
	}
	if _, err := os.Stat(filepath.Join(staging, readyMarker)); err != nil {
		// Nothing staged, or an unfinished upload: discard it.
		if err := os.RemoveAll(staging); err != nil {
			return fmt.Errorf("restore: clean %s: %w", staging, err)
		}
		return nil
	}
	// Prepare the place for the replaced data before marking the restore
	// as started: nothing has been touched if this fails.
	prev := filepath.Join(p.BackupsDir, previousDir)
	if err := os.RemoveAll(prev); err != nil {
		return fmt.Errorf("restore: clean %s: %w", prev, err)
	}
	if err := os.MkdirAll(filepath.Join(prev, "files"), 0o700); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if err := os.Rename(filepath.Join(staging, readyMarker), filepath.Join(staging, applyMarker)); err != nil {
		return fmt.Errorf("restore: %w", err)
	}

	// Every move is recorded so that a failure can be undone.
	var done [][2]string
	mv := func(src, dst string) error {
		if err := move(src, dst); err != nil {
			return err
		}
		done = append(done, [2]string{src, dst})
		return nil
	}
	mvAll := func(src, dst string) error {
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type().IsRegular() {
				if err := mv(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
					return err
				}
			}
		}
		return nil
	}
	apply := func() error {
		// The old database, with its WAL files.
		for _, suffix := range []string{"", "-wal", "-shm"} {
			src := p.DBPath + suffix
			if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err := mv(src, filepath.Join(prev, filepath.Base(p.DBPath)+suffix)); err != nil {
				return fmt.Errorf("move the current database aside: %w", err)
			}
		}
		stagedFiles := filepath.Join(staging, "files")
		if _, err := os.Stat(stagedFiles); err == nil {
			if err := mvAll(p.FilesDir, filepath.Join(prev, "files")); err != nil {
				return fmt.Errorf("move the current library files aside: %w", err)
			}
			if err := mvAll(stagedFiles, p.FilesDir); err != nil {
				return fmt.Errorf("move the restored library files: %w", err)
			}
		}
		if err := mv(filepath.Join(staging, dbEntry), p.DBPath); err != nil {
			return fmt.Errorf("move the restored database: %w", err)
		}
		return nil
	}
	if err := apply(); err != nil {
		// Undo in reverse order. If that works, the current data is intact
		// and SSHCab can start; the staged restore is discarded.
		for i := len(done) - 1; i >= 0; i-- {
			if uerr := move(done[i][1], done[i][0]); uerr != nil {
				return fmt.Errorf("restore: %w; undoing it also failed (%v). The replaced data is in %s. "+
					"Fix %s and %s, then delete %s to start", err, uerr, prev, p.DBPath, p.FilesDir, staging)
			}
		}
		_ = os.RemoveAll(staging)
		log.Error("restore failed and was undone; SSHCab starts with the current data", "error", err)
		return nil
	}
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("restore: clean %s: %w", staging, err)
	}
	log.Warn("backup restored; the replaced data is kept until the next restore", "previous", prev)
	return nil
}

// move renames a file, copying it when src and dst are on different
// file systems. A failed copy leaves no partial dst behind.
func move(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Rename fails across file systems (EXDEV, or ERROR_NOT_SAME_DEVICE on
	// Windows); copy instead. Other errors make the copy fail too.
	in, err := os.Open(src) //nolint:gosec // paths from config
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // paths from config
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = in.Close()
	return os.Remove(src)
}
