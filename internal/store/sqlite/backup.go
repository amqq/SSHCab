package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// Snapshot writes a consistent copy of the database to path, which must not
// exist. It runs on the read pool, so writers are not blocked.
func (db *DB) Snapshot(ctx context.Context, path string) error {
	if _, err := db.r.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("sqlite: snapshot: %w", err)
	}
	return nil
}

// DataSize estimates the size of a snapshot: the used pages of the database.
func (db *DB) DataSize(ctx context.Context) (int64, error) {
	var pages, free, size int64
	row := db.r.QueryRowContext(ctx, `SELECT p.page_count, f.freelist_count, s.page_size
		FROM pragma_page_count() p, pragma_freelist_count() f, pragma_page_size() s`)
	if err := row.Scan(&pages, &free, &size); err != nil {
		return 0, fmt.Errorf("sqlite: size: %w", err)
	}
	return (pages - free) * size, nil
}

// SchemaVersion is the newest migration this build knows.
func SchemaVersion() int {
	entries, _ := fs.ReadDir(migrationFS, "migrations")
	v := 0
	for _, e := range entries {
		if n, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0]); err == nil && n > v {
			v = n
		}
	}
	return v
}

// BackupFileInfo describes a database file taken from a backup.
type BackupFileInfo struct {
	SchemaVersion int
	StoredNames   []string // stored_name of every library file
}

// InspectFile opens a standalone database file read-only, checks that it
// is intact and that this build can use it, and lists its library files.
func InspectFile(ctx context.Context, path string) (BackupFileInfo, error) {
	var info BackupFileInfo
	if strings.ContainsAny(path, "?#") {
		return info, fmt.Errorf("sqlite: database path must not contain '?' or '#'")
	}
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows: file:///C:/...
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String()+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return info, fmt.Errorf("sqlite: open: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var check string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&check); err != nil {
		return info, fmt.Errorf("the backup does not contain a valid SSHCab database: %w", err)
	}
	if check != "ok" {
		return info, fmt.Errorf("the backup database is damaged: %s", check)
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&info.SchemaVersion); err != nil {
		return info, fmt.Errorf("the backup does not contain a valid SSHCab database: %w", err)
	}
	if info.SchemaVersion < 1 || info.SchemaVersion > SchemaVersion() {
		return info, fmt.Errorf("the backup was made by a newer SSHCab version (schema %d, this build supports %d)",
			info.SchemaVersion, SchemaVersion())
	}
	rows, err := db.QueryContext(ctx, `SELECT stored_name FROM files`)
	if err != nil {
		return info, fmt.Errorf("the backup does not contain a valid SSHCab database: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return info, err
		}
		info.StoredNames = append(info.StoredNames, n)
	}
	return info, rows.Err()
}
