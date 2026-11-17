// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockTPMReader(f *os.File) error {
	return unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_RDLCK, Whence: 0})
}
