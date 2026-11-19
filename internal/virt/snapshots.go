// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/model"
)

func snapshotTime(value string) *time.Time {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n <= 0 || n > 253402300799 {
		return nil
	}
	t := time.Unix(n, 0).UTC()
	return &t
}
func boundedSnapshotText(s string, limit int) string {
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
func unknownSnapshot(source, name string) model.Snapshot {
	return model.Snapshot{ID: model.Revision(source, name), Name: boundedSnapshotText(name, 256), Source: source, Identity: "uuid", Capture: "unknown", Warnings: []string{}, Files: []model.SnapshotFile{}}
}

// Read only the selected VM-name catalogue. Never interpolate a domain name
// containing path components, follow catalogue symlinks or create directories.
func readVMCatalogue(root, name string) ([]byte, error) {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, "\x00\r\n/\\") {
		return nil, errors.New("unsafe native catalogue name")
	}
	for _, path := range []string{root, filepath.Join(root, name)} {
		st, e := os.Lstat(path)
		if os.IsNotExist(e) {
			return []byte("null"), nil
		}
		if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("native catalogue location unavailable")
		}
	}
	path := filepath.Join(root, name, "snapshots.db")
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return []byte("null"), nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, errors.New("native catalogue file unavailable")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		return nil, errors.New("native catalogue file changed")
	}
	raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return nil, errors.New("native catalogue read exceeded limit")
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(st, after) || after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
		return nil, errors.New("native catalogue changed during read")
	}
	return raw, nil
}
func nativeSnapshotRows(raw []byte) ([]model.Snapshot, error) {
	if len(raw) > 1<<20 || uniqueJSON(raw) != nil {
		return nil, errors.New("native catalogue is unreadable")
	}
	if x := strings.TrimSpace(string(raw)); x == "null" || x == "[]" || x == "{}" {
		return []model.Snapshot{}, nil
	}
	var records map[string]json.RawMessage
	if json.Unmarshal(raw, &records) != nil || len(records) > 256 {
		return nil, errors.New("native catalogue format or entry count is unsupported")
	}
	rows := []model.Snapshot{}
	for name, data := range records {
		row := unknownSnapshot("native", name)
		row.Identity = "name"
		var meta struct {
			Name        string `json:"name"`
			Description string `json:"desc"`
			Parent      string `json:"parent"`
			State       string `json:"state"`
			Created     string `json:"creationtime"`
			Disks       []struct {
				Attributes map[string]string `json:"@attributes"`
			} `json:"disks"`
			Backing map[string][]string `json:"backing"`
			Memory  struct {
				Attributes map[string]string `json:"@attributes"`
			} `json:"memory"`
		}
		single, _ := json.Marshal(map[string]json.RawMessage{name: data})
		refs, e := nativeSnapshotReferences(single)
		if e != nil || json.Unmarshal(data, &meta) != nil {
			row.Warnings = append(row.Warnings, "Snapshot metadata uses an unsupported format.")
			rows = append(rows, row)
			continue
		}
		row.Recognized = true
		row.Description = boundedSnapshotText(meta.Description, 4096)
		row.Parent = boundedSnapshotText(meta.Parent, 256)
		row.State = boundedSnapshotText(meta.State, 64)
		row.Created = snapshotTime(meta.Created)
		row.Capture = "disk_only"
		if meta.Memory.Attributes["snapshot"] == "external" {
			row.Capture = "memory_included"
		}
		paths := map[string]bool{}
		for _, disk := range meta.Disks {
			target := disk.Attributes["name"]
			for i, path := range meta.Backing[target] {
				role, format := "backing", ""
				if i == 0 {
					role, format = "overlay", "qcow2"
				}
				row.Files = append(row.Files, model.SnapshotFile{Path: path, Target: target, Role: role, Format: format, UsedByVM: []string{}})
				paths[path] = true
			}
		}
		for _, ref := range refs {
			if !paths[ref.Path] {
				row.Files = append(row.Files, model.SnapshotFile{Path: ref.Path, Role: "dependency", Format: ref.Format, UsedByVM: []string{}})
				paths[ref.Path] = true
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
func libvirtSnapshotRow(raw, id, name string) model.Snapshot {
	row := unknownSnapshot("libvirt", name)
	refs, e := snapshotReferences(raw, id, name)
	var meta struct {
		Description string `xml:"description"`
		Parent      string `xml:"parent>name"`
		State       string `xml:"state"`
		Created     string `xml:"creationTime"`
		Memory      struct {
			Snapshot string `xml:"snapshot,attr"`
		} `xml:"memory"`
	}
	if e != nil || xml.Unmarshal([]byte(raw), &meta) != nil {
		row.Warnings = append(row.Warnings, "Snapshot metadata uses an unsupported format.")
		return row
	}
	row.Recognized = true
	row.Description = boundedSnapshotText(meta.Description, 4096)
	row.Parent = boundedSnapshotText(meta.Parent, 256)
	row.State = boundedSnapshotText(meta.State, 64)
	row.Created = snapshotTime(meta.Created)
	row.Capture = "unknown"
	switch meta.Memory.Snapshot {
	case "no":
		row.Capture = "disk_only"
	case "internal", "external":
		row.Capture = "memory_included"
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		if !seen[ref.Path] {
			row.Files = append(row.Files, model.SnapshotFile{Path: ref.Path, Target: ref.Target, Role: "dependency", Format: ref.Format, UsedByVM: []string{}})
			seen[ref.Path] = true
		}
	}
	return row
}

// Snapshots is an explicit read: no image opening, writes, collector, or jobs.
// The native catalogue is associated by current VM name; this does not prove
// that its original owner had the same UUID after a rename/name reuse.
func (c *Client) Snapshots(ctx context.Context, id string) (model.SnapshotInventory, error) {
	out := model.SnapshotInventory{VMID: id, ObservedAt: time.Now().UTC(), Complete: true, Warnings: []string{}, Entries: []model.Snapshot{}}
	if !ValidUUID(id) {
		return out, errors.New("invalid VM identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	before, e := c.VM(ctx, id)
	if e != nil {
		return out, e
	}
	out.VMRevision = before.Revision
	env := c.referenceEnvironment()
	raw, nativeErr := readVMCatalogue(env.catalogue, before.Name)
	if nativeErr != nil {
		out.Complete = false
		out.Warnings = append(out.Warnings, "Native snapshot catalogue could not be read.")
	} else {
		rows, e := nativeSnapshotRows(raw)
		if e != nil {
			out.Complete = false
			out.Warnings = append(out.Warnings, "Native snapshot catalogue could not be read.")
		} else {
			out.Entries = append(out.Entries, rows...)
			if len(rows) > 0 {
				out.Warnings = append(out.Warnings, "Native catalogue identity is based on the VM name. Verify it before recovery.")
			}
		}
	}
	names, e := c.Call(ctx, "--readonly", "snapshot-list", id, "--name")
	libvirtReadable := e == nil
	seals := []string{before.Revision, string(raw)}
	snapshots := map[string]string{}
	if e != nil {
		out.Complete = false
		out.Warnings = append(out.Warnings, "Libvirt snapshot metadata could not be read.")
	} else {
		seen := map[string]bool{}
		budget := 0
		for _, name := range strings.Split(strings.TrimSuffix(string(names), "\n"), "\n") {
			if name == "" {
				continue
			}
			if len(name) > 256 || strings.TrimSpace(name) != name || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\x00\r\n") || seen[name] || len(seen) >= 256 {
				return out, errors.New("snapshot names or count exceed supported limits")
			}
			seen[name] = true
			data, e := c.Call(ctx, "--readonly", "snapshot-dumpxml", id, name)
			budget += len(data)
			if budget > 8<<20 {
				return out, errors.New("snapshot XML budget exceeded")
			}
			if e != nil {
				row := unknownSnapshot("libvirt", name)
				row.Warnings = append(row.Warnings, "Snapshot metadata could not be read.")
				out.Entries = append(out.Entries, row)
				continue
			}
			snapshots[name] = string(data)
			out.Entries = append(out.Entries, libvirtSnapshotRow(string(data), id, name))
		}
	}
	if len(out.Entries) > 256 {
		return out, errors.New("snapshot entry limit exceeded")
	}
	// Compare only this VM's reported source/chain paths. No claim of global
	// exclusivity follows from an empty UsedByVM observation.
	used := map[string][]string{}
	for scope, definition := range map[string]*model.Definition{"live": before.Active, "config": &before.Saved} {
		if definition == nil {
			continue
		}
		for _, disk := range definition.Disks {
			for _, path := range append([]string{disk.Source}, disk.BackingFiles...) {
				used[path] = append(used[path], scope)
			}
		}
	}
	mounts, mountErr := env.mounts()
	if mountErr != nil {
		out.Complete = false
		out.Warnings = append(out.Warnings, "Storage mount information could not be read.")
	}
	fileCount := 0
	for i := range out.Entries {
		row := &out.Entries[i]
		if !row.Recognized {
			out.Complete = false
		}
		if row.Created == nil {
			row.Warnings = append(row.Warnings, "Snapshot creation time is unavailable.")
		}
		for j := range row.Files {
			if e := ctx.Err(); e != nil {
				return out, e
			}
			fileCount++
			if fileCount > 4096 {
				return out, errors.New("snapshot file limit exceeded")
			}
			file := &row.Files[j]
			st, e := os.Stat(file.Path)
			if e != nil || !st.Mode().IsRegular() {
				row.Warnings = appendUnique(row.Warnings, "Some referenced files are unavailable.")
				out.Complete = false
				continue
			}
			file.Available = true
			size := st.Size()
			file.FileBytes = &size
			if stat, ok := st.Sys().(*syscall.Stat_t); ok && stat.Blocks >= 0 && stat.Blocks <= 1<<54 {
				allocated := stat.Blocks * 512
				file.AllocatedBytes = &allocated
			}
			for path, scopes := range used {
				same := file.Path == path
				if mountErr == nil {
					same = same || sameManagedPath(file.Path, path, mounts)
				}
				if !same {
					other, e := os.Stat(path)
					same = e == nil && os.SameFile(st, other)
				}
				if same {
					for _, scope := range scopes {
						file.UsedByVM = appendUnique(file.UsedByVM, scope)
					}
				}
			}
			sort.Strings(file.UsedByVM)
		}
	}
	// Detect observed catalogue/VM changes without trying to repair or overwrite.
	after, e := c.VM(ctx, id)
	if e != nil || after.Revision != before.Revision || after.Name != before.Name {
		return out, errors.New("VM changed while loading snapshots; refresh the timeline")
	}
	if nativeErr == nil {
		current, e := readVMCatalogue(env.catalogue, before.Name)
		if e != nil || string(current) != string(raw) {
			return out, errors.New("native snapshot catalogue changed while loading; refresh the timeline")
		}
	}
	if libvirtReadable {
		current, e := c.Call(ctx, "--readonly", "snapshot-list", id, "--name")
		if e != nil || string(current) != string(names) {
			return out, errors.New("snapshot inventory changed while loading; refresh the timeline")
		}
		ordered := []string{}
		for name := range snapshots {
			ordered = append(ordered, name)
		}
		sort.Strings(ordered)
		for _, name := range ordered {
			current, e := c.Call(ctx, "--readonly", "snapshot-dumpxml", id, name)
			if e != nil || string(current) != snapshots[name] {
				return out, errors.New("snapshot metadata changed while loading; refresh the timeline")
			}
			seals = append(seals, name, string(current))
		}
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.Created == nil && b.Created != nil {
			return false
		}
		if a.Created != nil && b.Created == nil {
			return true
		}
		if a.Created != nil && !a.Created.Equal(*b.Created) {
			return a.Created.After(*b.Created)
		}
		return a.ID < b.ID
	})
	out.Revision = model.Revision(seals...)
	data, _ := json.Marshal(out)
	if len(data) > 2<<20 {
		return out, errors.New("snapshot response limit exceeded")
	}
	return out, nil
}
func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
