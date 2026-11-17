// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func backupFixture(t *testing.T) (*Coordinator, *Repository, *virt.BackupCapture) {
	r, path := repoFixture(t)
	source := &virt.BackupCapture{VMID: testIntent().VMID, Name: "Backup fixture", XML: "<domain/>", VMRevision: "vm-revision", Revision: "source-revision", Disks: []virt.BackupDisk{{Target: "vda", Path: "/fixture/source", Format: "qcow2", Bytes: 8}}}
	c := &Coordinator{BackupDirectory: func() string { return path }, open: func(p string) (*Repository, error) { return localRepository(p, func() error { return nil }) }, capture: func(context.Context, string) (virt.BackupCapture, error) { return *source, nil }, flatten: func(ctx context.Context, src, format string, f *os.File) error {
		_, e := f.WriteAt([]byte("raw-data"), 0)
		return e
	}}
	return c, r, source
}
func backupChange() model.Change {
	return model.Change{Kind: "backup.complete", Mode: "stopped-full", VMID: testIntent().VMID}
}
func TestStoppedBackupJobPublishesIndependentArtifacts(t *testing.T) {
	c, r, _ := backupFixture(t)
	engine, store := verificationEngine(t, c)
	p, e := engine.Preview(context.Background(), backupChange())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = engine.SubmitReadOnly(context.Background(), p.ID, p.ID); e == nil {
		t.Fatal("backup bypassed mutation gate")
	}
	j, e := engine.Submit(context.Background(), p.ID, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := engine.Submit(context.Background(), p.ID, p.ID)
	if e != nil || duplicate.ID != j.ID {
		t.Fatal(duplicate, e)
	}
	j = waitVerification(t, store, j.ID)
	if j.State != "succeeded" || j.Code != "BACKUP_COMPLETED" {
		t.Fatal(j)
	}
	set, e := r.Verify(context.Background(), p.ID)
	if e != nil || set.Status != "integrity_checked" || set.Manifest.JobID != j.ID || set.Manifest.Artifacts[1].Format != "raw" {
		t.Fatal(set, e)
	}
	if j.LiveVerified || j.SavedVerified {
		t.Fatal("storage job claimed VM mutation verification")
	}
}
func TestBackupFailureRetainsIncompleteSetAndRequiresInspection(t *testing.T) {
	for _, failure := range []string{"copy", "source_drift"} {
		t.Run(failure, func(t *testing.T) {
			c, r, source := backupFixture(t)
			base := c.flatten
			c.flatten = func(ctx context.Context, p, f string, out *os.File) error {
				if failure == "copy" {
					return errors.New("injected copy failure")
				}
				e := base(ctx, p, f, out)
				source.Revision = "changed"
				return e
			}
			engine, store := verificationEngine(t, c)
			p, e := engine.Preview(context.Background(), backupChange())
			if e != nil {
				t.Fatal(e)
			}
			j, e := engine.Submit(context.Background(), p.ID, p.ID)
			if e != nil {
				t.Fatal(e)
			}
			j = waitVerification(t, store, j.ID)
			if j.State != "recovery_required" {
				t.Fatal(j)
			}
			set, e := r.Read(p.ID)
			if e != nil || set.Status != "incomplete" {
				t.Fatal(set, e)
			}
			observed, e := engine.Inspect(context.Background(), j.ID)
			if e != nil || observed["workflow"] != true {
				t.Fatal(observed, e)
			}
			if e = engine.Resolve(context.Background(), j.ID, observed["revision"].(string)); e != nil {
				t.Fatal(e)
			}
			if _, e = os.Stat(filepath.Join(c.BackupDirectory(), "set-"+p.ID, "intent.json")); e != nil {
				t.Fatal("recovery removed artifacts", e)
			}
		})
	}
}
func TestBackupCheckpointFailurePreventsSideEffect(t *testing.T) {
	c, r, _ := backupFixture(t)
	p, e := c.Preview(context.Background(), backupChange())
	if e != nil {
		t.Fatal(e)
	}
	called := false
	c.flatten = func(context.Context, string, string, *os.File) error { called = true; return nil }
	_, _, e = c.RunWorkflow(context.Background(), model.Job{ID: model.ID(), Plan: p}, func(string) error { return errors.New("journal unavailable") })
	if e == nil || called {
		t.Fatal("checkpoint failure ignored")
	}
	if _, e = r.Read(p.ID); !os.IsNotExist(e) {
		t.Fatal("set created before intent checkpoint", e)
	}
}
func TestBackupCannotSelectArbitraryTargetsOrOverwriteSets(t *testing.T) {
	c, r, _ := backupFixture(t)
	for _, field := range []string{"target", "value", "extra", "format", "mode"} {
		ch := backupChange()
		switch field {
		case "target":
			ch.Target = "/boot/file"
		case "value":
			ch.Value = "/boot/file"
		case "extra":
			ch.Extra = "command"
		case "format":
			ch.Format = "raw"
		case "mode":
			ch.Mode = "live"
		}
		if _, e := c.Preview(context.Background(), ch); e == nil {
			t.Fatal(field)
		}
	}
	p, e := c.Preview(context.Background(), backupChange())
	if e != nil {
		t.Fatal(e)
	}
	j := model.Job{ID: model.ID(), Plan: p}
	cp := func(string) error { return nil }
	if _, _, e = c.RunWorkflow(context.Background(), j, cp); e != nil {
		t.Fatal(e)
	}
	before, e := r.Verify(context.Background(), p.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.RunWorkflow(context.Background(), j, cp); e == nil {
		t.Fatal("backup overwrote existing set")
	}
	after, e := r.Verify(context.Background(), p.ID)
	if e != nil || before.Manifest.Checksums["disk-00.raw"] != after.Manifest.Checksums["disk-00.raw"] {
		t.Fatal("set modified")
	}
}
func TestRawProducerFailureCannotPublish(t *testing.T) {
	r, _ := repoFixture(t)
	stage, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	if e = stage.WriteArtifact(context.Background(), "config.xml", strings.NewReader("<domain/>")); e != nil {
		t.Fatal(e)
	}
	if e = stage.ProduceRaw(context.Background(), "disk-0.raw", func(ctx context.Context, f *os.File) error { return f.Truncate(7) }); e == nil {
		t.Fatal("short generated image accepted")
	}
	if _, e = stage.Publish(context.Background()); e == nil {
		t.Fatal("failed producer published")
	}
}
