// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"fmt"
	"os"
	"syscall"
)

func artifactCTime(f os.FileInfo) string {
	s, ok := f.Sys().(*syscall.Stat_t)
	if !ok {
		return "unavailable"
	}
	return fmt.Sprintf("%d:%d", s.Ctimespec.Sec, s.Ctimespec.Nsec)
}
