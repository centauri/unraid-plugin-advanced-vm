// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

var incrementalCheckpointName = regexp.MustCompile(`^avm-[a-f0-9]{32}$`)

// Tracking modifies QCOW2 metadata. Require standalone disks owned only by this
// VM, including stopped definitions and snapshot references on the host.
func (c *Client) CheckIncrementalSources(ctx context.Context, source BackupCapture) error {
	if len(source.Files) != len(source.Disks) || len(source.Disks) == 0 {
		return errors.New("Incremental capture requires standalone disks without backing layers.")
	}
	protected := map[string]os.FileInfo{}
	targets := map[string]string{}
	for _, d := range source.Disks {
		found := 0
		for _, f := range source.Files {
			if f.Path == d.Path && f.Role == "disk" {
				found++
			}
		}
		if found != 1 || d.Format != "qcow2" {
			return errors.New("Incremental disk source mapping is unsupported.")
		}
		st, e := os.Lstat(d.Path)
		if e != nil || !st.Mode().IsRegular() {
			return errors.New("Incremental source must be a regular disk image.")
		}
		protected[d.Path], targets[d.Path] = st, d.Target
	}
	return c.checkGraph(ctx, model.Change{Value: source.Disks[0].Path}, protected, 0, func(ref imageReference) bool {
		return ref.Owner == source.VMID && ref.CatalogueEntry == "" && ref.Format == "qcow2" && len(ref.Layers) == 0 && targets[ref.Path] == ref.Target && ref.Target != ""
	})
}

type backupCheckpoint struct {
	XMLName xml.Name `xml:"domaincheckpoint"`
	Name    string   `xml:"name"`
	Disks   []struct {
		Name       string `xml:"name,attr"`
		Checkpoint string `xml:"checkpoint,attr"`
		Bitmap     string `xml:"bitmap,attr,omitempty"`
	} `xml:"disks>disk"`
}

func (c *Client) BackupCheckpoints(ctx context.Context, id string) ([]string, error) {
	if !ValidUUID(id) {
		return nil, errors.New("invalid VM identity")
	}
	raw, e := c.Call(ctx, "--readonly", "checkpoint-list", id, "--name")
	if e != nil {
		return nil, e
	}
	lines := strings.Fields(string(raw))
	if len(lines) > 64 {
		return nil, errors.New("Too many backup checkpoints. Consolidation is required.")
	}
	return lines, nil
}
func (c *Client) VerifyBackupCheckpoint(ctx context.Context, id, name string, source BackupCapture) error {
	if !ValidUUID(id) || !incrementalCheckpointName.MatchString(name) {
		return errors.New("invalid backup checkpoint identity")
	}
	raw, e := c.Call(ctx, "--readonly", "checkpoint-dumpxml", id, name)
	if e != nil {
		return errors.New("The required backup checkpoint is unavailable. Create a new full base.")
	}
	var cp backupCheckpoint
	if xml.Unmarshal(raw, &cp) != nil || cp.Name != name {
		return errors.New("Backup checkpoint metadata changed.")
	}
	want := map[string]bool{}
	for _, d := range source.Disks {
		want[d.Target] = true
	}
	for _, d := range cp.Disks {
		if d.Checkpoint == "no" {
			continue
		}
		if !want[d.Name] || d.Checkpoint != "bitmap" || d.Bitmap != name {
			return errors.New("Backup checkpoint disk mapping changed. Create a new full base.")
		}
		delete(want, d.Name)
	}
	if len(want) != 0 {
		return errors.New("Backup checkpoint does not cover every writable disk.")
	}
	return nil
}

// Delete exactly one checkpoint through libvirt. Never use --children (which
// destroys retained tracking) or --metadata (which leaves unowned bitmaps).
// A timeout is deliberately returned to the journal; the caller must inspect
// the actual checkpoint inventory instead of replaying this command.
func (c *Client) DeleteBackupCheckpoint(ctx context.Context, id, name string, source BackupCapture) error {
	if e := c.VerifyBackupCheckpoint(ctx, id, name, source); e != nil {
		return e
	}
	_, e := c.Call(ctx, "checkpoint-delete", id, name)
	return e
}
func NewIncrementalBoundary(source BackupCapture, dir, socket, token, parent string) (PullBoundary, error) {
	b, e := NewBoundary(source, dir, socket, token)
	if e != nil {
		return b, e
	}
	if !incrementalCheckpointName.MatchString("avm-"+token) || (parent != "" && !incrementalCheckpointName.MatchString("avm-"+parent)) {
		return b, errors.New("invalid incremental boundary")
	}
	if parent != "" {
		b.Incremental = "avm-" + parent
		for i := range b.Disks {
			if b.Disks[i].Backup == "yes" {
				b.Disks[i].Bitmap = "avm-" + token
			}
		}
	}
	return b, nil
}

// The checkpoint and all-disk backup boundary are one libvirt transaction.
// No bitmap-reset or low-level QMP mutation is exposed to the task API.
func (c *Client) BeginCheckpointPull(ctx context.Context, id string, b PullBoundary, name string) error {
	if !ValidUUID(id) || !incrementalCheckpointName.MatchString(name) || b.Mode != "pull" || b.Server.Transport != "unix" {
		return errors.New("invalid checkpoint backup request")
	}
	dir := filepath.Dir(b.Server.Socket)
	if e := storage.Runtime(dir); e != nil {
		return e
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return errors.New("private RAM checkpoint directory unavailable")
	}
	cp := backupCheckpoint{Name: name}
	for _, d := range b.Disks {
		item := struct {
			Name       string `xml:"name,attr"`
			Checkpoint string `xml:"checkpoint,attr"`
			Bitmap     string `xml:"bitmap,attr,omitempty"`
		}{Name: d.Name, Checkpoint: "no"}
		if d.Backup == "yes" {
			item.Checkpoint = "bitmap"
			item.Bitmap = name
		}
		cp.Disks = append(cp.Disks, item)
	}
	raw, e := xml.Marshal(cp)
	if e != nil {
		return e
	}
	path := filepath.Join(dir, "checkpoint.xml")
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer os.Remove(path)
	if _, e = f.Write(raw); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return c.inputXML(ctx, b, "backup-begin", id, "/dev/stdin", path)
}
