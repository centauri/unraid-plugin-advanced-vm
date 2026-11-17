// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

const historyFolder = "unraid-advanced-vm-history"

// HistoryPools lists eligible direct pool mounts without opening or creating any history directories.
func HistoryPools() []string {
	mounts, err := SystemMounts()
	pools := []string{}
	if err != nil {
		return pools
	}
	for _, m := range mounts {
		if validPool(m, mounts) != nil {
			continue
		}
		if found, err := Match(m.Path, mounts); err == nil && found == m {
			pools = append(pools, m.Path)
		}
	}
	sort.Strings(pools)
	return pools
}

// PrepareHistoryDirectory only creates the fixed plugin folder on an explicitly selected, mounted pool.
// All custom paths must already exist. The pinned pool fd prevents mkdir from falling through to the root filesystem.
func PrepareHistoryDirectory(path string) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) || filepath.Base(path) != historyFolder {
		_, err = Open(path)
		return err
	}
	root := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return errors.New("select a direct mounted local pool")
	}
	mounts, err := SystemMounts()
	if err != nil {
		return err
	}
	m, err := Match(root, mounts)
	if err != nil || m.Path != root || validPool(m, mounts) != nil {
		return errors.New("select a writable local data pool")
	}
	dir, err := os.Open(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := checkHistoryRoot(dir, m); err != nil {
		return err
	}
	if err := unix.Mkdirat(int(dir.Fd()), historyFolder, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	if err := checkHistoryRoot(dir, m); err != nil {
		return err
	}
	_, err = Open(path)
	return err
}

func checkHistoryRoot(dir *os.File, expected Mount) error {
	// Linux identifies the actual mount of an open fd, including stacked and bind mounts.
	info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", dir.Fd()))
	if err != nil {
		return err
	}
	hasMount := false
	for _, line := range strings.Split(string(info), "\n") {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			hasMount = strings.TrimSpace(id) == expected.ID
			break
		}
	}
	if !hasMount {
		return errors.New("telemetry pool descriptor does not match the selected mount")
	}
	opened, err := dir.Stat()
	if err != nil {
		return err
	}
	atPath, err := os.Lstat(expected.Path)
	if err != nil || !atPath.IsDir() || !os.SameFile(opened, atPath) {
		return errors.New("telemetry pool directory changed")
	}
	mounts, err := SystemMounts()
	if err != nil {
		return err
	}
	now, err := Match(expected.Path, mounts)
	if err != nil || now != expected || validPool(now, mounts) != nil {
		return errors.New("telemetry pool mount changed")
	}
	return nil
}
