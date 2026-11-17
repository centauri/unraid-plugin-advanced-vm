// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func bindRetention(c *Coordinator, keep int) {
	c.Retention = func(string) RetentionPolicy { return RetentionPolicy{strings.Repeat("e", 64), keep} }
	c.CheckIdle = func(context.Context, string) error { return nil }
	c.Unused = func(context.Context, []string) error { return nil }
}
func runFull(t *testing.T, c *Coordinator, cp func(string) error) (model.Job, string, error) {
	t.Helper()
	ctx := context.Background()
	p, e := c.reviewBackup(ctx, backupChange())
	if e != nil {
		t.Fatal(e)
	}
	j := model.Job{ID: model.ID(), Plan: p}
	_, msg, e := c.RunWorkflow(ctx, j, cp)
	return j, msg, e
}
func TestAutomaticRetentionProtectsLegacyAndRestoreSources(t *testing.T) {
	c, r, _ := backupFixture(t)
	cp := func(string) error { return nil }
	legacy, _, e := runFull(t, c, cp)
	if e != nil {
		t.Fatal(e)
	}
	bindRetention(c, 1)
	held, _, e := runFull(t, c, cp)
	if e != nil {
		t.Fatal(e)
	}
	root, e := r.openSet(held.Plan.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = holdForRestore(root, held.Plan.ID); e != nil {
		t.Fatal(e)
	}
	root.Close()
	first, _, e := runFull(t, c, cp)
	if e != nil {
		t.Fatal(e)
	}
	latest, msg, e := runFull(t, c, cp)
	if e != nil || !strings.Contains(msg, "removed 1") {
		t.Fatal(msg, e)
	}
	for _, j := range []model.Job{legacy, held, latest} {
		if _, e = r.Verify(context.Background(), j.Plan.ID); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = r.Read(first.Plan.ID); !os.IsNotExist(e) {
		t.Fatal("eligible old backup not removed", e)
	}
}
func TestFailedReplacementCannotTriggerCleanup(t *testing.T) {
	c, r, _ := backupFixture(t)
	bindRetention(c, 1)
	cp := func(string) error { return nil }
	old, _, e := runFull(t, c, cp)
	if e != nil {
		t.Fatal(e)
	}
	c.flatten = func(context.Context, string, string, *os.File) error { return errors.New("failed copy") }
	if _, _, e = runFull(t, c, cp); e == nil {
		t.Fatal("failed backup succeeded")
	}
	if _, e = r.Verify(context.Background(), old.Plan.ID); e != nil {
		t.Fatal("old backup lost", e)
	}
}
func TestRetentionStopsBeforeUnsafeUnlink(t *testing.T) {
	for _, scenario := range []string{"unknown file", "symlink", "hardlink", "VM reference", "unresolved journal", "policy disabled", "replacement drift"} {
		t.Run(scenario, func(t *testing.T) {
			c, r, _ := backupFixture(t)
			bindRetention(c, 1)
			cp := func(string) error { return nil }
			old, _, e := runFull(t, c, cp)
			if e != nil {
				t.Fatal(e)
			}
			folder := filepath.Join(c.BackupDirectory(), "set-"+old.Plan.ID)
			disk := filepath.Join(folder, "disk-00.raw")
			switch scenario {
			case "unknown file":
				e = os.WriteFile(filepath.Join(folder, "unrelated"), []byte("preserve"), 0600)
			case "symlink":
				if e = os.Rename(disk, disk+".original"); e == nil {
					e = os.Symlink(disk+".original", disk)
				}
			case "hardlink":
				e = os.Link(disk, filepath.Join(filepath.Dir(folder), "external"))
			case "VM reference":
				c.Unused = func(context.Context, []string) error { return errors.New("referenced by a running VM") }
			case "unresolved journal":
				c.CheckIdle = func(context.Context, string) error { return errors.New("operation needs recovery") }
			case "policy disabled":
				c.Unused = func(context.Context, []string) error { c.Retention = nil; return nil }
			case "replacement drift":
				c.Unused = func(ctx context.Context, _ []string) error {
					sets, e := r.List(ctx)
					if e != nil {
						return e
					}
					for _, s := range sets {
						if s.ID != old.Plan.ID {
							return os.WriteFile(filepath.Join(c.BackupDirectory(), "set-"+s.ID, "disk-00.raw"), []byte("corrupt!"), 0600)
						}
					}
					return errors.New("missing replacement")
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			_, msg, e := runFull(t, c, cp)
			if e != nil || !strings.Contains(msg, "Retention paused") {
				t.Fatal(msg, e)
			}
			if _, e = os.Lstat(disk); e != nil {
				t.Fatal("removed unsafe candidate", e)
			}
		})
	}
}
func TestInterruptedRetirementIsInspectableAndNeverReplayed(t *testing.T) {
	c, r, _ := backupFixture(t)
	bindRetention(c, 1)
	cp := func(string) error { return nil }
	old, _, e := runFull(t, c, cp)
	if e != nil {
		t.Fatal(e)
	}
	stage := ""
	j, _, e := runFull(t, c, func(s string) error {
		if strings.HasPrefix(s, "retention_unlink_") {
			return errors.New("crash")
		}
		stage = s
		return nil
	})
	if e == nil {
		t.Fatal("interruption reported success")
	}
	j.Stage = stage
	inspect, e := c.InspectWorkflow(context.Background(), j)
	if e != nil || inspect["outcomes"].(map[string]string)["retention"] != "quarantine_present" {
		t.Fatal(inspect, e)
	}
	if _, e = r.Verify(context.Background(), j.Plan.ID); e != nil {
		t.Fatal("replacement not usable", e)
	}
	_, msg, e := runFull(t, c, cp)
	if e != nil || !strings.Contains(msg, "interrupted retirement") {
		t.Fatal(msg, e)
	}
	if _, e = os.Stat(filepath.Join(c.BackupDirectory(), ".avm-retire-"+old.Plan.ID, "set", "disk-00.raw")); e != nil {
		t.Fatal("quarantine replayed", e)
	}
}
func TestRetentionPolicyPreviewInvalidated(t *testing.T) {
	c, _, _ := backupFixture(t)
	bindRetention(c, 7)
	p, e := c.reviewBackup(context.Background(), backupChange())
	if e != nil {
		t.Fatal(e)
	}
	bindRetention(c, 1)
	if e = c.CheckWorkflow(context.Background(), p); e == nil {
		t.Fatal("stale destructive policy accepted")
	}
}

// Native test receives an already-created private, EMPTY, disposable directory on a real pool.
func TestNativeRetentionOnPrivatePool(t *testing.T) {
	path := os.Getenv("AVM_RETENTION_TEST_DIR")
	if path == "" {
		t.Skip("private Unraid test pool not configured")
	}
	if !strings.HasPrefix(path, "/mnt/data-pool/advanced-vm-test/retention-fixture-") {
		t.Fatal("unexpected test directory")
	}
	files, e := os.ReadDir(path)
	if e != nil || len(files) != 0 {
		t.Fatal("empty fixture required")
	}
	r, e := OpenRepository(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	c, _, _ := backupFixture(t)
	c.open = nil
	c.BackupDirectory = func() string { return path }
	bindRetention(c, 1)
	c.Unused = (&virt.Client{Runner: virt.ExecRunner{}}).UnreferencedBackupFiles
	first, _, e := runFull(t, c, func(string) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	second, msg, e := runFull(t, c, func(string) error { return nil })
	if e != nil || !strings.Contains(msg, "removed 1") {
		t.Fatal(msg, e)
	}
	if _, e = r.Read(first.Plan.ID); !os.IsNotExist(e) {
		t.Fatal("candidate remains", e)
	}
	if _, e = r.Verify(context.Background(), second.Plan.ID); e != nil {
		t.Fatal(e)
	}
	t.Logf("Real mount and host ownership checks passed: retired %s; verified replacement %s at %s", first.Plan.ID, second.Plan.ID, time.Now().UTC())
}

func TestRetentionKeepsNewestTwoEnrolledSets(t *testing.T) {
	c, r, _ := backupFixture(t)
	bindRetention(c, 2)
	jobs := make([]model.Job, 4)
	for i := range jobs {
		j, _, err := runFull(t, c, func(string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		jobs[i] = j
	}
	for i, j := range jobs {
		_, err := r.Verify(context.Background(), j.Plan.ID)
		if i < 2 && !os.IsNotExist(err) || i >= 2 && err != nil {
			t.Fatal(i, err)
		}
	}
}

func TestLiveRetentionCannotRetireStoppedRecovery(t *testing.T) {
	r, _ := repoFixture(t)
	ctx := context.Background()
	var sets []Intent
	for idx, mode := range []string{"stopped-full", "live-disks", "live-disks"} {
		i := testIntent()
		i.ID = model.ID()
		i.JobID = model.ID()
		i.RetentionOwner = strings.Repeat("d", 64)
		i.Mode = mode
		i.Created = i.Created.Add(time.Duration(idx) * time.Hour)
		if mode == "live-disks" {
			i.Consistency = "crash"
		}
		stage, err := r.Begin(i)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, stage)
		if _, err = stage.Publish(ctx); err != nil {
			t.Fatal(err)
		}
		stage.Close()
		sets = append(sets, i)
	}
	plan, err := r.retirement(ctx, sets[2], 1)
	if err != nil || len(plan.Candidates) != 1 || plan.Candidates[0].ID != sets[1].ID {
		t.Fatal(plan, err)
	}
}

func TestRetentionInventoryDescribesTheSelectedSet(t *testing.T) {
	c, r, _ := backupFixture(t)
	cp := func(string) error { return nil }
	legacy, _, err := runFull(t, c, cp)
	if err != nil {
		t.Fatal(err)
	}
	bindRetention(c, 10)
	var backups []model.Job
	for n := 0; n < 3; n++ {
		j, _, err := runFull(t, c, cp)
		if err != nil {
			t.Fatal(err)
		}
		backups = append(backups, j)
	}
	root, err := r.openSet(backups[0].Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = holdForRestore(root, backups[0].Plan.ID)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	sets, err := r.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	inv := Inventory{Sets: sets}
	bindRetention(c, 1)
	inv.DescribeRetention(c.Retention)
	want := map[string]string{legacy.Plan.ID: "unmanaged", backups[0].Plan.ID: "restore_hold", backups[1].Plan.ID: "over_limit", backups[2].Plan.ID: "kept"}
	if len(sets) != len(want) {
		t.Fatal("listing changed", len(sets))
	}
	for _, set := range inv.Sets {
		if set.Cleanup != want[set.ID] || len(set.DiskTargets) == 0 || len(set.RecoveryRoles) == 0 {
			t.Fatal(set)
		}
		if _, err := r.Verify(context.Background(), set.ID); err != nil {
			t.Fatal("inventory changed a backup", err)
		}
	}
	inv.DescribeRetention(func(string) RetentionPolicy { return RetentionPolicy{strings.Repeat("f", 64), 2} })
	for _, s := range inv.Sets {
		if (s.ID == backups[1].Plan.ID || s.ID == backups[2].Plan.ID) && s.Cleanup != "other_policy" {
			t.Fatal(s)
		}
	}
}
