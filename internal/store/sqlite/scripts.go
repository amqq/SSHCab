package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type scriptRepo struct{ db *DB }

const scriptSelect = `SELECT id, name, pre_install, source_type, body, install_command, post_install, inputs,
	created_at, updated_at, last_used_at FROM scripts`

func scanScript(row scanner) (store.Script, error) {
	var (
		s                store.Script
		created, updated int64
		used             sql.NullInt64
	)
	err := row.Scan(&s.ID, &s.Name, &s.PreInstall, &s.SourceType, &s.Body, &s.InstallCommand, &s.PostInstall,
		&s.Inputs, &created, &updated, &used)
	if err != nil {
		return s, err
	}
	s.CreatedAt, s.UpdatedAt = fromMillis(created), fromMillis(updated)
	s.LastUsedAt = nullTime(used)
	return s, nil
}

func nullTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMillis(v.Int64)
	return &t
}

func (r scriptRepo) List(ctx context.Context) ([]store.Script, error) {
	rows, err := r.db.r.QueryContext(ctx, scriptSelect+` ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Script
	for rows.Next() {
		s, err := scanScript(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r scriptRepo) Get(ctx context.Context, id int64) (store.Script, error) {
	s, err := scanScript(r.db.r.QueryRowContext(ctx, scriptSelect+` WHERE id = ?`, id))
	return s, mapErr(err)
}

func (r scriptRepo) Create(ctx context.Context, s *store.Script) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `INSERT INTO scripts (name, pre_install, source_type, body, install_command,
		post_install, inputs, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.PreInstall, s.SourceType, s.Body, s.InstallCommand, s.PostInstall, s.Inputs, now, now)
	if err != nil {
		return mapErr(err)
	}
	s.ID, _ = res.LastInsertId()
	s.CreatedAt, s.UpdatedAt = fromMillis(now), fromMillis(now)
	return nil
}

func (r scriptRepo) Update(ctx context.Context, s *store.Script) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `UPDATE scripts SET name = ?, pre_install = ?, source_type = ?, body = ?,
		install_command = ?, post_install = ?, inputs = ?, updated_at = ? WHERE id = ?`,
		s.Name, s.PreInstall, s.SourceType, s.Body, s.InstallCommand, s.PostInstall, s.Inputs, now, s.ID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	s.UpdatedAt = fromMillis(now)
	return nil
}

func (r scriptRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.db.w.ExecContext(ctx, `DELETE FROM scripts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r scriptRepo) TouchUsed(ctx context.Context, id int64, at time.Time) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE scripts SET last_used_at = ? WHERE id = ?`, toMillis(at), id)
	return err
}

func (r scriptRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM scripts`).Scan(&n)
	return n, err
}
