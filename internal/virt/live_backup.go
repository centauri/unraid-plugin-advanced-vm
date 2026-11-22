// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

// File contents can change during guest shutdown. Bind each disk and backing
// layer to the same file and mount without treating normal guest IO as drift.
func liveDiskIdentity(path string, mounts []storage.Mount) (string, error) {
	if _, err := backupFile(path, "disk", mounts); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	m, err := storage.Match(real, mounts)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	stat := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d/%s", stat.Dev, stat.Ino, m.ID), nil
}

// Check the structural disk requirements shared by capture and the scheduler.
func liveDiskLayout(x XMLDomain) error {
	if len(x.Devices.HostDevices) != 0 {
		return errors.New("passthrough storage cannot be ruled out on this VM")
	}
	count := 0
	seen := map[string]bool{}
	for _, d := range x.Devices.Disks {
		if seen[d.Target.Dev] || d.Target.Dev == "" {
			return errors.New("duplicate disk target")
		}
		seen[d.Target.Dev] = true
		if d.Device == "cdrom" && d.ReadOnly != nil {
			continue
		}
		if d.Device != "disk" || d.Type != "file" || d.Source.File == "" || d.ReadOnly != nil || d.Shareable != nil || !backupTarget.MatchString(d.Target.Dev) || (d.Driver.Type != "raw" && d.Driver.Type != "qcow2") {
			return errors.New("all writable disks must be exclusive file-backed RAW or QCOW2 devices")
		}
		count++
	}
	if count == 0 || count > 32 {
		return errors.New("one to 32 writable disks are supported")
	}
	return nil
}

func scheduleBackupProfile(raw string) *model.BackupProfile {
	var x XMLDomain
	if xml.Unmarshal([]byte(raw), &x) != nil {
		return nil
	}
	_, loader, nvram, fullErr := backupDefinition(raw, x)
	profile := &model.BackupProfile{Full: fullErr == nil && (x.OS.Firmware != "efi" || (loader != "" && nvram != ""))}
	if liveDiskLayout(x) != nil {
		return profile
	}
	if _, err := retirementDependencies(raw); err != nil {
		return profile
	}
	profile.Live = true
	profile.Incremental = true
	for _, d := range x.Devices.Disks {
		if d.Device == "disk" && (d.Driver.Type != "qcow2" || (d.Backing != nil && d.Backing.Source.File != "")) {
			profile.Incremental = false
		}
	}
	profile.LiveVM = profile.Full && CheckLiveRecoveryDefinition(raw) == nil
	return profile
}

// CaptureLive identifies the running writer without treating normal guest writes
// as drift. It never opens an active image with qemu-img.
func (c *Client) CaptureLive(ctx context.Context, id string) (BackupCapture, error) {
	var out BackupCapture
	if !ValidUUID(id) {
		return out, errors.New("invalid VM identity")
	}
	instance, err := c.liveID(ctx, id)
	if err != nil {
		return out, err
	}
	v, err := c.VM(ctx, id)
	if err != nil {
		return out, err
	}
	if v.State != "running" || v.Active == nil {
		return out, errors.New("live disk protection requires a running persistent VM")
	}
	active, _, err := Parse(v.ActiveXML)
	if err != nil || !strings.EqualFold(active.UUID, id) {
		return out, errors.New("active VM identity changed")
	}
	saved, _, err := Parse(v.SavedXML)
	if err != nil {
		return out, err
	}
	for _, raw := range []string{v.ActiveXML, v.SavedXML} {
		if _, e := retirementDependencies(raw); e != nil {
			return out, e
		}
	}
	seenImages := map[string]bool{}
	for _, view := range []XMLDomain{active, saved} {
		if err = liveDiskLayout(view); err != nil {
			return out, err
		}
	}
	refs, err := domainReferences(v.ActiveXML, id, true)
	if err != nil {
		return out, err
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		return out, err
	}
	if len(active.Devices.Disks) != len(saved.Devices.Disks) {
		return out, errors.New("active and saved disk inventories differ")
	}
	identities := []string{id, instance, v.SavedXML}
	for _, d := range active.Devices.Disks {
		target := d.Target.Dev
		matched := false
		for _, s := range saved.Devices.Disks {
			if s.Target.Dev == target && s.Device == d.Device && s.Type == d.Type && s.Source.File == d.Source.File && s.Driver.Type == d.Driver.Type && (s.ReadOnly == nil) == (d.ReadOnly == nil) && (s.Shareable == nil) == (d.Shareable == nil) {
				matched = true
			}
		}
		if !matched {
			return out, errors.New("active and saved media differ")
		}
		if d.Device == "cdrom" && d.ReadOnly != nil {
			continue
		}
		disk, err := findDisk(*v.Active, target)
		if err != nil || disk.Capacity <= 0 || disk.Capacity > 1<<50 {
			return out, errors.New("live virtual disk capacity is unavailable")
		}
		out.Disks = append(out.Disks, BackupDisk{target, d.Source.File, d.Driver.Type, disk.Capacity})
		identities = append(identities, target, d.Driver.Type, fmt.Sprint(disk.Capacity))
		for _, ref := range refs {
			if ref.Target != target {
				continue
			}
			for _, layer := range append([]imageReference{ref}, ref.Layers...) {
				key, err := liveDiskIdentity(layer.Path, mounts)
				if err != nil {
					return out, err
				}
				if layer.Path == d.Source.File {
					if seenImages[key] {
						return out, errors.New("writable disks alias the same image")
					}
					seenImages[key] = true
				}
				identities = append(identities, layer.Path, layer.Format, key)
				out.Files = append(out.Files, BackupFile{Path: layer.Path, Role: "disk", Identity: key})
			}
		}
	}
	end, err := c.liveID(ctx, id)
	if err != nil || end != instance {
		return out, errors.New("running instance changed during inspection")
	}
	out.VMID = v.UUID
	out.Name = v.Name
	out.XML = v.SavedXML
	out.VMRevision = instance
	out.Revision = model.Revision(identities...)
	return out, nil
}

type backupExport struct {
	Name    string `xml:"name,attr"`
	Backup  string `xml:"backup,attr"`
	Type    string `xml:"type,attr,omitempty"`
	Export  string `xml:"exportname,attr,omitempty"`
	Bitmap  string `xml:"exportbitmap,attr,omitempty"`
	Scratch *struct {
		File string `xml:"file,attr"`
	} `xml:"scratch,omitempty"`
}
type PullBoundary struct {
	XMLName     xml.Name `xml:"domainbackup"`
	Mode        string   `xml:"mode,attr"`
	Incremental string   `xml:"incremental,omitempty"`
	Server      struct {
		Transport string `xml:"transport,attr"`
		Socket    string `xml:"socket,attr"`
	} `xml:"server"`
	Disks []backupExport `xml:"disks>disk"`
}

func NewBoundary(source BackupCapture, dir, socket, token string) (PullBoundary, error) {
	var p PullBoundary
	x, _, err := Parse(source.XML)
	if err != nil {
		return p, err
	}
	p.Mode = "pull"
	p.Server.Transport = "unix"
	p.Server.Socket = socket
	for _, d := range x.Devices.Disks {
		item := backupExport{Name: d.Target.Dev, Backup: "no"}
		if d.Device == "disk" {
			item.Backup = "yes"
			item.Type = "file"
			item.Export = "avm-" + token + "-" + d.Target.Dev
			item.Scratch = &struct {
				File string `xml:"file,attr"`
			}{filepath.Join(dir, "scratch-"+d.Target.Dev+".qcow2")}
		}
		p.Disks = append(p.Disks, item)
	}
	return p, nil
}
func (c *Client) inputXML(ctx context.Context, value any, args ...string) error {
	in, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("libvirt XML transport unavailable")
	}
	b, err := xml.Marshal(value)
	if err != nil {
		return err
	}
	_, err = in.RunInput(ctx, "virsh", b, append([]string{"--connect", "qemu:///system", "--quiet"}, args...)...)
	return err
}
func (c *Client) BeginPull(ctx context.Context, id string, p PullBoundary) error {
	return c.inputXML(ctx, p, "backup-begin", id, "/dev/stdin")
}
func (c *Client) CheckPull(ctx context.Context, id, instance string, p PullBoundary) error {
	live, err := c.liveID(ctx, id)
	if err != nil || live != instance {
		return errors.New("backup running instance changed")
	}
	b, err := c.Call(ctx, "--readonly", "backup-dumpxml", id)
	if err != nil {
		return err
	}
	var got PullBoundary
	if xml.Unmarshal(b, &got) != nil || got.Mode != "pull" || got.Server != p.Server || got.Incremental != p.Incremental {
		return errors.New("active backup endpoint does not match this task")
	}
	expected := map[string]backupExport{}
	for _, x := range p.Disks {
		if x.Backup == "yes" {
			expected[x.Name] = x
		}
	}
	for _, x := range got.Disks {
		if x.Backup == "no" {
			continue
		}
		want, ok := expected[x.Name]
		if !ok || x.Export != want.Export || x.Bitmap != want.Bitmap || x.Scratch == nil || *x.Scratch != *want.Scratch {
			return errors.New("active backup export mapping changed")
		}
		delete(expected, x.Name)
	}
	if len(expected) != 0 {
		return errors.New("backup export missing")
	}
	return nil
}
func (c *Client) IdleDomainJob(ctx context.Context, id string) error {
	b, err := c.Call(ctx, "--readonly", "domjobinfo", id)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == "Job type" && strings.TrimSpace(v) == "None" {
			return nil
		}
	}
	return errors.New("another domain operation is active or its status is unknown")
}
func (c *Client) EndPull(ctx context.Context, id, instance string, p PullBoundary) error {
	if err := c.CheckPull(ctx, id, instance, p); err != nil {
		return err
	}
	if _, err := c.Call(ctx, "domjobabort", id); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		if err := c.IdleDomainJob(limit, id); err == nil {
			return nil
		}
		select {
		case <-limit.Done():
			return errors.New("backup export shutdown was not confirmed")
		case <-time.After(150 * time.Millisecond):
		}
	}
}
func (c *Client) FreezeStatus(ctx context.Context, id string) (string, error) {
	b, err := c.Call(ctx, "qemu-agent-command", id, `{"execute":"guest-fsfreeze-status"}`, "--timeout", "3")
	if err != nil {
		return "", err
	}
	var x struct {
		Status string `json:"return"`
	}
	if json.Unmarshal(b, &x) != nil || (x.Status != "thawed" && x.Status != "frozen") {
		return "", errors.New("guest filesystem freeze status is unavailable")
	}
	return x.Status, nil
}
