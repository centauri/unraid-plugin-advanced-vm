// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Opt-in smoke test. The caller supplies an empty, private directory on the
// explicitly designated test pool. Synthetic bytes are not a VM backup.
func TestNativePoolRepository(t *testing.T) {
	path := os.Getenv("AVM_BACKUP_TEST_DIRECTORY")
	if path == "" {
		t.Skip("requires an explicit disposable native pool directory")
	}
	if runtime.GOOS != "linux" || filepath.Dir(path) != "/mnt/data-pool/advanced-vm-test/backups" || !strings.HasPrefix(filepath.Base(path), "repository-") {
		t.Fatal("unexpected native test location")
	}
	entries, e := os.ReadDir(path)
	if e != nil || len(entries) != 0 {
		t.Fatal("native test directory must already exist and be empty", e)
	}
	r, e := OpenRepository(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	i := testIntent()
	s, e := r.Begin(i)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	writeFixture(t, s)
	if _, e = s.Publish(context.Background()); e != nil {
		t.Fatal(e)
	}
	got, e := r.Verify(context.Background(), i.ID)
	if e != nil || got.Status != "integrity_checked" {
		t.Fatal(got, e)
	}
	if _, e = r.Begin(i); e == nil {
		t.Fatal("existing set was overwritten")
	}
	i.ID = strings.Repeat("c", 32)
	i.JobID = strings.Repeat("d", 32)
	partial, e := r.Begin(i)
	if e != nil {
		t.Fatal(e)
	}
	defer partial.Close()
	if e = partial.WriteArtifact(context.Background(), "disk-0.raw", interfaceReader{Reader: strings.NewReader(""), err: errors.New("synthetic interrupted source")}); e == nil {
		t.Fatal("source failure ignored")
	}
	if _, e = partial.Publish(context.Background()); e == nil {
		t.Fatal("incomplete set published")
	}
	list, e := r.List(context.Background())
	if e != nil || len(list) != 2 || list[0].Status != "completed" || list[1].Status != "incomplete" {
		t.Fatal(list, e)
	}
	if _, e = os.Stat(filepath.Join(path, "set-"+i.ID, "complete.json")); !os.IsNotExist(e) {
		t.Fatal("partial set completion record exists")
	}
	t.Log("Mounted pool publication, independent checksums, duplicate protection and interrupted-set isolation passed with synthetic data")
}
