// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

// Read-only observation, scoped to the selected target. A result cannot be submitted as a plan.
type GrowthGuidance struct {
	PoolFreeBytes uint64   `json:"poolFreeBytes,string,omitempty"`
	VMID          string   `json:"vmId"`
	Revision      string   `json:"revision"`
	Target        string   `json:"target"`
	Available     bool     `json:"available"`
	Capacity      int64    `json:"capacity,string,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Snapshots     []string `json:"snapshots,omitempty"`
}

type snapshotFileConflict struct {
	path  string
	names []string
}

func (e *snapshotFileConflict) Error() string {
	return "the image is referenced by another disk or recovery point: " + strings.Join(e.names, ", ")
}

func internalSnapshotConflict(path string, records []json.RawMessage) error {
	if len(records) > 256 {
		return errors.New("internal snapshot inventory exceeds the supported limit")
	}
	var names []string
	for _, data := range records {
		var item struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &item) != nil || item.Name == "" {
			return errors.New("internal snapshot metadata could not be read")
		}
		names = appendUnique(names, boundedSnapshotText(item.Name, 256))
	}
	return &snapshotFileConflict{path, names}
}

func growthSnapshots(d model.Disk, entries []model.Snapshot, mounts []storage.Mount) []string {
	files := map[string]os.FileInfo{}
	for _, path := range append([]string{d.Source}, d.BackingFiles...) {
		if path != "" {
			files[path], _ = os.Stat(path)
		}
	}
	names := []string{}
	for _, entry := range entries {
		matched := false
		for _, ref := range entry.Files {
			info, _ := os.Stat(ref.Path)
			for path, st := range files {
				if sameManagedPath(path, ref.Path, mounts) || (st != nil && info != nil && os.SameFile(st, info)) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if matched {
			names = appendUnique(names, entry.Name)
		}
	}
	return names
}

func (c *Client) diskSnapshotBlockers(ctx context.Context, v model.VM, disk model.Disk) ([]string, error) {
	snapshots, err := c.Snapshots(ctx, v.UUID)
	if err != nil || snapshots.VMRevision != v.Revision {
		return nil, errors.New("Refresh VM inventory and check the disk again.")
	}
	mounts, err := c.referenceEnvironment().mounts()
	if err != nil {
		return nil, err
	}
	names := growthSnapshots(disk, snapshots.Entries, mounts)
	if len(names) == 0 && !snapshots.Complete {
		return nil, errors.New("Snapshot metadata is incomplete. Inspect the snapshot timeline before resizing.")
	}
	return names, nil
}

func (c *Client) GrowthGuidance(ctx context.Context, id, target string) (GrowthGuidance, error) {
	g := GrowthGuidance{VMID: id, Target: target}
	if !ValidUUID(id) || target == "" || len(target) > 128 {
		return g, errors.New("invalid VM or disk target")
	}
	v, err := c.VM(ctx, id)
	if err != nil {
		return g, err
	}
	g.Revision = v.Revision
	def := v.Saved
	if v.Active != nil {
		def = *v.Active
	}
	disk, err := findDisk(def, target)
	if err != nil {
		return g, err
	}
	g.Snapshots, err = c.diskSnapshotBlockers(ctx, v, disk)
	if err != nil {
		return g, err
	}
	switch {
	case len(g.Snapshots) > 0:
		return g, nil

	case disk.ReadOnly:
		g.Reason = "This disk is read-only or shared. Growth requires exclusive write access."
	case disk.Backing:
		g.Reason = "This disk has backing layers. Growth requires an independent image."
	case !v.Capabilities["disk.grow"].Available:
		g.Reason = v.Capabilities["disk.grow"].Reason
	case v.State == "shut off":
		_, f, e := openOfflineDisk(v, target)
		if e != nil {
			g.Reason = e.Error()
			return g, nil
		}
		defer f.Close()
		image, e := c.inspectOfflineImage(ctx, v, target, f)
		if e != nil {
			var conflict *snapshotFileConflict
			if errors.As(e, &conflict) {
				current, readErr := f.Stat()
				other, statErr := os.Stat(conflict.path)
				if readErr == nil && statErr == nil && os.SameFile(current, other) {
					g.Snapshots = conflict.names
					sort.Strings(g.Snapshots)
					return g, nil
				}
				g.Reason = "Another image has internal snapshots. Exclusive ownership could not be verified."
				return g, nil
			}
			g.Reason = e.Error()
			return g, nil
		}
		g.Capacity = image.size
	case v.State == "running":
		capacity, e := c.liveGrowthCapacity(ctx, v.UUID, disk)
		if e != nil {
			g.Reason = e.Error()
			return g, nil
		}
		g.Capacity = capacity
	default:
		g.Reason = "The VM must be running or fully shut off."
	}
	g.Available = g.Capacity > 0 && g.Reason == ""
	if g.Available {
		g.PoolFreeBytes = storage.FreeBytes(disk.Source)
	}
	return g, nil
}

func (c *Client) liveGrowthCapacity(ctx context.Context, id string, disk model.Disk) (int64, error) {
	if disk.ReadOnly || disk.Backing || !disk.ChainKnown || disk.Source == "" || (disk.Format != "raw" && disk.Format != "qcow2") {
		return 0, errors.New("resize requires an exclusive file-backed disk without backing layers")
	}
	if err := c.ExclusiveDisk(ctx, id, disk); err != nil {
		return 0, err
	}
	help, err := c.Call(ctx, "help", "blockresize")
	if err != nil || !strings.Contains(string(help), "--extend") {
		return 0, errors.New("this hypervisor does not advertise guarded grow-only disk resizing")
	}
	return c.Capacity(ctx, id, disk.Target)
}
