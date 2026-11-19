// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

// Optical media is read-only. Unlike writable disk attachment and recovery
// storage, it may live in a pool's separately mounted ZFS share dataset, or on
// a read-only pool. Writable images reuse the identity checks with an additional
// read-only guard. Operation databases still require VerifyPool.
func mediaFileIdentity(path string) (string, error) {
	if len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") {
		return "", errors.New("Invalid ISO path")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		return "", err
	}
	return validateMediaFile(path, real, st, mounts, storage.MountSource)
}

func validateMediaFile(path, real string, st os.FileInfo, mounts []storage.Mount, source func(storage.Mount) (string, error)) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || real != path {
		return "", errors.New("ISO paths must be absolute and contain no symlinks")
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "mnt" || parts[1] == "user" || parts[1] == "user0" || parts[1] == "remotes" || strings.HasPrefix(parts[1], "disk") {
		return "", errors.New("Select an ISO on a mounted local pool or one of its ZFS datasets")
	}
	for _, part := range parts {
		if part == ".zfs" {
			return "", errors.New("Select an ISO outside the ZFS snapshot directory")
		}
	}
	rootPath := "/mnt/" + parts[1]
	root, err := storage.Match(rootPath, mounts)
	if err != nil || root.Path != rootPath || root.Root != "/" || (root.FS != "zfs" && root.FS != "xfs" && root.FS != "btrfs") {
		return "", errors.New("The ISO pool is missing or is not a direct local mount")
	}
	var identities []string
	for _, m := range mounts {
		if !storage.Within(path, m.Path) || !storage.Within(m.Path, rootPath) {
			continue
		}
		// Check every intervening mount, including stacked or unrelated mounts
		// hidden beneath the final dataset. A path prefix alone is not proof.
		current, err := storage.Match(m.Path, mounts)
		if err != nil || current != m || m.Root != "/" || path == m.Path || (m.Path != rootPath && (m.FS != "zfs" || root.FS != "zfs")) {
			return "", errors.New("The ISO path crosses an unsupported or ambiguous mount")
		}
		for _, other := range mounts {
			if other.Path == "/boot" && other.Device == m.Device {
				return "", errors.New("ISO storage on the boot device is forbidden")
			}
		}
		src, err := source(m)
		if err != nil {
			return "", err
		}
		if m.FS == "zfs" && src != strings.TrimPrefix(m.Path, "/mnt/") {
			return "", errors.New("The ISO dataset does not belong to the selected pool path")
		}
		identities = append(identities, model.Revision(m.ID, m.Device, m.Root, m.Path, m.FS, m.Options, src))
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Size() <= 0 || !ok || stat.Nlink != 1 {
		return "", errors.New("ISO must be a non-empty regular file without hard links")
	}
	sort.Strings(identities)
	return fmt.Sprintf("%d:%d/", stat.Dev, stat.Ino) + model.Revision(identities...), nil
}
