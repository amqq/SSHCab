package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type tokenRepo struct{ db *DB }

const tokenSelect = `SELECT id, name, token_hash, prefix, created_at, expires_at, last_used_at, last_used_ip FROM api_tokens` //nolint:gosec // a query, not a credential

func scanToken(row scanner) (store.APIToken, error) {
	var (
		t                store.APIToken
		created, expires int64
		used             sql.NullInt64
	)
	if err := row.Scan(&t.ID, &t.Name, &t.Hash, &t.Prefix, &created, &expires, &used, &t.LastUsedIP); err != nil {
		return t, mapErr(err)
	}
	t.CreatedAt, t.ExpiresAt = fromMillis(created), fromMillis(expires)
	if used.Valid {
		u := fromMillis(used.Int64)
		t.LastUsedAt = &u
	}
	return t, nil
}

func (r tokenRepo) List(ctx context.Context) ([]store.APIToken, error) {
	rows, err := r.db.r.QueryContext(ctx, tokenSelect+` ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.APIToken{}
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r tokenRepo) Create(ctx context.Context, t *store.APIToken) error {
	res, err := r.db.w.ExecContext(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?)`, t.Name, t.Hash, t.Prefix, toMillis(t.CreatedAt), toMillis(t.ExpiresAt))
	if err != nil {
		return mapErr(err)
	}
	t.ID, err = res.LastInsertId()
	return err
}

func (r tokenRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.db.w.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r tokenRepo) FindByHash(ctx context.Context, hash string) (store.APIToken, error) {
	return scanToken(r.db.r.QueryRowContext(ctx, tokenSelect+` WHERE token_hash = ?`, hash))
}

func (r tokenRepo) TouchUsed(ctx context.Context, id int64, at time.Time, ip string) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ?, last_used_ip = ? WHERE id = ?`, toMillis(at), ip, id)
	return err
}
