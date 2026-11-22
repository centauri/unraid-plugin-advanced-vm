// SPDX-License-Identifier: GPL-2.0-only
// Package transfer keeps transfer measurements and destination budgets in RAM.
package transfer

import (
	"context"
	"math"
	"sync"
	"time"
)

type Snapshot struct {
	Phase     string `json:"phase"`
	Total     int64  `json:"totalBytes"`
	Done      int64  `json:"phaseBytes"`
	Sent      int64  `json:"sentBytes"`
	Received  int64  `json:"receivedBytes"`
	Verified  int64  `json:"verifiedBytes"`
	Elapsed   int64  `json:"elapsedSeconds"`
	Rate      *int64 `json:"bytesPerSecond,omitempty"`
	Remaining *int64 `json:"remainingSeconds,omitempty"`
}
type sample struct{ second, wire, work int64 }
type Work struct {
	JobID       string `json:"jobId"`
	VMID        string `json:"vmId"`
	SetID       string `json:"setId"`
	Destination string `json:"destinationId"`
}
type Active struct {
	Work
	Transfer Snapshot `json:"transfer"`
}
type Meter struct {
	work                      Work
	mu                        sync.Mutex
	start, phaseStart, finish time.Time
	snapshot                  Snapshot
	samples                   [10]sample
}
type Manager struct {
	mu      sync.Mutex
	jobs    map[string]*Meter
	order   []string
	budgets map[string]*Pacer
}
type jobKey struct{}
type spanKey struct{}
type span struct{ base, extent, size int64 }

func (m *Manager) Start(ctx context.Context, work Work) (context.Context, func()) {
	id := work.JobID
	if m == nil || id == "" {
		return ctx, func() {}
	}
	m.mu.Lock()
	if m.jobs == nil {
		m.jobs = make(map[string]*Meter)
	}
	if len(m.order) >= 64 {
		delete(m.jobs, m.order[0])
		m.order = m.order[1:]
	}
	now := time.Now()
	meter := &Meter{work: work, start: now, phaseStart: now, snapshot: Snapshot{Phase: "preparing"}}
	m.jobs[id] = meter
	m.order = append(m.order, id)
	m.mu.Unlock()
	return context.WithValue(ctx, jobKey{}, meter), func() { meter.mu.Lock(); meter.finish = time.Now(); meter.mu.Unlock() }
}
func (m *Manager) Active(vmID string) []Active {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []Active{}
	for _, j := range m.jobs {
		if j.work.VMID != vmID {
			continue
		}
		j.mu.Lock()
		if j.finish.IsZero() {
			result = append(result, Active{j.work, j.snapshotAt(time.Now())})
		}
		j.mu.Unlock()
	}
	return result
}

// WithoutMeter retains cancellation and deadlines for maintenance reads following a verified copy.
func WithoutMeter(ctx context.Context) context.Context {
	return context.WithValue(ctx, jobKey{}, (*Meter)(nil))
}
func From(ctx context.Context) *Meter { m, _ := ctx.Value(jobKey{}).(*Meter); return m }
func (m *Manager) Snapshot(id string) *Snapshot {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return nil
	}
	s := j.at(time.Now())
	return &s
}
func (m *Meter) Phase(name string, total int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshot.Phase = name
	m.snapshot.Total = total
	m.snapshot.Done = 0
	m.phaseStart = time.Now()
	clear(m.samples[:])
}
func (m *Meter) Verified(n int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshot.Verified += n
}
func WithSpan(ctx context.Context, base, extent, size int64) context.Context {
	if From(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, spanKey{}, span{base, extent, size})
}
func (m *Meter) bucket(now time.Time) *sample {
	sec := now.Unix()
	b := &m.samples[sec%int64(len(m.samples))]
	if b.second != sec {
		*b = sample{second: sec}
	}
	return b
}
func (m *Meter) advance(b *sample, pos int64) {
	pos = min(m.snapshot.Total, pos)
	if pos > m.snapshot.Done {
		b.work += pos - m.snapshot.Done
		m.snapshot.Done = pos
	}
}

// Position returns completed logical bytes in the current phase.
func (m *Meter) Position() int64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshot.Done
}

func (m *Meter) Mark(position int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.advance(m.bucket(time.Now()), position)
}

// Count actual payload bytes independently of logical progress. Re-reading a
// request can increase wire traffic but never credits the same range twice.
func observe(ctx context.Context, upload bool, n int, position int64) {
	m := From(ctx)
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if upload {
		m.snapshot.Sent += int64(n)
	} else {
		m.snapshot.Received += int64(n)
	}
	b := m.bucket(time.Now())
	b.wire += int64(n)
	if s, ok := ctx.Value(spanKey{}).(span); ok && s.size > 0 {
		// Each span covers at most one 32 MiB transport chunk.
		m.advance(b, s.base+min(s.size, position)*s.extent/s.size)
	}
}
func (m *Meter) at(now time.Time) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotAt(now)
}
func (m *Meter) snapshotAt(now time.Time) Snapshot {
	s := m.snapshot
	if !m.finish.IsZero() {
		now = m.finish
	}
	s.Elapsed = int64(now.Sub(m.start).Seconds())
	if !m.finish.IsZero() || (s.Phase != "copy" && s.Phase != "download" && s.Phase != "verify-remote") {
		return s
	}
	since := time.Unix(now.Unix()-int64(len(m.samples))+1, 0)
	if m.phaseStart.After(since) {
		since = m.phaseStart
	}
	secs := now.Sub(since).Seconds()
	if secs < 1 {
		return s
	}
	var wire, work int64
	for _, b := range m.samples {
		if b.second >= since.Unix() && b.second <= now.Unix() {
			wire += b.wire
			work += b.work
		}
	}
	rate := int64(math.Round(float64(wire) / secs))
	s.Rate = &rate
	if rate > 0 && work > 0 && s.Done < s.Total {
		eta := int64(math.Ceil(float64(s.Total-s.Done) * secs / float64(work)))
		s.Remaining = &eta
	}
	return s
}
