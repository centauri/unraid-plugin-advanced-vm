// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"errors"
	"syscall"
)

func FreeBytes(path string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
}
func RequireSpace(path string, bytes uint64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return err
	}
	if uint64(st.Bavail)*uint64(st.Bsize) < bytes {
		return errors.New("insufficient free pool capacity for operation recovery")
	}
	return nil
}
