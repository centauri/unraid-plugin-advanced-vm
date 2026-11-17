package telemetry

import (
	"testing"
	"time"
)

func TestBoundedBufferAndExpiry(t *testing.T) {
	b := New(1024, time.Hour)
	now := time.Now()
	for i := 0; i < 10000; i++ {
		b.Add(now, map[string]string{"code": "REPEATED_FAILURE"})
	}
	if b.Bytes() > 1024 {
		t.Fatal("buffer exceeded budget")
	}
	b.Add(now.Add(2*time.Hour), "new")
	if len(b.Snapshot()) != 1 {
		t.Fatal("expired samples retained")
	}
}

func TestDisabledCollectionDoesNotExposeExpiredSamples(t *testing.T) {
	for _, read := range []func(*Buffer) int{func(b *Buffer) int { return len(b.Snapshot()) }, func(b *Buffer) int { return len(b.Recent(120, 4096)) }, func(b *Buffer) int { return b.Bytes() }} {
		b := New(4096, time.Hour)
		b.Add(time.Now().Add(-2*time.Hour), map[string]uint64{"cpu": 1})
		if read(b) != 0 {
			t.Fatal("expired observation remained after the producer stopped")
		}
	}
}
