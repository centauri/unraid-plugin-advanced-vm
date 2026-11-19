// SPDX-License-Identifier: GPL-2.0-only
//go:build linux

package virt

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"path/filepath"
)

// Direct I/O on a checksummed Btrfs image failed native Windows acceptance.
// Keep this profile closed regardless of kernel version until qualified. Never
// change inode flags automatically: doing so would alter storage guarantees.
func directIODiskIdentity(path string) (string, error) {
	identity, err := imageFileIdentity(path)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	fd, err := unix.Open(real, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	var fs unix.Statfs_t
	if err = unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return "", errors.New("The disk backing file is not a regular file.")
	}
	if err = unix.Fstatfs(fd, &fs); err != nil {
		return "", err
	}
	flags := 0
	if fs.Type == unix.BTRFS_SUPER_MAGIC {
		flags, err = unix.IoctlGetInt(fd, unix.FS_IOC_GETFLAGS)
		if err != nil {
			return "", errors.New("Btrfs disk attributes could not be verified. Use writeback or writethrough cache with the threads I/O backend.")
		}
		if err = validateDirectIOProfile(true, flags&0x00800000 != 0); err != nil {
			return "", err
		}
	}
	again, err := imageFileIdentity(path)
	if err != nil || again != identity {
		return "", errors.New("Disk storage changed during inspection.")
	}
	return fmt.Sprintf("%s:%d:%d:%d:%d", identity, st.Dev, st.Ino, fs.Type, flags), nil
}
