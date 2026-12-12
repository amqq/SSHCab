package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type templateRepo struct{ db *DB }

const templateSelect = `SELECT id, name, description, steps, created_at, updated_at, last_used_at FROM templates`

func scanTemplate(row scanner) (store.Template, error) {
	var (
		t                store.Template
		created, updated int64
		used             sql.NullInt64
	)
	if err := row.Scan(&t.ID, &t.Name, &t.Description, &t.Steps, &created, &updated, &used); err != nil {
		return t, err
	}
	t.CreatedAt, t.UpdatedAt, t.LastUsedAt = fromMillis(created), fromMillis(updated), nullTime(used)
	return t, nil
}

func (r templateRepo) List(ctx context.Context) ([]store.Template, error) {
	rows, err := r.db.r.QueryContext(ctx, templateSelect+` ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r templateRepo) Get(ctx context.Context, id int64) (store.Template, error) {
	t, err := scanTemplate(r.db.r.QueryRowContext(ctx, templateSelect+` WHERE id = ?`, id))
	return t, mapErr(err)
}

func (r templateRepo) Create(ctx context.Context, t *store.Template) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `INSERT INTO templates (name, description, steps, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, t.Name, t.Description, t.Steps, now, now)
	if err != nil {
		return mapErr(err)
	}
	t.ID, _ = res.LastInsertId()
	t.CreatedAt, t.UpdatedAt = fromMillis(now), fromMillis(now)
	return nil
}

func (r templateRepo) Update(ctx context.Context, t *store.Template) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `UPDATE templates SET name = ?, description = ?, steps = ?, updated_at = ?
		WHERE id = ?`, t.Name, t.Description, t.Steps, now, t.ID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	t.UpdatedAt = fromMillis(now)
	return nil
}

func (r templateRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.db.w.ExecContext(ctx, `DELETE FROM templates WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r templateRepo) TouchUsed(ctx context.Context, id int64, at time.Time) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE templates SET last_used_at = ? WHERE id = ?`, toMillis(at), id)
	return err
}

func (r templateRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM templates`).Scan(&n)
	return n, err
}
