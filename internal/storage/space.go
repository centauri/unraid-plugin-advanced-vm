// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"errors"
	"syscall"
)

type PoolSpace struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
}

func ReadPoolSpace(path string) *PoolSpace {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return nil
	}
	return &PoolSpace{uint64(st.Blocks) * uint64(st.Bsize), uint64(st.Bavail) * uint64(st.Bsize)}
}

func FreeBytes(path string) uint64 {
	if space := ReadPoolSpace(path); space != nil {
		return space.Available
	}
	return 0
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
