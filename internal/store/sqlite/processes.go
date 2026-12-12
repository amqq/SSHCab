package sqlite

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/amqq/SSHCab/internal/store"
)

type processRepo struct{ db *DB }

const processSelect = `SELECT id, name, type, status, has_errors, concurrency, on_error, target_label, targets, config,
	total, done, failed, error, started_at, ended_at FROM processes`

func scanProcess(row scanner) (store.Process, error) {
	var (
		p       store.Process
		started int64
		ended   sql.NullInt64
	)
	err := row.Scan(&p.ID, &p.Name, &p.Type, &p.Status, &p.HasErrors, &p.Concurrency, &p.OnError, &p.TargetLabel,
		&p.Targets, &p.Config, &p.Total, &p.Done, &p.Failed, &p.Error, &started, &ended)
	if err != nil {
		return p, err
	}
	p.StartedAt, p.EndedAt = fromMillis(started), nullTime(ended)
	return p, nil
}

func (r processRepo) Create(ctx context.Context, p *store.Process, targets []store.Target) error {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO processes (name, type, status, has_errors, concurrency, on_error,
		target_label, targets, config, total, started_at) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.Type, p.Status, p.Concurrency, p.OnError, p.TargetLabel, p.Targets, p.Config, len(targets),
		toMillis(p.StartedAt))
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	p.Total = len(targets)
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO process_targets (process_id, server_id, server_name, host, status)
		VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range targets {
		t := &targets[i]
		t.ProcessID = p.ID
		res, err := stmt.ExecContext(ctx, p.ID, t.ServerID, t.ServerName, t.Host, t.Status)
		if err != nil {
			return err
		}
		t.ID, _ = res.LastInsertId()
	}
	return tx.Commit()
}

func (r processRepo) Get(ctx context.Context, id int64) (store.Process, error) {
	p, err := scanProcess(r.db.r.QueryRowContext(ctx, processSelect+` WHERE id = ?`, id))
	return p, mapErr(err)
}

func (r processRepo) List(ctx context.Context, active bool) ([]store.Process, error) {
	q := processSelect + ` WHERE status = 'running' ORDER BY started_at DESC, id DESC`
	if !active {
		q = processSelect + ` WHERE status <> 'running' ORDER BY started_at DESC, id DESC`
	}
	rows, err := r.db.r.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Process
	for rows.Next() {
		p, err := scanProcess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r processRepo) UpdateProgress(ctx context.Context, id int64, done, failed int, hasErrors bool) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE processes SET done = ?, failed = ?, has_errors = ? WHERE id = ?`,
		done, failed, hasErrors, id)
	return err
}

func (r processRepo) Finish(ctx context.Context, id int64, status, errMsg string, hasErrors bool, done, failed int, at time.Time) error {
	_, err := r.db.w.ExecContext(ctx, `UPDATE processes SET status = ?, error = ?, has_errors = ?, done = ?, failed = ?,
		ended_at = ? WHERE id = ?`, status, errMsg, hasErrors, done, failed, toMillis(at), id)
	return err
}

func (r processRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM processes`).Scan(&n)
	return n, err
}

// Column lists: the light one skips the potentially large output columns.
const (
	targetLight = `id, process_id, server_id, server_name, host, status, exit_code, error, combined, truncated,
	out_hash, err_text, err_hash, bytes_done, bytes_total, steps, started_at, ended_at`
	targetFull = targetLight + `, stdout, stderr`
)

func scanTarget(row scanner, full bool) (store.Target, error) {
	var (
		t              store.Target
		exit           sql.NullInt64
		started, ended sql.NullInt64
	)
	dest := []any{&t.ID, &t.ProcessID, &t.ServerID, &t.ServerName, &t.Host, &t.Status, &exit, &t.Error, &t.Combined,
		&t.Truncated, &t.OutHash, &t.ErrText, &t.ErrHash, &t.BytesDone, &t.BytesTotal, &t.Steps, &started, &ended}
	if full {
		dest = append(dest, &t.Stdout, &t.Stderr)
	}
	if err := row.Scan(dest...); err != nil {
		return t, err
	}
	if exit.Valid {
		c := int(exit.Int64)
		t.ExitCode = &c
	}
	t.StartedAt, t.EndedAt = nullTime(started), nullTime(ended)
	return t, nil
}

func (r processRepo) Targets(ctx context.Context, processID int64) ([]store.Target, error) {
	rows, err := r.db.r.QueryContext(ctx, `SELECT `+targetLight+` FROM process_targets WHERE process_id = ? ORDER BY id`, processID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Target
	for rows.Next() {
		t, err := scanTarget(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r processRepo) Target(ctx context.Context, processID, targetID int64) (store.Target, error) {
	t, err := scanTarget(r.db.r.QueryRowContext(ctx, `SELECT `+targetFull+` FROM process_targets
		WHERE process_id = ? AND id = ?`, processID, targetID), true)
	return t, mapErr(err)
}

func ms(t *time.Time) any {
	if t == nil {
		return nil
	}
	return toMillis(*t)
}

func (r processRepo) SaveTarget(ctx context.Context, t *store.Target) error {
	var exit any
	if t.ExitCode != nil {
		exit = *t.ExitCode
	}
	_, err := r.db.w.ExecContext(ctx, `UPDATE process_targets SET status = ?, exit_code = ?, error = ?, stdout = ?,
		stderr = ?, combined = ?, truncated = ?, out_hash = ?, err_text = ?, err_hash = ?, bytes_done = ?,
		bytes_total = ?, steps = ?, started_at = ?, ended_at = ? WHERE id = ?`,
		t.Status, exit, t.Error, t.Stdout, t.Stderr, t.Combined, t.Truncated, t.OutHash, t.ErrText, t.ErrHash,
		t.BytesDone, t.BytesTotal, stepsOrEmpty(t.Steps), ms(t.StartedAt), ms(t.EndedAt), t.ID)
	return err
}

// groupTextLimit caps the sample text returned for each output group.
const groupTextLimit = 64 << 10

func (r processRepo) Groups(ctx context.Context, processID int64, errors bool) ([]store.OutputGroup, error) {
	q := `SELECT out_hash, substr(stdout, 1, ?), id FROM process_targets
		WHERE process_id = ? AND status = 'succeeded' AND out_hash <> '' ORDER BY id`
	if errors {
		q = `SELECT err_hash, substr(err_text, 1, ?), id FROM process_targets
			WHERE process_id = ? AND status = 'failed' AND err_hash <> '' ORDER BY id`
	}
	rows, err := r.db.r.QueryContext(ctx, q, groupTextLimit, processID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := map[string]int{}
	var out []store.OutputGroup
	for rows.Next() {
		var (
			hash, text string
			id         int64
		)
		if err := rows.Scan(&hash, &text, &id); err != nil {
			return nil, err
		}
		i, ok := index[hash]
		if !ok {
			index[hash] = len(out)
			out = append(out, store.OutputGroup{Hash: hash, Text: text})
			i = len(out) - 1
		}
		out[i].Count++
		out[i].TargetIDs = append(out[i].TargetIDs, id)
	}
	return out, rows.Err()
}

func (r processRepo) serverOps(ctx context.Context, where string, args ...any) ([]store.ServerOperation, error) {
	// where is always a constant from this file; values are bound as args.
	q := `SELECT ` + prefixCols("t.", targetLight) + `, p.name, p.type FROM process_targets t ` + //nolint:gosec // constant query parts
		`JOIN processes p ON p.id = t.process_id WHERE ` + where
	rows, err := r.db.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ServerOperation
	for rows.Next() {
		var (
			op             store.ServerOperation
			exit           sql.NullInt64
			started, ended sql.NullInt64
		)
		t := &op.Target
		if err := rows.Scan(&t.ID, &t.ProcessID, &t.ServerID, &t.ServerName, &t.Host, &t.Status, &exit, &t.Error,
			&t.Combined, &t.Truncated, &t.OutHash, &t.ErrText, &t.ErrHash, &t.BytesDone, &t.BytesTotal,
			&t.Steps, &started, &ended, &op.ProcessName, &op.ProcessType); err != nil {
			return nil, err
		}
		if exit.Valid {
			c := int(exit.Int64)
			t.ExitCode = &c
		}
		t.StartedAt, t.EndedAt = nullTime(started), nullTime(ended)
		out = append(out, op)
	}
	return out, rows.Err()
}

// prefixCols turns "a, b" into "t.a, t.b".
func prefixCols(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = prefix + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

func (r processRepo) ServerOperations(ctx context.Context, serverID int64, limit int) ([]store.ServerOperation, error) {
	return r.serverOps(ctx, `t.server_id = ? AND t.status IN ('succeeded', 'failed')
		ORDER BY t.ended_at DESC, t.id DESC LIMIT ?`, serverID, limit)
}

func (r processRepo) ServerActive(ctx context.Context, serverID int64) ([]store.ServerOperation, error) {
	return r.serverOps(ctx, `t.server_id = ? AND t.status = 'running' AND p.status = 'running' ORDER BY t.id`, serverID)
}

func (r processRepo) Interrupt(ctx context.Context, reason, errHash string, at time.Time) (int, error) {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := toMillis(at)
	if _, err := tx.ExecContext(ctx, `UPDATE process_targets SET status = 'failed', error = ?, err_text = ?, err_hash = ?,
		ended_at = ? WHERE status = 'running' AND process_id IN (SELECT id FROM processes WHERE status = 'running')`,
		reason, reason, errHash, now); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE process_targets SET status = 'skipped', error = ?
		WHERE status = 'pending' AND process_id IN (SELECT id FROM processes WHERE status = 'running')`,
		"Not started: "+reason); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `UPDATE processes SET status = 'failed', error = ?, ended_at = ?, has_errors = 1,
		done = (SELECT COUNT(*) FROM process_targets t WHERE t.process_id = processes.id AND t.status IN ('succeeded','failed')),
		failed = (SELECT COUNT(*) FROM process_targets t WHERE t.process_id = processes.id AND t.status = 'failed')
		WHERE status = 'running'`, reason, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), tx.Commit()
}

func (r processRepo) CountRunningWithFile(ctx context.Context, fileID int64) (int, error) {
	var n int
	a, b := fileIDPatterns(fileID)
	err := r.db.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM processes WHERE status = 'running'
		AND (config LIKE ? OR config LIKE ?)`, a, b).Scan(&n)
	return n, err
}

func stepsOrEmpty(s string) string {
	if s == "" {
		return "[]"
	}
	return s
}

func (r processRepo) DeleteFinishedBefore(ctx context.Context, t time.Time) (int, error) {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := toMillis(t)
	// Targets go explicitly (cheaper than relying on per-row cascades).
	if _, err := tx.ExecContext(ctx, `DELETE FROM process_targets WHERE process_id IN
		(SELECT id FROM processes WHERE status <> 'running' AND ended_at < ?)`, cutoff); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM processes WHERE status <> 'running' AND ended_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), tx.Commit()
}

func (r processRepo) DeleteFinished(ctx context.Context, ids []int64) (int, error) {
	tx, err := r.db.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	removed := 0
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `DELETE FROM processes WHERE id = ? AND status <> 'running'`, id)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		if n > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM process_targets WHERE process_id = ?`, id); err != nil {
				return 0, err
			}
			removed++
		}
	}
	return removed, tx.Commit()
}

// fileIDPatterns match "file_id":<id> in a process config. The id can
// appear in the File Uploader config or anywhere in a template snapshot.
func fileIDPatterns(fileID int64) (string, string) {
	id := strconv.FormatInt(fileID, 10)
	return `%"file_id":` + id + `,%`, `%"file_id":` + id + `}%`
}

func (r processRepo) ListWithFile(ctx context.Context, fileID int64) ([]store.Process, error) {
	a, b := fileIDPatterns(fileID)
	rows, err := r.db.r.QueryContext(ctx, processSelect+` WHERE config LIKE ? OR config LIKE ?
		ORDER BY started_at DESC, id DESC`, a, b)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.Process
	for rows.Next() {
		p, err := scanProcess(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
