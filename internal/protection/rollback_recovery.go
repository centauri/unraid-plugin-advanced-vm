// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type rollbackReceipt struct {
	Point    virt.Checkpoint
	Versions []string
}

func rollbackReady(p model.Plan) string { return "rollback-ready-" + p.ID + ".json" }
func rollbackFileSeal(files []virt.BackupFile, exclude []virt.CheckpointDisk) string {
	omit := map[string]bool{}
	for _, d := range exclude {
		omit[d.Overlay] = true
	}
	var stamps []string
	for _, f := range files {
		if !omit[f.Path] {
			stamps = append(stamps, f.Path, f.Identity)
		}
	}
	return model.Revision(stamps...)
}
func discardReceipt(r *Repository, p model.Plan, point virt.Checkpoint) error {
	var record rollbackReceipt
	if e := r.check(); e != nil {
		return e
	}
	_, e := readDocument(r.root, rollbackReady(p), &record)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(record.Point, point) {
		return errors.New("rollback verification record changed")
	}
	if e = r.root.Remove(rollbackReady(p)); e != nil {
		return e
	}
	return syncDirectory(r.root)
}
func verifyRegisteredRollback(ctx context.Context, t snapshotTask, p model.Plan, point virt.Checkpoint, versions []string) error {
	if t.seal != p.Before["nextCatalogue"] {
		return errors.New("restored catalogue differs from reviewed result")
	}
	if e := t.guard(ctx); e != nil {
		return e
	}
	observed, e := t.c.Virt.OfflineCheckpoint(ctx, t.chain, t.chain, t.seal, false)
	if e != nil {
		return e
	}
	definition, e := virt.RollbackXMLRevision(observed.XML)
	if e != nil || definition != p.Before["expectedXML"] || rollbackFileSeal(observed.Files, point.Disks) != p.Before["oldFiles"] {
		return errors.New("restored disks or VM configuration changed before registration completed")
	}
	return t.c.Virt.CheckRollbackVersions(point, versions)
}

// Recovery may finish only metadata. It never issues a define, image write,
// guest power command or disk removal.
type rollbackObservation struct {
	state, catalogue, owner, action, revision string
	chain, next                               virt.CheckpointChain
	original                                  virt.Checkpoint
	receipt                                   rollbackReceipt
	held                                      bool
}

func (o rollbackObservation) result() map[string]any {
	return map[string]any{"outcomes": map[string]string{"definition": o.state, "nativeCatalogue": o.catalogue, "ownership": o.owner, "preRestorePoint": o.original.Name}, "canResolve": false, "rollbackAction": o.action, "revision": o.revision}
}
func (c *Coordinator) observeRollback(ctx context.Context, j model.Job, r *Repository) (rollbackObservation, error) {
	p := j.Plan
	var o rollbackObservation
	if e := json.Unmarshal([]byte(p.Before["checkpoint"]), &o.original); e != nil {
		return o, e
	}
	s := o.original
	if s.ID != p.ID || s.UUID != p.Change.VMID || s.Validate() != nil {
		return o, errors.New("invalid restore recovery record")
	}
	o.state, o.catalogue, o.owner = "unknown", "unknown", "unknown"
	chain, rev, e := loadChain(r, s.UUID)
	if e != nil {
		return o, e
	}
	o.chain = chain
	if len(chain) == 0 {
		return o, nil
	}
	var intent virt.Checkpoint
	_, e = readDocument(r.root, pendingFile(s.UUID), &intent)
	switch {
	case e == nil:
		if !reflect.DeepEqual(intent, s) {
			return o, nil
		}
		o.held = true
	case !os.IsNotExist(e):
		return o, e
	}
	raw, e := c.Virt.StoppedXML(ctx, s.UUID)
	if e != nil {
		return o, nil
	}
	xmlRev, e := virt.RollbackXMLRevision(raw)
	if e != nil {
		return o, e
	}
	if model.Revision(raw) == p.Before["originalXML"] {
		o.state = "previous_disk_mapping"
	} else if xmlRev == p.Before["expectedXML"] {
		o.state = "restored_disk_mapping"
	}
	if rev == p.Before["chainRevision"] {
		o.owner = "original"
	} else if chain[len(chain)-1].ID == s.ID {
		o.owner = "restored"
	} else {
		return o, nil
	}
	mount, e := c.Virt.CatalogueStorageIdentity()
	if e != nil || mount != p.Before["catalogueMount"] {
		return o, nil
	}
	if e = c.CheckIdle(ctx, j.ID); e != nil {
		return o, e
	}
	old := chain
	if o.owner == "restored" {
		old = chain[:len(chain)-1]
	}
	if len(old) == 0 {
		return o, nil
	}
	oldSeal, e := c.Virt.ChainCatalogue(s.VM, old, s.Name)
	if e == nil && oldSeal == p.Before["catalogue"] {
		o.catalogue = "original"
	}
	_, e = readDocument(r.root, rollbackReady(p), &o.receipt)
	hasReceipt := e == nil
	if e != nil && !os.IsNotExist(e) {
		return o, e
	}
	if hasReceipt {
		unpinned := o.receipt.Point
		unpinned.Disks = slices.Clone(unpinned.Disks)
		for i := range unpinned.Disks {
			unpinned.Disks[i].OverlayID = ""
		}
		if !reflect.DeepEqual(s, unpinned) || len(o.receipt.Versions) != len(s.Disks) {
			return o, nil
		}
		o.next = append(slices.Clone(old), o.receipt.Point)
	}
	if o.next != nil {
		if o.next.Validate(s.UUID) != nil {
			return o, nil
		}
		if o.owner == "restored" && !reflect.DeepEqual(o.next, chain) {
			return o, nil
		}
		seal, e := c.Virt.ChainCatalogue(s.VM, o.next, "")
		if e == nil && seal == p.Before["nextCatalogue"] {
			o.catalogue = "restored"
		}
	}
	switch o.state {
	case "previous_disk_mapping":
		if o.owner != "original" || o.catalogue != "original" {
			return o, nil
		}
		observed, e := c.Virt.OfflineCheckpoint(ctx, old, old, oldSeal, false)
		if e != nil || observed.Revision != p.Before["source"] {
			return o, nil
		}
		o.action = "abandon"
	case "restored_disk_mapping":
		if o.next == nil || o.catalogue == "unknown" || o.owner == "restored" && o.catalogue != "restored" {
			return o, nil
		}
		native := old
		seal := p.Before["catalogue"]
		if o.catalogue == "restored" {
			native = o.next
			seal = p.Before["nextCatalogue"]
		}
		observed, e := c.Virt.OfflineCheckpoint(ctx, o.next, native, seal, false)
		if e != nil || rollbackFileSeal(observed.Files, s.Disks) != p.Before["oldFiles"] {
			return o, nil
		}
		if hasReceipt && c.Virt.CheckRollbackVersions(o.receipt.Point, o.receipt.Versions) != nil {
			return o, nil
		}
		o.action = "finish"
	}
	if o.action != "" {
		o.revision = model.Revision(p.Revision, rev, xmlRev, o.action, o.catalogue, o.owner)
	}
	return o, nil
}
func (c *Coordinator) restoreRepository(p model.Plan) (*Repository, error) {
	if c.StateDirectory == nil || p.Before["stateDirectory"] != c.StateDirectory() || c.CheckIdle == nil {
		return nil, errors.New("restore the original state directory before inspection")
	}
	r, id, _, e := c.destination(c.StateDirectory())
	if e != nil {
		return nil, e
	}
	if id != p.Before["stateIdentity"] {
		r.Close()
		return nil, errors.New("restore the original state pool before inspection")
	}
	return r, nil
}
func (c *Coordinator) inspectRollback(ctx context.Context, j model.Job) (map[string]any, error) {
	r, e := c.restoreRepository(j.Plan)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	o, e := c.observeRollback(ctx, j, r)
	if e != nil {
		return nil, e
	}
	return o.result(), nil
}
func (c *Coordinator) ReconcileRollback(ctx context.Context, j model.Job, revision string) (bool, error) {
	p := j.Plan
	r, e := c.restoreRepository(p)
	if e != nil {
		return false, e
	}
	defer r.Close()
	o, e := c.observeRollback(ctx, j, r)
	if e != nil {
		return false, e
	}
	if revision == "" || o.revision != revision || o.action == "" {
		return false, errors.New("inspect the stopped VM and its current restore evidence again")
	}
	if o.action == "finish" {
		if o.catalogue == "original" {
			if e = c.Virt.SyncChainCatalogue(o.original.VM, o.chain, o.next, p.Before["catalogue"], p.Before["catalogueMount"]); e != nil {
				return false, e
			}
		}
		seal, e := c.Virt.ChainCatalogue(o.original.VM, o.next, "")
		if e != nil || seal != p.Before["nextCatalogue"] {
			return false, errors.New("native catalogue verification failed")
		}
		if o.owner == "original" {
			if _, e = publishChain(r, o.original.UUID, p.Before["chainRevision"], o.next); e != nil {
				return false, e
			}
		}
		checked, e := c.observeRollback(ctx, j, r)
		if e != nil || checked.action != "finish" || checked.owner != "restored" || checked.catalogue != "restored" {
			return false, errors.New("restored snapshot registration requires inspection")
		}
	}
	if o.held {
		if e = removeRecord(r, pendingFile(o.original.UUID), o.original); e != nil {
			return false, e
		}
	}
	return o.action == "finish", nil
}

// A crash between registration and the terminal SQLite commit must leave the
// proof available for reconciliation. A leftover terminal proof is harmless.
func (c *Coordinator) ReleaseRollbackProof(j model.Job) {
	p := j.Plan
	if p.Change.Kind != "snapshot.restore" || (j.Code != "SNAPSHOT_RESTORED" && j.Code != "RESTORE_NOT_APPLIED") || !j.Terminal() {
		return
	}
	r, e := c.restoreRepository(p)
	if e != nil {
		return
	}
	defer r.Close()
	var receipt rollbackReceipt
	if _, e = readDocument(r.root, rollbackReady(p), &receipt); e != nil {
		return
	}
	if receipt.Point.ID == p.ID && receipt.Point.UUID == p.Change.VMID && receipt.Point.Name == p.Before["safetyPoint"] {
		_ = discardReceipt(r, p, receipt.Point)
	}
}
