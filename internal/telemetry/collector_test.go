package telemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/virt"
)

type waitingRunner struct {
	calls   atomic.Int64
	started chan struct{}
}

func (r *waitingRunner) Run(ctx context.Context, _ string, _ ...string) ([]byte, error) {
	r.calls.Add(1)
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestDisableCancelsCollectionAndStopsProducer(t *testing.T) {
	s, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	r := &waitingRunner{started: make(chan struct{}, 1)}
	c := NewCollector(s, &virt.Client{Runner: r})
	c.interval = func(int) time.Duration { return time.Millisecond }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	select {
	case <-r.started:
	case <-time.After(time.Second):
		t.Fatal("collector did not start")
	}
	settings := s.Get()
	settings.Monitoring = false
	if _, err := s.Apply(settings); err != nil {
		t.Fatal(err)
	}
	c.Changed()
	before := r.calls.Load()
	time.Sleep(30 * time.Millisecond)
	if r.calls.Load() != before || c.Metrics.Bytes() != 0 || c.Logs.Bytes() != 0 {
		t.Fatal("disabled collection continued or retained cancelled output")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("collector did not stop")
	}
}
func TestLoggingCoalescesExpiresAndDisables(t *testing.T) {
	s, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	c := NewCollector(s, nil)
	for i := 0; i < 10000; i++ {
		c.Event("warning", "FAILURE", "A static warning")
	}
	if len(c.Logs.Snapshot()) != 1 {
		t.Fatal("warning storm was not coalesced")
	}
	c.Event("debug", "DEBUG_A", "Debug disabled")
	if len(c.Logs.Snapshot()) != 1 {
		t.Fatal("debug enabled by default")
	}
	until := c.Debug(true)
	if time.Until(until) > 15*time.Minute {
		t.Fatal("unbounded debug")
	}
	c.Event("debug", "DEBUG_B", "Debug enabled")
	c.debugUntil = time.Now().Add(-time.Second)
	c.Event("debug", "DEBUG_C", "Expired")
	if len(c.Logs.Snapshot()) != 2 {
		t.Fatal("debug expiry failed")
	}
	v := s.Get()
	v.Logging = false
	s.Apply(v)
	c.Event("error", "ERROR", "Disabled")
	if len(c.Logs.Snapshot()) != 2 {
		t.Fatal("disabled logger wrote an event")
	}
}

// Failure-only collection must not create history, even after flush deadlines.
type historyRunner struct {
	calls  atomic.Int64
	failed atomic.Bool
	empty  atomic.Bool
}

func (r *historyRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls.Add(1)
	if r.failed.Load() {
		return nil, errors.New("injected collection failure")
	}
	if strings.Contains(strings.Join(args, " "), "list --all --uuid") {
		if r.empty.Load() {
			return []byte{}, nil
		}
		return []byte("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"), nil
	}
	return []byte("Domain: 'Fixture VM'\n  cpu.time=12\n  vcpu.current=1\n"), nil
}
func TestHistoryWaitsForNewDataAndStopsWritingAfterFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	s, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	v := s.Get()
	v.History = true
	v.StateDirectory = "/mnt/fixture/state"
	v.Logging = false
	if _, err := s.Apply(v); err != nil {
		t.Fatal(err)
	}
	r := &historyRunner{}
	r.failed.Store(true)
	c := NewCollector(s, &virt.Client{Runner: r})
	c.interval = func(int) time.Duration { return time.Millisecond }
	c.historyInterval = func(int) time.Duration { return 5 * time.Millisecond }
	var opens atomic.Int64
	c.openHistory = func(string) (*History, error) { opens.Add(1); return openHistoryDB(path, func() error { return nil }) }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	// Several elapsed persistence windows with unsuccessful samples.
	time.Sleep(50 * time.Millisecond)
	if r.calls.Load() < 5 {
		t.Fatal("collector did not exercise repeated failures")
	}
	if opens.Load() != 0 {
		t.Fatal("empty history initialized")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("empty history file created", err)
	}
	r.empty.Store(true)
	r.failed.Store(false)
	time.Sleep(40 * time.Millisecond)
	if opens.Load() != 0 || c.Metrics.Bytes() != 0 {
		t.Fatal("empty host produced history or samples")
	}
	r.empty.Store(false)
	deadline := time.Now().Add(time.Second)
	for c.Metrics.Bytes() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if c.Metrics.Bytes() == 0 {
		t.Fatal("no successful sample")
	}
	// A later failed collection must still flush already gathered data.
	r.failed.Store(true)
	for opens.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if opens.Load() != 1 {
		t.Fatal("pending data was not persisted")
	}
	time.Sleep(30 * time.Millisecond)
	c.persistMu.Lock()
	before, err := os.Stat(path)
	c.persistMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	c.persistMu.Lock()
	after, err := os.Stat(path)
	c.persistMu.Unlock()
	if err != nil || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() || opens.Load() != 1 {
		t.Fatal("failure-only rounds wrote or reopened history", err)
	}
}

func TestDefaultHistoryWaitDoesNotTouchPoolWhileRAMFills(t *testing.T) {
	s, _ := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	v := s.Get()
	if !v.History {
		t.Fatal("new installations must enable pool history")
	}
	v.StateDirectory = "/mnt/test/state"
	if _, e := s.Apply(v); e != nil {
		t.Fatal(e)
	}
	c := NewCollector(s, &virt.Client{Runner: &historyRunner{}})
	if c.historyInterval(v.HistoryMinutes()) != 12*time.Hour {
		t.Fatal("wrong production flush interval")
	}
	c.interval = func(int) time.Duration { return time.Millisecond }
	var opened atomic.Bool
	c.openHistory = func(string) (*History, error) { opened.Store(true); return nil, errors.New("unexpected pool access") }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	deadline := time.Now().Add(time.Second)
	for len(c.Metrics.Snapshot()) < 5 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	<-done
	if len(c.Metrics.Snapshot()) < 5 || opened.Load() {
		t.Fatal("sampling opened the pool before its deadline")
	}
}

func TestDefaultHistoryWithoutPoolSkipsEveryFlush(t *testing.T) {
	s, err := config.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Get().Validate(); err != nil || !s.Get().History || s.Get().StateDirectory != "" {
		t.Fatalf("invalid fresh configuration: %v", err)
	}
	c := NewCollector(s, &virt.Client{Runner: &historyRunner{}})
	c.interval = func(int) time.Duration { return time.Millisecond }
	c.historyInterval = func(int) time.Duration { return 0 }
	var attempted atomic.Bool
	c.openHistory = func(string) (*History, error) {
		attempted.Store(true)
		return nil, errors.New("unexpected history open")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	limit := time.Now().Add(time.Second)
	for len(c.Metrics.Snapshot()) < 5 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if len(c.Metrics.Snapshot()) < 5 || attempted.Load() {
		t.Fatal("empty pool requires RAM-only collection")
	}
}
