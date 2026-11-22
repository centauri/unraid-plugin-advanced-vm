// SPDX-License-Identifier: GPL-2.0-only
package transfer

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

type Window struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
	KiB      int    `json:"kibPerSecond"`
}
type Policy struct {
	KiB    int     `json:"kibPerSecond"`
	Window *Window `json:"window,omitempty"`
}

func (p Policy) Validate() error {
	valid := func(k int) bool { return k == 0 || k >= 64 && k <= 1048576 }
	if !valid(p.KiB) {
		return errors.New("Choose unlimited or a bandwidth of 64 to 1048576 KiB/s.")
	}
	if w := p.Window; w != nil {
		a, e := time.Parse("15:04", w.Start)
		b, f := time.Parse("15:04", w.End)
		if !valid(w.KiB) || e != nil || f != nil || a.Format("15:04") != w.Start || b.Format("15:04") != w.End || w.Start == w.End {
			return errors.New("Choose a valid bandwidth window with different start and end times.")
		}
		if w.Timezone == "" || w.Timezone == "Local" {
			return errors.New("Select an explicit bandwidth timezone.")
		}
		if _, e = time.LoadLocation(w.Timezone); e != nil {
			return errors.New("Unknown bandwidth timezone.")
		}
	}
	return nil
}

type Pacer struct {
	mu     sync.Mutex
	policy Policy
	zone   *time.Location
	next   time.Time
}

func (m *Manager) Configure(policies map[string]Policy) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.budgets == nil {
		m.budgets = make(map[string]*Pacer)
	}
	for id := range m.budgets {
		if _, ok := policies[id]; !ok {
			delete(m.budgets, id)
		}
	}
	for id, policy := range policies {
		p := m.budgets[id]
		if p == nil {
			p = &Pacer{}
			m.budgets[id] = p
		}
		zone := time.UTC
		if policy.Window != nil {
			loc, e := time.LoadLocation(policy.Window.Timezone)
			if e == nil {
				zone = loc
			}
		}
		p.mu.Lock()
		p.policy = policy
		p.zone = zone
		p.mu.Unlock()
	}
}
func (m *Manager) Budget(id string) *Pacer {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.budgets[id]
}
func (p *Pacer) rate(now time.Time) int {
	w := p.policy.Window
	if w != nil {
		local := now.In(p.zone).Format("15:04")
		if (w.Start < w.End && local >= w.Start && local < w.End) || (w.Start > w.End && (local >= w.Start || local < w.End)) {
			return w.KiB
		}
	}
	return p.policy.KiB
}
func (p *Pacer) wait(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p == nil || n == 0 {
		return nil
	}
	p.mu.Lock()
	now := time.Now()
	rate := p.rate(now)
	if rate == 0 {
		p.mu.Unlock()
		return nil
	}
	start := p.next
	if start.Before(now) {
		start = now
	}
	end := start.Add(time.Duration(n) * time.Second / time.Duration(rate*1024))
	p.next = end
	p.mu.Unlock()
	timer := time.NewTimer(time.Until(end))
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err()
	case <-ctx.Done():
		p.mu.Lock()
		if p.next.Equal(end) {
			p.next = start
		}
		p.mu.Unlock()
		return ctx.Err()
	}
}

type payloadReader struct {
	ctx    context.Context
	src    io.Reader
	budget *Pacer
	upload bool
	pos    int64
	touch  func()
}

func Payload(ctx context.Context, src io.Reader, p *Pacer, upload bool, touch func()) io.Reader {
	return &payloadReader{ctx: ctx, src: src, budget: p, upload: upload, touch: touch}
}
func (r *payloadReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.src.Read(buf[:min(len(buf), 32<<10)])
	if n > 0 {
		if e := r.budget.wait(r.ctx, n); e != nil {
			return 0, e
		}
		r.pos += int64(n)
		observe(r.ctx, r.upload, n, r.pos)
		if r.touch != nil {
			r.touch()
		}
	}
	return n, err
}
