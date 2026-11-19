// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

// Source disks may have an Unraid user-share alias. Bind the inode and
// visible mount to this operation, independently of legitimate guest writes.
func MoveSourceIdentity(path string) (string, string, error) {
	mounts, e := storage.SystemMounts()
	if e != nil {
		return "", "", e
	}
	if _, e = backupFile(path, "disk", mounts); e != nil {
		return "", "", e
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return "", "", e
	}
	st, e := os.Lstat(real)
	if e != nil {
		return "", "", e
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || stat.Nlink != 1 {
		return "", "", errors.New("source disk identity unavailable")
	}
	m, e := storage.Match(real, mounts)
	if e != nil {
		return "", "", e
	}
	return model.Revision(real, fmt.Sprint(stat.Dev, ":", stat.Ino), m.ID, m.Device, m.Root, m.Path, m.FS, m.Options), m.Path, nil
}

// Read only the QCOW2 structural header. Guest sectors and allocation tables
// are never read here. Unknown features or layouts are refused before copying.
func checkMoveQCOW(path string, capacity int64) error {
	f, e := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	var h [104]byte
	if _, e = f.ReadAt(h[:], 0); e != nil {
		return e
	}
	u := binary.BigEndian
	version := u.Uint32(h[4:])
	bits := u.Uint32(h[20:])
	if string(h[:4]) != "QFI\xfb" || (version != 2 && version != 3) || bits < 9 || bits > 21 || u.Uint64(h[24:]) != uint64(capacity) || !allZero(h[8:20]) || !allZero(h[32:36]) || !allZero(h[60:72]) {
		return errors.New("unsupported QCOW2 dependencies, snapshot, encryption or capacity")
	}
	off := int64(72)
	if version == 3 {
		off = int64(u.Uint32(h[100:]))
		if off < 104 || off > 112 || off%8 != 0 || u.Uint64(h[72:]) != 0 || u.Uint64(h[80:])&^1 != 0 || u.Uint64(h[88:]) != 0 {
			return errors.New("unsupported QCOW2 feature flags")
		}
	}
	end := int64(1) << bits
	for off+8 <= end {
		var ext [8]byte
		if _, e = f.ReadAt(ext[:], off); e != nil {
			return e
		}
		tag, n := u.Uint32(ext[:]), int64(u.Uint32(ext[4:]))
		if tag == 0 && n == 0 {
			return nil
		}
		if tag != 0x6803f857 {
			return errors.New("QCOW2 has a bitmap, external data or unsupported extension")
		}
		off += 8 + ((n + 7) &^ 7)
	}
	return errors.New("invalid QCOW2 extension table")
}
