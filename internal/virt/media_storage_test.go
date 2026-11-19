// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unraid-advanced-vm/internal/storage"
)

func TestISOPoolDatasetBoundary(t *testing.T) {
	f := filepath.Join(t.TempDir(), "fixture.iso")
	if err := os.WriteFile(f, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(f)
	if err != nil {
		t.Fatal(err)
	}
	base := []storage.Mount{
		{ID: "1", Device: "0:1", Root: "/", Path: "/", FS: "tmpfs", Options: "rw"},
		{ID: "2", Device: "8:1", Root: "/", Path: "/boot", FS: "vfat", Options: "rw"},
		{ID: "49", Device: "0:41", Root: "/", Path: "/mnt/data-pool", FS: "zfs", Options: "rw"},
		{ID: "77", Device: "0:71", Root: "/", Path: "/mnt/data-pool/isos", FS: "zfs", Options: "rw"},
	}
	path := "/mnt/data-pool/isos/virtio-win-0.1.271-1.iso"
	source := func(m storage.Mount) (string, error) { return strings.TrimPrefix(m.Path, "/mnt/"), nil }
	validate := func(m []storage.Mount) (string, error) { return validateMediaFile(path, path, st, m, source) }
	original, err := validate(base)
	if err != nil {
		t.Fatal("valid child ZFS dataset", err)
	}
	tests := []struct {
		name    string
		mutate  func([]storage.Mount) []storage.Mount
		allowed bool
	}{
		{"read-only ISO dataset", func(m []storage.Mount) []storage.Mount { m[3].Options = "ro"; return m }, true},
		{"read-only pool", func(m []storage.Mount) []storage.Mount { m[2].Options = "ro"; return m }, true},
		{"missing pool", func(m []storage.Mount) []storage.Mount { return append(m[:2], m[3]) }, false},
		{"missing dataset exposes pool", func(m []storage.Mount) []storage.Mount { return m[:3] }, true},
		{"boot device alias", func(m []storage.Mount) []storage.Mount { m[3].Device = "8:1"; return m }, false},
		{"remote dataset", func(m []storage.Mount) []storage.Mount { m[3].FS = "nfs"; return m }, false},
		{"bind mount", func(m []storage.Mount) []storage.Mount { m[3].Root = "/other"; return m }, false},
		{"stacked child", func(m []storage.Mount) []storage.Mount { return append(m, m[3]) }, false},
		{"stacked root", func(m []storage.Mount) []storage.Mount { return append(m, m[2]) }, false},
		{"unrelated root filesystem", func(m []storage.Mount) []storage.Mount { m[2].FS = "tmpfs"; return m }, false},
		{"new dataset mount", func(m []storage.Mount) []storage.Mount { m[3].ID = "777"; return m }, true},
		{"new root mount", func(m []storage.Mount) []storage.Mount { m[2].ID = "499"; return m }, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, err := validate(tc.mutate(append([]storage.Mount(nil), base...)))
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v error=%v", tc.allowed, err)
			}
			if err == nil && id == original {
				t.Fatal("changed mount must invalidate prior review")
			}
		})
	}
	for _, foreign := range []string{"other-pool/isos", "data-pool/elsewhere", "data-pool/isos@old"} {
		_, err := validateMediaFile(path, path, st, base, func(m storage.Mount) (string, error) {
			if m.ID == "77" {
				return foreign, nil
			}
			return source(m)
		})
		if err == nil {
			t.Fatalf("accepted foreign dataset %s", foreign)
		}
	}
	if _, err := validateMediaFile(path, path, st, base, func(storage.Mount) (string, error) { return "", errors.New("mount changed") }); err == nil {
		t.Fatal("accepted mount source race")
	}
	for _, p := range []string{"/mnt/user/isos/test.iso", "/boot/test.iso", "/mnt/data-pool/.zfs/snapshot/old/test.iso", "/mnt/data-pool/isos/../test.iso"} {
		if _, err := validateMediaFile(p, p, st, base, source); err == nil {
			t.Fatal("accepted forbidden path", p)
		}
	}
	if _, err := validateMediaFile(path, path+"-symlink", st, base, source); err == nil {
		t.Fatal("accepted symlink")
	}
	for _, fs := range []string{"xfs", "btrfs"} {
		mounts := append([]storage.Mount(nil), base[:3]...)
		mounts[2].FS = fs
		if _, err := validate(mounts); err != nil {
			t.Fatal(fs, err)
		}
	}

}

func TestISOInterveningMounts(t *testing.T) {
	f := filepath.Join(t.TempDir(), "fixture.iso")
	if err := os.WriteFile(f, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(f)
	mounts := []storage.Mount{
		{ID: "1", Device: "0:10", Root: "/", Path: "/mnt/pool", FS: "zfs", Options: "rw"},
		{ID: "2", Device: "0:11", Root: "/", Path: "/mnt/pool/isos", FS: "zfs", Options: "rw"},
		{ID: "3", Device: "0:12", Root: "/", Path: "/mnt/pool/isos/nested", FS: "zfs", Options: "rw"},
	}
	path := "/mnt/pool/isos/nested/test.iso"
	source := func(m storage.Mount) (string, error) { return strings.TrimPrefix(m.Path, "/mnt/"), nil }
	if _, err := validateMediaFile(path, path, st, mounts, source); err != nil {
		t.Fatal(err)
	}
	mounts[1].FS = "tmpfs"
	if _, err := validateMediaFile(path, path, st, mounts, source); err == nil {
		t.Fatal("accepted foreign intervening mount")
	}
	mounts[1].FS = "zfs"
	if err := os.Link(f, f+".hardlink"); err != nil {
		t.Fatal(err)
	}
	st, _ = os.Stat(f)
	if _, err := validateMediaFile(path, path, st, mounts, source); err == nil {
		t.Fatal("accepted hard links")
	}
}

func TestWritableChildDataset(t *testing.T) {
	f := filepath.Join(t.TempDir(), "disk.raw")
	if e := os.WriteFile(f, []byte("sentinel"), 0600); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(f)
	mounts := []storage.Mount{{ID: "1", Device: "1:1", Root: "/", Path: "/mnt/pool", FS: "zfs", Options: "rw"}, {ID: "2", Device: "1:2", Root: "/", Path: "/mnt/pool/domains/guest", FS: "zfs", Options: "rw"}}
	path := "/mnt/pool/domains/guest/disk.img"
	source := func(m storage.Mount) (string, error) { return strings.TrimPrefix(m.Path, "/mnt/"), nil }
	if _, e := validateWritableImage(path, path, st, mounts, source); e != nil {
		t.Fatal(e)
	}
	for _, index := range []int{0, 1} {
		m := append([]storage.Mount(nil), mounts...)
		m[index].Options = "ro"
		if _, e := validateWritableImage(path, path, st, m, source); e == nil {
			t.Fatal("read-only image accepted")
		}
	}
	if _, e := validateWritableImage(path, path, st, mounts, func(storage.Mount) (string, error) { return "foreign/dataset", nil }); e == nil {
		t.Fatal("foreign dataset accepted")
	}
	if _, e := validateWritableImage(path, path, st, mounts[1:], source); e == nil {
		t.Fatal("missing pool accepted")
	}
}
