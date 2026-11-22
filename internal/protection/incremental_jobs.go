// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

func incrementalAction(kind string) bool {
	return kind == copyChain || kind == retrieveChain || kind == "backup.incremental" || kind == "backup.verify-chain" || kind == "backup.materialize" || kind == "backup.prune-chains"
}
func incrementalSourceKey(s virt.BackupCapture) string {
	type sourceFile struct{ Path, Role, Identity string }
	files := []sourceFile{}
	for _, f := range s.Files {
		files = append(files, sourceFile{f.Path, f.Role, f.Identity})
	}
	raw, _ := json.Marshal([]any{s.VMID, s.XML, s.Disks, files})
	return model.Revision(string(raw))
}
func (c *Coordinator) reviewIncremental(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !incrementalAction(ch.Kind) || !vmID.MatchString(ch.VMID) || ch.Extra != "" || ch.Format != "" || ch.NetworkType != "" || ch.AccessVLAN != 0 || ch.CapacityMiB != 0 {
		return p, errors.New("Invalid incremental backup request.")
	}
	if ch.Kind == copyChain || ch.Kind == retrieveChain {
		return c.reviewChainTransfer(ctx, ch, id)
	}
	if ch.Kind == "backup.prune-chains" {
		return c.reviewChainCleanup(ctx, ch, id)
	}
	if ch.Kind == "backup.materialize" || ch.Kind == "backup.verify-chain" {
		return c.reviewMaterialize(ctx, ch, id)
	}
	if (ch.Mode != "base" && ch.Mode != "next" && ch.Mode != "auto") || (ch.Value != "crash" && ch.Value != "filesystem") || (ch.Mode == "next" && !setID.MatchString(ch.Target)) || (ch.Mode != "next" && ch.Target != "") {
		return p, errors.New("Select a full base or a completed incremental parent.")
	}
	retention := c.chainPolicy(ch.VMID)
	source, e := c.Virt.CaptureLive(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	for _, d := range source.Disks {
		if d.Format != "qcow2" {
			return p, errors.New("Incremental capture currently requires QCOW2 for every writable disk. Use an independent full backup for RAW disks.")
		}
	}
	if e = c.Virt.CheckIncrementalSources(ctx, source); e != nil {
		return p, e
	}
	timeline, e := c.Virt.Snapshots(ctx, ch.VMID)
	if e != nil || !timeline.Complete || len(timeline.Entries) != 0 {
		return p, errors.New("Incremental capture requires a verified empty snapshot inventory. Existing snapshots are preserved.")
	}
	if e = c.Virt.IdleDomainJob(ctx, ch.VMID); e != nil {
		return p, e
	}
	if ch.Value == "filesystem" {
		s, e := c.Virt.FreezeStatus(ctx, ch.VMID)
		if e != nil || s != "thawed" {
			return p, errors.New("Filesystem consistency requires a responding, thawed guest agent.")
		}
	}
	checkpoints, e := c.Virt.BackupCheckpoints(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if len(checkpoints) >= 64 {
		return p, errors.New("The backup checkpoint limit is reached. Preserve the chain and review consolidation before creating more points.")
	}
	for _, name := range checkpoints {
		if !strings.HasPrefix(name, "avm-") || !setID.MatchString(strings.TrimPrefix(name, "avm-")) {
			return p, errors.New("Another backup tool owns checkpoints for this VM. Incremental capture is unavailable.")
		}
	}
	path := c.BackupDirectory()
	r, identity, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	if e = r.noChainRetirement(""); e != nil {
		return p, e
	}
	parent := ch.Target
	if ch.Mode == "auto" {
		list, e := r.List(ctx)
		if e != nil {
			return p, e
		}
		var latest time.Time
		for _, s := range list {
			if s.VMID == ch.VMID && strings.HasPrefix(s.Mode, "incremental") {
				if s.Status != "completed" {
					return p, errors.New("An incomplete incremental capture needs inspection before automatic continuation.")
				}
				if s.Created != nil && s.Created.After(latest) {
					parent = s.ID
					latest = *s.Created
				}
			}
		}
	}
	parentRevision := ""
	sourceKey := incrementalSourceKey(source)
	if parent != "" {
		chain, e := r.incrementalChain(ctx, parent)
		if e != nil {
			return p, e
		}
		if ch.Mode == "auto" && retention.Keep > 0 && len(chain) >= retention.BaseEvery {
			parent = ""
		}
		if len(chain) >= 64 {
			return p, errors.New("The incremental chain limit is reached. Create and verify a new full base.")
		}
		if parent != "" {
			m := chain[len(chain)-1]
			if m.Point.VMID != ch.VMID || m.SourceKey != sourceKey {
				return p, errors.New("VM disk layout or saved configuration changed. Create a new full base.")
			}
			if e = c.Virt.VerifyBackupCheckpoint(ctx, ch.VMID, "avm-"+parent, source); e != nil {
				return p, e
			}
			parentRevision = incrementalRecordDigest(m)
		}
	}
	bytes, maxDisk := uint64(64<<20), uint64(0)
	resources := []string{"vm:" + ch.VMID, "storage-pool:" + pool, scope(path, ch.VMID)}
	for _, d := range source.Disks {
		bytes += uint64(d.Bytes)*3 + 16<<20
		maxDisk = max(maxDisk, uint64(d.Bytes))
		resources = append(resources, "disk:"+d.Path)
	}
	bytes += 2 * maxDisk
	if e = r.space(bytes); e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Revision: model.Revision(source.Revision, sourceKey, identity, path, parent, parentRevision, ch.Value, chainPolicyKey(retention)), Expires: time.Now().UTC().Add(2 * time.Minute), Resources: resources, BeforeScopes: map[string]model.ScopeValue{}, Before: map[string]string{"repository": path, "repositoryIdentity": identity, "sourceRevision": source.Revision, "sourceKey": sourceKey, "instance": source.VMRevision, "parent": parent, "parentRevision": parentRevision, "vmName": source.Name, "bytes": fmt.Sprint(bytes), "chainPolicy": chainPolicyKey(retention)}, Summary: "Capture all writable QCOW2 disks at one live boundary and retain the full dependency chain. Firmware, TPM and guest memory are excluded. Automatic full-backup retention never deletes these points."}
	if parent == "" {
		p.Summary += " This creates a new full base and starts checkpoint tracking."
		if policy := retention; policy.Keep > 0 {
			p.Before["chainKeep"] = fmt.Sprint(policy.Keep)
			p.Summary += fmt.Sprintf(" After verification, the enabled chain policy keeps %d complete chains and may remove older eligible chains.", policy.Keep)
		}
	} else {
		p.Summary += " Only changed blocks are transferred; verification reconstructs full images on the pool."
	}
	return p, nil
}

func (c *Coordinator) runIncremental(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	if j.Plan.Change.Kind == copyChain || j.Plan.Change.Kind == retrieveChain {
		return c.runChainTransfer(ctx, j, cp)
	}
	if j.Plan.Change.Kind == "backup.prune-chains" {
		return c.runChainCleanup(ctx, j, cp)
	}
	if j.Plan.Change.Kind == "backup.materialize" || j.Plan.Change.Kind == "backup.verify-chain" {
		code, msg, err := c.runMaterialize(ctx, j, cp)
		if err != nil && j.Plan.Change.Kind == "backup.verify-chain" {
			return "", "", chainVerificationError{err}
		}
		return code, msg, err
	}
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	source, e := c.Virt.CaptureLive(ctx, p.Change.VMID)
	if e != nil || source.Revision != p.Before["sourceRevision"] {
		return "", "", errors.New("Incremental source changed after review.")
	}
	r, identity, _, e := c.destination(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["repositoryIdentity"] {
		return "", "", errors.New("Incremental repository identity changed.")
	}
	var chain []incrementalRecord
	if parent := p.Before["parent"]; parent != "" {
		chain, e = r.incrementalChain(ctx, parent)
		if e != nil {
			return "", "", e
		}
		for _, m := range chain {
			if e = r.verifyIncremental(ctx, m); e != nil {
				return "", "", e
			}
		}
	}
	if e = cp("incremental_prepare"); e != nil {
		return "", "", e
	}
	if e = r.root.Mkdir("inc-"+p.ID, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(r.root); e != nil {
		return "", "", e
	}
	root, e := r.incRoot(p.ID)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	guard := func() error { return r.checkInc(p.ID, root) }
	if e = writeDocument(root, "intent.json", p); e != nil {
		return "", "", e
	}
	if e = writeIncData(root, "config.xml", []byte(source.XML)); e != nil {
		return "", "", e
	}
	point := incremental.Point{Version: 2, ID: p.ID, VMID: p.Change.VMID, Created: time.Now().UTC(), Consistency: p.Change.Value, Parent: p.Before["parent"]}
	if len(chain) > 0 {
		point.ParentManifest, e = chain[len(chain)-1].Point.Digest()
		if e != nil {
			return "", "", e
		}
	}
	record := incrementalRecord{Point: point, Name: source.Name, JobID: j.ID, SourceKey: p.Before["sourceKey"], ConfigBytes: int64(len(source.XML)), ConfigSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(source.XML)))}
	socket := liveSocket(p.ID)
	dir := filepath.Dir(socket)
	if e = storage.Runtime(dir); e != nil {
		return "", "", e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return "", "", e
	}
	defer os.Remove(dir)
	boundary, e := virt.NewIncrementalBoundary(source, filepath.Join(p.Before["repository"], "inc-"+p.ID), socket, p.ID, point.Parent)
	if e != nil {
		return "", "", e
	}
	if e = cp("incremental_establish_boundary"); e != nil {
		return "", "", e
	}
	begin := func(ctx context.Context) error {
		if e := guard(); e != nil {
			return e
		}
		return c.Virt.BeginCheckpointPull(ctx, p.Change.VMID, boundary, "avm-"+p.ID)
	}
	if p.Change.Value == "filesystem" {
		e = virt.WithFreeze(ctx, p.Change.VMID, source.VMRevision, begin)
	} else {
		e = begin(ctx)
	}
	if e != nil {
		c.endOwnedPull(p.Change.VMID, source.VMRevision, boundary)
		return "", "", e
	}
	ended := false
	defer func() {
		if !ended {
			c.endOwnedPull(p.Change.VMID, source.VMRevision, boundary)
		}
	}()
	for _, d := range source.Disks {
		if e = cp("incremental_capture_" + d.Target); e != nil {
			return "", "", e
		}
		if e = c.Virt.CheckPull(ctx, p.Change.VMID, source.VMRevision, boundary); e != nil {
			return "", "", e
		}
		disk := incremental.PointDisk{Target: d.Target, Bytes: d.Bytes}
		name := d.Target + ".raw"
		if point.Parent != "" {
			name = d.Target + ".avmdelta"
		}
		f, e := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", "", e
		}
		e = guardDuring(ctx, guard, func(ctx context.Context) error {
			if point.Parent == "" {
				if e := f.Truncate(d.Bytes); e != nil {
					return e
				}
				return virt.CopyExport(ctx, socket, "avm-"+p.ID+"-"+d.Target, f)
			}
			parent := chain[len(chain)-1]
			var prior incremental.PointDisk
			for _, x := range parent.Point.Disks {
				if x.Target == d.Target {
					prior = x
				}
			}
			h := incremental.Header{Version: 2, Boundary: p.ID, ParentSet: point.Parent, ParentManifest: point.ParentManifest, ParentDiskSHA256: prior.ImageSHA256, Checkpoint: "avm-" + point.Parent, Target: d.Target, VirtualSize: d.Bytes}
			export, e := incremental.Open(ctx, socket, "avm-"+p.ID+"-"+d.Target, "avm-"+p.ID, d.Bytes)
			if e != nil {
				return e
			}
			defer export.Close()
			seal, e := incremental.Capture(ctx, export, &incrementalOutput{f, d.Bytes + d.Bytes/512*13 + 4108, guard}, h)
			if e != nil {
				return e
			}
			disk.Delta = &incremental.DeltaArtifact{Header: h, Seal: seal}
			return nil
		})
		if e == nil {
			e = f.Sync()
		}
		closeErr := f.Close()
		if e != nil {
			return "", "", e
		}
		if closeErr != nil {
			return "", "", closeErr
		}
		if point.Parent == "" {
			sum, e := hashArtifact(ctx, root, ArtifactSpec{Name: name, Bytes: d.Bytes}, guard)
			if e != nil {
				return "", "", e
			}
			disk.FullSHA256 = sum
			disk.ImageSHA256 = sum
		}
		record.Point.Disks = append(record.Point.Disks, disk)
	}
	if e = cp("incremental_end_export"); e != nil {
		return "", "", e
	}
	ended = true
	if e = c.Virt.EndPull(ctx, p.Change.VMID, source.VMRevision, boundary); e != nil {
		return "", "", e
	}
	for _, d := range source.Disks {
		if _, e = root.Lstat("scratch-" + d.Target + ".qcow2"); !os.IsNotExist(e) {
			return "", "", errors.New("Incremental scratch cleanup is incomplete.")
		}
	}
	fresh, e := c.Virt.CaptureLive(ctx, p.Change.VMID)
	if e != nil || fresh.Revision != source.Revision {
		return "", "", errors.New("VM configuration changed during incremental capture.")
	}
	if e = c.Virt.VerifyBackupCheckpoint(ctx, p.Change.VMID, "avm-"+p.ID, source); e != nil {
		return "", "", e
	}
	slices.SortFunc(record.Point.Disks, func(a, b incremental.PointDisk) int { return strings.Compare(a.Target, b.Target) })
	if len(chain) > 0 {
		if e = cp("incremental_reconstruct_verify"); e != nil {
			return "", "", e
		}
		for i := range record.Point.Disks {
			d := &record.Point.Disks[i]
			parentName := "work-" + d.Target + "-parent.raw"
			parent, e := root.OpenFile(parentName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return "", "", e
			}
			e = guardDuring(ctx, guard, func(ctx context.Context) error {
				_, e := r.reconstructIncremental(ctx, chain, d.Target, root, parent, guard)
				return e
			})
			if e != nil {
				parent.Close()
				return "", "", e
			}
			delta, e := regular(root, incArtifact(*d), d.Delta.Seal.Bytes)
			if e != nil {
				parent.Close()
				return "", "", e
			}
			resultName := "work-" + d.Target + "-result.raw"
			result, e := root.OpenFile(resultName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				parent.Close()
				delta.Close()
				return "", "", e
			}
			e = guardDuring(ctx, guard, func(ctx context.Context) error {
				var e error
				d.ImageSHA256, e = incremental.Apply(ctx, parent, delta, result, d.Delta.Header, d.Delta.Seal)
				return e
			})
			parent.Close()
			delta.Close()
			result.Close()
			if e != nil {
				return "", "", e
			}
			for _, name := range []string{parentName, resultName} {
				if e = removeIncrementalWork(root, name, guard); e != nil {
					return "", "", e
				}
			}
		}
	}
	if e = cp("incremental_publish"); e != nil {
		return "", "", e
	}
	points := make([]incremental.Point, 0, len(chain)+1)
	for _, prior := range chain {
		fresh, e := r.readIncremental(prior.Point.ID)
		if e != nil || incrementalRecordDigest(fresh) != incrementalRecordDigest(prior) {
			return "", "", errors.New("An incremental ancestor changed before publication.")
		}
		points = append(points, prior.Point)
	}
	points = append(points, record.Point)
	if _, e = incremental.ValidateChain(points); e != nil {
		return "", "", e
	}
	if e = r.publishIncremental(ctx, root, record); e != nil {
		return "", "", e
	}
	return c.afterIncrementalPublication(ctx, j, record, cp)
}

type chainVerificationError struct{ error }

func (e chainVerificationError) ConfirmedFailure() (string, string) {
	return "INCREMENTAL_CHAIN_UNVERIFIED", e.Error()
}
