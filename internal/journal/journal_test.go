package journal

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

func newJob(key, resource string) model.Job {
	now := time.Now().UTC()
	return model.Job{ID: model.ID(), Key: key, State: "queued", Created: now, Updated: now, Plan: model.Plan{Resources: []string{resource}}}
}
func TestDurableLocksIdempotencyRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	check := func() error { return nil }
	s, e := Open(path, check)
	if e != nil {
		t.Fatal(e)
	}
	j := newJob("one", "vm:a")
	j, e = s.Create(j)
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := s.Create(newJob("one", "vm:a"))
	if e != nil || duplicate.ID != j.ID {
		t.Fatal("idempotency broken", e)
	}
	if _, e = s.Create(newJob("two", "vm:a")); e == nil {
		t.Fatal("resource conflict admitted")
	}
	s.Close()
	s, e = Open(path, check)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.Recover(); e != nil {
		t.Fatal(e)
	}
	j, e = s.Get(j.ID)
	if e != nil || j.State != "recovery_required" {
		t.Fatal("interrupted operation not retained", e)
	}
	if _, e = s.Create(newJob("three", "vm:a")); e == nil {
		t.Fatal("recovery lock lost")
	}
	j.State = "failed"
	if e = s.Update(j); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Create(newJob("four", "vm:a")); e != nil {
		t.Fatal("resolved lock not released", e)
	}
}
func TestPoolLossStopsWrites(t *testing.T) {
	present := true
	s, e := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error {
		if !present {
			return errors.New("pool disappeared")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	present = false
	if _, e = s.Create(newJob("one", "vm:a")); e == nil {
		t.Fatal("write admitted after pool loss")
	}
}

func TestDurabilityAfterConnectionReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations #1.sqlite")
	s, err := Open(path, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	// Discard the original connection so a connection-local setup cannot
	// accidentally make the durability check pass.
	s.db.SetMaxIdleConns(0)
	var mode string
	var syncLevel int
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("PRAGMA synchronous").Scan(&syncLevel); err != nil {
		t.Fatal(err)
	}
	if mode != "delete" || syncLevel != 3 {
		t.Fatalf("durability after reconnect: journal %q, synchronous %d", mode, syncLevel)
	}
}
