// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMaintenanceReadsAllHeldVMsAndVerifiedMemory(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := newJob("two guests", "vm:first")
	job.Plan.Resources = append(job.Plan.Resources, "vm:second", "startup-orchestration")
	if _, err = store.Create(job); err != nil {
		t.Fatal(err)
	}
	// A recent history page would miss this still-running job.
	for n := 0; n < 510; n++ {
		id := fmt.Sprintf("done-%d", n)
		_, err = store.db.Exec("INSERT INTO jobs VALUES(?,?,?,?,'{}')", id, id, "succeeded", time.Now().Unix()+1)
		if err != nil {
			t.Fatal(err)
		}
	}
	mem := newJob("memory", "vm:third")
	mem.Plan.Change.Kind = "memory.assign"
	mem.Plan.Change.VMID = "third"
	mem.Plan.Change.Value = "2048"
	if _, err = store.Create(mem); err != nil {
		t.Fatal(err)
	}
	mem.SavedVerified = true
	mem.State = "succeeded"
	if err = store.Update(mem); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "recovery_required", "succeeded"} {
		job.State = state
		if err = store.Update(job); err != nil {
			t.Fatal(err)
		}
		facts, err := store.Maintenance(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if state == "succeeded" && len(facts.Locks) != 0 {
			t.Fatal(facts.Locks)
		}
		if state != "succeeded" && (len(facts.Locks) != 2 || facts.Locks["first"].Job != job.ID || facts.Locks["second"].State != state) {
			t.Fatal(facts.Locks)
		}
		if facts.Memory["third"].Value != "2048" {
			t.Fatal(facts.Memory)
		}
	}
}

func TestMaintenanceResumeLinkRollsBackWithConflictingLock(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source := newJob("original", "vm:db")
	source.Plan.Change.Kind = "maintenance.run"
	if _, err = s.Create(source); err != nil {
		t.Fatal(err)
	}
	source.State = "failed"
	source.Code = "STARTUP_BLOCKED"
	if err = s.Update(source); err != nil {
		t.Fatal(err)
	}
	holder := newJob("held", "vm:app")
	if _, err = s.Create(holder); err != nil {
		t.Fatal(err)
	}
	resume := newJob("resume", "vm:app")
	resume.Plan.Change.Kind = "maintenance.run"
	resume.Plan.Change.Mode = "resume"
	resume.Plan.Change.Target = source.ID
	if _, err = s.Create(resume); err == nil {
		t.Fatal("conflicting lock accepted")
	}
	original, err := s.Get(source.ID)
	if err != nil || original.MaintenanceNext != "" {
		t.Fatal("rolled-back child linked")
	}
	holder.State = "succeeded"
	if err = s.Update(holder); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Create(resume); err != nil {
		t.Fatal(err)
	}
	resume.State = "succeeded"
	if err = s.Update(resume); err != nil {
		t.Fatal(err)
	}
	second := newJob("second", "vm:app")
	second.Plan.Change = resume.Plan.Change
	if _, err = s.Create(second); err == nil {
		t.Fatal("source task consumed twice")
	}
	original, err = s.Get(source.ID)
	if err != nil || original.MaintenanceNext != resume.ID {
		t.Fatal("lost original link")
	}
}

func TestMaintenanceTimelineFitsBeforeAdmittingDowntime(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := newJob("large", "vm:one")
	job.Plan.Change.Kind = "maintenance.run"
	job.Plan.Before = map[string]string{"name-one": "Application", "checks": strings.Repeat("r", 64<<10-1300)}
	if _, err = store.Create(job); err == nil || !strings.Contains(err.Error(), "timeline") {
		t.Fatalf("admission: %v", err)
	}
	if jobs, err := store.List(); err != nil || len(jobs) != 0 {
		t.Fatalf("unexpected admission: %v %v", jobs, err)
	}
}
