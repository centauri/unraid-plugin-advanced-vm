//go:build !linux

// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"context"
	"errors"
	"io"
	"os"
)

func Preflight() error { return errors.New("File recovery requires an Unraid Linux host.") }
func Run(context.Context, *os.File, string, Request, io.Writer) (Reply, error) {
	return Reply{}, Preflight()
}
