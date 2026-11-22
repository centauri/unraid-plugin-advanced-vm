// SPDX-License-Identifier: GPL-2.0-only
package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestTransferAccountingAndRetention(t *testing.T) {
	var m Manager
	ctx, finish := m.Start(context.Background(), Work{JobID: "job", VMID: "vm"})
	meter := From(ctx)
	meter.Phase("download", 3000)
	meter.phaseStart = time.Now().Add(-2 * time.Second)
	r := Payload(WithSpan(ctx, 0, 1000, 1000), bytes.NewReader(make([]byte, 1000)), nil, false, nil)
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}
	observe(WithSpan(ctx, 0, 1000, 1000), false, 1000, 1000)
	s := m.Snapshot("job")
	if s.Done != 1000 || s.Received != 2000 || s.Verified != 0 || s.Rate == nil || *s.Rate <= 0 || s.Remaining == nil || *s.Remaining <= 0 {
		t.Fatal(s)
	}
	if stalled := meter.at(time.Now().Add(time.Minute)); stalled.Remaining != nil || *stalled.Rate != 0 {
		t.Fatal(stalled)
	}
	if len(m.Active("other")) != 0 || len(m.Active("vm")) != 1 {
		t.Fatal("VM scope")
	}
	meter.Phase("verify-local", 3000)
	meter.Verified(3000)
	meter.Mark(3000)
	finish()
	if final := m.Snapshot("job"); final.Verified != 3000 || final.Rate != nil || len(m.Active("vm")) != 0 {
		t.Fatal(final)
	}
	for i := 0; i < 64; i++ {
		_, stop := m.Start(ctx, Work{JobID: string(rune('a' + i))})
		stop()
	}
	if m.Snapshot("job") != nil || len(m.jobs) != 64 {
		t.Fatal("RAM retention")
	}
}
func TestSharedDestinationBudget(t *testing.T) {
	var m Manager
	policy := Policy{KiB: 256}
	m.Configure(map[string]Policy{"one": policy, "two": {}})
	p := m.Budget("one")
	start := time.Now()
	done := make(chan error, 2)
	for _, up := range []bool{false, true} {
		go func(up bool) {
			_, e := io.Copy(io.Discard, Payload(context.Background(), bytes.NewReader(make([]byte, 128<<10)), m.Budget("one"), up, nil))
			done <- e
		}(up)
	}
	if m.Budget("two") == p {
		t.Fatal("independent destinations share a budget")
	}
	for i := 0; i < 2; i++ {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	if time.Since(start) < 980*time.Millisecond {
		t.Fatal("aggregate upload and download exceeded limit")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := p.wait(ctx, 32<<10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	m.Configure(map[string]Policy{"one": {}})
	if m.Budget("one") != p || p.rate(time.Now()) != 0 {
		t.Fatal("running transfer missed changed limit")
	}
}
func TestLocalWindow(t *testing.T) {
	w := Window{Start: "21:00", End: "07:00", Timezone: "Europe/Amsterdam", KiB: 0}
	p := Policy{KiB: 1024, Window: &w}
	if e := p.Validate(); e != nil {
		t.Fatal(e)
	}
	var m Manager
	m.Configure(map[string]Policy{"a": p})
	for stamp, want := range map[string]int{"2026-11-19T19:59:00Z": 1024, "2026-11-19T20:00:00Z": 0, "2026-11-20T05:59:00Z": 0, "2026-11-20T06:00:00Z": 1024, "2026-07-01T19:00:00Z": 0} {
		now, _ := time.Parse(time.RFC3339, stamp)
		if got := m.Budget("a").rate(now); got != want {
			t.Errorf("%s got %d want %d", stamp, got, want)
		}
	}
	w.End = w.Start
	if p.Validate() == nil || (Policy{KiB: 12}).Validate() == nil {
		t.Fatal("invalid policy accepted")
	}
}
