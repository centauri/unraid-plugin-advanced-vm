// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type offlineImage struct {
	path, identity, generation, fileKey string
	size                                int64
}

func offlineGrowth(ch model.Change) bool {
	return ch.Kind == "disk.grow" && ch.Mode == "offline"
}

// Bind the review to the inode and mounted storage. The generation also detects
// in-place changes before submission, but naturally changes after resizing.
func offlineImageIdentity(source string, f *os.File) (offlineImage, error) {
	var out offlineImage
	mounts, err := storage.SystemMounts()
	if err != nil {
		return out, err
	}
	real, err := filepath.EvalSymlinks(source)
	if err != nil {
		return out, err
	}
	if err = nativeExclusiveAlias(source, real); err != nil {
		return out, err
	}
	mount, err := storage.Match(real, mounts)
	if err != nil || !backupDataMount(real, mount, mounts) || mount.FS == "fuse.shfs" || strings.Contains(","+mount.Options+",", ",ro,") {
		return out, errors.New("offline growth requires a writable direct local filesystem or an exclusive share")
	}
	if mount.FS == "zfs" {
		// Native Unraid mounts one ZFS dataset per share. Validate its source
		// as well as its visible mountpoint before admitting a write.
		dataset, e := storage.MountSource(mount)
		if e != nil || dataset != strings.TrimPrefix(mount.Path, "/mnt/") {
			return out, errors.New("ZFS mount does not match the reviewed dataset")
		}
	}
	for _, m := range mounts {
		if m.Path == "/boot" && m.Device == mount.Device {
			return out, errors.New("boot-device storage is forbidden")
		}
	}
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	now, err := os.Lstat(real)
	if err != nil || !os.SameFile(st, now) || !st.Mode().IsRegular() || st.Size() <= 0 {
		return out, errors.New("disk file identity changed")
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return out, errors.New("hard-linked disks cannot be resized")
	}
	out.fileKey = fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	out.path = real
	out.identity = model.Revision(real, out.fileKey, mount.ID, mount.Device, mount.Path, mount.Root, mount.FS, mount.Options)
	out.generation = backupCTime(stat)
	return out, nil
}

// The child inherits the reviewed inode. A rename or daemon exit cannot redirect
// the operation to a different file at the original path.
const growFD = "/proc/self/fd/3"

func (c *Client) pinnedImageCommand(ctx context.Context, f *os.File, args ...string) ([]byte, error) {
	runner, ok := c.Runner.(interface {
		RunImageFile(context.Context, *os.File, ...string) ([]byte, error)
	})
	if !ok {
		return nil, errors.New("pinned image access unavailable")
	}
	return runner.RunImageFile(ctx, f, args...)
}

func nativeDiskLockPolicy(raw string) error {
	dec := xml.NewDecoder(strings.NewReader(raw))
	for {
		token, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		elem, ok := token.(xml.StartElement)
		if ok && elem.Name.Space == "http://libvirt.org/schemas/domain/qemu/1.0" && (elem.Name.Local == "commandline" || elem.Name.Local == "override") {
			return errors.New("custom QEMU arguments or device overrides prevent verifying native image locking")
		}
	}
}

func (c *Client) inspectOfflineImage(ctx context.Context, v model.VM, target string, f *os.File) (offlineImage, error) {
	var out offlineImage
	if v.State != "shut off" || v.Active != nil {
		return out, errors.New("offline disk growth requires a fully stopped VM")
	}
	disk, err := findDisk(v.Saved, target)
	if err != nil || !disk.OfflineGrow {
		return out, errors.New("select a standalone writable RAW or QCOW2 file disk")
	}
	if err = c.NoManagedSave(ctx, v.UUID); err != nil {
		return out, err
	}
	out, err = offlineImageIdentity(disk.Source, f)
	if err != nil {
		return out, err
	}
	ref := model.Change{Kind: "disk.grow", VMID: v.UUID, Target: target, Format: disk.Format, Value: disk.Source}
	if err = c.diskOwnership(ctx, ref); err != nil {
		return out, err
	}
	raw, err := c.pinnedImageCommand(ctx, f, "info", "--output=json", growFD)
	if err != nil {
		return out, errors.New("disk is busy or offline image inspection failed")
	}
	size, err := standaloneImageSize(raw, disk.Format)
	if err != nil {
		return out, err
	}
	current, err := offlineImageIdentity(disk.Source, f)
	if err != nil || current != out {
		return out, errors.New("disk changed during offline inspection")
	}
	currentVM, err := c.VM(ctx, v.UUID)
	if err != nil || currentVM.State != "shut off" || currentVM.Revision != v.Revision {
		return out, errors.New("VM changed during offline inspection")
	}
	out.size = size
	return out, nil
}

func openOfflineDisk(v model.VM, target string) (model.Disk, *os.File, error) {
	d, err := findDisk(v.Saved, target)
	if err != nil || v.State != "shut off" || !d.OfflineGrow || referencePath(d.Source) != nil {
		return d, nil, errors.New("select an eligible disk on a fully stopped VM")
	}
	f, err := os.OpenFile(d.Source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	return d, f, err
}

func (c *Client) reviewOfflineGrowth(ctx context.Context, v model.VM, p model.Plan) (model.Plan, error) {
	ch := p.Change
	size, err := integer(ch.Value, 512, 1<<60)
	if err != nil || size%512 != 0 || ch.Format != "" || ch.Extra != "" {
		return p, errors.New("enter a positive total capacity in whole 512-byte sectors")
	}
	help, err := c.Runner.Run(ctx, "qemu-img", "resize", "--help")
	if err != nil || !strings.Contains(string(help), "--shrink") {
		return p, errors.New("qemu-img grow-only resize support is unavailable")
	}
	disk, f, err := openOfflineDisk(v, ch.Target)
	if err != nil {
		return p, err
	}
	defer f.Close()
	image, err := c.inspectOfflineImage(ctx, v, ch.Target, f)
	if err != nil {
		return p, err
	}
	if size <= image.size {
		return p, errors.New("disk growth must increase capacity; shrinking is forbidden")
	}
	old := strconv.FormatInt(image.size, 10)
	p.Revision = v.Revision
	p.Summary = ch.Kind
	p.Before = map[string]string{"source": disk.Source, "format": disk.Format, "fileIdentity": image.identity, "generation": image.generation, "capacity": old}
	p.BeforeScopes = map[string]model.ScopeValue{"offline": {Value: old}}
	p.Resources = []string{"vm:" + ch.VMID, "disk:" + disk.Source, "file:" + image.fileKey}
	return p, nil
}

func (c *Client) offlineGrowPlan(ctx context.Context, p model.Plan, apply bool) (bool, error) {
	v, err := c.VM(ctx, p.Change.VMID)
	if err != nil || v.Revision != p.Revision {
		return false, errors.New("VM configuration changed after review")
	}
	disk, f, err := openOfflineDisk(v, p.Change.Target)
	if err != nil {
		return false, err
	}
	defer f.Close()
	image, err := c.inspectOfflineImage(ctx, v, p.Change.Target, f)
	if err != nil {
		return false, err
	}
	if image.identity != p.Before["fileIdentity"] || disk.Source != p.Before["source"] || disk.Format != p.Before["format"] {
		return false, errors.New("reviewed disk identity changed")
	}
	size, err := integer(p.Change.Value, 512, 1<<60)
	if err != nil || size%512 != 0 {
		return false, errors.New("invalid reviewed capacity")
	}
	if !apply {
		return image.size == size, nil
	}
	if image.generation != p.Before["generation"] || strconv.FormatInt(image.size, 10) != p.Before["capacity"] || size <= image.size {
		return false, errors.New("disk changed after review; request a new preview")
	}
	// QEMU takes its image permissions before it reads the current capacity.
	// An absolute size without --shrink cannot truncate a concurrently grown disk.
	opts := "driver=" + disk.Format + ",file.driver=file,file.locking=on,file.filename=" + growFD
	if _, err = c.pinnedImageCommand(ctx, f, "resize", "--image-opts", opts, p.Change.Value); err != nil {
		return false, errors.New("locked offline resize did not complete; inspect the disk before retrying")
	}
	return true, f.Sync()
}

// Admit only Unraid's native exclusive-share directory alias, never arbitrary file symlinks.
func nativeExclusiveAlias(source, real string) error {
	if !filepath.IsAbs(source) || filepath.Clean(source) != source {
		return errors.New("disk paths must be absolute and clean")
	}
	if real != source {
		parts := strings.Split(strings.TrimPrefix(source, "/mnt/user/"), "/")
		if !strings.HasPrefix(source, "/mnt/user/") || len(parts) < 2 {
			return errors.New("only native exclusive share aliases are supported")
		}
		share, err := os.Readlink("/mnt/user/" + parts[0])
		if !filepath.IsAbs(share) {
			share = filepath.Join("/mnt/user", share)
		}
		roots := strings.Split(strings.TrimPrefix(share, "/"), "/")
		if err != nil || !filepath.IsAbs(share) || len(roots) != 3 || roots[0] != "mnt" || roots[2] != parts[0] || filepath.Join(share, filepath.Join(parts[1:]...)) != real {
			return errors.New("disk source is not a matching exclusive share alias")
		}
	}
	return nil
}
