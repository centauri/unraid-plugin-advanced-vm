// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"context"
	"path/filepath"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

func TestLastProtectionEvidenceSurvivesCleanupAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	check := func() error { return nil }
	s, err := Open(path, check)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Truncate(time.Second).Add(-45 * 24 * time.Hour)
	const first = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	const second = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	record := func(vm, kind, mode, state, code string, at time.Time) string {
		j := newJob(model.ID(), "vm:"+vm)
		j.Plan.Change = model.Change{VMID: vm, Kind: kind, Mode: mode, Target: "target"}
		j.Plan.Before = map[string]string{"sourceSet": "original"}
		if _, err := s.Create(j); err != nil {
			t.Fatal(err)
		}
		j.State = state
		j.Code = code
		j.Updated = at
		if err := s.Update(j); err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	copyID := record(first, "backup.copy", "external", "succeeded", "BACKUP_COPIED", old.Add(100*time.Millisecond))
	earlier := record(first, "backup.copy", "remote", "succeeded", "BACKUP_COPIED", old.Add(5*time.Millisecond))
	record(first, "restore.boot-test", "isolated-validation", "succeeded", "RESTORE_BOOT_TESTED", old)
	restoreID := record(first, "restore.external-test", "external", "succeeded", "RESTORE_BOOT_TESTED", old.Add(time.Millisecond))
	record(first, "restore.external-test", "external", "failed", "CLOUD_RESTORE_TEST_FAILED", time.Now())
	record(first, "backup.copy", "external", "failed", "BACKUP_COPIED", time.Now())
	record(first, "restore.define", "isolated-validation", "succeeded", "RESTORE_DEFINED", time.Now())
	record(second, "backup.verify", "offline", "succeeded", "BACKUP_VERIFIED", time.Now())
	other := record(second, "backup.copy", "remote", "succeeded", "BACKUP_COPIED", time.Now())
	s.Close()
	s, err = Open(path, check)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proof, err := s.ProtectionEvidence(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(proof) != 2 || proof[first].Copy == nil || proof[first].Copy.JobID != copyID || proof[first].Copy.SetID != "target" ||
		proof[first].Restore == nil || proof[first].Restore.JobID != restoreID || proof[first].Restore.SetID != "original" ||
		proof[second].Copy == nil || proof[second].Copy.JobID != other || proof[second].Restore != nil {
		t.Fatalf("unexpected evidence %#v", proof)
	}
	if _, err := s.Get(copyID); err != nil {
		t.Fatal("missing linked task", err)
	}
	if _, err := s.Get(earlier); err == nil {
		t.Fatal("obsolete evidence was retained")
	}
}
