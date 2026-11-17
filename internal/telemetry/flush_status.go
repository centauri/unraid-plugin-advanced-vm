// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/storage"
)

type FlushStatus struct {
	Revision       string                 `json:"revision"`
	LastWrite      *time.Time             `json:"lastWrite,omitempty"`
	LegacyModified *time.Time             `json:"legacyModified,omitempty"`
	Next           *time.Time             `json:"next,omitempty"`
	PreviousFailed bool                   `json:"previousFailed,omitempty"`
	Unavailable    bool                   `json:"unavailable,omitempty"`
	Advice         *storage.HistoryAdvice `json:"advice,omitempty"`
}

func (c *Collector) setRound(dir string, at time.Time, failed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roundDirectory, c.roundAt, c.roundFailed = dir, at, failed
}

func (c *Collector) forecast(s config.Settings) (*time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !s.Enabled || !s.Monitoring || !s.History || s.HistoryPath() == "" || s.HistoryPath() != c.roundDirectory || c.roundAt.IsZero() {
		return nil, false
	}
	due := c.roundAt.Add(c.historyInterval(s.HistoryMinutes()))
	// Writes are checked after sampling. Align the estimate with the worker timer.
	if !c.nextSample.IsZero() {
		step := c.interval(s.SampleSeconds)
		wait := due.Sub(c.nextSample)
		due = c.nextSample
		if wait > 0 && step > 0 {
			due = due.Add(((wait + step - 1) / step) * step)
		}
	}
	return &due, c.roundFailed
}

func readFlushStatus(ctx context.Context, path string, check func() error, out *FlushStatus) error {
	return withHistoryDB(ctx, path, check, func(ctx context.Context, db *sql.DB) error {
		var has bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='history_flush')").Scan(&has); err != nil {
			return err
		}
		if !has {
			var populated bool
			if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM samples)").Scan(&populated); err != nil {
				return err
			}
			if populated {
				// Older databases have no batch receipt. Report file mtime under its own label.
				info, err := os.Stat(path)
				if err != nil {
					return err
				}
				t := info.ModTime().UTC()
				out.LegacyModified = &t
			}
			return nil
		}
		var nanos int64
		if err := db.QueryRowContext(ctx, "SELECT written_at FROM history_flush WHERE id=1").Scan(&nanos); err != nil {
			return err
		}
		t := time.Unix(0, nanos).UTC()
		out.LastWrite = &t
		return nil
	})
}

func (c *Collector) FlushStatus(ctx context.Context) FlushStatus {
	s := c.Settings.Get()
	out := FlushStatus{Revision: config.Revision(s)}
	out.Next, out.PreviousFailed = c.forecast(s)
	if s.HistoryPath() == "" {
		return out
	}
	g, err := storage.Open(s.HistoryPath())
	if err != nil {
		out.Unavailable = true
		return out
	}
	dir, err := g.Pin()
	if err != nil {
		out.Unavailable = true
		return out
	}
	defer dir.Close()
	advice := storage.RecommendHistory(ctx, g, c.Client.Runner)
	path := filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "history.sqlite")
	if err = readFlushStatus(ctx, path, g.Check, &out); err != nil || g.Check() != nil {
		out.LastWrite = nil
		out.LegacyModified = nil
		out.Unavailable = true
		return out
	}
	out.Advice = &advice
	return out
}
