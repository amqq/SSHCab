package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type serverRepo struct{ db *DB }

const serverSelect = `SELECT s.id, s.name, s.group_id, g.name, s.host, s.port, s.username, s.password,
	s.private_key, s.key_passphrase, s.hostname, s.datacenter, s.country, s.city, s.host_key,
	s.last_connected_at, s.created_at, s.updated_at, s.system_info, s.system_info_at
	FROM servers s JOIN server_groups g ON g.id = s.group_id`

func scanServer(row scanner) (store.Server, error) {
	var (
		s                store.Server
		last, infoAt     sql.NullInt64
		created, updated int64
	)
	err := row.Scan(&s.ID, &s.Name, &s.GroupID, &s.GroupName, &s.Host, &s.Port, &s.Username, &s.Password,
		&s.PrivateKey, &s.KeyPassphrase, &s.Hostname, &s.Datacenter, &s.Country, &s.City, &s.HostKey,
		&last, &created, &updated, &s.SystemInfo, &infoAt)
	if err != nil {
		return s, err
	}
	if infoAt.Valid {
		t := fromMillis(infoAt.Int64)
		s.SystemInfoAt = &t
	}
	if last.Valid {
		t := fromMillis(last.Int64)
		s.LastConnectedAt = &t
	}
	s.CreatedAt, s.UpdatedAt = fromMillis(created), fromMillis(updated)
	return s, nil
}

func (r serverRepo) List(ctx context.Context, groupID int64) ([]store.Server, error) {
	q, args := serverSelect, []any{}
	if groupID > 0 {
		q += ` WHERE s.group_id = ?`
		args = append(args, groupID)
	}
	rows, err := r.db.r.QueryContext(ctx, q+` ORDER BY s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Server
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r serverRepo) Get(ctx context.Context, id int64) (store.Server, error) {
	s, err := scanServer(r.db.r.QueryRowContext(ctx, serverSelect+` WHERE s.id = ?`, id))
	return s, mapErr(err)
}

func (r serverRepo) FindByHostPort(ctx context.Context, host string, port int) (store.Server, error) {
	s, err := scanServer(r.db.r.QueryRowContext(ctx, serverSelect+` WHERE s.host = ? AND s.port = ?`, host, port))
	return s, mapErr(err)
}

func nullMillis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return toMillis(*t)
}

func (r serverRepo) Create(ctx context.Context, s *store.Server) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `INSERT INTO servers (name, group_id, host, port, username, password,
		private_key, key_passphrase, hostname, datacenter, country, city, host_key, last_connected_at,
		created_at, updated_at, system_info, system_info_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.Name, s.GroupID, s.Host, s.Port, s.Username, s.Password, s.PrivateKey, s.KeyPassphrase,
		s.Hostname, s.Datacenter, s.Country, s.City, s.HostKey, nullMillis(s.LastConnectedAt), now, now,
		s.SystemInfo, nullMillis(s.SystemInfoAt))
	if err != nil {
		return mapErr(err)
	}
	s.ID, _ = res.LastInsertId()
	s.CreatedAt, s.UpdatedAt = fromMillis(now), fromMillis(now)
	return nil
}

func (r serverRepo) Update(ctx context.Context, s *store.Server) error {
	now := nowMillis()
	res, err := r.db.w.ExecContext(ctx, `UPDATE servers SET name = ?, group_id = ?, host = ?, port = ?,
		username = ?, password = ?, private_key = ?, key_passphrase = ?, hostname = ?, datacenter = ?,
		country = ?, city = ?, host_key = ?, last_connected_at = ?, updated_at = ?, system_info = ?,
		system_info_at = ? WHERE id = ?`,
		s.Name, s.GroupID, s.Host, s.Port, s.Username, s.Password, s.PrivateKey, s.KeyPassphrase,
		s.Hostname, s.Datacenter, s.Country, s.City, s.HostKey, nullMillis(s.LastConnectedAt), now,
		s.SystemInfo, nullMillis(s.SystemInfoAt), s.ID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	s.UpdatedAt = fromMillis(now)
	return nil
}

func (r serverRepo) Delete(ctx context.Context, id int64) error {
	res, err := r.db.w.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r serverRepo) DeleteMany(ctx context.Context, ids []int64) (int, error) {
	return r.each(ctx, ids, `DELETE FROM servers WHERE id = ?`)
}

func (r serverRepo) MoveToGroup(ctx context.Context, ids []int64, groupID int64) (int, error) {
	return r.each(ctx, ids, `UPDATE servers SET group_id = ?, updated_at = ? WHERE id = ?`, groupID, nowMillis())
}

// each runs query once per id (the id is the last argument) in one
// transaction and returns the number of rows changed.
func (r serverRepo) each(ctx context.Context, ids []int64, query string, args ...any) (int, error) {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	n := 0
	for _, id := range ids {
		res, err := stmt.ExecContext(ctx, append(args, id)...)
		if err != nil {
			return 0, mapErr(err)
		}
		c, _ := res.RowsAffected()
		n += int(c)
	}
	return n, mapErr(tx.Commit())
}

func (r serverRepo) SetHostKey(ctx context.Context, id int64, hostKey string) error {
	res, err := r.db.w.ExecContext(ctx, `UPDATE servers SET host_key = ?, updated_at = ? WHERE id = ?`, hostKey, nowMillis(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r serverRepo) ClaimHostKey(ctx context.Context, id int64, hostKey string) (string, error) {
	if _, err := r.db.w.ExecContext(ctx, `UPDATE servers SET host_key = ?, updated_at = ? WHERE id = ? AND host_key = ''`,
		hostKey, nowMillis(), id); err != nil {
		return "", err
	}
	var cur string
	err := r.db.w.QueryRowContext(ctx, `SELECT host_key FROM servers WHERE id = ?`, id).Scan(&cur)
	return cur, mapErr(err)
}

func (r serverRepo) TouchConnected(ctx context.Context, id int64, at time.Time) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE servers SET last_connected_at = ? WHERE id = ?`, toMillis(at), id)
	return err
}

func (r serverRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers`).Scan(&n)
	return n, err
}

func (r serverRepo) SetSystemInfo(ctx context.Context, id int64, info string, at time.Time) error {
	res, err := r.db.w.ExecContext(ctx, `UPDATE servers SET system_info = ?, system_info_at = ? WHERE id = ?`, info, toMillis(at), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}
