// SPDX-License-Identifier: GPL-2.0-only
package virt

import "errors"

func validateDirectIOProfile(btrfs, noCOW bool) error {
	if btrfs && !noCOW {
		return errors.New("Direct I/O is not qualified for checksummed Btrfs VM disks. Choose writeback or writethrough cache with the threads I/O backend. Existing disk attributes are not changed automatically.")
	}
	return nil
}
