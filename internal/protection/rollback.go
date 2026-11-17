// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func (c *Coordinator) reviewRollback(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "snapshot.restore" || ch.Mode != "stopped-disks" || !vmID.MatchString(ch.VMID) || !setID.MatchString(id) || ch.Target == "" || ch.Value != "" || ch.Format != "" || ch.Extra != "" {
		return p, errors.New("invalid snapshot restore request")
	}
	if !c.SnapshotWritable || c.StateDirectory == nil {
		return p, errors.New("snapshot restore requires the validated native catalogue adapter")
	}
	path := c.StateDirectory()
	r, identity, pool, e := c.destination(path)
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
	index := slices.IndexFunc(chain, func(s virt.Checkpoint) bool { return s.Name == ch.Target })
	if index < 0 {
		return p, errors.New("selected snapshot is not a managed recovery point")
	}
	if len(chain) >= virt.MaxSnapshotKeep {
		return p, errors.New("retire the oldest snapshot to make room for the pre-restore point")
	}
	name := "BeforeRestore-" + id[:12]
	seal, e := c.Virt.ChainCatalogue(chain[0].VM, chain, name)
	if e != nil {
		return p, e
	}
	names, e := c.Virt.Call(ctx, "--readonly", "snapshot-list", ch.VMID, "--name")
	if e != nil {
		return p, e
	}
	for _, native := range strings.Split(string(names), "\n") {
		if native == name || slices.ContainsFunc(chain, func(s virt.Checkpoint) bool { return s.Name == native }) {
			return p, errors.New("libvirt metadata conflicts with managed snapshot ownership")
		}
	}
	mount, e := c.Virt.CatalogueStorageIdentity()
	if e != nil {
		return p, e
	}
	source, e := c.Virt.OfflineCheckpoint(ctx, chain, chain, seal, true)
	if e != nil {
		return p, e
	}
	point, e := virt.NewCheckpoint(source, id, name, "Disk state before restoring "+ch.Target)
	if e != nil {
		return p, e
	}
	next := append(slices.Clone(chain), point)
	if e = next.Validate(ch.VMID); e != nil {
		return p, e
	}
	if e = admitOwnershipDocument(chain, point); e != nil {
		return p, e
	}
	catalogueBytes, e := c.Virt.CatalogueUpdate(point.VM, chain, next, seal)
	if e != nil {
		return p, e
	}
	nextXML, e := virt.RollbackDefinition(source.XML, point, restoreUUID(id))
	if e != nil {
		return p, e
	}
	expected, e := virt.RollbackXMLRevision(nextXML)
	if e != nil {
		return p, e
	}
	pools, e := snapshotSpace(point)
	if e != nil {
		return p, e
	}
	resources := []string{"vm:" + point.UUID, "storage-pool:" + pool}
	for _, v := range pools {
		if v != pool {
			resources = append(resources, "storage-pool:"+v)
		}
	}
	var total int64
	for _, d := range point.Disks {
		if e = requireAbsentAbsolute(d.Overlay); e != nil {
			return p, e
		}
		resources = append(resources, "disk:"+d.Overlay)
		total += d.Bytes + (16 << 20)
	}
	for _, f := range source.Files {
		resources = append(resources, "disk:"+f.Path)
	}
	raw, e := json.Marshal(point)
	if e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Resources: resources, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Restore all managed disks of this stopped VM and retain its previous state as a new snapshot.", Before: map[string]string{
		"name": ch.Target, "safetyPoint": name, "checkpoint": string(raw), "source": source.Revision, "originalXML": model.Revision(source.XML), "expectedXML": expected, "disks": fmt.Sprint(len(point.Disks)), "bytes": fmt.Sprint(total), "selectedID": chain[index].ID, "oldFiles": rollbackFileSeal(source.Files, nil), "nextCatalogue": model.Revision(string(catalogueBytes)),
		"stateDirectory": path, "stateIdentity": identity, "chainRevision": rev, "catalogueMount": mount, "catalogue": seal}}
	p.Revision = model.Revision(ch.Kind, ch.VMID, ch.Target, id, source.Revision, rev, path, identity, seal, mount, expected)
	return p, nil
}

func (c *Coordinator) runRollback(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	var point virt.Checkpoint
	if e := json.Unmarshal([]byte(p.Before["checkpoint"]), &point); e != nil {
		return "", "", e
	}
	if point.ID != p.ID || point.UUID != p.Change.VMID || point.Name != p.Before["safetyPoint"] {
		return "", "", errors.New("rollback identity changed")
	}
	if e := point.Validate(); e != nil {
		return "", "", e
	}
	r, identity, _, e := c.destination(p.Before["stateDirectory"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["stateIdentity"] {
		return "", "", errors.New("state directory changed")
	}
	chain, rev, e := loadChain(r, point.UUID)
	if e != nil || rev != p.Before["chainRevision"] {
		return "", "", errors.New("snapshot chain changed before restore")
	}
	index := slices.IndexFunc(chain, func(s virt.Checkpoint) bool { return s.ID == p.Before["selectedID"] && s.Name == p.Change.Target })
	if index < 0 {
		return "", "", errors.New("selected snapshot no longer exists")
	}
	selected := chain[index]
	original := point
	original.Disks = slices.Clone(point.Disks)
	t := snapshotTask{c: c, r: r, j: j, cp: cp, root: chain[0], chain: chain, revision: rev, seal: p.Before["catalogue"]}
	before := func() (virt.BackupCapture, error) {
		if e := t.guard(ctx); e != nil {
			return virt.BackupCapture{}, e
		}
		source, e := c.Virt.OfflineCheckpoint(ctx, chain, chain, t.seal, true)
		if e == nil && source.Revision != p.Before["source"] {
			e = errors.New("offline source or definition changed during snapshot restore")
		}
		return source, e
	}
	if e = t.intent(ctx, original, "rollback_prepare"); e != nil {
		return "", "", e
	}
	for i := range point.Disks {
		if e = cp(fmt.Sprintf("rollback_stage_%02d", i)); e != nil {
			return "", "", e
		}
		if e = virt.PrepareRollbackDisk(ctx, point.Disks[i], selected.Disks[i], func() error { _, e := before(); return e }); e != nil {
			return "", "", e
		}
		if e = point.Disks[i].PinOverlay(); e != nil {
			return "", "", e
		}
	}
	// Validate every prepared disk again immediately before switching the VM.
	// A staged image may have been replaced while later disks were being copied.
	versions, e := c.Virt.VerifyRollbackDisks(ctx, point, selected)
	if e != nil {
		return "", "", e
	}
	source, e := before()
	if e != nil {
		return "", "", e
	}
	definition, e := virt.RollbackDefinition(source.XML, point, restoreUUID(p.ID))
	if e != nil {
		return "", "", e
	}
	if e = writeDocument(r.root, rollbackReady(p), rollbackReceipt{Point: point, Versions: versions}); e != nil {
		return "", "", e
	}
	if e = cp("rollback_define"); e != nil {
		return "", "", e
	}
	if _, e = before(); e != nil {
		return "", "", e
	}
	if e = c.Virt.CheckRollbackVersions(point, versions); e != nil {
		return "", "", e
	}
	if e = c.Virt.DefineRollback(ctx, point.UUID, source.XML, definition); e != nil {
		return "", "", e
	}
	if e = cp("rollback_verify_definition"); e != nil {
		return "", "", e
	}
	next := append(slices.Clone(chain), point)
	after, e := c.Virt.OfflineCheckpoint(ctx, next, chain, t.seal, true)
	if e != nil {
		return "", "", e
	}
	xmlRev, e := virt.RollbackXMLRevision(after.XML)
	if e != nil || xmlRev != p.Before["expectedXML"] {
		return "", "", errors.New("restored definition differs from the reviewed disk switch")
	}
	for _, f := range source.Files {
		if !slices.Contains(after.Files, f) {
			return "", "", errors.New("previous disk state changed before verification")
		}
	}
	if e = c.Virt.CheckRollbackVersions(point, versions); e != nil {
		return "", "", e
	}
	if e = cp("rollback_publish_point"); e != nil {
		return "", "", e
	}
	if e = t.publish(ctx, next); e != nil {
		return "", "", e
	}
	if e = verifyRegisteredRollback(ctx, t, p, point, versions); e != nil {
		return "", "", e
	}
	if e = removeRecord(r, pendingFile(point.UUID), original); e != nil {
		return "", "", e
	}
	if e = cp("rollback_registration_verified"); e != nil {
		return "", "", e
	}
	return "SNAPSHOT_RESTORED", fmt.Sprintf("Restored disks to %s. The VM is stopped. Its previous disk state is available as %s.", selected.Name, point.Name), nil
}
