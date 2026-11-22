// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

var backupTarget = regexp.MustCompile(`^(hd|sd|vd)[a-z]{1,3}$`)

type BackupDisk struct {
	Target, Path, Format string
	Bytes                int64
}
type BackupFile struct {
	Path, Role, Identity string
	Bytes                int64
}
type BackupCapture struct {
	VMID, Name, XML, VMRevision, Revision string
	Disks                                 []BackupDisk
	Files                                 []BackupFile
}

// BackupDefinition rejects dependencies the stopped-full writer cannot capture.
// Original XML bytes remain authoritative; this parser never rewrites a domain.
func BackupDefinition(raw string) (XMLDomain, string, string, error) {
	x, _, e := Parse(raw)
	if e != nil {
		return x, "", "", e
	}
	return backupDefinition(raw, x)
}

func backupDefinition(raw string, x XMLDomain) (XMLDomain, string, string, error) {
	fail := func(reason string) (XMLDomain, string, string, error) {
		return x, "", "", errors.New("unsupported backup dependency: " + reason)
	}
	dec := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	allowedDevices := map[string]bool{"emulator": true, "disk": true, "controller": true, "interface": true, "input": true, "graphics": true, "video": true, "audio": true, "sound": true, "channel": true, "serial": true, "console": true, "memballoon": true, "rng": true, "tpm": true, "watchdog": true, "panic": true}
	for {
		t, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail("invalid XML")
		}
		switch n := t.(type) {
		case xml.StartElement:
			metadata := len(stack) > 1 && stack[1] == "metadata"
			if len(stack) > 1 && stack[1] == "memoryBacking" && n.Name.Local != "nosharepages" {
				return fail("memory backing")
			}
			if n.Name.Space != "" && !metadata {
				return fail("executable XML namespace")
			}
			if len(stack) == 2 && stack[1] == "devices" && !allowedDevices[n.Name.Local] {
				return fail("device type " + n.Name.Local)
			}
			if !metadata {
				if n.Name.Local == "acpi" && len(stack) > 0 && stack[len(stack)-1] == "os" {
					return fail("external ACPI table")
				}
				switch n.Name.Local {
				case "auth", "secret", "encryption", "hostdev", "filesystem", "shmem", "launchSecurity", "sysinfo", "kernel", "initrd", "dtb":
					return fail("external state element " + n.Name.Local)
				}
				if n.Name.Local == "interface" {
					for _, a := range n.Attr {
						if a.Name.Local == "type" && a.Value != "bridge" && a.Value != "network" && a.Value != "direct" {
							return fail("network interface type")
						}
					}
				}
			}
			stack = append(stack, n.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	devices, e := domainDevices(raw)
	if e != nil {
		return fail("device XML")
	}
	targets := map[string]bool{}
	disks := 0
	for _, device := range devices {
		if device.node.XMLName.Local == "disk" && !backupDiskShape(device.data) {
			return fail("disk extension")
		}
	}
	for _, d := range x.Devices.Disks {
		if d.Source.File == "" && (d.Device == "cdrom" || d.Device == "floppy") {
			continue
		}
		if d.Device != "disk" || d.Type != "file" || d.ReadOnly != nil || d.Shareable != nil || !backupTarget.MatchString(d.Target.Dev) || targets[d.Target.Dev] || (d.Driver.Type != "raw" && d.Driver.Type != "qcow2") {
			return fail("disk type, target or sharing")
		}
		targets[d.Target.Dev] = true
		disks++
	}
	if disks == 0 || disks > 32 {
		return fail("disk count")
	}
	var osData struct {
		OS struct {
			Loader []struct {
				ReadOnly string `xml:"readonly,attr"`
				Type     string `xml:"type,attr"`
				Format   string `xml:"format,attr"`
				Path     string `xml:",chardata"`
			} `xml:"loader"`
			NVRAM []struct {
				Format   string                       `xml:"format,attr"`
				Type     string                       `xml:"type,attr"`
				Path     string                       `xml:",chardata"`
				Children []struct{ XMLName xml.Name } `xml:",any"`
			} `xml:"nvram"`
		} `xml:"os"`
	}
	if xml.Unmarshal([]byte(raw), &osData) != nil || len(osData.OS.Loader) > 1 || len(osData.OS.NVRAM) > 1 {
		return fail("firmware structure")
	}
	loader, nvram := "", ""
	if len(osData.OS.Loader) > 0 {
		l := osData.OS.Loader[0]
		if l.ReadOnly != "yes" || l.Type != "pflash" || (l.Format != "" && l.Format != "raw") || len(osData.OS.NVRAM) != 1 {
			return fail("firmware loader")
		}
		n := osData.OS.NVRAM[0]
		if (n.Format != "" && n.Format != "raw") || (n.Type != "" && n.Type != "file") || len(n.Children) > 0 {
			return fail("NVRAM format")
		}
		loader = strings.TrimSpace(l.Path)
		nvram = strings.TrimSpace(n.Path)
		if (!storage.Within(loader, "/usr/share/qemu") && !storage.Within(loader, "/mnt")) || (!storage.Within(nvram, "/etc/libvirt/qemu/nvram") && !storage.Within(nvram, "/mnt")) {
			return fail("firmware paths")
		}
	} else if len(osData.OS.NVRAM) > 0 {
		return fail("NVRAM without loader")
	}
	tpm, e := SoftwareTPM(raw)
	if e != nil {
		return fail(e.Error())
	}
	if tpm != nil && (loader == "" || nvram == "") {
		return fail("software TPM backup requires explicit UEFI flash and NVRAM")
	}
	if tpm != nil {
		if _, err := isolatedTPMDevices(raw); err != nil {
			return fail(err.Error())
		}
	}
	return x, loader, nvram, nil
}

func backupFile(path, role string, mounts []storage.Mount) (BackupFile, error) {
	f := BackupFile{Path: path, Role: role}
	if referencePath(path) != nil {
		return f, errors.New("backup source path is invalid")
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return f, e
	}
	if real != path {
		// Unraid exclusive shares may be symlinks to a direct pool. Admit only
		// the identical share-relative path; retain the resolved identity in the seal.
		if role != "disk" || (!storage.Within(path, "/mnt/user") && !storage.Within(path, "/mnt/user0")) || !backupSamePath(path, real, mounts) {
			return f, errors.New("backup source symlink is not a matching managed share alias")
		}

	}
	st, e := os.Lstat(real)
	if e != nil {
		return f, e
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Size() <= 0 || stat.Nlink != 1 {
		return f, errors.New("backup source must be a nonempty regular file without hard links")
	}
	mount, e := storage.Match(real, mounts)
	firmwareMounts := ""
	if role == "firmware" && storage.Within(real, "/usr/share/qemu") {
		// overlayfs can expose a lower file's st_dev. Fingerprint the complete
		// visible /usr mount stack instead of guessing a single layer by device.
		if !storage.Within(real, "/usr/share/qemu") {
			return f, errors.New("unsupported firmware path")
		}
		layers := []storage.Mount{}
		for _, m := range mounts {
			if storage.Within(real, m.Path) {
				layers = append(layers, m)
			}
		}
		if len(layers) == 0 {
			return f, errors.New("firmware mount unavailable")
		}
		encoded, _ := json.Marshal(layers)
		firmwareMounts = string(encoded)
		e = nil
	}
	if e != nil {
		return f, fmt.Errorf("%s source mount unavailable: %w", role, e)
	}
	for _, m := range mounts {
		if m.Path == "/boot" && m.Device == mount.Device {
			return f, errors.New("boot-device backup sources are unsupported")
		}
	}
	if role == "disk" {
		if !backupDataMount(real, mount, mounts) {
			return f, errors.New("backup disk is not on supported managed storage")
		}
	} else if role != "nvram" && role != "firmware" && role != "tpm" {
		return f, errors.New("unsupported backup file role")
	}
	if role != "disk" && storage.Within(real, "/mnt") && !backupDataMount(real, mount, mounts) {
		return f, errors.New("firmware state is not on supported managed storage")
	}
	if role != "disk" && st.Size() > 64<<20 {
		return f, errors.New("firmware state exceeds backup size limit")
	}
	f.Bytes = st.Size()
	f.Identity = model.Revision(fmt.Sprintf("%d:%d:%d:%d:%d:%d:%s", stat.Dev, stat.Ino, stat.Uid, st.Mode(), st.Size(), st.ModTime().UnixNano(), backupCTime(stat)), mount.ID, mount.Device, mount.Root, mount.Path, mount.FS, mount.Options, real, firmwareMounts)
	return f, nil
}

func (c *Client) CaptureStopped(ctx context.Context, id string) (BackupCapture, error) {
	out := BackupCapture{}
	v, e := c.VM(ctx, id)
	if e != nil {
		return out, e
	}
	if v.State != "shut off" || v.Active != nil {
		return out, errors.New("the VM must already be fully stopped; this workflow never shuts it down")
	}
	if e = c.NoManagedSave(ctx, id); e != nil {
		return out, e
	}
	x, loader, nvram, e := BackupDefinition(v.SavedXML)
	if e != nil {
		return out, e
	}
	env := c.referenceEnvironment()
	mounts, e := env.mounts()
	if e != nil {
		return out, e
	}
	ownership, e := c.captureOwnership(ctx, env.catalogue, false, "backup")
	if e != nil {
		return out, e
	}
	files := map[string]BackupFile{}
	add := func(path, role string) error {
		f, e := backupFile(path, role, mounts)
		if e != nil {
			return e
		}
		if old, ok := files[path]; ok && (old.Identity != f.Identity || old.Role != role) {
			return errors.New("backup source changed during inspection")
		}
		files[path] = f
		return nil
	}
	for _, d := range x.Devices.Disks {
		if d.Device != "disk" {
			continue
		}
		top := BackupDisk{Target: d.Target.Dev, Path: d.Source.File, Format: d.Driver.Type}
		path, format := top.Path, top.Format
		seen := map[string]bool{}
		for {
			if seen[path] || len(seen) >= 64 {
				return out, errors.New("backup backing chain is cyclic or too deep")
			}
			seen[path] = true
			if e = add(path, "disk"); e != nil {
				return out, e
			}
			// Never query images used by another active or saved VM. Own historical
			// checkpoints may refer to these sources; no source is ever modified.
			for _, ref := range ownership.refs {
				refs := append([]imageReference{ref}, ref.Layers...)
				for _, r := range refs {
					if backupSamePath(path, r.Path, mounts) && (ref.Active || (ref.Owner != "" && !strings.EqualFold(ref.Owner, id))) {
						return out, errors.New("backup source is shared with another VM or is active")
					}
				}
			}
			raw, e := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", "-f", format, path)
			if e != nil {
				return out, e
			}
			parsed, e := parseReferencedImage(raw, path)
			if e != nil || parsed.format != format {
				return out, errors.New("unsupported backup image metadata")
			}
			var size struct {
				Bytes int64 `json:"virtual-size"`
			}
			if json.Unmarshal(raw, &size) != nil || size.Bytes <= 0 || size.Bytes > 1<<50 {
				return out, errors.New("invalid backup image size")
			}
			if path == top.Path {
				top.Bytes = size.Bytes
			}
			if e = add(path, "disk"); e != nil {
				return out, e
			}
			if len(parsed.backing) == 0 {
				break
			}
			path, format = parsed.backing[0].Path, parsed.backing[0].Format
			if format != "raw" && format != "qcow2" {
				return out, errors.New("backing image format must be explicit")
			}
		}
		out.Disks = append(out.Disks, top)
	}
	statePaths := map[string]string{"firmware": loader, "nvram": nvram}
	tpm, e := SoftwareTPM(v.SavedXML)
	if e != nil {
		return out, e
	}
	if tpm != nil {
		secure, err := c.Call(ctx, "dumpxml", id, "--inactive", "--security-info")
		if err != nil || strings.TrimSpace(string(secure)) != strings.TrimSpace(v.SavedXML) {
			return out, errors.New("cannot capture a TPM guest with redacted secrets or unverifiable secure XML")
		}
		dir, e := tpm.directory(id)
		if e != nil {
			return out, e
		}
		statePaths["tpm"] = filepath.Join(dir, TPMPermanent)
		lock, e := LockTPM(statePaths["tpm"])
		if e != nil {
			return out, e
		}
		defer lock.Close()
	}
	for role, path := range statePaths {
		if role != "firmware" && path != "" {
			for _, ref := range ownership.stateRefs {
				if ref.Owner != id || ref.Active {
					if backupSamePath(path, ref.Path, mounts) {
						return out, errors.New("VM recovery state is shared or active")
					}
				}
			}
		}
		if path != "" {
			if e = add(path, role); e != nil {
				return out, e
			}
		}
	}
	after, e := c.VM(ctx, id)
	if e != nil || v.Revision != after.Revision {
		return out, errors.New("VM changed during backup inspection")
	}
	afterMounts, e := env.mounts()
	if e != nil {
		return out, e
	}
	for _, f := range files {
		fresh, e := backupFile(f.Path, f.Role, afterMounts)
		if e != nil || fresh.Identity != f.Identity {
			return out, errors.New("backup source changed during inspection")
		}
		out.Files = append(out.Files, f)
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].Path < out.Files[j].Path })
	out.VMID = v.UUID
	out.Name = v.Name
	out.XML = v.SavedXML
	out.VMRevision = v.Revision
	raw, _ := json.Marshal(struct {
		Disks []BackupDisk
		Files []BackupFile
	}{out.Disks, out.Files})
	out.Revision = model.Revision(v.Revision, string(raw))
	return out, nil
}

// Sources may live in native ZFS child datasets. Destinations still use the
// stricter storage.Open policy; this read-only policy never creates directories.
func backupDataMount(path string, m storage.Mount, mounts []storage.Mount) bool {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "mnt" || parts[1] == "disks" {
		return false
	}
	root := "/mnt/" + parts[1]
	if root == "/mnt/user" || root == "/mnt/user0" {
		return m.Path == root && m.FS == "fuse.shfs" && m.Root == "/"
	}
	parent, e := storage.Match(root, mounts)
	if e != nil || parent.Path != root {
		return false
	}
	if m.Root != "/" || parent.Root != "/" {
		return false
	}
	local := func(fs string) bool { return fs == "xfs" || fs == "zfs" || fs == "btrfs" }
	return local(m.FS) && local(parent.FS) && (m.Path == root || m.FS == "zfs" && parent.FS == "zfs")
}
func backupSamePath(a, b string, mounts []storage.Mount) bool {
	if sameManagedPath(a, b, mounts) {
		return true
	}
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		share, direct := pair[0], pair[1]
		prefix := ""
		if strings.HasPrefix(share, "/mnt/user/") {
			prefix = "/mnt/user/"
		} else if strings.HasPrefix(share, "/mnt/user0/") {
			prefix = "/mnt/user0/"
		}
		parts := strings.Split(strings.TrimPrefix(direct, "/"), "/")
		if prefix != "" && len(parts) > 2 && parts[0] == "mnt" && parts[1] != "user" && parts[1] != "user0" && parts[1] != "disks" {
			if strings.TrimPrefix(share, prefix) == strings.Join(parts[2:], "/") {
				return true
			}
		}
	}
	x, e := os.Stat(a)
	if e != nil {
		return false
	}
	y, e := os.Stat(b)
	return e == nil && os.SameFile(x, y)
}

// Source slices, data stores and unknown disk extensions cannot be flattened
// correctly merely by opening source.file. Require the tested file-disk schema.
func backupDiskShape(raw string) bool {
	dec := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	seen := map[string]bool{}
	allowed := map[string]string{"disk": "type device snapshot", "driver": "name type cache error_policy rerror_policy io ioeventfd event_idx copy_on_read discard detect_zeroes iothread queues queue_size", "source": "file startupPolicy", "target": "dev bus tray removable rotation_rate", "boot": "order loadparm", "address": "type domain bus slot function multifunction controller target unit", "serial": "", "alias": "name", "readonly": "", "shareable": "", "blockio": "logical_block_size physical_block_size discard_granularity"}
	for {
		tok, e := dec.Token()
		if e == io.EOF {
			return true
		}
		if e != nil {
			return false
		}
		switch n := tok.(type) {
		case xml.StartElement:
			path := strings.Join(stack, "/")
			if n.Name.Space != "" {
				return false
			}
			if path == "disk" {
				if seen[n.Name.Local] {
					return false
				}
				seen[n.Name.Local] = true
			}
			if n.Name.Local == "backingStore" { // Only an empty inactive terminator is supported.
				if len(n.Attr) != 0 {
					return false
				}
			} else if n.Name.Local == "iotune" || path == "disk/iotune" { // Scheduling only, no file dependency.
				if len(n.Attr) != 0 {
					return false
				}
			} else {
				attrs, ok := allowed[n.Name.Local]
				if !ok || (path != "" && path != "disk") {
					return false
				}
				keys := map[string]bool{}
				for _, a := range n.Attr {
					if a.Name.Space != "" || keys[a.Name.Local] || !strings.Contains(" "+attrs+" ", " "+a.Name.Local+" ") {
						return false
					}
					keys[a.Name.Local] = true
				}
			}
			if path == "disk/source" || path == "disk/backingStore" {
				return false
			}
			stack = append(stack, n.Name.Local)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}

func (c *Client) NoManagedSave(ctx context.Context, id string) error {
	// A managed save represents suspended state and must not be labelled shutdown.
	info, e := c.Call(ctx, "--readonly", "dominfo", id)
	if e != nil {
		return e
	}
	saved := false
	for _, line := range strings.Split(string(info), "\n") {
		k, val, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == "Managed save" {
			saved = true
			if strings.TrimSpace(val) != "no" {
				return errors.New("managed-save state is incompatible with offline disk operations")
			}
		}
	}
	if !saved {
		return errors.New("managed-save status unavailable")
	}

	return nil
}

func OpenStateFile(source BackupFile) (*os.File, error) {
	mounts, e := storage.SystemMounts()
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(source.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	current, e := backupFile(source.Path, source.Role, mounts)
	pinned, pe := f.Stat()
	visible, ve := os.Lstat(source.Path)
	if e != nil || current.Identity != source.Identity || pe != nil || ve != nil || !os.SameFile(pinned, visible) {
		f.Close()
		return nil, errors.New("recovery state file changed before copying")
	}
	return f, nil
}
