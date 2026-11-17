// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestGrowthSnapshotNamesFollowFileIdentityNotTargetLabel(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "disk")
	alias := filepath.Join(dir, "exclusive-share")
	if err := os.WriteFile(image, []byte("protected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(image, alias); err != nil {
		t.Fatal(err)
	}
	snapshot := func(name, path string) model.Snapshot {
		return model.Snapshot{Name: name, Files: []model.SnapshotFile{{Path: path, Target: "hdc"}}}
	}
	entries := []model.Snapshot{snapshot("other disk", filepath.Join(dir, "other")), snapshot("recover to begin", alias), snapshot("recover to begin", image), snapshot("second", image)}
	for _, d := range []model.Disk{{Source: image}, {Source: "/some/overlay", BackingFiles: []string{image}}} {
		if got := growthSnapshots(d, entries, nil); !reflect.DeepEqual(got, []string{"recover to begin", "second"}) {
			t.Fatal(got)
		}
	}
}

func TestInternalSnapshotConflictNamesAreBoundToImage(t *testing.T) {
	raw := []byte(`{"format":"qcow2","virtual-size":4096,"snapshots":[{"name":"before update"}]}`)
	_, err := parseReferencedImage(raw, "/pool/selected")
	var conflict *snapshotFileConflict
	if !errors.As(err, &conflict) || conflict.path != "/pool/selected" || !reflect.DeepEqual(conflict.names, []string{"before update"}) {
		t.Fatalf("unexpected conflict: %v", err)
	}
	if err := internalSnapshotConflict("disk", []json.RawMessage{json.RawMessage(`{}`)}); err == nil || errors.As(err, &conflict) {
		t.Fatal("did not reject unnamed metadata")
	}
}
