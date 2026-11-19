// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// Points are ordered by ancestry. A restore point is the content of its Base
// at the boundary. Its Overlay receives subsequent writes.
type CheckpointChain []Checkpoint

const MaxSnapshotKeep = model.MaxSnapshotKeep
const MaxCheckpointDepth = MaxSnapshotKeep + 1 // room for the verified replacement

func (chain CheckpointChain) Validate(vmID string) error {
	if len(chain) > MaxCheckpointDepth {
		return errors.New("managed snapshot chain exceeds supported depth")
	}
	names, ids, paths, files := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for index, s := range chain {
		if e := s.Validate(); e != nil {
			return e
		}
		if s.UUID != vmID || s.VM != chain[0].VM || len(s.Disks) != len(chain[0].Disks) || names[s.Name] || ids[s.ID] {
			return errors.New("inconsistent snapshot membership or duplicate identity")
		}
		names[s.Name] = true
		ids[s.ID] = true
		for i, d := range s.Disks {
			if index == 0 {
				if paths[d.Base] || files[d.BaseID] {
					return errors.New("shared checkpoint base")
				}
				paths[d.Base] = true
				files[d.BaseID] = true
			} else {
				prev := chain[index-1].Disks[i]
				if d.Target != prev.Target || d.Base != prev.Overlay || d.BaseID != prev.OverlayID || d.Format != "qcow2" || d.Bytes != prev.Bytes {
					return errors.New("snapshot ancestry or capacity changed")
				}
			}
			if paths[d.Overlay] || d.OverlayID != "" && files[d.OverlayID] {
				return errors.New("duplicate overlay identity")
			}
			paths[d.Overlay] = true
			if d.OverlayID != "" {
				files[d.OverlayID] = true
			}
		}
	}
	return nil
}

// After retiring the oldest overlay, its immediate child reads the original
// base containing that overlay's committed contents. Younger points keep their IDs.
func (chain CheckpointChain) AfterOldest() CheckpointChain {
	if len(chain) <= 1 {
		return nil
	}
	next := slices.Clone(chain[1:])
	next[0].Disks = slices.Clone(next[0].Disks)
	for i, old := range chain[0].Disks {
		d := &next[0].Disks[i]
		d.Base, d.BaseID, d.Format = old.Base, old.BaseID, old.Format
	}
	return next
}

type checkpointLayer struct{ path, format, id string }

func (chain CheckpointChain) layers(idx int, root CheckpointDisk) []checkpointLayer {
	out := make([]checkpointLayer, 0, len(chain)+1)
	for i := len(chain) - 1; i >= 0; i-- {
		d := chain[i].Disks[idx]
		out = append(out, checkpointLayer{d.Overlay, "qcow2", d.OverlayID})
	}
	return append(out, checkpointLayer{root.Base, root.Format, root.BaseID})
}
func (c *Client) CheckLayout(ctx context.Context, s Checkpoint, disk int, chain CheckpointChain) error {
	d := s.Disks[disk]
	layers := chain.layers(disk, d)
	for _, l := range layers {
		identity, e := imageFileIdentity(l.path)
		if e != nil || l.id == "" || identity != l.id {
			return errors.New("snapshot file or pool identity changed")
		}
	}
	for _, scope := range []string{"live", "config"} {
		def, raw, e := c.deviceDefinition(ctx, s.UUID, scope)
		if e != nil {
			return e
		}
		actual, e := findDisk(def, d.Target)
		if e != nil || actual.ReadOnly || actual.Source != layers[0].path || actual.Format != layers[0].format || len(def.Disks) != len(s.Disks) {
			return errors.New("active or saved disk mapping changed")
		}
		var x struct {
			Disks []struct {
				Target struct {
					Dev string `xml:"dev,attr"`
				} `xml:"target"`
				Backing *storageLayer `xml:"backingStore"`
				Mirror  *struct{}     `xml:"mirror"`
			} `xml:"devices>disk"`
		}
		if e = xml.Unmarshal([]byte(raw), &x); e != nil {
			return e
		}
		for _, xd := range x.Disks {
			if xd.Mirror != nil {
				return errors.New("a competing block mirror is active")
			}
			if xd.Target.Dev != d.Target {
				continue
			}
			if scope == "config" && xd.Backing == nil {
				continue
			} // libvirt often persists only the top
			if scope == "live" && !actual.ChainKnown {
				return errors.New("live storage chain is incomplete")
			}
			b := xd.Backing
			for _, l := range layers[1:] {
				if b == nil || b.Type != "file" || b.Source.File != l.path || b.Format.Type != l.format {
					return errors.New("snapshot backing chain differs from ownership")
				}
				b = b.Backing
			}
			if b != nil && (b.Type != "" || b.Source.File != "" || b.Backing != nil) {
				return errors.New("unexpected extra snapshot backing layer")
			}
		}
	}
	job, e := c.Call(ctx, "--readonly", "blockjob", s.UUID, d.Target, "--info", "--raw")
	if e != nil {
		return e
	}
	if len(strings.TrimSpace(string(job))) != 0 {
		return errors.New("a disk block job is active")
	}

	return nil
}

// 'catalogue' describes the native records, 'layout' the expected QEMU chain
// per disk. They intentionally differ between the first and last disk commit.
func (c *Client) ExclusiveLayout(ctx context.Context, root Checkpoint, layouts []CheckpointChain, catalogue CheckpointChain, seal string, addingPoint bool) error {
	for i := range root.Disks {
		if e := c.CheckLayout(ctx, root, i, layouts[i]); e != nil {
			return fmt.Errorf("%s: %w", root.Disks[i].Target, e)
		}
	}
	return c.exclusiveCheckpointFiles(ctx, root, layouts, catalogue, seal, addingPoint, true)
}

func (c *Client) exclusiveCheckpointFiles(ctx context.Context, root Checkpoint, layouts []CheckpointChain, catalogue CheckpointChain, seal string, addingPoint, live bool) error {
	protected := map[string]os.FileInfo{}
	tops := map[string][]checkpointLayer{}
	owned := map[string]bool{}
	for _, s := range catalogue {
		owned[s.Name] = true
	}
	for i, d := range root.Disks {
		layers := layouts[i].layers(i, d)
		tops[d.Target] = layers
		for _, l := range layers {
			st, e := os.Lstat(l.path)
			if e != nil {
				return e
			}
			protected[l.path] = st
		}
	}
	check := func() error {
		actual, e := c.ChainCatalogue(root.VM, catalogue, "")
		if e != nil || actual != seal {
			return errors.New("snapshot catalogue ownership changed")
		}
		return nil
	}
	if e := check(); e != nil {
		return e
	}
	additionalRefs := 0
	if addingPoint {
		additionalRefs = len(root.Disks) * (len(catalogue) + 2)
	}
	e := c.checkGraph(ctx, model.Change{Value: tops[root.Disks[0].Target][0].path}, protected, additionalRefs, func(ref imageReference) bool {
		if ref.CatalogueVM == root.VM && owned[ref.CatalogueEntry] {
			return true
		}
		l := tops[ref.Target]
		if ref.Owner != root.UUID || len(l) == 0 || ref.Path != l[0].path || ref.Format != l[0].format {
			return false
		}
		if !ref.Active {
			return true
		}
		if !live || len(ref.Layers) != len(l)-1 {
			return false
		}
		for i, layer := range ref.Layers {
			if layer.Path != l[i+1].path || layer.Format != l[i+1].format {
				return false
			}
		}
		return true
	})
	if e != nil {
		return e
	}
	return check()
}

func (chain CheckpointChain) nativeRecord(index int) (json.RawMessage, error) {
	s := chain[index]
	raw, e := s.nativeEntry()
	if e != nil || index == 0 {
		return raw, e
	}
	var rec map[string]any
	if e = json.Unmarshal(raw, &rec); e != nil {
		return nil, e
	}
	backing := map[string][]string{}
	for i, d := range s.Disks {
		var paths []string
		for _, l := range chain[:index+1].layers(i, chain[0].Disks[i]) {
			paths = append(paths, l.path)
		}
		backing[d.Target] = paths
		rev := slices.Clone(paths)
		slices.Reverse(rev)
		backing["r"+d.Target] = rev
	}
	rec["parent"] = chain[index-1].Name
	rec["backing"] = backing
	return json.Marshal(rec)
}

func (c *Client) ChainCatalogue(vm string, chain CheckpointChain, unused string) (string, error) {
	raw, e := readVMCatalogue(c.referenceEnvironment().catalogue, vm)
	if e != nil {
		return "", e
	}
	if _, e = nativeSnapshotReferences(raw); e != nil {
		return "", e
	}
	var records map[string]json.RawMessage
	if strings.TrimSpace(string(raw)) != "[]" {
		if e = json.Unmarshal(raw, &records); e != nil {
			return "", e
		}
	}
	if unused != "" && records[unused] != nil {
		return "", errors.New("snapshot name already exists in the native catalogue")
	}
	managed := make(map[string]bool, len(chain))
	for _, point := range chain {
		managed[point.Name] = true
	}
	for name, raw := range records {
		if managed[name] {
			continue
		}
		var other struct {
			Parent string `json:"parent"`
		}
		if err := json.Unmarshal(raw, &other); err != nil {
			return "", err
		}
		if managed[other.Parent] || unused != "" && other.Parent == unused {
			return "", errors.New("an unmanaged snapshot names a managed point as its parent")
		}
	}
	for i, s := range chain {
		want, e := chain.nativeRecord(i)
		if e != nil {
			return "", e
		}
		var actual, expected any
		if json.Unmarshal(records[s.Name], &actual) != nil || json.Unmarshal(want, &expected) != nil {
			return "", errors.New("missing managed snapshot catalogue entry")
		}
		a, _ := json.Marshal(actual)
		b, _ := json.Marshal(expected)
		if string(a) != string(b) {
			return "", errors.New("managed snapshot catalogue entry was changed")
		}
	}
	return model.Revision(string(raw)), nil
}

// A non-active commit ends automatically. Rediscover the exact chain instead
// of interpreting command acceptance or a vanished job as success.
func (c *Client) CommitInterior(ctx context.Context, s Checkpoint, idx int, after CheckpointChain, guard func() error) error {
	d := s.Disks[idx]
	if _, e := c.Call(ctx, "blockcommit", s.UUID, d.Target, "--base", d.Base, "--top", d.Overlay); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	var idleSince time.Time
	for {
		if e := guard(); e != nil {
			return e
		}
		status, e := c.Call(ctx, "--readonly", "blockjob", s.UUID, d.Target, "--info", "--raw")
		if e != nil {
			return e
		}
		job := strings.TrimSpace(string(status))
		kind, _, _ := strings.Cut(job, "\n")
		if job == "" {
			if err := c.CheckLayout(ctx, s, idx, after); err == nil {
				return nil
			} else if !idleSince.IsZero() && time.Since(idleSince) >= 5*time.Second {
				return fmt.Errorf("interior commit ended with unverified ancestry: %w", err)
			}
			if idleSince.IsZero() {
				idleSince = time.Now()
			}
		} else if strings.TrimSpace(kind) != "type=Block Commit" || !idleSince.IsZero() {
			return errors.New("unexpected block job while verifying snapshot commit")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) CatalogueUpdate(vm string, before, after CheckpointChain, seal string) ([]byte, error) {
	current, e := c.ChainCatalogue(vm, before, "")
	if e != nil || current != seal {
		return nil, errors.New("native catalogue changed before update")
	}
	raw, e := readVMCatalogue(c.referenceEnvironment().catalogue, vm)
	if e != nil || model.Revision(string(raw)) != seal {
		return nil, errors.New("native catalogue revision changed")
	}
	m := map[string]json.RawMessage{}
	if strings.TrimSpace(string(raw)) != "[]" {
		if e = json.Unmarshal(raw, &m); e != nil {
			return nil, e
		}
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	for _, s := range before {
		delete(m, s.Name)
	}
	for i, s := range after {
		if m[s.Name] != nil {
			return nil, errors.New("snapshot name belongs to another catalogue entry")
		}
		m[s.Name], e = after.nativeRecord(i)
		if e != nil {
			return nil, e
		}
	}
	next, e := json.MarshalIndent(m, "", "  ")
	if e != nil {
		return nil, e
	}
	refs, e := nativeSnapshotReferences(next)
	if e != nil {
		return nil, e
	}
	if len(after) > len(before) {
		var usedBytes int
		all, _, err := catalogueUsage(c.referenceEnvironment().catalogue, &usedBytes)
		if err != nil {
			return nil, err
		}
		oldRefs := 0
		for _, ref := range all {
			if ref.CatalogueVM == vm {
				oldRefs++
			}
		}
		oldBytes := len(raw)
		if string(raw) == "null" {
			oldBytes = 0
		}
		if len(m) > 256 || len(all)-oldRefs+len(refs) > 4096 || usedBytes-oldBytes+len(next) > 8<<20 {
			return nil, errors.New("new checkpoint would exceed the catalogue inspection budget")
		}
	}
	return next, nil
}
