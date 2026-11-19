// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
)

type incTestSource []byte

func (s incTestSource) Dirty(off int64) (int64, bool, error) {
	return 512, off == 512 || off == 2048, nil
}
func (s incTestSource) ReadAt(b []byte, off int64) (int, error) { return copy(b, s[off:]), nil }
func incSHA(b []byte) string                                    { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func incrementalFixture(t *testing.T) (*Coordinator, *Repository, []incrementalRecord, []byte) {
	t.Helper()
	r, path := repoFixture(t)
	c := &Coordinator{BackupDirectory: func() string { return path }, open: func(p string) (*Repository, error) { return localRepository(p, func() error { return nil }) }}
	data := bytes.Repeat([]byte{37}, 4096)
	config := []byte("<domain/>")
	base := incrementalRecord{Point: incremental.Point{Version: 2, ID: strings.Repeat("a", 32), VMID: testIntent().VMID, Created: time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC), Consistency: "crash", Disks: []incremental.PointDisk{{Target: "vda", Bytes: 4096, ImageSHA256: incSHA(data), FullSHA256: incSHA(data)}}}, Name: "Incremental fixture", JobID: strings.Repeat("b", 32), SourceKey: strings.Repeat("c", 64), ConfigSHA256: incSHA(config), ConfigBytes: int64(len(config))}
	publish := func(m incrementalRecord, artifact []byte) {
		t.Helper()
		if e := r.root.Mkdir("inc-"+m.Point.ID, 0700); e != nil {
			t.Fatal(e)
		}
		root, e := r.incRoot(m.Point.ID)
		if e != nil {
			t.Fatal(e)
		}
		defer root.Close()
		for name, b := range map[string][]byte{"config.xml": config, incArtifact(m.Point.Disks[0]): artifact} {
			if e = writeIncData(root, name, b); e != nil {
				t.Fatal(e)
			}
		}
		if e = r.publishIncremental(context.Background(), root, m); e != nil {
			t.Fatal(e)
		}
	}
	publish(base, data)
	changed := append([]byte{}, data...)
	clear(changed[512:1024])
	copy(changed[2048:2560], bytes.Repeat([]byte{83}, 512))
	parentHash, _ := base.Point.Digest()
	h := incremental.Header{Version: 2, Boundary: strings.Repeat("d", 32), ParentSet: base.Point.ID, ParentManifest: parentHash, ParentDiskSHA256: incSHA(data), Checkpoint: "avm-" + base.Point.ID, Target: "vda", VirtualSize: 4096}
	var delta bytes.Buffer
	seal, e := incremental.Capture(context.Background(), incTestSource(changed), &delta, h)
	if e != nil {
		t.Fatal(e)
	}
	next := base
	next.Point = incremental.Point{Version: 2, ID: h.Boundary, VMID: base.Point.VMID, Created: base.Point.Created.Add(time.Minute), Consistency: "crash", Parent: base.Point.ID, ParentManifest: parentHash, Disks: []incremental.PointDisk{{Target: "vda", Bytes: 4096, ImageSHA256: incSHA(changed), Delta: &incremental.DeltaArtifact{Header: h, Seal: seal}}}}
	publish(next, delta.Bytes())
	return c, r, []incrementalRecord{base, next}, changed
}
func TestIncrementalCatalogueMaterializationAndFullRetention(t *testing.T) {
	c, r, chain, want := incrementalFixture(t)
	ctx := context.Background()
	list, e := r.List(ctx)
	if e != nil || len(list) != 2 {
		t.Fatal(list, e)
	}
	for _, s := range list {
		if s.Status != "completed" || s.VirtualBytes != 4096 {
			t.Fatal(s)
		}
	}
	ch := model.Change{Kind: "backup.materialize", Mode: "standalone", VMID: chain[1].Point.VMID, Target: chain[1].Point.ID}
	engine, store := verificationEngine(t, c)
	p, e := engine.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = engine.SubmitReadOnly(ctx, p.ID, p.ID); e == nil {
		t.Fatal("materialize bypasses mutation gate")
	}
	j, e := engine.Submit(ctx, p.ID, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := engine.Submit(ctx, p.ID, p.ID)
	if e != nil || duplicate.ID != j.ID {
		t.Fatal(duplicate, e)
	}
	j = waitVerification(t, store, j.ID)
	if j.State != "succeeded" || j.Code != "INCREMENTAL_MATERIALIZED" {
		t.Fatal(j)
	}
	set, e := r.Verify(ctx, p.ID)
	if e != nil || set.Status != "integrity_checked" || set.Manifest.Mode != "live-disks" {
		t.Fatal(set, e)
	}
	got, e := os.ReadFile(filepath.Join(c.BackupDirectory(), "set-"+p.ID, "disk-00.raw"))
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("reconstruction", e)
	}
	// Existing retention selects only independent v1 sets, never any chain node.
	replacement := testIntent()
	replacement.ID = strings.Repeat("e", 32)
	replacement.Created = chain[1].Point.Created.Add(time.Hour)
	replacement.RetentionOwner = strings.Repeat("f", 64)
	stage, e := r.Begin(replacement)
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	writeFixture(t, stage)
	if _, e = stage.Publish(ctx); e != nil {
		t.Fatal(e)
	}
	retirement, e := r.retirement(ctx, replacement, 1)
	if e != nil || len(retirement.Candidates) != 0 {
		t.Fatal(retirement, e)
	}
	for _, m := range chain {
		if e = r.verifyIncremental(ctx, m); e != nil {
			t.Fatal(e)
		}
	}
}
func TestIncrementalBrokenChainAndArtifactsFailClosed(t *testing.T) {
	for _, fault := range []string{"base missing", "base corrupt", "delta corrupt", "manifest corrupt", "symlink base", "pool lost"} {
		t.Run(fault, func(t *testing.T) {
			c, r, chain, _ := incrementalFixture(t)
			ctx := context.Background()
			ch := model.Change{Kind: "backup.materialize", Mode: "standalone", VMID: chain[1].Point.VMID, Target: chain[1].Point.ID}
			p, e := c.Preview(ctx, ch)
			if e != nil {
				t.Fatal(e)
			}
			base := filepath.Join(c.BackupDirectory(), "inc-"+chain[0].Point.ID)
			switch fault {
			case "base missing":
				e = os.Rename(base, base+"-missing")
			case "base corrupt":
				e = os.WriteFile(filepath.Join(base, "vda.raw"), bytes.Repeat([]byte{99}, 4096), 0600)
			case "delta corrupt":
				e = os.WriteFile(filepath.Join(c.BackupDirectory(), "inc-"+chain[1].Point.ID, "vda.avmdelta"), []byte("bad"), 0600)
			case "manifest corrupt":
				e = os.WriteFile(filepath.Join(base, "point.json"), []byte("{}"), 0600)
			case "symlink base":
				e = os.Rename(base, base+"-real")
				if e == nil {
					e = os.Symlink(base+"-real", base)
				}
			case "pool lost":
				c.open = func(string) (*Repository, error) { return nil, errors.New("pool unavailable") }
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil }); e == nil {
				t.Fatal("invalid chain reconstructed")
			}
			if _, e = os.Stat(filepath.Join(c.BackupDirectory(), "set-"+p.ID, "complete.json")); !os.IsNotExist(e) {
				t.Fatal("failed materialization published", e)
			}
			_ = r
		})
	}
}
func TestIncrementalMaterializationInterruptionLeavesRecoverableData(t *testing.T) {
	for _, boundary := range []string{"incremental_verify_chain", "incremental_prepare_full_set", "incremental_materialize_vda", "incremental_publish_full_set"} {
		t.Run(boundary, func(t *testing.T) {
			c, r, chain, _ := incrementalFixture(t)
			ctx := context.Background()
			p, e := c.Preview(ctx, model.Change{Kind: "backup.materialize", Mode: "standalone", VMID: chain[1].Point.VMID, Target: chain[1].Point.ID})
			if e != nil {
				t.Fatal(e)
			}
			j := model.Job{ID: model.ID(), Plan: p}
			if _, _, e = c.RunWorkflow(ctx, j, func(stage string) error {
				if stage == boundary {
					return errors.New("journal interrupted")
				}
				return nil
			}); e == nil {
				t.Fatal("interruption ignored")
			}
			state, e := c.InspectWorkflow(ctx, j)
			if e != nil {
				t.Fatal(e)
			}
			observed := state["outcomes"].(map[string]string)["backup"]
			if observed != "absent" && observed != "incomplete" {
				t.Fatal(state)
			}
			for _, m := range chain {
				if e = r.verifyIncremental(ctx, m); e != nil {
					t.Fatal("ancestor changed", e)
				}
			}
		})
	}
}

func TestVerifyIncrementalChainChecksAncestorsWithoutPublishing(t *testing.T) {
	c, r, chain, _ := incrementalFixture(t)
	engine, store := verificationEngine(t, c)
	ctx := context.Background()
	check := func(state, code string) {
		ch := model.Change{Kind: "backup.verify-chain", Mode: "verify", VMID: chain[1].Point.VMID, Target: chain[1].Point.ID}
		p, err := engine.Preview(ctx, ch)
		if err != nil || p.Before["bytes"] != "0" {
			t.Fatal(p, err)
		}
		job, err := engine.Submit(ctx, p.ID, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		job = waitVerification(t, store, job.ID)
		if job.State != state || job.Code != code {
			t.Fatal(job)
		}
		inventory, err := r.List(ctx)
		if err != nil || len(inventory) != 2 {
			t.Fatal(inventory, err)
		}
	}
	check("succeeded", "INCREMENTAL_CHAIN_VERIFIED")
	root, err := r.incRoot(chain[0].Point.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	disk, err := root.OpenFile(incArtifact(chain[0].Point.Disks[0]), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = disk.WriteAt([]byte{99}, 0); err != nil {
		t.Fatal(err)
	}
	disk.Close()
	check("failed", "INCREMENTAL_CHAIN_UNVERIFIED")
}
