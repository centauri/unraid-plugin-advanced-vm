// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransferListExplainsUnavailableSources(t *testing.T) {
	r, path := repoFixture(t)
	for _, name := range []string{"debian.raw", "appliance.ova", "shared.vmdk", "empty.ovf", "group.qcow2"} {
		data := "fixture"
		if name == "empty.ovf" {
			data = ""
		}
		if err := os.WriteFile(filepath.Join(path, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(path, "shared.vmdk"), filepath.Join(path, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(path, "group.qcow2"), 0660); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("debian.raw", filepath.Join(path, "alias.raw")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(path, "set-"+strings.Repeat("c", 32)), 0700); err != nil {
		t.Fatal(err)
	}
	v, err := r.listTransfers(context.Background(), Transfers{Directory: path})
	if err != nil || len(v.Entries) != 1 || v.Entries[0].Name != "debian.raw" || v.Entries[0].Modified == nil || *v.Entries[0].FileBytes != 7 || len(v.Unavailable) != 5 {
		t.Fatal(v, err)
	}
	for _, entry := range v.Unavailable {
		if entry.Blocked == "" {
			t.Fatal(entry)
		}
	}
}
