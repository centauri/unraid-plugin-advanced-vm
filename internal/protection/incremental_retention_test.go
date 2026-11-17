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
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
)

func newerChainBase(t *testing.T, r *Repository, base incrementalRecord, id string, created time.Time) incrementalRecord {
	t.Helper()
	m := base
	m.Point.ID = id
	m.Point.Created = created
	m.JobID = model.ID()
	if e := r.root.Mkdir("inc-"+id, 0700); e != nil {
		t.Fatal(e)
	}
	root, e := r.incRoot(id)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	source, e := r.incRoot(base.Point.ID)
	if e != nil {
		t.Fatal(e)
	}
	defer source.Close()
	for _, name := range []string{"config.xml", "vda.raw"} {
		data, e := source.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		if e = writeIncData(root, name, data); e != nil {
			t.Fatal(e)
		}
	}
	if e = writeDocument(root, "intent.json", model.Plan{ID: id, Change: model.Change{Kind: "backup.incremental", VMID: m.Point.VMID}}); e != nil {
		t.Fatal(e)
	}
	if e = r.publishIncremental(context.Background(), root, m); e != nil {
		t.Fatal(e)
	}
	return m
}
func addFixtureIntents(t *testing.T, r *Repository, points []incrementalRecord) {
	t.Helper()
	for _, m := range points {
		root, e := r.incRoot(m.Point.ID)
		if e != nil {
			t.Fatal(e)
		}
		e = writeDocument(root, "intent.json", model.Plan{ID: m.Point.ID, Change: model.Change{Kind: "backup.incremental", VMID: m.Point.VMID}})
		root.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
}
func TestWholeChainSelectionPreservesDependencyBranchesAndLastBase(t *testing.T) {
	_, r, chain, _ := incrementalFixture(t)
	ctx := context.Background()
	vm := chain[0].Point.VMID
	s, e := r.selectChains(ctx, vm, 1)
	if e != nil || len(s.Removed) != 0 {
		t.Fatal(s, e)
	}
	// A newer base that precedes the old chain's latest branch is not a replacement.
	newerChainBase(t, r, chain[0], strings.Repeat("e", 32), chain[0].Point.Created.Add(time.Second))
	s, e = r.selectChains(ctx, vm, 1)
	if e != nil || len(s.Removed) != 0 {
		t.Fatal("recent branch lost", s, e)
	}
	newest := newerChainBase(t, r, chain[0], strings.Repeat("f", 32), chain[1].Point.Created.Add(time.Hour))
	s, e = r.selectChains(ctx, vm, 1)
	if e != nil || len(s.Removed) != 3 || len(s.Kept) != 1 || s.Kept[0].Point.ID != newest.Point.ID {
		t.Fatal(s, e)
	}
	s, e = r.selectChains(ctx, vm, 2)
	if e != nil || len(s.Removed) != 1 || s.Removed[0].Point.ID != strings.Repeat("e", 32) {
		t.Fatal("branch split", s, e)
	}
}
func TestWholeChainCleanupRejectsIncompleteUnknownAndQuarantinedPoints(t *testing.T) {
	for _, fault := range []string{"incomplete", "missing ancestor", "unknown", "quarantine"} {
		t.Run(fault, func(t *testing.T) {
			_, r, chain, _ := incrementalFixture(t)
			newerChainBase(t, r, chain[0], strings.Repeat("e", 32), chain[1].Point.Created.Add(time.Hour))
			var e error
			switch fault {
			case "incomplete":
				e = r.root.Mkdir("inc-"+strings.Repeat("f", 32), 0700)
			case "missing ancestor":
				e = r.root.Rename("inc-"+chain[0].Point.ID, "missing-base")
			case "unknown":
				e = r.root.Mkdir("inc-unknown", 0700)
			case "quarantine":
				e = r.root.Mkdir(chainQuarantine+strings.Repeat("f", 32), 0700)
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = r.selectChains(context.Background(), chain[0].Point.VMID, 1); e == nil {
				t.Fatal("unsafe cleanup selected")
			}
		})
	}
}
func TestChainQuarantineResumeAndSurvivorChecks(t *testing.T) {
	for _, fault := range []string{"none", "interrupt", "partial unlink", "retained corrupt", "unknown candidate", "held candidate", "referenced", "pool lost", "replaced file"} {
		t.Run(fault, func(t *testing.T) {
			c, r, chain, _ := incrementalFixture(t)
			ctx := context.Background()
			addFixtureIntents(t, r, chain)
			newer := newerChainBase(t, r, chain[0], strings.Repeat("e", 32), chain[1].Point.Created.Add(time.Hour))
			selection, e := r.selectChains(ctx, chain[0].Point.VMID, 1)
			if e != nil {
				t.Fatal(e)
			}
			id := model.ID()
			record, e := r.proveChainRemoval(ctx, selection, id, model.ID(), chain[0].Point.VMID)
			if e != nil {
				t.Fatal(e)
			}
			survivor, closeSurvivor, e := r.pinChainSurvivors(ctx, record.Kept)
			if e != nil {
				t.Fatal(e)
			}
			defer closeSurvivor()
			if e = r.root.Mkdir(chainQuarantine+id, 0700); e != nil {
				t.Fatal(e)
			}
			q, e := r.root.OpenRoot(chainQuarantine + id)
			if e != nil {
				t.Fatal(e)
			}
			defer q.Close()
			if e = writeDocument(q, "retirement.json", record); e != nil {
				t.Fatal(e)
			}
			c.Unused = func(context.Context, []string) error { return nil }
			guard := survivor
			cp := func(string) error { return nil }
			basePath := filepath.Join(c.BackupDirectory(), "inc-"+chain[0].Point.ID)
			switch fault {
			case "interrupt":
				cp = func(stage string) error {
					if stage == "chain_unlink_"+chain[0].Point.ID {
						return errors.New("injected power loss")
					}
					return nil
				}
			case "partial unlink":
				count := 0
				cp = func(stage string) error {
					if strings.HasPrefix(stage, "chain_file_") {
						count++
						if count == 2 {
							return errors.New("interrupted after one payload removal")
						}
					}
					return nil
				}
			case "retained corrupt":
				e = os.WriteFile(filepath.Join(c.BackupDirectory(), "inc-"+newer.Point.ID, "vda.raw"), []byte("bad"), 0600)
			case "unknown candidate":
				e = os.WriteFile(filepath.Join(basePath, "unknown"), []byte("preserve"), 0600)
			case "held candidate":
				e = os.WriteFile(filepath.Join(basePath, restoreHold), []byte("preserve"), 0600)
			case "referenced":
				c.Unused = func(context.Context, []string) error { return errors.New("referenced by another VM") }
			case "pool lost":
				guard = func() error { return errors.New("pool unavailable") }
			case "replaced file":
				e = os.WriteFile(filepath.Join(basePath, "vda.raw"), make([]byte, 4096), 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			e = c.finishChainFiles(ctx, r, c.BackupDirectory(), q, record, guard, cp)
			if fault == "none" {
				if e != nil {
					t.Fatal(e)
				}
			} else {
				if e == nil {
					t.Fatal("fault ignored")
				}
				if fault == "interrupt" || fault == "partial unlink" {
					// Reopen the durable state as a new coordinator, never replaying a checkpoint.
					loaded, reopened, e := r.readChainRetirement(id)
					if e != nil {
						t.Fatal(e)
					}
					defer reopened.Close()
					if e = c.finishChainFiles(ctx, r, c.BackupDirectory(), reopened, loaded, survivor, func(string) error { return nil }); e != nil {
						t.Fatal(e)
					}
				} else {
					if _, e = r.incRoot(chain[1].Point.ID); e != nil {
						t.Fatal("another old point deleted", e)
					}
					return
				}
			}
			for _, m := range chain {
				if _, e = r.root.Lstat("inc-" + m.Point.ID); !os.IsNotExist(e) {
					t.Fatal("old point still visible", e)
				}
			}
			if e = r.verifyIncremental(ctx, newer); e != nil {
				t.Fatal("survivor damaged", e)
			}
			if e = r.noChainRetirement(""); e != nil {
				t.Fatal("completed audit blocks capture", e)
			}
			if _, e = r.root.Lstat(".avm-chain-retired-" + id); e != nil {
				t.Fatal("durable cleanup audit missing", e)
			}
		})
	}
}

func TestChangedAutomaticChainPolicyCannotStartDeletionAfterCapture(t *testing.T) {
	c := &Coordinator{ChainPolicy: func(string) incremental.Retention { return incremental.Retention{Keep: 1, BaseEvery: 2} }}
	called := false
	code, message, e := c.afterIncrementalPublication(context.Background(), model.Job{Plan: model.Plan{Before: map[string]string{"chainPolicy": "2/7"}}}, incrementalRecord{}, func(string) error { called = true; return nil })
	if e != nil || code != "INCREMENTAL_COMPLETED" || called || !strings.Contains(message, "policy changed") {
		t.Fatal(code, message, e, called)
	}
}
