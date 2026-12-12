package process

import (
	"context"
	"time"
)

// retentionEvery is how often old history is removed.
const retentionEvery = time.Hour

// PruneHistory removes finished processes older than the retention period
// in Settings (0 keeps everything). It returns how many were removed.
func (e *Engine) PruneHistory(ctx context.Context, now time.Time) (int, error) {
	days := e.Settings.Get().HistoryRetentionDays
	if days <= 0 {
		return 0, nil
	}
	n, err := e.Store.Processes().DeleteFinishedBefore(ctx, now.Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		return 0, err
	}
	if n > 0 {
		e.Log.Info("removed old process history", "processes", n, "retention_days", days)
	}
	return n, nil
}

// RunRetention prunes history at startup and then every hour until ctx ends.
// Library files are not touched: they stay until the admin deletes them.
func (e *Engine) RunRetention(ctx context.Context) {
	for {
		if _, err := e.PruneHistory(ctx, time.Now()); err != nil && ctx.Err() == nil {
			e.Log.Warn("history retention failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retentionEvery):
		}
	}
}
