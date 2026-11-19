// SPDX-License-Identifier: GPL-2.0-only
package telemetry

import (
	"encoding/json"
	"sync"
	"time"
)

type Entry struct {
	At   time.Time       `json:"at"`
	Data json.RawMessage `json:"data"`
}
type Buffer struct {
	mu          sync.Mutex
	limit, used int
	age         time.Duration
	entries     []Entry
}

func New(limit int, age time.Duration) *Buffer {
	return &Buffer{limit: limit, age: age, entries: []Entry{}}
}
func (b *Buffer) Add(at time.Time, v any) {
	data, e := json.Marshal(v)
	if e != nil {
		return
	}
	cost := len(data) + 64
	if cost > b.limit {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = append(b.entries, Entry{at, data})
	b.used += cost
	b.expire(at)
}

// Caller holds mu. Reads also expire old data when collection is disabled.
func (b *Buffer) expire(at time.Time) {
	for len(b.entries) > 0 && (b.used > b.limit || at.Sub(b.entries[0].At) > b.age) {
		b.used -= len(b.entries[0].Data) + 64
		b.entries[0] = Entry{}
		b.entries = b.entries[1:]
	}
}
func (b *Buffer) Snapshot() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expire(time.Now())
	out := make([]Entry, len(b.entries))
	copy(out, b.entries)
	return out
}
func (b *Buffer) Bytes() int { b.mu.Lock(); defer b.mu.Unlock(); b.expire(time.Now()); return b.used }

// Recent bounds response size as well as retention size.
func (b *Buffer) Recent(count, maxBytes int) []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expire(time.Now())
	start := len(b.entries)
	size := 0
	for start > 0 && len(b.entries)-start < count {
		n := len(b.entries[start-1].Data) + 64
		if size+n > maxBytes {
			break
		}
		size += n
		start--
	}
	out := make([]Entry, len(b.entries)-start)
	copy(out, b.entries[start:])
	return out
}
