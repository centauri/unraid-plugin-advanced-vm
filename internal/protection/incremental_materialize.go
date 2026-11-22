// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

func (c *Coordinator) reviewMaterialize(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	verifyOnly := ch.Kind == "backup.verify-chain"
	if (verifyOnly && ch.Mode != "verify" || !verifyOnly && ch.Mode != "standalone") || !setID.MatchString(ch.Target) || ch.Value != "" {
		return p, errors.New("Select a completed incremental point to materialize.")
	}
	path := c.BackupDirectory()
	r, identity, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	chain, e := r.incrementalChain(ctx, ch.Target)
	if e != nil {
		return p, e
	}
	m := chain[len(chain)-1]
	if m.Point.VMID != ch.VMID {
		return p, errors.New("Incremental point belongs to a different VM.")
	}
	bytes, maxDisk := uint64(32<<20), uint64(0)
	for _, d := range m.Point.Disks {
		bytes += uint64(d.Bytes)
		maxDisk = max(maxDisk, uint64(d.Bytes))
	}
	bytes += 2 * maxDisk
	if verifyOnly {
		bytes = 0
	} else if e = r.space(bytes); e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Revision: model.Revision(path, identity, incrementalRecordDigest(m)), Expires: time.Now().UTC().Add(2 * time.Minute), Resources: []string{scope(path, ch.VMID), "storage-pool:" + pool}, BeforeScopes: map[string]model.ScopeValue{}, Before: map[string]string{"repository": path, "repositoryIdentity": identity, "parentRevision": incrementalRecordDigest(m), "vmName": m.Name, "bytes": fmt.Sprint(bytes)}, Summary: "Verify the complete dependency chain and reconstruct a new independent full disk backup on the backup pool. No VM is defined or started. The original chain is preserved. This disk-only set excludes firmware, TPM and guest memory."}
	if verifyOnly {
		p.Summary = "Read and verify the configuration and disk artifacts of every ancestor in the selected incremental chain."
	}
	return p, nil
}
func (c *Coordinator) runMaterialize(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	r, identity, _, e := c.destination(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["repositoryIdentity"] {
		return "", "", errors.New("Incremental repository identity changed.")
	}
	chain, e := r.incrementalChain(ctx, p.Change.Target)
	if e != nil {
		return "", "", e
	}
	last := chain[len(chain)-1]
	if incrementalRecordDigest(last) != p.Before["parentRevision"] {
		return "", "", errors.New("Incremental restore point changed after review.")
	}
	if e = cp("incremental_verify_chain"); e != nil {
		return "", "", e
	}
	for _, m := range chain {
		if e = r.verifyIncremental(ctx, m); e != nil {
			return "", "", e
		}
	}
	if p.Change.Kind == "backup.verify-chain" {
		fresh, err := r.incrementalChain(ctx, p.Change.Target)
		if err != nil || len(fresh) != len(chain) {
			return "", "", errors.New("The incremental chain changed during verification.")
		}
		for i := range chain {
			if incrementalRecordDigest(fresh[i]) != incrementalRecordDigest(chain[i]) {
				return "", "", errors.New("The incremental chain changed during verification.")
			}
		}
		if e = r.check(); e != nil {
			return "", "", e
		}
		return "INCREMENTAL_CHAIN_VERIFIED", "Stored incremental artifacts and checksums were verified through the selected restore point.", nil
	}
	i := Intent{Version: ManifestVersion, ID: p.ID, JobID: j.ID, VMID: last.Point.VMID, VMName: last.Name, Created: time.Now().UTC(), Mode: "live-disks", Consistency: last.Point.Consistency, Artifacts: []ArtifactSpec{{Name: "config.xml", Role: "config", Bytes: last.ConfigBytes}}}
	for index, d := range last.Point.Disks {
		i.Artifacts = append(i.Artifacts, ArtifactSpec{Name: fmt.Sprintf("disk-%02d.raw", index), Role: "disk", Target: d.Target, Format: "raw", Bytes: d.Bytes})
	}
	if e = cp("incremental_prepare_full_set"); e != nil {
		return "", "", e
	}
	stage, e := r.Begin(i)
	if e != nil {
		return "", "", e
	}
	defer stage.Close()
	root, e := r.incRoot(last.Point.ID)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	config, e := regular(root, "config.xml", last.ConfigBytes)
	if e != nil {
		return "", "", e
	}
	e = stage.WriteArtifact(ctx, "config.xml", config)
	config.Close()
	if e != nil {
		return "", "", e
	}
	if stage.sums["config.xml"] != last.ConfigSHA256 {
		return "", "", errors.New("Incremental configuration changed during staging.")
	}
	for index, d := range last.Point.Disks {
		if e = cp("incremental_materialize_" + d.Target); e != nil {
			return "", "", e
		}
		e = stage.ProduceRaw(ctx, fmt.Sprintf("disk-%02d.raw", index), func(ctx context.Context, out *os.File) error {
			if e := out.Truncate(0); e != nil {
				return e
			}
			return guardDuring(ctx, stage.check, func(ctx context.Context) error {
				_, e := r.reconstructIncremental(ctx, chain, d.Target, stage.root, out, stage.check)
				return e
			})
		})
		if e != nil {
			return "", "", e
		}
		if stage.sums[fmt.Sprintf("disk-%02d.raw", index)] != d.ImageSHA256 {
			return "", "", errors.New("Materialized image readback differs from the incremental point.")
		}
	}
	fresh, e := r.incrementalChain(ctx, last.Point.ID)
	if e != nil {
		return "", "", e
	}
	if incrementalRecordDigest(fresh[len(fresh)-1]) != p.Before["parentRevision"] {
		return "", "", errors.New("Incremental manifest changed before publication.")
	}
	if e = cp("incremental_publish_full_set"); e != nil {
		return "", "", e
	}
	if _, e = stage.Publish(ctx); e != nil {
		return "", "", e
	}
	return "INCREMENTAL_MATERIALIZED", "A new independent disk backup was verified and published. Open it in Backups for file recovery, supported VM restore or external copy. The incremental chain was preserved.", nil
}
func (c *Coordinator) inspectIncremental(ctx context.Context, j model.Job) (map[string]any, error) {
	if j.Plan.Change.Kind == retrieveChain {
		return c.inspectBackup(ctx, j)
	}
	if j.Plan.Change.Kind == copyChain {
		_, store, e := c.externalTarget(j.Plan.Change.Value)
		if e != nil {
			return nil, e
		}
		defer store.Close()
		if store.Identity() != j.Plan.Before["storeIdentity"] {
			return nil, errors.New("Incremental transfer destination changed.")
		}
		_, e = readRemoteChain(ctx, store, j.Plan.Change.Target)
		state := "complete"
		if os.IsNotExist(e) {
			state = "incomplete"
		} else if e != nil {
			return nil, e
		}
		return map[string]any{"canResolve": true, "revision": model.Revision(j.ID, state), "outcomes": map[string]string{"remotePoint": state}, "guidance": "Review a new transfer to verify all remote chunks. Existing objects are preserved."}, nil
	}
	if j.Plan.Change.Kind == "backup.prune-chains" || strings.HasPrefix(j.Stage, "chain_") {
		return c.inspectChainCleanup(ctx, j)
	}
	if j.Plan.Change.Kind == "backup.verify-chain" {
		return map[string]any{"workflow": true, "canResolve": true, "revision": model.Revision(j.ID, j.Stage), "outcomes": map[string]string{"verification": "incomplete"}, "guidance": "The interrupted check produced no integrity result. Run a fresh verification."}, nil
	}
	if j.Plan.Change.Kind == "backup.materialize" {
		return c.inspectBackup(ctx, j)
	}
	p := j.Plan
	r, e := c.repository(p.Before["repository"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	outcomes := map[string]string{"point": "absent", "checkpoint": "not_checked", "domainJob": "unknown", "replay": "never"}
	canResolve := false
	root, e := r.incRoot(p.ID)
	if e == nil {
		root.Close()
		outcomes["point"] = "incomplete"
		if m, e := r.readIncremental(p.ID); e == nil {
			if m.JobID != j.ID {
				return nil, errors.New("Incremental point belongs to another task.")
			}
			outcomes["point"] = "completed"
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	if e = c.Virt.IdleDomainJob(ctx, p.Change.VMID); e == nil {
		outcomes["domainJob"] = "idle"
		canResolve = true
	}
	names, e := c.Virt.BackupCheckpoints(ctx, p.Change.VMID)
	if e != nil {
		outcomes["checkpoint"] = "unknown"
		canResolve = false
	} else {
		outcomes["checkpoint"] = "absent"
		for _, name := range names {
			if name == "avm-"+p.ID {
				outcomes["checkpoint"] = "retained; it is not a completed recovery point by itself"
			}
		}
	}
	if p.Change.Value == "filesystem" {
		state, e := c.Virt.FreezeStatus(ctx, p.Change.VMID)
		outcomes["filesystems"] = state
		if e != nil || state != "thawed" {
			canResolve = false
		}
	}
	raw, _ := json.Marshal(outcomes)
	return map[string]any{"workflow": true, "canResolve": canResolve, "revision": model.Revision(j.ID, string(raw)), "outcomes": outcomes, "guidance": "No checkpoint or file is replayed or deleted. Preserve incomplete data. A manual continuation from the last completed point is reviewed again; automatic schedules remain paused while incomplete points exist."}, nil
}

// A tracked image graph cannot be changed by another plugin workflow until its
// checkpoints have been explicitly retired. Native-manager changes are detected
// by the saved-definition/source signature at the next incremental admission.
func (c *Coordinator) guardIncrementalGraph(ctx context.Context, ch model.Change) error {
	if !strings.HasPrefix(ch.Kind, "snapshot.") && ch.Kind != "disk.relocate" && ch.Kind != "disk.grow" && ch.Kind != "vm.relocate" && !(ch.Kind == "restore.define" && ch.Mode == originalIdentity) {
		return nil
	}
	// Only enforce when this plugin has recorded a chain for this VM. Unrelated
	// existing installations retain their previous capability-check behavior.
	if c.BackupDirectory == nil || c.BackupDirectory() == "" {
		return nil
	}
	r, e := c.repository(c.BackupDirectory())
	if e != nil {
		return e
	}
	defer r.Close()
	sets, e := r.List(ctx)
	if e != nil {
		return e
	}
	for _, s := range sets {
		if s.VMID == ch.VMID && strings.HasPrefix(s.Mode, "incremental") {
			names, e := c.Virt.BackupCheckpoints(ctx, ch.VMID)
			if e != nil {
				return e
			}
			if len(names) > 0 {
				return errors.New("Backup checkpoint tracking is active. Disk-chain changes are blocked to preserve incremental backup continuity.")
			}
			return nil
		}
	}
	return nil
}
