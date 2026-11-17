// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/storage"
)

func testIntent() Intent {
	return Intent{Version: 1, ID: strings.Repeat("a", 32), JobID: strings.Repeat("b", 32), VMID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", VMName: "Synthetic backup fixture", Created: time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC), Mode: "stopped-full", Consistency: "shutdown", Artifacts: []ArtifactSpec{{Name: "config.xml", Role: "config", Bytes: 9}, {Name: "disk-0.raw", Role: "disk", Target: "vda", Format: "raw", Bytes: 8}}}
}
func repoFixture(t *testing.T) (*Repository, string) {
	t.Helper()
	path := t.TempDir()
	r, e := localRepository(path, func() error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	return r, path
}
func writeFixture(t *testing.T, s *Stage) {
	t.Helper()
	if e := s.WriteArtifact(context.Background(), "config.xml", strings.NewReader("<domain/>")); e != nil {
		t.Fatal(e)
	}
	if e := s.WriteArtifact(context.Background(), "disk-0.raw", strings.NewReader("raw-data")); e != nil {
		t.Fatal(e)
	}
}
func TestBackupPublicationAndReadOnlyIntegrity(t *testing.T) {
	r, path := repoFixture(t)
	intent := testIntent()
	s, e := r.Begin(intent)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	before, e := r.Read(intent.ID)
	if e != nil || before.Status != "incomplete" {
		t.Fatal(before, e)
	}
	if _, e = s.Publish(context.Background()); e == nil {
		t.Fatal("missing files published")
	}
	writeFixture(t, s)
	m, e := s.Publish(context.Background())
	if e != nil || len(m.Checksums) != 2 {
		t.Fatal(m, e)
	}
	stamps := map[string]time.Time{}
	root := filepath.Join(path, "set-"+intent.ID)
	for _, n := range []string{"intent.json", "manifest.json", "complete.json", "config.xml", "disk-0.raw"} {
		st, _ := os.Stat(filepath.Join(root, n))
		stamps[n] = st.ModTime()
	}
	completed, e := r.Read(intent.ID)
	if e != nil || completed.Status != "completed" {
		t.Fatal(completed, e)
	}
	verified, e := r.Verify(context.Background(), intent.ID)
	if e != nil || verified.Status != "integrity_checked" {
		t.Fatal(verified, e)
	}
	// Integrity checking is an observation, never a persisted claim of boot testing.
	completed, _ = r.Read(intent.ID)
	if completed.Status != "completed" {
		t.Fatal("read claimed verification")
	}
	for n, stamp := range stamps {
		st, _ := os.Stat(filepath.Join(root, n))
		if !st.ModTime().Equal(stamp) {
			t.Fatal("verification wrote", n)
		}
	}
	if _, e = r.Begin(intent); e == nil {
		t.Fatal("existing set overwritten")
	}
	if e = s.WriteArtifact(context.Background(), "disk-0.raw", strings.NewReader("raw-data")); e == nil {
		t.Fatal("published stage mutated")
	}
}
func TestBackupIncompleteArtifactsAreRetained(t *testing.T) {
	for _, scenario := range []string{"short", "long", "cancel", "producer", "pool loss"} {
		t.Run(scenario, func(t *testing.T) {
			r, path := repoFixture(t)
			s, e := r.Begin(testIntent())
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			ctx := context.Background()
			source := interfaceReader{Reader: strings.NewReader("raw-data")}
			switch scenario {
			case "short":
				source.Reader = strings.NewReader("short")
			case "long":
				source.Reader = strings.NewReader("too much data")
			case "cancel":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "producer":
				source.err = errors.New("copy interrupted")
			case "pool loss":
				calls := 0
				r.check = func() error {
					calls++
					if calls >= 3 {
						return errors.New("mount replaced")
					}
					return nil
				}
			}
			if e = s.WriteArtifact(ctx, "disk-0.raw", source); e == nil {
				t.Fatal("failed producer accepted")
			}
			r.check = func() error { return nil }
			if _, e = s.Publish(context.Background()); e == nil {
				t.Fatal("partial stage published")
			}
			set, e := r.Read(testIntent().ID)
			if e != nil || set.Status != "incomplete" {
				t.Fatal(set, e)
			}
			if _, e = os.Stat(filepath.Join(path, "set-"+testIntent().ID)); e != nil {
				t.Fatal("partial directory removed")
			}
		})
	}
}

type interfaceReader struct {
	*strings.Reader
	err error
}

func (r interfaceReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	return r.Reader.Read(p)
}
func TestBackupCorruptionAndUnsafeFiles(t *testing.T) {
	for _, scenario := range []string{"checksum", "truncated", "symlink", "hardlink", "manifest", "seal", "future"} {
		t.Run(scenario, func(t *testing.T) {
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
			root := filepath.Join(path, "set-"+testIntent().ID)
			switch scenario {
			case "checksum":
				os.WriteFile(filepath.Join(root, "disk-0.raw"), []byte("bad-data"), 0600)
			case "truncated":
				os.Truncate(filepath.Join(root, "disk-0.raw"), 3)
			case "symlink":
				os.Remove(filepath.Join(root, "disk-0.raw"))
				os.Symlink("config.xml", filepath.Join(root, "disk-0.raw"))
			case "hardlink":
				os.Link(filepath.Join(root, "disk-0.raw"), filepath.Join(root, "alias.raw"))
			case "manifest":
				os.WriteFile(filepath.Join(root, "manifest.json"), []byte(`{}`), 0600)
			case "seal":
				os.WriteFile(filepath.Join(root, "complete.json"), []byte(`{"version":1`), 0600)
			case "future":
				p := filepath.Join(root, "manifest.json")
				raw, _ := os.ReadFile(p)
				os.WriteFile(p, bytes.Replace(raw, []byte(`"version": 1`), []byte(`"version": 99`), 1), 0600)
			}
			if _, e = r.Verify(context.Background(), testIntent().ID); e == nil {
				t.Fatal("unsafe backup verified")
			}
		})
	}
}
func TestBackupPublicationDetectsCorruptionBeforeCompletion(t *testing.T) {
	r, path := repoFixture(t)
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	writeFixture(t, s)
	os.WriteFile(filepath.Join(path, "set-"+testIntent().ID, "disk-0.raw"), []byte("bad-data"), 0600)
	if _, e = s.Publish(context.Background()); e == nil {
		t.Fatal("corrupt copy published")
	}
	if _, e = os.Stat(filepath.Join(path, "set-"+testIntent().ID, "complete.json")); !os.IsNotExist(e) {
		t.Fatal("completion record created")
	}
}
func TestBackupManifestRejectsExecutableOrEscapingInput(t *testing.T) {
	for _, name := range []string{"../disk.raw", "/boot/config/new", "intent.json", "complete.json", "dir/file.raw", ".hidden"} {
		i := testIntent()
		i.Artifacts[1].Name = name
		if i.Validate() == nil {
			t.Fatal(name)
		}
	}
	for _, raw := range []string{`{"version":1,"version":2}`, `{"version":1} {}`, `{"version":1,"execute":"command"}`} {
		var i Intent
		if decodeDocument([]byte(raw), &i) == nil {
			t.Fatal(raw)
		}
	}
	for _, mutate := range []func(*Intent){func(i *Intent) { i.Version = 2 }, func(i *Intent) { i.Artifacts[1].Target = "" }, func(i *Intent) { i.Artifacts = append(i.Artifacts, i.Artifacts[1]) }, func(i *Intent) {
		i.Mode = "live-disks"
		i.Consistency = "filesystem"
		i.Artifacts = append(i.Artifacts, ArtifactSpec{Name: "tpm.bin", Role: "tpm", Bytes: 10})
	}} {
		i := testIntent()
		mutate(&i)
		if i.Validate() == nil {
			t.Fatal(i)
		}
	}
}
func TestBackupRootReplacementAndAdmission(t *testing.T) {
	r, path := repoFixture(t)
	r.space = func(uint64) error { return errors.New("pool full") }
	if _, e := r.Begin(testIntent()); e == nil {
		t.Fatal("full pool accepted")
	}
	entries, _ := os.ReadDir(path)
	if len(entries) != 0 {
		t.Fatal("full-pool preflight wrote files")
	}
	r.space = func(uint64) error { return nil }
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	old := filepath.Join(path, "set-"+testIntent().ID)
	os.Rename(old, old+"-retained")
	os.Mkdir(old, 0700)
	if e = s.WriteArtifact(context.Background(), "disk-0.raw", strings.NewReader("raw-data")); e == nil {
		t.Fatal("replaced staging path accepted")
	}
}
func TestBackupSetListingDoesNotPromoteIncompleteSets(t *testing.T) {
	r, _ := repoFixture(t)
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	sets, e := r.List(context.Background())
	if e != nil || len(sets) != 1 || sets[0].Status != "incomplete" {
		t.Fatal(sets, e)
	}
	raw, _ := json.Marshal(testIntent())
	var i Intent
	if e = decodeDocument(raw, &i); e != nil {
		t.Fatal(e)
	}
}

// Kept internal so production callers cannot replace the mounted-pool check.
func localRepository(path string, check func() error) (*Repository, error) {
	root, e := os.OpenRoot(filepath.Clean(path))
	if e != nil {
		return nil, e
	}
	return &Repository{root: root, check: check, space: func(n uint64) error { return storage.RequireSpace(path, n) }}, nil
}

func TestBackupReviewedIntentIsImmutable(t *testing.T) {
	r, _ := repoFixture(t)
	i := testIntent()
	stage, e := r.Begin(i)
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	i.Artifacts[1].Name = "changed.raw"
	i.Artifacts[0].Bytes = 200
	writeFixture(t, stage)
	m, e := stage.Publish(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	m.Artifacts[1].Name = "changed-again.raw"
	m.Checksums["disk-0.raw"] = "bad"
	result, e := r.Verify(context.Background(), i.ID)
	if e != nil || result.Status != "integrity_checked" {
		t.Fatal(result, e)
	}
}
func TestBackupNestedMountsAreRejected(t *testing.T) {
	path := "/mnt/pool/backups"
	for _, mount := range []string{path, path + "/set-abc", path + "/set-abc/disk.raw"} {
		if rejectNestedMounts(path, []storage.Mount{{Path: mount}}) == nil {
			t.Fatal(mount)
		}
	}
	if e := rejectNestedMounts(path, []storage.Mount{{Path: "/mnt/pool"}, {Path: "/mnt/pool/backups-other"}}); e != nil {
		t.Fatal(e)
	}
}
func TestBackupListIsBoundedAndCancellable(t *testing.T) {
	r, path := repoFixture(t)
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	writeFixture(t, s)
	if _, e = s.Publish(context.Background()); e != nil {
		t.Fatal(e)
	}
	list, e := r.List(context.Background())
	if e != nil || len(list) != 1 || list[0].StoredBytes != 17 {
		t.Fatal(list, e)
	}
	raw, _ := json.Marshal(list)
	if bytes.Contains(raw, []byte("checksums")) || bytes.Contains(raw, []byte("artifacts")) {
		t.Fatal("unbounded manifests in list")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = r.List(ctx); e == nil {
		t.Fatal("cancellation ignored")
	}
	if e = os.Chmod(filepath.Join(path, "set-"+testIntent().ID), 0755); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Verify(context.Background(), testIntent().ID); e == nil {
		t.Fatal("non-private set accepted")
	}
}

func TestBackupUnconfiguredInventoryDoesNotInitializeStorage(t *testing.T) {
	inv, e := ReadInventory(context.Background(), "", "")
	if e != nil || inv.Configured || len(inv.Sets) != 0 {
		t.Fatal(inv, e)
	}
	if _, e = ReadInventory(context.Background(), "", "../bad"); e == nil {
		t.Fatal("invalid VM identity accepted")
	}
	path := filepath.Join(t.TempDir(), "missing")
	if _, e = ReadInventory(context.Background(), path, ""); e == nil {
		t.Fatal("missing storage accepted")
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("read initialized missing storage")
	}
}

func TestBackupChangedIntentCannotBePublished(t *testing.T) {
	r, path := repoFixture(t)
	s, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	writeFixture(t, s)
	changed := testIntent()
	changed.VMName = "Different VM"
	raw, _ := json.Marshal(changed)
	if e = os.WriteFile(filepath.Join(path, "set-"+changed.ID, "intent.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Publish(context.Background()); e == nil {
		t.Fatal("changed intent published")
	}
	if _, e = os.Stat(filepath.Join(path, "set-"+changed.ID, "complete.json")); !os.IsNotExist(e) {
		t.Fatal("completion written")
	}
	var i Intent
	if decodeDocument([]byte(`{"version":1,"Version":2}`), &i) == nil {
		t.Fatal("case-folded duplicate metadata accepted")
	}
}

func TestIntegrityPoolLossAtEndCannotReportSuccess(t *testing.T) {
	r, _ := repoFixture(t)
	stage, e := r.Begin(testIntent())
	if e != nil {
		t.Fatal(e)
	}
	defer stage.Close()
	writeFixture(t, stage)
	checks := 0
	_, e = hashArtifact(context.Background(), stage.root, testIntent().Artifacts[1], func() error {
		checks++
		if checks > 1 {
			return errors.New("pool disappeared during read")
		}
		return nil
	})
	if e == nil {
		t.Fatal("pool loss at the end of a short read was ignored")
	}
}
