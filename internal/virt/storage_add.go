// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func storageAddition(kind string) bool {
	return kind == "controller.add" || kind == "disk.create" || kind == "disk.connect" || kind == "media.add"
}
func memoryLimitsMiB() (int64, int64) {
	raw, _ := os.ReadFile("/proc/meminfo")
	var total, available int64
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		n, e := strconv.ParseInt(fields[1], 10, 64)
		if e != nil || n < 0 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = n / 1024
		case "MemAvailable:":
			available = n / 1024
		}
	}
	return total, available
}

func additionXML(d model.Definition, ch model.Change) (string, error) {
	key, pos, _ := strings.Cut(ch.Extra, "/")
	for _, ctrl := range d.Controllers {
		if ctrl.ID != key || !slices.Contains(ctrl.Free, pos) {
			continue
		}
		bus, prefix := ctrl.Bus, "sd"
		drive := "disk"
		readonly := ""
		format := ch.Format
		if ch.Kind == "media.add" {
			drive = "cdrom"
			readonly = "<readonly/>"
			format = "raw"
		}
		address := ""
		switch bus {
		case "pci":
			if drive == "cdrom" {
				continue
			}
			bus = "virtio"
			prefix = "vd"
			address = fmt.Sprintf(`<address type="pci" domain="0x0000" bus="0x%s" slot="0x%s" function="0x0"/>`, pos[5:7], pos[8:10])
		case "ide", "sata", "scsi":
			_, idx, _ := strings.Cut(ctrl.ID, ":")
			p := strings.Split(pos, ":")
			if len(p) != 3 {
				continue
			}
			if bus == "ide" {
				prefix = "hd"
			}
			address = fmt.Sprintf(`<address type="drive" controller="%s" bus="%s" target="%s" unit="%s"/>`, idx, p[0], p[1], p[2])
		default:
			continue
		}
		if !slices.Contains(d.StorageTargets[prefix], ch.Target) {
			return "", errors.New("The selected device target is already used or incompatible with this bus.")
		}
		var source bytes.Buffer
		if ch.Value != "" {
			source.WriteString(`<source file="`)
			if e := xml.EscapeText(&source, []byte(ch.Value)); e != nil {
				return "", e
			}
			source.WriteString(`"/>`)
		}
		if format != "raw" && format != "qcow2" {
			return "", errors.New("Unsupported image format.")
		}
		return fmt.Sprintf(`<disk type="file" device="%s"><driver name="qemu" type="%s"/>%s<target dev="%s" bus="%s"/>%s%s</disk>`, drive, format, source.String(), ch.Target, bus, readonly, address), nil
	}
	return "", errors.New("The selected controller or port is unavailable.")
}

// Pin the verified parent mount before opening the new file with openat.
// A disappearing mount must never redirect image creation onto the RAM root.
func imageParent(path string) (*os.File, string, error) {
	if e := referencePath(path); e != nil {
		return nil, "", e
	}
	dir := filepath.Dir(path)
	mounts, e := storage.SystemMounts()
	if e != nil {
		return nil, "", e
	}
	mount, e := storage.VerifyPool(dir, mounts)
	if e != nil {
		return nil, "", e
	}
	if mount.Root != "/" {
		return nil, "", errors.New("An unaliased pool mount is required.")
	}
	f, e := os.OpenFile(dir, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if e != nil {
		return nil, "", e
	}
	st, e := f.Stat()
	fdinfo, fe := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if e != nil || fe != nil || !strings.Contains("\n"+string(fdinfo), "\nmnt_id:\t"+mount.ID+"\n") {
		f.Close()
		return nil, "", errors.New("Pool mount identity changed.")
	}
	s := st.Sys().(*syscall.Stat_t)
	return f, model.Revision(mount.ID, mount.Device, mount.Path, mount.FS, fmt.Sprint(s.Dev), fmt.Sprint(s.Ino)), nil
}
func newImageRoom(dir *os.File, mib int64) error {
	if mib < 1 || mib > 64<<20 {
		return errors.New("Use a disk capacity between 1 MiB and 64 TiB.")
	}
	var st unix.Statfs_t
	if e := unix.Fstatfs(int(dir.Fd()), &st); e != nil {
		return e
	}
	if uint64(st.Bavail)*uint64(st.Bsize) < (uint64(mib)+16)<<20 {
		return errors.New("Insufficient free pool space for this disk and image metadata.")
	}
	return nil
}
func (c *Client) reviewStorageAddition(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	if ch.Kind == "controller.add" {
		return c.reviewController(ctx, ch, id)
	}
	p := model.Plan{ID: id, Change: ch, Before: map[string]string{}, Expires: time.Now().UTC().Add(2 * time.Minute)}
	if !storageAddition(ch.Kind) || !ValidUUID(ch.VMID) || len(ch.Extra) > 100 || ch.AccessVLAN != 0 || ch.NetworkType != "" ||
		(ch.Mode != "config" && ch.Mode != "both") || (ch.Mode == "both" && (ch.Kind != "disk.create" || !strings.HasPrefix(ch.Extra, "pci:"))) {
		return p, errors.New("Unsupported storage application mode.")
	}
	if ch.Kind != "disk.create" && ch.CapacityMiB != 0 || ch.Kind == "media.add" && ch.Format != "" {
		return p, errors.New("Invalid device parameters.")
	}
	vm, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if vm.State != "running" && vm.State != "shut off" {
		return p, errors.New("The VM must be running or fully stopped.")
	}
	if e = c.NoManagedSave(ctx, vm.UUID); e != nil {
		return p, e
	}
	spec, e := additionXML(vm.Saved, ch)
	if e != nil {
		return p, e
	}
	p.Before["savedRevision"] = model.Revision(vm.SavedXML)
	p.Resources = []string{"vm:" + vm.UUID}
	if ch.Mode == "both" {
		_, pos, _ := strings.Cut(ch.Extra, "/")
		if vm.Active == nil || !slices.Contains(vm.Active.DiskHotplugSlots, pos) || !slices.Contains(vm.Saved.DiskHotplugSlots, pos) || !diskTarget.MatchString(ch.Target) {
			return p, errors.New("A common hotplug-capable VirtIO slot and secondary target are required.")
		}
		if _, e = additionXML(*vm.Active, ch); e != nil {
			return p, e
		}
		p.Before["instance"], e = c.liveID(ctx, ch.VMID)
		if e != nil {
			return p, e
		}
		p.Before["boot"], e = c.hostBootID()
		if e != nil {
			return p, e
		}
	}
	if ch.Value != "" {
		if e = referencePath(ch.Value); e != nil {
			return p, e
		}
		p.Resources = append(p.Resources, "disk:"+ch.Value)
	}
	switch ch.Kind {
	case "disk.create":
		ext := strings.ToLower(filepath.Ext(ch.Value))
		if (ch.Format == "raw" && ext != ".raw" && ext != ".img") || (ch.Format == "qcow2" && ext != ".qcow2") {
			return p, errors.New("Use a matching .raw, .img or .qcow2 filename.")
		}
		dir, identity, e := imageParent(ch.Value)
		if e != nil {
			return p, e
		}
		defer dir.Close()
		if e = newImageRoom(dir, ch.CapacityMiB); e != nil {
			return p, e
		}
		if _, e = os.Lstat(ch.Value); !os.IsNotExist(e) {
			return p, errors.New("A new disk requires an unused filename.")
		}
		if e = c.diskOwnership(ctx, ch); e != nil {
			return p, e
		}
		p.Before["identity"] = identity
	case "disk.connect":
		independent := ch
		independent.VMID = ""
		independent.Target = ""
		if e := c.diskOwnership(ctx, independent); e != nil {
			return p, e
		}
		identity, e := imageFileIdentity(ch.Value)
		if e != nil {
			return p, e
		}
		info, e := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", ch.Value)
		if e != nil {
			return p, e
		}
		if e = validateImageInfo(info, ch.Format); e != nil {
			return p, e
		}
		p.Before["identity"] = identity
	case "media.add":
		if ch.Value != "" {
			stamp, e := mediaIdentity(ch.Value)
			if e != nil {
				return p, e
			}
			p.Before["identity"] = stamp.Identity + stamp.CTime
		}
	}
	p.Summary = ch.Kind
	p.Revision = model.Revision(p.Before["savedRevision"], vm.State, spec, p.Before["identity"], p.Before["boot"], p.Before["instance"])
	return p, nil
}

func createImage(ctx context.Context, p model.Plan) (os.FileInfo, error) {
	ch := p.Change
	dir, identity, e := imageParent(ch.Value)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	if identity != p.Before["identity"] {
		return nil, errors.New("Image directory changed after review.")
	}
	if e = newImageRoom(dir, ch.CapacityMiB); e != nil {
		return nil, e
	}
	fd, e := unix.Openat(int(dir.Fd()), filepath.Base(ch.Value), unix.O_CREAT|unix.O_EXCL|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), ch.Value)
	defer f.Close()
	if ch.Format == "raw" {
		e = f.Truncate(ch.CapacityMiB << 20)
	} else {
		timed, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		cmd := exec.CommandContext(timed, "/usr/bin/qemu-img", "create", "-q", "-f", "qcow2", "/proc/self/fd/3", strconv.FormatInt(ch.CapacityMiB<<20, 10))
		cmd.ExtraFiles = []*os.File{f}
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		e = cmd.Run()
	}
	if e != nil {
		return nil, e
	}
	if e = f.Sync(); e != nil {
		return nil, e
	}
	if e = dir.Sync(); e != nil {
		return nil, e
	}
	return f.Stat()
}

func (c *Client) runStorageAddition(ctx context.Context, p model.Plan, mark func(string) error) (string, string, error) {
	ch := p.Change
	if ch.Kind == "controller.add" {
		return c.runController(ctx, p, mark)
	}
	fresh, e := c.reviewStorageAddition(ctx, ch, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("Storage review changed.")
	}
	var created os.FileInfo
	if ch.Kind == "disk.create" {
		if e = mark("create_disk_file"); e != nil {
			return "", "", e
		}
		created, e = createImage(ctx, p)
		if e != nil {
			return "", "", e
		}
	}
	scopes := []string{"config"}
	if ch.Mode == "both" {
		scopes = []string{"live", "config"}
	}
	for _, scope := range scopes {
		if e = mark("attach_storage_" + scope); e != nil {
			return "", "", e
		}
		if ch.Mode == "both" {
			boot, e := c.hostBootID()
			if e != nil || boot != p.Before["boot"] {
				return "", "", errors.New("Host boot changed.")
			}
			live, e := c.liveID(ctx, ch.VMID)
			if e != nil || live != p.Before["instance"] {
				return "", "", errors.New("Running VM changed.")
			}
		}
		if e = c.NoManagedSave(ctx, ch.VMID); e != nil {
			return "", "", e
		}
		if ch.Kind == "media.add" && ch.Value != "" {
			stamp, e := mediaIdentity(ch.Value)
			if e != nil || stamp.Identity+stamp.CTime != p.Before["identity"] {
				return "", "", errors.New("ISO changed after review.")
			}
		}
		if created != nil || ch.Kind == "disk.connect" {
			ownership := ch
			if scope != "config" || ch.Mode != "both" {
				ownership.VMID = ""
				ownership.Target = ""
			}
			if e = c.diskOwnership(ctx, ownership); e != nil {
				return "", "", e
			}
			identity, e := imageFileIdentity(ch.Value)
			if e != nil {
				return "", "", e
			}
			if created != nil {
				now, e := os.Lstat(ch.Value)
				if e != nil || !os.SameFile(created, now) {
					return "", "", errors.New("New disk identity changed.")
				}
			} else if identity != p.Before["identity"] {
				return "", "", errors.New("Image identity changed.")
			}
			if ch.Mode != "both" || scope == "live" {
				raw, e := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", ch.Value)
				if e != nil {
					return "", "", e
				}
				size, e := standaloneImageSize(raw, ch.Format)
				if e != nil || created != nil && size != ch.CapacityMiB<<20 {
					return "", "", errors.New("Image format or capacity changed.")
				}
			}
		}
		d, raw, e := c.deviceDefinition(ctx, ch.VMID, "config")
		if e != nil || model.Revision(raw) != p.Before["savedRevision"] {
			return "", "", errors.New("Saved VM definition changed.")
		}
		domain := ch.VMID
		if scope == "live" {
			domain = p.Before["instance"]
			d, _, e = c.deviceDefinition(ctx, ch.VMID, scope)
			if e != nil {
				return "", "", e
			}
		}
		spec, e := additionXML(d, ch)
		if e != nil {
			return "", "", e
		}
		r, ok := c.Runner.(InputRunner)
		if !ok {
			return "", "", errors.New("Device input transport unavailable.")
		}
		if _, e = r.RunInput(ctx, "virsh", []byte(spec), "--connect", "qemu:///system", "--quiet", "attach-device", domain, "/dev/stdin", "--"+scope); e != nil {
			return "", "", e
		}
		d, _, e = c.deviceDefinition(ctx, ch.VMID, scope)
		if e != nil || !additionPresent(d, ch) {
			return "", "", errors.New("Device attachment could not be verified.")
		}
	}
	if ch.Mode == "both" {
		instance, e := c.liveID(ctx, ch.VMID)
		if e != nil || instance != p.Before["instance"] {
			return "", "", errors.New("Running instance changed during attachment.")
		}
		live, _, e := c.deviceDefinition(ctx, ch.VMID, "live")
		if e != nil || !additionPresent(live, ch) {
			return "", "", errors.New("Active disk changed before saved verification.")
		}
	}
	return "STORAGE_DEVICE_VERIFIED", "The device and controller address were verified.", nil
}
func additionPresent(d model.Definition, ch model.Change) bool {
	key, pos, _ := strings.Cut(ch.Extra, "/")
	if ch.Kind == "media.add" {
		for _, dev := range d.Optical {
			if dev.Target == ch.Target {
				return dev.Controller == key && dev.Position == pos && dev.Source == ch.Value && dev.Supported
			}
		}
	} else {
		for _, dev := range d.Disks {
			if dev.Target == ch.Target {
				return dev.Controller == key && dev.Position == pos && dev.Source == ch.Value && dev.Format == ch.Format && !dev.ReadOnly && !dev.Backing
			}
		}
	}
	return false
}
func (c *Client) inspectStorageAddition(ctx context.Context, p model.Plan) (map[string]any, error) {
	vm, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return nil, e
	}
	if p.Change.Kind == "controller.add" {
		return map[string]any{"savedControllerPresent": controllerPresent(vm.Saved, p.Change)}, nil
	}
	result := map[string]any{"savedAttached": additionPresent(vm.Saved, p.Change), "requestedPath": p.Change.Value, "controllerPort": p.Change.Extra}
	if vm.Active != nil {
		result["liveAttached"] = additionPresent(*vm.Active, p.Change)
	}
	if p.Change.Kind == "disk.create" {
		_, err := os.Lstat(p.Change.Value)
		result["filePresent"] = err == nil
	}
	return result, nil
}
