// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func (c *Client) ExclusiveDisk(ctx context.Context, id string, d model.Disk) error {
	real, e := filepath.EvalSymlinks(d.Source)
	if e != nil {
		return e
	}
	if !storage.Within(real, "/mnt") || storage.Within(real, "/mnt/disks") {
		return errors.New("disk must reside on managed data storage")
	}
	st, e := os.Stat(real)
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return errors.New("disk is not a regular file")
	}
	if stat, ok := st.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
		return errors.New("hard-linked disks cannot be resized")
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return e
	}
	mount, e := storage.Match(real, mounts)
	if e != nil {
		return e
	}
	parts := strings.Split(strings.TrimPrefix(mount.Path, "/"), "/")
	managed := len(parts) == 2 && parts[0] == "mnt"
	local := mount.FS == "xfs" || mount.FS == "btrfs" || mount.FS == "zfs"
	share := (mount.Path == "/mnt/user" || mount.Path == "/mnt/user0") && mount.FS == "fuse.shfs"
	if !managed && mount.FS == "zfs" {
		// Native child datasets have their own mounts. Verify all ancestors and
		// kernel dataset sources, without relaxing journal/destination policies.
		if _, err := validateImageFile(real, real, st, mounts); err == nil {
			managed = true
		}
	}
	if !managed || (!local && !share) || strings.Contains(","+mount.Options+",", ",ro,") {
		return errors.New("disk storage is unavailable or unsupported")
	}
	for _, m := range mounts {
		if m.Path == "/boot" && m.Device == mount.Device {
			return errors.New("boot storage cannot contain managed disks")
		}
	}
	b, e := c.Call(ctx, "list", "--all", "--uuid")
	if e != nil {
		return e
	}
	for _, other := range strings.Fields(string(b)) {

		v, e := c.VM(ctx, other)
		if e != nil {
			return errors.New("exclusive disk ownership could not be established")
		}
		defs := []model.Definition{v.Saved}
		if v.Active != nil {
			defs = append(defs, *v.Active)
		}
		for _, def := range defs {
			for _, disk := range def.Disks {
				if strings.EqualFold(other, id) && disk.Target == d.Target && disk.Source == d.Source {
					continue
				}
				// An inactive QCOW2 disk may hide a backing chain. Never infer independence.
				if !disk.ChainKnown && disk.Format != "raw" {
					return errors.New("another disk has an unresolved backing chain; exclusive ownership cannot be established")
				}
				paths := append([]string{disk.Source}, disk.BackingFiles...)
				for _, path := range paths {
					if path == "" {
						continue
					}
					if !filepath.IsAbs(path) {
						return errors.New("relative backing paths require chain reconciliation")
					}
					otherStat, err := os.Stat(path)
					if err != nil {
						return errors.New("a referenced disk cannot be inspected for shared ownership")
					}
					if sameManagedPath(real, path, mounts) || os.SameFile(st, otherStat) {
						return errors.New("another disk or VM references the same underlying file")
					}
				}
			}
		}
	}
	return nil
}

// User shares and direct pool/array paths can name one file with different st_dev
// values. Treat a matching share-relative path as shared; ambiguity is read-only.
func sameManagedPath(a, b string, mounts []storage.Mount) bool {
	if a == b {
		return true
	}
	ma, ea := storage.Match(a, mounts)
	mb, eb := storage.Match(b, mounts)
	if ea != nil || eb != nil {
		return false
	}
	share := func(m storage.Mount) bool { return m.Path == "/mnt/user" || m.Path == "/mnt/user0" }
	if !share(ma) && !share(mb) {
		return false
	}
	if !strings.HasPrefix(ma.Path, "/mnt/") || !strings.HasPrefix(mb.Path, "/mnt/") {
		return false
	}
	ra, _ := filepath.Rel(ma.Path, a)
	rb, _ := filepath.Rel(mb.Path, b)
	return ra == rb
}
