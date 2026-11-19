// SPDX-License-Identifier: GPL-2.0-only
//go:build !linux

package virt

import "errors"

func directIODiskIdentity(string) (string, error) {
	return "", errors.New("Direct I/O storage checks require the Linux host.")
}
