package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type fileRepo struct{ db *DB }

const fileSelect = `SELECT id, name, stored_name, size, sha256, created_at, last_used_at FROM files`

func scanFile(row scanner) (store.File, error) {
	var (
		f       store.File
		created int64
		used    sql.NullInt64
	)
	if err := row.Scan(&f.ID, &f.Name, &f.StoredName, &f.Size, &f.SHA256, &created, &used); err != nil {
		return f, err
	}
	f.CreatedAt, f.LastUsedAt = fromMillis(created), nullTime(used)
	return f, nil
}

func (r fileRepo) List(ctx context.Context) ([]store.File, error) {
	rows, err := r.db.r.QueryContext(ctx, fileSelect+` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r fileRepo) Get(ctx context.Context, id int64) (store.File, error) {
	f, err := scanFile(r.db.r.QueryRowContext(ctx, fileSelect+` WHERE id = ?`, id))
	return f, mapErr(err)
}

func (r fileRepo) Create(ctx context.Context, f *store.File) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `INSERT INTO files (name, stored_name, size, sha256, created_at) VALUES (?, ?, ?, ?, ?)`,
		f.Name, f.StoredName, f.Size, f.SHA256, now)
	if err != nil {
		return mapErr(err)
	}
	f.ID, _ = res.LastInsertId()
	f.CreatedAt = fromMillis(now)
	return nil
}

func (r fileRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.db.w.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r fileRepo) TouchUsed(ctx context.Context, id int64, at time.Time) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE files SET last_used_at = ? WHERE id = ?`, toMillis(at), id)
	return err
}
