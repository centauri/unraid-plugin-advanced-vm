// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/jobs"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
)

func verificationFixture(t *testing.T) (*Coordinator, *Repository, string) {
	t.Helper()
	r, path := repoFixture(t)
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	writeFixture(t, s)
	if _, e = s.Publish(context.Background()); e != nil {
		t.Fatal(e)
	}
	s.Close()
	// Virt is deliberately nil: the VM may no longer exist after an incident.
	c := &Coordinator{BackupDirectory: func() string { return path }, open: func(p string) (*Repository, error) { return localRepository(p, func() error { return nil }) }}
	return c, r, path
}
func verificationChange() model.Change {
	return model.Change{Kind: "backup.verify", VMID: testIntent().VMID, Target: testIntent().ID, Mode: "verify"}
}
func waitVerification(t *testing.T, s *journal.Store, id string) model.Job {
	t.Helper()
	return waitForVerification(t, s, id, 5*time.Second)
}
func waitForVerification(t *testing.T, s *journal.Store, id string, timeout time.Duration) model.Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		j, e := s.Get(id)
		if e != nil {
			t.Fatal(e)
		}
		if j.Terminal() || j.State == "recovery_required" {
			return j
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatal("verification task did not settle")
	return model.Job{}
}
func verificationEngine(t *testing.T, c *Coordinator) (*jobs.Engine, *journal.Store) {
	t.Helper()
	store, e := journal.Open(filepath.Join(t.TempDir(), "operations.sqlite"), func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	engine := jobs.New(store, c)
	if e = engine.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { engine.Stop(); store.Close() })
	return engine, store
}
func TestIntegrityTaskWithoutExistingVM(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "intact", true: "corrupt"}[corrupt], func(t *testing.T) {
			c, r, path := verificationFixture(t)
			e, store := verificationEngine(t, c)
			plan, err := e.Preview(context.Background(), verificationChange())
			if err != nil {
				t.Fatal(err)
			}
			if corrupt {
				if err = os.WriteFile(filepath.Join(path, "set-"+testIntent().ID, "disk-0.raw"), []byte("bad-data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			j, err := e.SubmitReadOnly(context.Background(), plan.ID, "stable-verification-key")
			if err != nil {
				t.Fatal(err)
			}
			duplicate, err := e.SubmitReadOnly(context.Background(), plan.ID, "stable-verification-key")
			if err != nil || duplicate.ID != j.ID {
				t.Fatal(duplicate, err)
			}
			result := waitVerification(t, store, j.ID)
			if corrupt {
				if result.State != "failed" || result.Code != "INTEGRITY_FAILED" {
					t.Fatal(result)
				}
			} else {
				if result.State != "succeeded" || result.Code != "INTEGRITY_CHECKED" {
					t.Fatal(result)
				}
			}
			if result.LiveVerified || result.SavedVerified {
				t.Fatal("archive observation claimed VM change")
			}
			listed, err := r.Read(testIntent().ID)
			if err != nil || listed.Status != "completed" {
				t.Fatal("task altered repository completion", listed, err)
			}
		})
	}
}
func TestIntegrityReviewRejectsChangedMetadataOrDestination(t *testing.T) {
	for _, scenario := range []string{"destination", "identity", "metadata"} {
		t.Run(scenario, func(t *testing.T) {
			c, _, path := verificationFixture(t)
			e, _ := verificationEngine(t, c)
			plan, err := e.Preview(context.Background(), verificationChange())
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "destination":
				c.BackupDirectory = func() string { return path + "-changed" }
			case "identity":
				root := filepath.Join(path, "set-"+testIntent().ID)
				os.Rename(root, root+"-old")
				os.Mkdir(root, 0700)
			case "metadata":
				p := filepath.Join(path, "set-"+testIntent().ID, "complete.json")
				os.WriteFile(p, []byte(`{}`), 0600)
			}
			if _, err = e.SubmitReadOnly(context.Background(), plan.ID, "stable-verification-key"); err == nil {
				t.Fatal("stale review submitted")
			}
		})
	}
}
func TestInterruptedVerificationInspectionDoesNotReplay(t *testing.T) {
	c, _, _ := verificationFixture(t)
	plan, e := c.Preview(context.Background(), verificationChange())
	if e != nil {
		t.Fatal(e)
	}
	store, e := journal.Open(filepath.Join(t.TempDir(), "db"), func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	job := model.Job{ID: model.ID(), Key: "interrupted-check-key", Plan: plan, State: "running", Stage: "integrity_read", Created: time.Now(), Updated: time.Now()}
	if _, e = store.Create(job); e != nil {
		t.Fatal(e)
	}
	engine := jobs.New(store, c)
	if e = engine.Start(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer engine.Stop()
	result, e := store.Get(job.ID)
	if e != nil || result.State != "recovery_required" {
		t.Fatal(result, e)
	}
	inspection, e := engine.Inspect(context.Background(), job.ID)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(inspection)
	if !strings.Contains(string(raw), "not_established") || !strings.Contains(string(raw), "metadata_unchanged") {
		t.Fatal(string(raw))
	}
	if e = engine.Resolve(context.Background(), job.ID, inspection["revision"].(string)); e != nil {
		t.Fatal(e)
	}
	result, _ = store.Get(job.ID)
	if result.State != "failed" || result.Code == "INTEGRITY_CHECKED" {
		t.Fatal(result)
	}
}
func TestIntegrityRequestCannotSelectArbitraryPathsOrAnotherVM(t *testing.T) {
	c, _, _ := verificationFixture(t)
	for _, modify := range []func(*model.Change){func(ch *model.Change) { ch.Target = "../../boot" }, func(ch *model.Change) { ch.Value = "/etc/shadow" }, func(ch *model.Change) { ch.Mode = "live" }, func(ch *model.Change) { ch.Extra = "command" }, func(ch *model.Change) { ch.Format = "raw" }, func(ch *model.Change) { ch.VMID = "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee" }} {
		ch := verificationChange()
		modify(&ch)
		if _, e := c.Preview(context.Background(), ch); e == nil {
			t.Fatal(ch)
		}
	}
}
