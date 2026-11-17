// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/jobs"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
)

func copyFixture(t *testing.T) (*Coordinator, *Coordinator, string) {
	t.Helper()
	src, _, dest := restoreFixture(t)
	src.MoveHost = strings.Repeat("1", 64)
	dst := &Coordinator{MoveHost: strings.Repeat("2", 64), BackupDirectory: func() string { return dest }, CopyWritable: func() error { return nil }, open: src.open}
	peer := fleet.Peer{Label: "Recovery host", Address: "example.test", Port: 22, HostKey: "fixture key"}
	src.MovePeers = func() []fleet.Peer { return []fleet.Peer{peer} }
	src.copyTransport = func(ctx context.Context, _ fleet.Peer, in io.Reader) ([]byte, error) {
		var out bytes.Buffer
		e := dst.ServeCopy(ctx, src.MoveHost, in, &out)
		return out.Bytes(), e
	}
	return src, dst, dest
}
func copyChange() model.Change {
	return model.Change{Kind: "backup.copy", Mode: "remote", VMID: testIntent().VMID, Target: testIntent().ID, Value: "Recovery host"}
}
func TestBackupCopyThroughDurableEngine(t *testing.T) {
	src, dst, path := copyFixture(t)
	eng, store := verificationEngine(t, src)
	ctx := context.Background()
	p, e := eng.Preview(ctx, copyChange())
	if e != nil {
		t.Fatal(e)
	}
	j, e := eng.Submit(ctx, p.ID, p.ID)
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := eng.Submit(ctx, p.ID, p.ID)
	if e != nil || duplicate.ID != j.ID {
		t.Fatal("idempotency", e)
	}
	j = waitVerification(t, store, j.ID)
	if j.State != "succeeded" || j.Code != "BACKUP_COPIED" {
		t.Fatal(j)
	}
	r, e := dst.repository(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = r.Verify(ctx, testIntent().ID); e != nil {
		t.Fatal(e)
	}
	// No Virt client exists: even an orphan backup can be copied without touching a VM.
	for _, name := range []string{"config.xml", "disk-0.raw"} {
		a, _ := os.ReadFile(filepath.Join(src.BackupDirectory(), "set-"+testIntent().ID, name))
		b, _ := os.ReadFile(filepath.Join(path, "set-"+testIntent().ID, name))
		if !bytes.Equal(a, b) {
			t.Fatal(name)
		}
	}
	p, e = src.Preview(ctx, copyChange())
	if e != nil {
		t.Fatal(e)
	}
	if code, _, e := src.runCopy(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil || code != "BACKUP_COPIED" {
		t.Fatal("repeat verification", code, e)
	}
}
func TestBackupCopyInterruptedArtifactAndLostCompletion(t *testing.T) {
	for _, phase := range []string{"artifact", "completion"} {
		t.Run(phase, func(t *testing.T) {
			src, dst, path := copyFixture(t)
			ctx := context.Background()
			p, e := src.Preview(ctx, copyChange())
			if e != nil {
				t.Fatal(e)
			}
			transport := src.copyTransport
			src.copyTransport = func(ctx context.Context, peer fleet.Peer, in io.Reader) ([]byte, error) {
				var n [4]byte
				if _, e := io.ReadFull(in, n[:]); e != nil {
					return nil, e
				}
				size := int(n[0])<<24 | int(n[1])<<16 | int(n[2])<<8 | int(n[3])
				header := make([]byte, size)
				io.ReadFull(in, header)
				var q copyRequest
				if e := decodeDocument(header, &q); e != nil {
					return nil, e
				}
				data := in
				if phase == "artifact" && q.Artifact == "disk-0.raw" {
					data = io.LimitReader(in, 3)
				}
				framed, _ := frameCopy(q, data)
				reply, e := transport(ctx, peer, framed)
				if phase == "completion" && q.Op == "finish" && e == nil {
					return nil, errors.New("lost completion reply")
				}
				return reply, e
			}
			j := model.Job{Plan: p}
			if _, _, e = src.runCopy(ctx, j, func(string) error { return nil }); e == nil {
				t.Fatal("injection not exercised")
			}
			r, _ := dst.repository(path)
			defer r.Close()
			set, e := r.Read(testIntent().ID)
			if e != nil {
				t.Fatal(e)
			}
			want := "incomplete"
			if phase == "completion" {
				want = "completed"
			}
			if set.Status != want {
				t.Fatal(set)
			}
			src.copyTransport = transport
			inspection, e := src.inspectCopy(ctx, j)
			if e != nil || inspection["canResolve"] != true || inspection["copyState"] != want {
				t.Fatal(inspection, e)
			}
			config := filepath.Join(path, "set-"+testIntent().ID, "config.xml")
			before, _ := os.Stat(config)
			p, e = src.Preview(ctx, copyChange())
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = src.runCopy(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil {
				t.Fatal(e)
			}
			after, _ := os.Stat(config)
			if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("complete artifact rewritten")
			}
			if _, e = r.Verify(ctx, testIntent().ID); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestBackupCopyRejectsUnsafeAndChangedState(t *testing.T) {
	for _, scenario := range []string{"disabled", "host", "storage", "source corruption", "symlink", "hardlink", "collision", "pool lost", "full pool"} {
		t.Run(scenario, func(t *testing.T) {
			src, dst, path := copyFixture(t)
			ctx := context.Background()
			p, e := src.Preview(ctx, copyChange())
			if e != nil {
				t.Fatal(e)
			}
			switch scenario {
			case "disabled":
				dst.CopyWritable = func() error { return errors.New("disabled") }
			case "host":
				dst.MoveHost = strings.Repeat("3", 64)
			case "storage":
				dst.BackupDirectory = func() string { return t.TempDir() }
			case "source corruption":
				os.WriteFile(filepath.Join(src.BackupDirectory(), "set-"+testIntent().ID, "disk-0.raw"), []byte("bad-data"), 0600)
			case "collision":
				r, _ := dst.repository(path)
				s, e := r.Begin(testIntent())
				if e != nil {
					t.Fatal(e)
				}
				writeFixture(t, s)
				s.Publish(ctx)
				s.Close()
				r.Close()
			case "symlink", "hardlink":
				os.Mkdir(filepath.Join(path, "set-"+testIntent().ID), 0700)
				if scenario == "symlink" {
					os.Remove(filepath.Join(path, "set-"+testIntent().ID))
					os.Symlink(filepath.Join(src.BackupDirectory(), "set-"+testIntent().ID), filepath.Join(path, "set-"+testIntent().ID))
				} else {
					os.Link(filepath.Join(src.BackupDirectory(), "set-"+testIntent().ID, "intent.json"), filepath.Join(path, "set-"+testIntent().ID, "copy-owner.json"))
				}
			case "pool lost":
				dst.open = func(path string) (*Repository, error) {
					return localRepository(path, func() error { return errors.New("pool lost") })
				}
			case "full pool":
				dst.open = func(path string) (*Repository, error) {
					r, e := localRepository(path, func() error { return nil })
					if e == nil {
						r.space = func(uint64) error { return errors.New("full") }
					}
					return r, e
				}
			}
			if _, _, e = src.runCopy(ctx, model.Job{Plan: p}, func(string) error { return nil }); e == nil {
				t.Fatal("unsafe copy accepted")
			}
			if scenario != "collision" && scenario != "symlink" {
				if _, e = os.Stat(filepath.Join(path, "set-"+testIntent().ID, "complete.json")); !os.IsNotExist(e) {
					t.Fatal("invalid copy published", e)
				}
			}
		})
	}
}

func TestCopyProtocolRejectsAmbiguousHeadersAndForeignIdentity(t *testing.T) {
	src, dst, _ := copyFixture(t)
	for _, raw := range []string{`{"op":"probe","op":"finish"}`, `{"op":"probe","OP":"begin"}`, `{"command":"delete"}`, `{} {}`} {
		var frame bytes.Buffer
		n := len(raw)
		frame.Write([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
		frame.WriteString(raw)
		if e := dst.ServeCopy(context.Background(), src.MoveHost, &frame, io.Discard); e == nil {
			t.Fatal("invalid frame accepted", raw)
		}
	}
	r, _ := src.repository(src.BackupDirectory())
	defer r.Close()
	set, e := r.Read(testIntent().ID)
	if e != nil {
		t.Fatal(e)
	}
	q := copyRequest{Op: "probe", From: src.MoveHost, Manifest: *set.Manifest}
	if _, e = dst.receiveCopy(context.Background(), strings.Repeat("3", 64), q, strings.NewReader("")); e == nil {
		t.Fatal("foreign paired source")
	}
	for _, name := range []string{"copy-owner.json", "copy-disk-0.raw.part"} {
		m := *set.Manifest
		m.Artifacts = append([]ArtifactSpec{}, m.Artifacts...)
		m.Checksums = map[string]string{}
		for k, v := range set.Manifest.Checksums {
			m.Checksums[k] = v
		}
		old := m.Artifacts[0].Name
		m.Artifacts[0].Name = name
		m.Checksums[name] = m.Checksums[old]
		delete(m.Checksums, old)
		q.Manifest = m
		if _, e = dst.receiveCopy(context.Background(), src.MoveHost, q, strings.NewReader("")); e == nil {
			t.Fatal("reserved metadata name", name)
		}
	}
}
func TestIncomingCopyIsVisibleAndNotEnrolledInLocalRetention(t *testing.T) {
	src, dst, path := copyFixture(t)
	ctx := context.Background()
	p, e := src.Preview(ctx, copyChange())
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = src.runCopy(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	r, e := dst.repository(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	rows, e := r.List(ctx)
	if e != nil || len(rows) != 1 || rows[0].CopySource != src.MoveHost || rows[0].RetentionManaged {
		t.Fatal(rows, e)
	}
	// Copy metadata must preserve the original manifest exactly for local restore.
	source, _ := src.repository(src.BackupDirectory())
	defer source.Close()
	a, _ := source.Read(testIntent().ID)
	b, _ := r.Read(testIntent().ID)
	if manifestIdentity(*a.Manifest) != manifestIdentity(*b.Manifest) {
		t.Fatal("remote manifest changed")
	}
}

func TestInterruptedCopyTaskIsNotReplayedAtServiceStart(t *testing.T) {
	src, _, _ := copyFixture(t)
	ctx := context.Background()
	p, e := src.Preview(ctx, copyChange())
	if e != nil {
		t.Fatal(e)
	}
	store, e := journal.Open(filepath.Join(t.TempDir(), "tasks.sqlite"), func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	job := model.Job{ID: model.ID(), Key: "interrupted-copy-key", Plan: p, State: "running", Stage: "copy_artifact_disk-0.raw", Created: time.Now(), Updated: time.Now()}
	if _, e = store.Create(job); e != nil {
		t.Fatal(e)
	}
	calls := 0
	transport := src.copyTransport
	src.copyTransport = func(ctx context.Context, p fleet.Peer, r io.Reader) ([]byte, error) {
		calls++
		return transport(ctx, p, r)
	}
	engine := jobs.New(store, src)
	if e = engine.Start(ctx); e != nil {
		t.Fatal(e)
	}
	defer engine.Stop()
	result, e := store.Get(job.ID)
	if e != nil || result.State != "recovery_required" || calls != 0 {
		t.Fatal("unfinished copy replayed", result, calls, e)
	}
	inspection, e := engine.Inspect(ctx, job.ID)
	if e != nil || inspection["copyState"] != "absent" {
		t.Fatal(inspection, e)
	}
	if e = engine.Resolve(ctx, job.ID, inspection["revision"].(string)); e != nil {
		t.Fatal(e)
	}
	result, e = store.Get(job.ID)
	if e != nil || result.State != "failed" {
		t.Fatal(result, e)
	}
}
