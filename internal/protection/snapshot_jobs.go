// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

func (c *Coordinator) keepSnapshots(id string) int {
	if c.SnapshotKeep == nil {
		return 0
	}
	return c.SnapshotKeep(id)
}
func diskLayouts(n int, chain virt.CheckpointChain) []virt.CheckpointChain {
	out := make([]virt.CheckpointChain, n)
	for i := range out {
		out[i] = chain
	}
	return out
}
func (c *Coordinator) reviewCheckpoint(ctx context.Context, ch model.Change) (model.Plan, error) {
	var p model.Plan
	create := ch.Kind == "snapshot.create"
	if !checkpointAction(ch.Kind) || !vmID.MatchString(ch.VMID) || ch.Format != "" || ch.Target == "" || ch.Extra != "" || create && ch.Mode != "external" || !create && (ch.Mode != "commit" || ch.Value != "") {
		return p, errors.New("invalid snapshot request")
	}
	if !c.SnapshotWritable || c.StateDirectory == nil {
		return p, errors.New("snapshot changes require a validated native catalogue adapter")
	}
	path := c.StateDirectory()
	r, ident, statePool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	if e = requireAbsent(r.root, pendingFile(ch.VMID)); e != nil {
		return p, e
	}
	chain, rev, e := loadChain(r, ch.VMID)
	if e != nil {
		return p, e
	}
	source, e := c.Virt.CaptureLive(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if e = c.Virt.IdleDomainJob(ctx, ch.VMID); e != nil {
		return p, e
	}
	keep := c.keepSnapshots(ch.VMID)
	if keep < 0 || keep > virt.MaxSnapshotKeep {
		return p, errors.New("unsupported snapshot retention count")
	}
	p.ID = model.ID()
	var s virt.Checkpoint
	var next virt.CheckpointChain
	unused := ""
	if create {
		if len(chain) >= virt.MaxCheckpointDepth || len(chain) >= virt.MaxSnapshotKeep && keep == 0 {
			return p, errors.New("snapshot chain is full; retire the oldest point before creating another")
		}
		if strings.EqualFold(ch.Target, "Base") {
			return p, errors.New("Base is reserved in the native snapshot catalogue")
		}
		s, e = virt.NewCheckpoint(source, p.ID, ch.Target, ch.Value)
		if e != nil {
			return p, e
		}
		unused = s.Name
		next = append(slices.Clone(chain), s)
		if e = next.Validate(ch.VMID); e != nil {
			return p, e
		}
		if e = admitOwnershipDocument(chain, s); e != nil {
			return p, e
		}
	} else {
		if len(chain) == 0 || chain[0].Name != ch.Target {
			return p, errors.New("only the oldest managed checkpoint can be retired")
		}
		s = chain[0]
		next = chain.AfterOldest()
	}
	root := s
	if len(chain) > 0 {
		root = chain[0]
	}
	if source.Name != root.VM || len(source.Disks) != len(root.Disks) {
		return p, errors.New("VM identity or disk membership changed")
	}
	names, e := c.Virt.Call(ctx, "--readonly", "snapshot-list", s.UUID, "--name")
	if e != nil {
		return p, e
	}
	managed := map[string]bool{s.Name: true}
	for _, pt := range chain {
		managed[pt.Name] = true
	}
	for _, name := range strings.Split(string(names), "\n") {
		if managed[strings.TrimSpace(name)] {
			return p, errors.New("libvirt metadata conflicts with a managed snapshot name")
		}
	}
	seal, e := c.Virt.ChainCatalogue(s.VM, chain, unused)
	if e != nil {
		return p, e
	}
	mount, e := c.Virt.CatalogueStorageIdentity()
	if e != nil {
		return p, e
	}
	if _, e = c.Virt.CatalogueUpdate(s.VM, chain, next, seal); e != nil {
		return p, e
	}
	if e = c.Virt.ExclusiveLayout(ctx, root, diskLayouts(len(s.Disks), chain), chain, seal, create); e != nil {
		return p, e
	}
	pools, e := snapshotSpace(s)
	if e != nil {
		return p, e
	}
	resources := []string{"vm:" + ch.VMID, "storage-pool:" + statePool}
	for _, pool := range pools {
		if pool != statePool {
			resources = append(resources, "storage-pool:"+pool)
		}
	}
	if create {
		for _, d := range s.Disks {
			if e = requireAbsentAbsolute(d.Overlay); e != nil {
				return p, e
			}
		}
	}
	seen := map[string]bool{}
	for _, pt := range append(slices.Clone(chain), s) {
		for _, d := range pt.Disks {
			for _, file := range []string{d.Base, d.Overlay} {
				if !seen[file] {
					seen[file] = true
					resources = append(resources, "disk:"+file)
				}
			}
		}
	}
	raw, e := json.Marshal(s)
	if e != nil {
		return p, e
	}
	p.Change = ch
	p.Resources = resources
	p.BeforeScopes = map[string]model.ScopeValue{}
	p.Before = map[string]string{"checkpoint": string(raw), "chainRevision": rev, "stateDirectory": path, "stateIdentity": ident, "catalogue": seal, "catalogueMount": mount, "instance": source.VMRevision, "disks": fmt.Sprint(len(s.Disks)), "name": s.Name, "snapshotCount": strconv.Itoa(len(chain)), "keep": strconv.Itoa(keep)}
	p.Revision = model.Revision(source.Revision, path, ident, rev, mount, seal, ch.Target, ch.Value, ch.Kind, p.Before["keep"])
	p.Expires = time.Now().UTC().Add(2 * time.Minute)
	p.Summary = "Create a crash-consistent checkpoint across all writable disks."
	if create && keep > 0 {
		p.Summary += fmt.Sprintf(" After verification, keep the newest %d managed checkpoints.", keep)
	}
	if !create {
		p.Summary = "Retire the oldest checkpoint while preserving younger recovery points and current VM data."
	}
	return p, nil
}

type snapshotTask struct {
	c              *Coordinator
	r              *Repository
	j              model.Job
	cp             func(string) error
	root           virt.Checkpoint
	chain          virt.CheckpointChain
	revision, seal string
}

func (t *snapshotTask) guard(ctx context.Context) error {
	p := t.j.Plan
	if e := t.r.check(); e != nil {
		return e
	}
	if t.c.StateDirectory() != p.Before["stateDirectory"] || t.c.CheckIdle == nil {
		return errors.New("snapshot state storage or lock check unavailable")
	}
	if e := t.c.CheckIdle(ctx, t.j.ID); e != nil {
		return e
	}
	if p.Change.Kind == "snapshot.restore" {
		if _, e := t.c.Virt.StoppedXML(ctx, t.root.UUID); e != nil {
			return e
		}
	} else if e := t.c.Virt.RequireInstance(ctx, t.root.UUID, p.Before["instance"]); e != nil {
		return e
	}
	mount, e := t.c.Virt.CatalogueStorageIdentity()
	if e != nil || mount != p.Before["catalogueMount"] {
		return errors.New("catalogue mount changed")
	}
	seal, e := t.c.Virt.ChainCatalogue(t.root.VM, t.chain, "")
	if e != nil || seal != t.seal {
		return errors.New("catalogue changed after review")
	}
	_, rev, e := loadChain(t.r, t.root.UUID)
	if e != nil || rev != t.revision {
		return errors.New("checkpoint ownership changed after review")
	}
	return nil
}
func (t *snapshotTask) publish(ctx context.Context, next virt.CheckpointChain) error {
	if e := t.guard(ctx); e != nil {
		return e
	}
	expected, e := t.c.Virt.CatalogueUpdate(t.root.VM, t.chain, next, t.seal)
	if e != nil {
		return e
	}
	if e = t.c.Virt.SyncChainCatalogue(t.root.VM, t.chain, next, t.seal, t.j.Plan.Before["catalogueMount"]); e != nil {
		return e
	}
	if e = t.cp("snapshot_register"); e != nil {
		return e
	}
	if e = t.r.check(); e != nil {
		return e
	}
	seal, e := t.c.Virt.ChainCatalogue(t.root.VM, next, "")
	if e != nil || seal != model.Revision(string(expected)) {
		return errors.New("catalogue update was not verified")
	}
	rev, e := publishChain(t.r, t.root.UUID, t.revision, next)
	if e != nil {
		return e
	}
	t.chain = next
	t.revision = rev
	t.seal = seal
	return nil
}
func (t *snapshotTask) intent(ctx context.Context, s virt.Checkpoint, stage string) error {
	if e := t.cp(stage); e != nil {
		return e
	}
	if e := t.guard(ctx); e != nil {
		return e
	}
	return writeDocument(t.r.root, pendingFile(s.UUID), s)
}
func (t *snapshotTask) create(ctx context.Context, s virt.Checkpoint) error {
	original := s
	original.Disks = slices.Clone(s.Disks)
	if e := t.intent(ctx, original, "snapshot_create_intent"); e != nil {
		return e
	}
	if e := t.cp("snapshot_switch_disks"); e != nil {
		return e
	}
	if e := t.c.Virt.ExclusiveLayout(ctx, t.root, diskLayouts(len(s.Disks), t.chain), t.chain, t.seal, true); e != nil {
		return e
	}
	if e := t.guard(ctx); e != nil {
		return e
	}
	if e := t.c.Virt.CreateCheckpoint(ctx, s, false); e != nil {
		return e
	}
	for i := range s.Disks {
		if e := s.Disks[i].PinOverlay(); e != nil {
			return e
		}
	}
	next := append(slices.Clone(t.chain), s)
	for i := range s.Disks {
		if e := t.c.Virt.CheckLayout(ctx, t.root, i, next); e != nil {
			return e
		}
	}
	if e := t.cp("snapshot_sync_catalogue"); e != nil {
		return e
	}
	if e := t.publish(ctx, next); e != nil {
		return e
	}
	return removeRecord(t.r, pendingFile(s.UUID), original)
}
func (t *snapshotTask) retire(ctx context.Context, automatic bool) error {
	old := t.chain[0]
	next := t.chain.AfterOldest()
	if e := t.intent(ctx, old, "snapshot_retire_intent"); e != nil {
		return e
	}
	if _, e := snapshotSpace(old); e != nil {
		return e
	}
	if _, e := t.c.Virt.CatalogueUpdate(old.VM, t.chain, next, t.seal); e != nil {
		return e
	}
	layouts := diskLayouts(len(old.Disks), t.chain)
	for i, d := range old.Disks {
		if e := t.cp(fmt.Sprintf("snapshot_commit_%02d", i)); e != nil {
			return e
		}
		if e := t.c.Virt.ExclusiveLayout(ctx, old, layouts, t.chain, t.seal, false); e != nil {
			return e
		}
		if e := t.guard(ctx); e != nil {
			return e
		}
		if i == 0 && automatic && strconv.Itoa(t.c.keepSnapshots(old.UUID)) != t.j.Plan.Before["keep"] {
			return errors.New("snapshot retention policy changed before commit")
		}
		if len(next) > 0 {
			if e := t.c.Virt.CommitInterior(ctx, old, i, next, func() error { return t.guard(ctx) }); e != nil {
				return e
			}
		} else {
			if e := t.c.Virt.CommitCheckpoint(ctx, old, d); e != nil {
				return e
			}
			if e := t.cp(fmt.Sprintf("snapshot_pivot_%02d", i)); e != nil {
				return e
			}
			if e := t.c.Virt.PivotCheckpoint(ctx, old, d, func() error { return t.guard(ctx) }); e != nil {
				return e
			}
			if e := t.c.Virt.WaitBase(ctx, old, d); e != nil {
				return e
			}
		}
		layouts[i] = next
	}
	for i := range old.Disks {
		if e := t.c.Virt.CheckLayout(ctx, old, i, next); e != nil {
			return e
		}
	}
	if e := t.cp("snapshot_remove_catalogue"); e != nil {
		return e
	}
	if e := t.publish(ctx, next); e != nil {
		return e
	}
	for i, d := range old.Disks {
		if e := t.cp(fmt.Sprintf("snapshot_unlink_%02d", i)); e != nil {
			return e
		}
		if e := t.guard(ctx); e != nil {
			return e
		}
		for j := range old.Disks {
			if e := t.c.Virt.CheckLayout(ctx, old, j, next); e != nil {
				return e
			}
		}
		if e := t.c.Virt.RemoveOverlay(ctx, d); e != nil {
			return e
		}
	}
	return removeRecord(t.r, pendingFile(old.UUID), old)
}
func (c *Coordinator) runCheckpoint(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	s, e := plannedCheckpoint(p)
	if e != nil {
		return "", "", e
	}
	r, ident, _, e := c.destination(p.Before["stateDirectory"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if ident != p.Before["stateIdentity"] {
		return "", "", errors.New("checkpoint state directory changed")
	}
	chain, rev, e := loadChain(r, s.UUID)
	if e != nil || rev != p.Before["chainRevision"] {
		return "", "", errors.New("checkpoint chain changed")
	}
	root := s
	if len(chain) > 0 {
		root = chain[0]
	}
	t := snapshotTask{c: c, r: r, j: j, cp: cp, root: root, chain: chain, seal: p.Before["catalogue"], revision: rev}
	if p.Change.Kind == "snapshot.prune" {
		if e = t.retire(ctx, false); e != nil {
			return "", "", e
		}
		return "SNAPSHOT_PRUNED", "The oldest recovery point was retired. All remaining disk chains and overlay removal were verified.", nil
	}
	if e = t.create(ctx, s); e != nil {
		return "", "", e
	}
	keep, _ := strconv.Atoi(p.Before["keep"])
	count := 0
	for keep > 0 && len(t.chain) > keep {
		if keep != c.keepSnapshots(s.UUID) {
			return "SNAPSHOT_CREATED", "Snapshot created. Retention stopped because the policy changed.", nil
		}
		if e = t.retire(ctx, true); e != nil {
			return "", "", e
		}
		count++
	}
	return "SNAPSHOT_CREATED", fmt.Sprintf("Snapshot created. Retired %d older point(s). The managed chain contains %d point(s).", count, len(t.chain)), nil
}

func (c *Coordinator) inspectCheckpoint(ctx context.Context, j model.Job) (map[string]any, error) {
	if j.Plan.Before["chainRevision"] == "" {
		return c.inspectLegacyCheckpoint(ctx, j)
	}
	planned, e := plannedCheckpoint(j.Plan)
	if e != nil {
		return nil, e
	}
	r, ident, _, e := c.destination(j.Plan.Before["stateDirectory"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if ident != j.Plan.Before["stateIdentity"] {
		return nil, errors.New("checkpoint state directory changed")
	}
	chain, rev, e := loadChain(r, planned.UUID)
	if e != nil {
		return nil, e
	}
	outcomes := map[string]string{"managedPoints": strconv.Itoa(len(chain))}
	var pending virt.Checkpoint
	_, pe := readDocument(r.root, pendingFile(planned.UUID), &pending)
	clean := os.IsNotExist(pe)
	if !clean {
		outcomes["intent"] = "unresolved"
		if pe == nil {
			outcomes["affectedPoint"] = pending.Name
		}
	}
	current := planned
	if len(chain) > 0 {
		current = chain[0]
	}
	seal, e := c.Virt.ChainCatalogue(current.VM, chain, "")
	if e != nil {
		clean = false
		outcomes["catalogue"] = "conflict"
	} else {
		outcomes["catalogue"] = "verified"
	}
	for i, d := range current.Disks {
		if c.Virt.CheckLayout(ctx, current, i, chain) != nil {
			outcomes[d.Target] = "mixed_or_unknown"
			clean = false
		} else {
			outcomes[d.Target] = "chain_verified"
		}
	}
	// When the interrupted request never registered a point, retained overlay
	// files or a native entry still demand inspection before releasing locks.
	found := false
	for _, pt := range chain {
		if pt.ID == planned.ID {
			found = true
		}
	}
	if !found {
		if _, e = c.Virt.ChainCatalogue(current.VM, chain, planned.Name); e != nil {
			clean = false
		}
		for _, d := range planned.Disks {
			if requireAbsentAbsolute(d.Overlay) != nil {
				clean = false
			}
		}
	}
	raw, _ := json.Marshal(outcomes)
	return map[string]any{"outcomes": outcomes, "revision": model.Revision(string(raw), rev, seal, j.Plan.Revision), "canResolve": clean}, nil
}

func snapshotSpace(s virt.Checkpoint) ([]string, error) {
	mounts, e := storage.SystemMounts()
	if e != nil {
		return nil, e
	}
	byPool := map[string]uint64{}
	var pools []string
	for _, d := range s.Disks {
		m, e := storage.VerifyPool(d.Base, mounts)
		if e != nil {
			return nil, e
		}
		if _, ok := byPool[m.Path]; !ok {
			pools = append(pools, m.Path)
		}
		byPool[m.Path] += uint64(d.Bytes) + (16 << 20)
	}
	for _, pool := range pools {
		if e := storage.RequireSpace(pool, byPool[pool]); e != nil {
			return nil, e
		}
	}
	return pools, nil
}

func admitOwnershipDocument(chain virt.CheckpointChain, s virt.Checkpoint) error {
	// Reserve room for the inode identity recorded after the atomic switch.
	bounded := s
	bounded.Disks = slices.Clone(s.Disks)
	for i := range bounded.Disks {
		bounded.Disks[i].OverlayID = strings.Repeat("x", 128)
	}
	raw, e := json.MarshalIndent(chainValue(append(slices.Clone(chain), bounded)), "", "  ")
	var encoded json.RawMessage
	if e != nil || len(raw)+1 > maxManifest || decodeDocument(raw, &encoded) != nil {
		return errors.New("snapshot ownership document exceeds the recovery limit")
	}
	return nil
}
