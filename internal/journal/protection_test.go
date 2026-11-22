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
	other := record(second, "backup.copy-chain", "external", "succeeded", "EXTERNAL_CHAIN_VERIFIED", time.Now())
	record(second, "backup.copy-chain", "external", "failed", "EXTERNAL_CHAIN_VERIFIED", time.Now())
	record(second, "backup.retrieve-chain", "external", "succeeded", "EXTERNAL_CHAIN_RETRIEVED", time.Now())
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

func TestRetentionAcknowledgmentPreservesCopyVerificationDate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	j := newJob(model.ID(), "vm:test")
	j.Plan.Change = model.Change{VMID: "test", Kind: "backup.copy", Mode: "external", Target: "first"}
	if _, err = s.Create(j); err != nil {
		t.Fatal(err)
	}
	verified := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	j.CopyVerifiedAt = &verified
	for _, state := range []string{"partial", "failed"} {
		j.State = state
		j.Code = "CLOUD_RETENTION_PARTIAL"
		j.Updated = time.Now().UTC()
		if err = s.Update(j); err != nil {
			t.Fatal(err)
		}
		proof, e := s.ProtectionEvidence(ctx)
		if e != nil || proof["test"].Copy == nil || !proof["test"].Copy.At.Equal(verified) {
			t.Fatal(state, proof, e)
		}
	}
	next := newJob(model.ID(), "vm:test")
	next.Plan.Change = j.Plan.Change
	if _, err = s.Create(next); err != nil {
		t.Fatal(err)
	}
	next.State = "succeeded"
	next.Code = "BACKUP_COPIED"
	next.Updated = verified.Add(time.Second)
	if err = s.Update(next); err != nil {
		t.Fatal(err)
	}
	proof, e := s.ProtectionEvidence(ctx)
	if e != nil || proof["test"].Copy == nil || proof["test"].Copy.JobID != next.ID {
		t.Fatal(proof, e)
	}
}
