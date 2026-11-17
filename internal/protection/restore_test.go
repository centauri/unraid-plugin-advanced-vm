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
)

const recoveryXML = `<domain type="kvm"><name>Recovery fixture</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><memory unit="KiB">1024</memory><vcpu>1</vcpu><os><type machine="pc-i440fx-9.2">hvm</type></os><devices><disk type="file" device="disk"><driver name="qemu" type="qcow2"/><source file="/mnt/pool/source.qcow2"/><target dev="vda" bus="virtio"/></disk><interface type="bridge"><source bridge="br0"/><mac address="52:54:00:11:22:33"/></interface></devices></domain>`

func restoreFixture(t *testing.T) (*Coordinator, *Repository, string) {
	return restoreFixtureForOwner(t, "")
}
func restoreFixtureForOwner(t *testing.T, owner string) (*Coordinator, *Repository, string) {
	r, path := repoFixture(t)
	intent := testIntent()
	intent.RetentionOwner = owner
	intent.Artifacts[0].Bytes = int64(len(recoveryXML))
	s, e := r.Begin(intent)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WriteArtifact(context.Background(), "config.xml", strings.NewReader(recoveryXML)); e != nil {
		t.Fatal(e)
	}
	if e = s.WriteArtifact(context.Background(), "disk-0.raw", strings.NewReader("raw-data")); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Publish(context.Background()); e != nil {
		t.Fatal(e)
	}
	s.Close()
	output := t.TempDir()
	c := &Coordinator{BackupDirectory: func() string { return path }, RestoreDirectory: func() string { return output }, open: func(p string) (*Repository, error) { return localRepository(p, func() error { return nil }) }}
	return c, r, output
}
func restoreChange() model.Change {
	return model.Change{Kind: "restore.stage", Mode: "isolated-validation", VMID: testIntent().VMID, Target: testIntent().ID}
}
func TestRestoreStagesAndVerifiesWithoutOriginalVM(t *testing.T) {
	c, r, output := restoreFixture(t)
	engine, store := verificationEngine(t, c)
	plan, e := engine.Preview(context.Background(), restoreChange())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = engine.SubmitReadOnly(context.Background(), plan.ID, plan.ID); e == nil {
		t.Fatal("restore bypassed mutation gate")
	}
	j, e := engine.Submit(context.Background(), plan.ID, plan.ID)
	if e != nil {
		t.Fatal(e)
	}
	j = waitVerification(t, store, j.ID)
	if j.State != "succeeded" || j.Code != "RESTORE_STAGED" {
		t.Fatal(j)
	}
	directory := filepath.Join(output, "restore-"+plan.ID)
	raw, e := os.ReadFile(filepath.Join(directory, "domain.xml"))
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(raw), plan.Before["newVM"]) || strings.Contains(string(raw), "52:54:00") || !strings.Contains(string(raw), directory+"/disk-0.raw") {
		t.Fatal(string(raw))
	}
	if _, e = r.Verify(context.Background(), testIntent().ID); e != nil {
		t.Fatal("source changed", e)
	}
	if _, e = os.Stat(filepath.Join(directory, "restore-ready.json")); e != nil {
		t.Fatal(e)
	}
	// Replaying against the same directory must not overwrite any restored data.
	if _, _, e = c.runRestore(context.Background(), j, func(string) error { return nil }); e == nil {
		t.Fatal("restore overwrote existing output")
	}
}

// A completed copy already occupies its share of the admitted capacity.
func TestRestoreDoesNotReserveCopiedArtifactsTwice(t *testing.T) {
	c, _, output := restoreFixture(t)
	plan, err := c.Preview(context.Background(), restoreChange())
	if err != nil {
		t.Fatal(err)
	}
	checkedPublicationSpace := false
	open := c.open
	c.open = func(path string) (*Repository, error) {
		r, err := open(path)
		if err == nil && path == output {
			r.space = func(need uint64) error {
				_, err := os.Stat(filepath.Join(output, "restore-"+plan.ID, "domain.xml"))
				if err == nil {
					checkedPublicationSpace = true
					if need != 4<<20 {
						return errors.New("expected only publication headroom")
					}
				}
				return nil
			}
		}
		return r, err
	}
	code, _, err := c.runRestore(context.Background(), model.Job{ID: model.ID(), Plan: plan}, func(string) error { return nil })
	if err != nil || code != "RESTORE_STAGED" || !checkedPublicationSpace {
		t.Fatalf("publish verified recovery: %s (capacity checked: %t): %v", code, checkedPublicationSpace, err)
	}
}

func TestCorruptRestoreRetainsIncompleteFilesAndDoesNotPublish(t *testing.T) {
	c, _, output := restoreFixture(t)
	plan, e := c.Preview(context.Background(), restoreChange())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(c.BackupDirectory(), "set-"+testIntent().ID, "disk-0.raw"), []byte("bad-data"), 0600); e != nil {
		t.Fatal(e)
	}
	j := model.Job{ID: model.ID(), Plan: plan}
	if _, _, e = c.runRestore(context.Background(), j, func(string) error { return nil }); e == nil {
		t.Fatal("corrupt source restored")
	}
	if _, e = os.Stat(filepath.Join(output, "restore-"+plan.ID, "restore-ready.json")); !os.IsNotExist(e) {
		t.Fatal("corrupt restore published")
	}
	inspection, e := c.inspectRestore(context.Background(), j)
	if e != nil || inspection["workflow"] != true {
		t.Fatal(inspection, e)
	}
}
func TestRestoreReviewRejectsConfigMismatchAndDestinationDrift(t *testing.T) {
	c, _, _ := restoreFixture(t)
	p, e := c.Preview(context.Background(), restoreChange())
	if e != nil {
		t.Fatal(e)
	}
	c.RestoreDirectory = func() string { return t.TempDir() }
	if e = c.CheckWorkflow(context.Background(), p); e == nil {
		t.Fatal("destination drift accepted")
	}
	c, _, _ = restoreFixture(t)
	if e = os.WriteFile(filepath.Join(c.BackupDirectory(), "set-"+testIntent().ID, "config.xml"), []byte(strings.Replace(recoveryXML, "Recovery fixture", "Different fixture", 1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Preview(context.Background(), restoreChange()); e == nil {
		t.Fatal("unverified configuration accepted")
	}
}

func TestRecoveryDefinitionRequiresVerifiedFilesAndUnusedIdentity(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "corrupt"}[corrupt], func(t *testing.T) {
			c, _, destination := restoreFixture(t)
			stage, e := c.Preview(context.Background(), restoreChange())
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = c.runRestore(context.Background(), model.Job{ID: model.ID(), Plan: stage}, func(string) error { return nil }); e != nil {
				t.Fatal(e)
			}
			defined := false
			calls := 0
			c.restoreAvailable = func(context.Context, string, string) error {
				if defined {
					return errors.New("identity exists")
				}
				return nil
			}
			c.restoreDefine = func(_ context.Context, xml, id, name string) error {
				calls++
				if id != stage.Before["newVM"] || !strings.Contains(xml, id) || strings.Contains(xml, "<interface") {
					return errors.New("unexpected definition")
				}
				defined = true
				return nil
			}
			c.restoreVerify = func(context.Context, string) (bool, error) { return defined, nil }
			engine, store := verificationEngine(t, c)
			change := model.Change{Kind: "restore.define", Mode: "isolated-validation", VMID: stage.Change.VMID, Target: stage.ID}
			review, e := engine.Preview(context.Background(), change)
			if e != nil {
				t.Fatal(e)
			}
			if corrupt {
				if e = os.WriteFile(filepath.Join(destination, "restore-"+stage.ID, "disk-0.raw"), []byte("bad-data"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			job, e := engine.Submit(context.Background(), review.ID, review.ID)
			if e != nil {
				t.Fatal(e)
			}
			job = waitVerification(t, store, job.ID)
			if corrupt {
				if defined || calls != 0 || job.State != "recovery_required" {
					t.Fatal("corruption reached libvirt", job)
				}
			} else {
				if !defined || calls != 1 || job.Code != "RESTORE_DEFINED" || job.State != "succeeded" {
					t.Fatal(job, calls)
				}
				if _, e = engine.Preview(context.Background(), change); e == nil {
					t.Fatal("existing identity can be overwritten")
				}
			}
		})
	}
}

func TestRecoveryDefinitionDetectsArtifactChangedDuringDefine(t *testing.T) {
	c, _, destination := restoreFixture(t)
	stage, err := c.Preview(context.Background(), restoreChange())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.runRestore(context.Background(), model.Job{ID: model.ID(), Plan: stage}, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	c.restoreAvailable = func(context.Context, string, string) error { return nil }
	calls := 0
	c.restoreDefine = func(context.Context, string, string, string) error {
		calls++
		return os.WriteFile(filepath.Join(destination, "restore-"+stage.ID, "disk-0.raw"), []byte("modified"), 0600)
	}
	c.restoreVerify = func(context.Context, string) (bool, error) { return true, nil }
	engine, store := verificationEngine(t, c)
	review, err := engine.Preview(context.Background(), model.Change{Kind: "restore.define", Mode: "isolated-validation", VMID: stage.Change.VMID, Target: stage.ID})
	if err != nil {
		t.Fatal(err)
	}
	job, err := engine.Submit(context.Background(), review.ID, review.ID)
	if err != nil {
		t.Fatal(err)
	}
	job = waitVerification(t, store, job.ID)
	if calls != 1 || job.State != "recovery_required" {
		t.Fatal("changed artifact was reported successful", job, calls)
	}
	again, err := engine.Submit(context.Background(), review.ID, review.ID)
	if err != nil || again.ID != job.ID || calls != 1 {
		t.Fatal("uncertain definition was replayed", err, calls)
	}
}

func TestRestoreStagesEnrolledSourceAndPinsManifest(t *testing.T) {
	c, r, _ := restoreFixtureForOwner(t, strings.Repeat("e", 64))
	ctx := context.Background()
	change := restoreChange()
	p, err := c.Preview(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	j := model.Job{ID: model.ID(), Plan: p}
	_, _, err = c.runRestore(ctx, j, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	root, err := r.openSet(change.Target)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var hold heldSource
	if _, err = readDocument(root, restoreHold, &hold); err != nil || hold != (heldSource{1, change.Target}) {
		t.Fatal(hold, err)
	}
}

func TestLiveRecoveryRejectsMissingFirmwareAndHostState(t *testing.T) {
	m := Manifest{Intent: testIntent()}
	m.Mode = "live-disks"
	m.Consistency = "filesystem"
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{recoveryXML, true},
		{strings.Replace(recoveryXML, "<os>", "<os firmware='efi'>", 1), false},
		{strings.Replace(recoveryXML, "</os>", "<varstore path='/mnt/p/uefi'/></os>", 1), false},
		{strings.Replace(recoveryXML, "</devices>", "<tpm/></devices>", 1), false},
		{strings.Replace(recoveryXML, "</devices>", "<serial type='file'><source path='/mnt/p/log'/></serial></devices>", 1), false},
		{strings.Replace(recoveryXML, "</devices>", "<channel type='unix'><source path='/tmp/original.sock'/></channel></devices>", 1), false},
	} {
		_, e := recoveryConfig(m, tc.raw)
		if (e == nil) != tc.ok {
			t.Fatal(e, tc.ok)
		}
	}
}
