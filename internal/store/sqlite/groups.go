package sqlite

import (
	"context"
	"fmt"

	"github.com/amqq/SSHCab/internal/store"
)

type groupRepo struct{ db *DB }

const groupSelect = `SELECT g.id, g.name, g.description, g.is_default, g.created_at, g.updated_at,
	(SELECT COUNT(*) FROM servers s WHERE s.group_id = g.id)
	FROM server_groups g`

type scanner interface{ Scan(dest ...any) error }

func scanGroup(row scanner) (store.Group, error) {
	var (
		g                store.Group
		created, updated int64
	)
	if err := row.Scan(&g.ID, &g.Name, &g.Description, &g.IsDefault, &created, &updated, &g.ServerCount); err != nil {
		return g, err
	}
	g.CreatedAt, g.UpdatedAt = fromMillis(created), fromMillis(updated)
	return g, nil
}

func (r groupRepo) List(ctx context.Context) ([]store.Group, error) {
	rows, err := r.db.r.QueryContext(ctx, groupSelect+` ORDER BY g.is_default DESC, g.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Group
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r groupRepo) Get(ctx context.Context, id int64) (store.Group, error) {
	g, err := scanGroup(r.db.r.QueryRowContext(ctx, groupSelect+` WHERE g.id = ?`, id))
	return g, mapErr(err)
}

func (r groupRepo) GetDefault(ctx context.Context) (store.Group, error) {
	g, err := scanGroup(r.db.r.QueryRowContext(ctx, groupSelect+` WHERE g.is_default = 1`))
	return g, mapErr(err)
}

func (r groupRepo) Create(ctx context.Context, g *store.Group) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx,
		`INSERT INTO server_groups (name, description, is_default, created_at, updated_at) VALUES (?, ?, 0, ?, ?)`,
		g.Name, g.Description, now, now)
	if err != nil {
		return mapErr(err)
	}
	g.ID, _ = res.LastInsertId()
	g.IsDefault = false
	g.CreatedAt, g.UpdatedAt = fromMillis(now), fromMillis(now)
	return nil
}

func (r groupRepo) Update(ctx context.Context, g *store.Group) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx,
		`UPDATE server_groups SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
		g.Name, g.Description, now, g.ID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	g.UpdatedAt = fromMillis(now)
	return nil
}

func (r groupRepo) Delete(ctx context.Context, id int64) (int, error) {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var isDefault bool
	if err := tx.QueryRowContext(ctx, `SELECT is_default FROM server_groups WHERE id = ?`, id).Scan(&isDefault); err != nil {
		return 0, mapErr(err)
	}
	if isDefault {
		return 0, store.ErrDefaultGroup
	}
	var defaultID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM server_groups WHERE is_default = 1`).Scan(&defaultID); err != nil {
		return 0, fmt.Errorf("find default group: %w", mapErr(err))
	}
	res, err := tx.ExecContext(ctx, `UPDATE servers SET group_id = ?, updated_at = ? WHERE group_id = ?`, defaultID, nowMillis(), id)
	if err != nil {
		return 0, err
	}
	moved, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM server_groups WHERE id = ?`, id); err != nil {
		return 0, err
	}
	return int(moved), tx.Commit()
}

func (r groupRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_groups`).Scan(&n)
	return n, err
}
