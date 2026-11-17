// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"errors"
	"os"
)

func lockTPMReader(*os.File) error { return errors.New("swtpm writer exclusion requires Linux") }
