// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unraid-advanced-vm/internal/model"
)

var vmRenameName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_. -]{0,79}$`)

func (c *Client) reviewRename(ctx context.Context, v model.VM, name string) error {
	if v.State != "shut off" || v.Active != nil {
		return errors.New("Stop the VM before changing its name.")
	}
	if !vmRenameName.MatchString(name) || strings.TrimSpace(name) != name || name == v.Name {
		return errors.New("Enter a different VM name using letters, numbers, spaces, dots, underscores or hyphens.")
	}
	if e := c.NoManagedSave(ctx, v.UUID); e != nil {
		return e
	}
	// Name-indexed native catalogues cannot be silently left behind or adopted.
	root := c.referenceEnvironment().catalogue
	for _, n := range []string{v.Name, name} {
		if filepath.Base(n) != n || strings.ContainsAny(n, "/\\\x00") {
			return errors.New("The VM name has unsupported path characters.")
		}
		_, e := os.Lstat(filepath.Join(root, n))
		if !os.IsNotExist(e) {
			return errors.New("A native snapshot catalogue uses the old or new name. Resolve it before renaming.")
		}
	}
	names, e := c.Call(ctx, "--readonly", "snapshot-list", v.UUID, "--name")
	if e != nil || strings.TrimSpace(string(names)) != "" {
		return errors.New("Rename requires a VM without native or libvirt snapshots.")
	}
	names, e = c.Call(ctx, "--readonly", "list", "--all", "--name")
	if e != nil {
		return e
	}
	for _, existing := range strings.Split(string(names), "\n") {
		if existing == name {
			return errors.New("Another VM already uses this name.")
		}
	}
	return nil
}
