// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/filerecovery"
	"unraid-advanced-vm/internal/model"
)

func TestFileRecoveryPublicationAndInterruption(t *testing.T) {
	for _, failure := range []string{"", "copy", "after-copy", "before-publish", "corrupt-source", "source-changed", "wrong-volume", "unsafe-path"} {
		t.Run(failure, func(t *testing.T) {
			c, _, backup := verificationFixture(t)
			destination := t.TempDir()
			c.RestoreDirectory = func() string { return destination }
			calls := 0
			content := "Recovered ordinary file\n"
			sum := sha256.Sum256([]byte(content))
			c.fileRun = func(ctx context.Context, f *os.File, format string, q filerecovery.Request, w io.Writer) (filerecovery.Reply, error) {
				calls++
				if q.Operation != "export" {
					return filerecovery.Reply{Version: 1, Volumes: []filerecovery.Volume{{Name: "vda", Filesystem: "ext4"}}}, nil
				}
				if _, e := io.WriteString(w, content); e != nil {
					return filerecovery.Reply{}, e
				}
				if failure == "copy" {
					return filerecovery.Reply{}, errors.New("injected helper failure")
				}
				if failure == "source-changed" {
					os.WriteFile(filepath.Join(backup, "set-"+testIntent().ID, "disk-0.raw"), []byte("changed!"), 0600)
				}
				return filerecovery.Reply{Version: 1, File: &filerecovery.Entry{Name: "bewijs.txt", Kind: "file", Bytes: int64(len(content))}, SHA256: hex.EncodeToString(sum[:])}, nil
			}
			ch := model.Change{Kind: "backup.files.export", Mode: "read-only", VMID: testIntent().VMID, Target: testIntent().ID, Value: "vda", Format: "vda", Extra: "bewijs.txt"}
			if failure == "wrong-volume" {
				ch.Format = "sda"
			}
			if failure == "unsafe-path" {
				ch.Extra = "../escape"
			}
			p, e := c.Preview(context.Background(), ch)
			if strings.HasPrefix(failure, "wrong") || failure == "unsafe-path" {
				if e == nil {
					t.Fatal("unsafe selection")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			if failure == "corrupt-source" {
				os.WriteFile(filepath.Join(backup, "set-"+testIntent().ID, "disk-0.raw"), []byte("corrupt!"), 0600)
				p, e = c.Preview(context.Background(), ch)
				if e != nil {
					t.Fatal(e)
				}
			}
			cp := func(stage string) error {
				if failure == "before-publish" && stage == "files_publish_verified_result" || failure == "after-copy" && stage == "files_read_isolated_helper" {
					return errors.New("injected checkpoint failure")
				}
				return nil
			}
			code, _, e := c.RunWorkflow(context.Background(), model.Job{ID: model.ID(), Plan: p}, cp)
			if failure == "" {
				if e != nil || code != "FILES_RECOVERED" {
					t.Fatal(code, e)
				}
				report, e := c.ReadFileReport(p)
				if e != nil {
					t.Fatal(e)
				}
				b, e := os.ReadFile(report.Output)
				if e != nil || string(b) != content {
					t.Fatal(e, string(b))
				}
				if report.Result.SHA256 != hex.EncodeToString(sum[:]) {
					t.Fatal(report)
				}
				if e = c.CheckWorkflow(context.Background(), p); e != nil {
					t.Fatal(e)
				}
			} else {
				if e == nil {
					t.Fatal("failure published")
				}
				if _, e = c.ReadFileReport(p); e == nil {
					t.Fatal("incomplete result visible")
				}
				if failure == "corrupt-source" && calls != 0 {
					t.Fatal("corrupt image opened")
				}
			}
			b, _ := os.ReadFile(filepath.Join(backup, "set-"+testIntent().ID, "disk-0.raw"))
			if failure != "source-changed" && failure != "corrupt-source" && string(b) != "raw-data" {
				t.Fatal("source modified")
			}
		})
	}
}
func TestFileBrowserRunsThroughDurableJobWithoutVM(t *testing.T) {
	c, _, _ := verificationFixture(t)
	dest := t.TempDir()
	c.RestoreDirectory = func() string { return dest }
	c.fileRun = func(context.Context, *os.File, string, filerecovery.Request, io.Writer) (filerecovery.Reply, error) {
		return filerecovery.Reply{Version: 1, Volumes: []filerecovery.Volume{{Name: "vda", Filesystem: "ext4"}}}, nil
	}
	engine, store := verificationEngine(t, c)
	ch := model.Change{Kind: "backup.files.browse", Mode: "read-only", VMID: testIntent().VMID, Target: testIntent().ID, Value: "vda"}
	p, e := engine.Preview(context.Background(), ch)
	if e != nil {
		t.Fatal(e)
	}
	job, e := engine.Submit(context.Background(), p.ID, "file-inspection-stable-key")
	if e != nil {
		t.Fatal(e)
	}
	j := waitVerification(t, store, job.ID)
	if j.State != "succeeded" {
		t.Fatal(j.State, j.Code, j.Message)
	}
	r, e := c.ReadFileReport(j.Plan)
	if e != nil || len(r.Result.Volumes) != 1 {
		t.Fatal(r, e)
	}
	// A restarted coordinator reads only the durable report, without a helper or VM.
	restarted := &Coordinator{open: c.open}
	if _, e = restarted.ReadFileReport(j.Plan); e != nil {
		t.Fatal(e)
	}
}

func TestFileRecoveryCrashRequiresInspectionWithoutReplay(t *testing.T) {
	c, _, _ := verificationFixture(t)
	destination := t.TempDir()
	c.RestoreDirectory = func() string { return destination }
	calls := 0
	c.fileRun = func(context.Context, *os.File, string, filerecovery.Request, io.Writer) (filerecovery.Reply, error) {
		calls++
		return filerecovery.Reply{Version: 1, Volumes: []filerecovery.Volume{{Name: "vda", Filesystem: "ext4"}}}, nil
	}
	ch := model.Change{Kind: "backup.files.browse", Mode: "read-only", VMID: testIntent().VMID, Target: testIntent().ID, Value: "vda"}
	p, e := c.Preview(context.Background(), ch)
	if e != nil {
		t.Fatal(e)
	}
	_, _, e = c.RunWorkflow(context.Background(), model.Job{ID: model.ID(), Plan: p}, func(stage string) error {
		if stage == "files_publish_verified_result" {
			return errors.New("simulated power loss before publication")
		}
		return nil
	})
	if e == nil {
		t.Fatal("interruption ignored")
	}
	restarted := &Coordinator{open: c.open}
	observed, e := restarted.inspectFiles(p)
	if e != nil || observed["canResolve"] != true || observed["revision"] == "" {
		t.Fatal(observed, e)
	}
	if calls != 1 {
		t.Fatal("helper replayed")
	}
	if _, e = restarted.ReadFileReport(p); e == nil {
		t.Fatal("partial directory exposed as complete")
	}
	if _, e = os.Stat(filepath.Join(p.Before["output"], "incomplete.json")); e != nil {
		t.Fatal("lost recovery intent", e)
	}
}
func TestFileRecoveryHashCacheInvalidatesChangedImage(t *testing.T) {
	c, r, backup := verificationFixture(t)
	root, e := r.openSet(testIntent().ID)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	a := testIntent().Artifacts[1]
	want := sha256.Sum256([]byte("raw-data"))
	sum := hex.EncodeToString(want[:])
	st, _ := root.Stat(a.Name)
	if h, e := c.verifiedFileHash(context.Background(), root, a, sum, fileIdentity(st), func() error { return nil }); e != nil || h != sum {
		t.Fatal(h, e)
	}
	os.WriteFile(filepath.Join(backup, "set-"+testIntent().ID, a.Name), []byte("changed!"), 0600)
	after, _ := root.Stat(a.Name)
	if h, e := c.verifiedFileHash(context.Background(), root, a, sum, fileIdentity(after), func() error { return nil }); e != nil || h == sum {
		t.Fatal("reused stale hash", h, e)
	}
}
