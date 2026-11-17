// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"fmt"
	"syscall"
)

func backupCTime(s *syscall.Stat_t) string { return fmt.Sprintf("%d:%d", s.Ctim.Sec, s.Ctim.Nsec) }
