// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"context"
	"sync"
	"time"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/virt"
)

type Collector struct {
	mu              sync.Mutex
	persistMu       sync.Mutex
	interval        func(int) time.Duration
	historyInterval func(int) time.Duration
	openHistory     func(string) (*History, error)
	activeCancel    context.CancelFunc
	roundDirectory  string
	roundAt         time.Time
	nextSample      time.Time
	roundFailed     bool
	debugUntil      time.Time
	lastLog         map[string]time.Time
	Settings        *config.Store
	Client          *virt.Client
	Metrics, Logs   *Buffer
	Wake            chan struct{}
}

func NewCollector(s *config.Store, v *virt.Client) *Collector {
	return &Collector{historyInterval: func(minutes int) time.Duration { return time.Duration(minutes) * time.Minute }, openHistory: OpenHistory, interval: func(seconds int) time.Duration { return time.Duration(seconds) * time.Second }, Settings: s, Client: v, Metrics: New(48<<20, 24*time.Hour), Logs: New(8<<20, 24*time.Hour), Wake: make(chan struct{}, 1), lastLog: map[string]time.Time{}}
}
func (c *Collector) Changed() {
	c.persistMu.Lock()
	defer c.persistMu.Unlock()
	c.mu.Lock()
	if c.activeCancel != nil {
		c.activeCancel()
	}
	c.mu.Unlock()
	select {
	case c.Wake <- struct{}{}:
	default:
	}
}
func (c *Collector) Run(ctx context.Context) {
	var history *History
	var historyPath string
	lastRound := time.Now().UTC()
	pendingSince := lastRound
	defer func() {
		if history != nil {
			history.Close()
		}
	}()
	for {
		s := c.Settings.Get()
		destination := ""
		if s.Enabled && s.Monitoring && s.History {
			destination = s.HistoryPath()
		}
		if historyPath != destination {
			if history != nil {
				history.Close()
				history = nil
			}
			historyPath = destination
			lastRound = time.Now().UTC()
			pendingSince = lastRound
			c.setRound(historyPath, lastRound, false)
		}
		if !s.Enabled || !s.Monitoring {
			select {
			case <-ctx.Done():
				return
			case <-c.Wake:
				continue
			}
		}
		cadence := c.interval(s.SampleSeconds)
		c.mu.Lock()
		c.nextSample = time.Now().UTC().Add(cadence)
		c.mu.Unlock()
		timer := time.NewTimer(cadence)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-c.Wake:
			timer.Stop()
			continue
		case <-timer.C:
		}
		s = c.Settings.Get()
		if !s.Enabled || !s.Monitoring {
			continue
		}
		sampleCtx, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.activeCancel = cancel
		c.mu.Unlock()
		data, err := c.Read(sampleCtx)
		cancel()
		c.mu.Lock()
		c.activeCancel = nil
		c.mu.Unlock()
		s = c.Settings.Get()
		if !s.Enabled || !s.Monitoring {
			continue
		}
		if err == nil {
			if len(data) > 0 {
				for _, values := range data {
					values["sample.interval"] = uint64(s.SampleSeconds)
				}
				c.Metrics.Add(time.Now().UTC(), data)
				c.Event("debug", "METRICS_COLLECTED", "Local VM statistics collected.")
			}
		} else if s.Logging {
			c.Event("warning", "METRICS_UNAVAILABLE", "VM statistics could not be collected.")
		}
		c.persistMu.Lock()
		s = c.Settings.Get()
		if historyPath != "" && s.Enabled && s.Monitoring && s.History && historyPath == s.HistoryPath() && time.Since(lastRound) >= c.historyInterval(s.HistoryMinutes()) {
			// Select pending data before opening SQLite: an empty batch must
			// not initialize a database or touch an existing history file.
			batch := []Entry{}
			cutoff := time.Now().UTC()
			for _, sample := range c.Metrics.Snapshot() {
				if sample.At.After(pendingSince) && !sample.At.After(cutoff) {
					batch = append(batch, sample)
				}
			}
			var persistErr error
			if len(batch) > 0 {
				if history == nil {
					history, persistErr = c.openHistory(s.HistoryPath())
				}
				if persistErr == nil && history != nil {
					persistErr = history.Append(batch)
				}
			}
			lastRound = cutoff
			if persistErr == nil {
				pendingSince = cutoff
			}
			c.setRound(historyPath, lastRound, persistErr != nil)
			if persistErr != nil {
				if history != nil {
					history.Close()
					history = nil
				}
				if s.Logging {
					c.Event("warning", "HISTORY_PAUSED", "Persistent history is unavailable; no fallback storage is used.")
				}
			}
		}
		c.persistMu.Unlock()
	}
}

// Debug is RAM-only, expires automatically, and never records raw XML or command output.
func (c *Collector) Debug(enabled bool) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.debugUntil = time.Time{}
	if enabled {
		c.debugUntil = time.Now().UTC().Add(15 * time.Minute)
	}
	return c.debugUntil
}
func (c *Collector) DebugUntil() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.Settings.Get().Logging || time.Now().After(c.debugUntil) {
		return time.Time{}
	}
	return c.debugUntil
}
func (c *Collector) Event(level, code, message string) {
	if !c.Settings.Get().Logging {
		return
	}
	now := time.Now().UTC()
	c.mu.Lock()
	defer c.mu.Unlock()
	if level == "debug" && now.After(c.debugUntil) {
		return
	}
	if level != "warning" && level != "error" && level != "debug" {
		return
	}
	if now.Sub(c.lastLog[code]) < time.Minute {
		return
	}
	if len(c.lastLog) >= 64 {
		for k, v := range c.lastLog {
			if now.Sub(v) > time.Minute {
				delete(c.lastLog, k)
			}
		}
		if len(c.lastLog) >= 64 {
			return
		}
	}
	c.lastLog[code] = now
	c.Logs.Add(now, map[string]string{"level": level, "code": code, "message": message})
}
