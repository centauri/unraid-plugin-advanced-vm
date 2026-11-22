// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/transfer"
	"unraid-advanced-vm/internal/virt"
)

func (c *Coordinator) SupportsWorkflow(kind string) bool {
	if incrementalAction(kind) {
		return true
	}
	return kind == maintenanceKind || kind == cloudTestKind || fileAction(kind) || kind == "backup.retrieve" || kind == "backup.copy" || kind == "vm.create" || kind == "restore.boot-test" || kind == "vm.clone" || virt.ControlAction(kind) || kind == "vm.relocate" || kind == "disk.relocate" || virt.ResourceAction(kind) || kind == "vm.import" || kind == "vm.export" || kind == "startup.start" || templateAction(kind) || kind == "snapshot.restore" || checkpointAction(kind) || kind == "backup.live" || kind == "backup.complete" || kind == "restore.stage" || kind == "restore.define"
}
func (c *Coordinator) captureBackup(ctx context.Context, id string) (virt.BackupCapture, error) {
	if c.capture != nil {
		return c.capture(ctx, id)
	}
	return c.Virt.CaptureStopped(ctx, id)
}
func (c *Coordinator) destination(path string) (*Repository, string, string, error) {
	r, e := c.repository(path)
	if e != nil {
		return nil, "", "", e
	}
	st, e := r.root.Stat(".")
	if e != nil {
		r.Close()
		return nil, "", "", e
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		r.Close()
		return nil, "", "", errors.New("backup repository identity unavailable")
	}
	identity := fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	pool := path
	if c.open == nil {
		mounts, e := storage.SystemMounts()
		if e != nil {
			r.Close()
			return nil, "", "", e
		}
		m, e := storage.VerifyPool(path, mounts)
		if e != nil {
			r.Close()
			return nil, "", "", e
		}
		identity = model.Revision(identity, m.ID, m.Device, m.Root, m.Path, m.FS, m.Options)
		pool = m.Path
	}
	return r, identity, pool, nil
}
func backupArtifacts(c virt.BackupCapture) []ArtifactSpec {
	a := []ArtifactSpec{{Name: "config.xml", Role: "config", Bytes: int64(len(c.XML))}}
	for i, d := range c.Disks {
		a = append(a, ArtifactSpec{Name: fmt.Sprintf("disk-%02d.raw", i), Role: "disk", Target: d.Target, Format: "raw", Bytes: d.Bytes})
	}
	for _, f := range c.Files {
		if f.Role != "disk" {
			a = append(a, ArtifactSpec{Name: f.Role + ".bin", Role: f.Role, Bytes: f.Bytes})
		}
	}
	return a
}
func (c *Coordinator) reviewBackup(ctx context.Context, ch model.Change) (model.Plan, error) {
	p := model.Plan{}
	if ch.Kind == "backup.complete" && ch.Mode == "graceful-full" {
		return c.reviewDowntime(ctx, ch)
	}
	if (ch.Kind != "backup.complete" && ch.Kind != "vm.export") || ch.Mode != "stopped-full" || !vmID.MatchString(ch.VMID) || ch.Target != "" || ch.Value != "" || ch.Extra != "" || ch.Format != "" {
		return p, errors.New("invalid stopped backup request")
	}
	path := c.captureDestination(ch.Kind)
	if path == "" {
		if ch.Kind == "vm.export" {
			return p, errors.New("select a transfer directory in Settings")
		}
		return p, errors.New("select a backup directory in Settings")
	}
	source, e := c.captureBackup(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	r, identity, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	bytes := uint64(1 << 20)
	for _, a := range backupArtifacts(source) {
		bytes += uint64(a.Bytes)
	}
	if e = r.space(bytes); e != nil {
		return p, e
	}
	resources := []string{"vm:" + strings.ToLower(ch.VMID), "storage-pool:" + pool}
	for _, f := range source.Files {
		resources = append(resources, "disk:"+f.Path)
	}
	p = model.Plan{ID: model.ID(), Change: ch, Revision: model.Revision(source.Revision, identity, path), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Create a standalone full backup of this already stopped VM, including all supported disks and firmware state. No VM is started or stopped. Restore has not been tested.", Resources: resources, Before: map[string]string{"repository": path, "repositoryIdentity": identity, "sourceRevision": source.Revision, "vmRevision": source.VMRevision, "bytes": fmt.Sprint(bytes)}, BeforeScopes: map[string]model.ScopeValue{}}
	if ch.Kind == "vm.export" {
		m := Manifest{Intent: Intent{VMID: ch.VMID, Mode: "stopped-full", Artifacts: backupArtifacts(source)}}
		a, fw, e := readAppliance(source.XML, m)
		if e != nil {
			return model.Plan{}, e
		}
		if _, e = importDefinition(a, fw, restoreUUID(p.ID), "Export review", path, ""); e != nil {
			return model.Plan{}, e
		}
		p.Summary = "Export the stopped VM, independent RAW disks and supported recovery state to a portable directory."
		return p, nil
	}
	if e = c.applyRetention(&p); e != nil {
		return model.Plan{}, e
	}
	p.Resources = append(p.Resources, scope(path, ch.VMID))
	return p, nil
}
func (c *Coordinator) captureDestination(kind string) string {
	if kind == "vm.export" {
		if c.TransferDirectory == nil {
			return ""
		}
		return c.TransferDirectory()
	}
	return c.BackupDirectory()
}
func (c *Coordinator) CheckWorkflow(ctx context.Context, p model.Plan) error {
	if p.Change.Kind == cloudTestKind {
		q, e := c.reviewCloudTest(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if q.Revision != p.Revision {
			return errors.New("Cloud restore review changed.")
		}
		return nil
	}
	if incrementalAction(p.Change.Kind) {
		fresh, e := c.reviewIncremental(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("Incremental backup review changed.")
		}
		return nil
	}
	if e := c.guardIncrementalGraph(ctx, p.Change); e != nil {
		return e
	}
	if fileAction(p.Change.Kind) {
		fresh, e := c.reviewFiles(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("File recovery review changed.")
		}
		return nil
	}
	if p.Change.Kind == "backup.retrieve" || p.Change.Kind == "backup.copy" && p.Change.Mode == "external" {
		q, e := c.reviewExternal(ctx, p.Change)
		if e != nil {
			return e
		}
		if q.Revision != p.Revision {
			return errors.New("External backup review changed.")
		}
		return nil
	}
	if p.Change.Kind == "backup.copy" {
		fresh, e := c.reviewCopy(ctx, p.Change)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("backup copy review changed")
		}
		return nil
	}
	if p.Change.Kind == "vm.create" {
		fresh, e := c.reviewCreate(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("Installer or destination changed.")
		}
		return nil
	}
	if p.Change.Kind == "restore.boot-test" {
		fresh, e := c.reviewBootTest(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("Recovery boot review changed.")
		}
		return nil
	}
	if p.Change.Kind == "vm.clone" {
		fresh, e := c.reviewClone(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("Clone review changed.")
		}
		return nil
	}
	if virt.ControlAction(p.Change.Kind) {
		fresh, e := c.reviewControl(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("The reviewed VM changed.")
		}
		return nil
	}
	if p.Change.Kind == "vm.relocate" {
		fresh, e := c.reviewHostMove(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("offline move source, peer or destination changed")
		}
		return nil
	}
	if p.Change.Kind == "disk.relocate" {
		fresh, e := c.reviewMove(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("relocation review changed")
		}
		return nil
	}
	if virt.ResourceAction(p.Change.Kind) {
		fresh, e := c.Virt.ReviewResource(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("resource review changed")
		}
		return nil
	}
	if p.Change.Kind == "vm.import" {
		fresh, e := c.reviewImport(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("source or destination changed since import review")
		}
		return nil
	}
	if p.Change.Kind == maintenanceKind {
		fresh, e := c.reviewMaintenance(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("Maintenance plan changed. Review it again.")
		}
		return nil
	}
	if p.Change.Kind == "startup.start" {
		fresh, e := c.reviewStartup(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("startup review changed")
		}
		return nil
	}
	if templateAction(p.Change.Kind) {
		fresh, e := c.reviewTemplate(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("template review changed")
		}
		return nil
	}
	if p.Change.Kind == "snapshot.restore" {
		fresh, e := c.reviewRollback(ctx, p.Change, p.ID)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("snapshot restore sources changed since review")
		}
		return nil
	}
	if checkpointAction(p.Change.Kind) {
		fresh, e := c.reviewCheckpoint(ctx, p.Change)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("snapshot state changed after review")
		}
		return nil
	}
	if p.Change.Kind == "backup.live" {
		fresh, e := c.reviewLive(ctx, p.Change)
		if e != nil {
			return e
		}
		if fresh.Revision != p.Revision {
			return errors.New("live backup source or storage changed")
		}
		return nil
	}
	if p.Change.Kind == "restore.define" {
		return c.checkDefine(ctx, p)
	}
	if p.Change.Kind == "restore.stage" {
		return c.checkRestore(ctx, p, 0)
	}
	if p.Before["repository"] == "" || c.captureDestination(p.Change.Kind) != p.Before["repository"] {
		return errors.New("backup destination changed")
	}
	fresh, e := c.reviewBackup(ctx, p.Change)
	if e != nil {
		return e
	}
	if fresh.Revision != p.Revision {
		return errors.New("backup source or destination changed after review")
	}
	return nil
}
func (c *Coordinator) RunWorkflow(ctx context.Context, j model.Job, checkpoint func(string) error) (string, string, error) {
	if c.Transfers != nil && c.CopyTargets != nil && j.Plan.Change.Mode == "external" && (j.Plan.Change.Kind == cloudTestKind || j.Plan.Change.Kind == copyChain || j.Plan.Change.Kind == retrieveChain || j.Plan.Change.Kind == "backup.copy" || j.Plan.Change.Kind == "backup.retrieve") {
		if t, e := backupcopy.Find(c.CopyTargets(), j.Plan.Change.Value); e == nil && t.Kind == "s3" {
			var stop func()
			ctx, stop = c.Transfers.Start(ctx, transfer.Work{JobID: j.ID, VMID: j.Plan.Change.VMID, SetID: j.Plan.Change.Target, Destination: t.ID})
			defer stop()
		}
	}
	if j.Plan.Change.Kind == cloudTestKind {
		return c.runCloudTest(ctx, j.Plan, checkpoint)
	}
	if incrementalAction(j.Plan.Change.Kind) {
		return c.runIncremental(ctx, j, checkpoint)
	}
	if fileAction(j.Plan.Change.Kind) {
		return c.runFiles(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "backup.retrieve" || j.Plan.Change.Kind == "backup.copy" && j.Plan.Change.Mode == "external" {
		return c.runExternal(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "backup.copy" {
		return c.runCopy(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "vm.create" {
		return c.runCreate(ctx, j.Plan, checkpoint)
	}
	if j.Plan.Change.Kind == "restore.boot-test" {
		return c.runBootTest(ctx, j.Plan, checkpoint)
	}
	if j.Plan.Change.Kind == "vm.clone" {
		return c.runClone(ctx, j.Plan, checkpoint)
	}
	if virt.ControlAction(j.Plan.Change.Kind) {
		return c.Virt.RunControl(ctx, j.Plan, checkpoint)
	}
	if j.Plan.Change.Kind == "backup.complete" && j.Plan.Change.Mode == "graceful-full" {
		return c.runDowntime(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "disk.relocate" {
		return c.runMove(ctx, j.Plan, checkpoint)
	}
	if j.Plan.Change.Kind == "vm.relocate" {
		return c.runHostMove(ctx, j, checkpoint)
	}
	if virt.ResourceAction(j.Plan.Change.Kind) {
		return c.Virt.RunResource(ctx, j.Plan, checkpoint)
	}
	if j.Plan.Change.Kind == "vm.import" {
		return c.runImport(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == maintenanceKind {
		return c.runMaintenance(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "startup.start" {
		return c.runStartup(ctx, j, checkpoint)
	}
	if templateAction(j.Plan.Change.Kind) {
		return c.runTemplate(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "snapshot.restore" {
		return c.runRollback(ctx, j, checkpoint)
	}
	if checkpointAction(j.Plan.Change.Kind) {
		return c.runCheckpoint(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "backup.live" {
		return c.runLive(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "restore.define" {
		return c.runDefine(ctx, j, checkpoint)
	}
	if j.Plan.Change.Kind == "restore.stage" {
		return c.runRestore(ctx, j, checkpoint)
	}
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	source, e := c.captureBackup(ctx, p.Change.VMID)
	if e != nil || source.Revision != p.Before["sourceRevision"] {
		return "", "", errors.New("backup source changed")
	}
	r, identity, _, e := c.destination(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["repositoryIdentity"] {
		return "", "", errors.New("backup destination changed")
	}
	intent := Intent{RetentionOwner: p.Before["owner"], Version: ManifestVersion, ID: p.ID, JobID: j.ID, VMID: source.VMID, VMName: source.Name, Created: time.Now().UTC(), Mode: "stopped-full", Consistency: "shutdown", Artifacts: backupArtifacts(source)}
	if e = checkpoint("backup_create_intent"); e != nil {
		return "", "", e
	}
	stage, e := r.Begin(intent)
	if e != nil {
		return "", "", e
	}
	defer stage.Close()
	for _, f := range source.Files {
		if f.Role == "tpm" {
			lock, err := virt.LockTPM(f.Path)
			if err != nil {
				return "", "", err
			}
			defer lock.Close()
		}
	}
	if e = checkpoint("backup_copy_configuration"); e != nil {
		return "", "", e
	}
	if e = stage.WriteArtifact(ctx, "config.xml", strings.NewReader(source.XML)); e != nil {
		return "", "", e
	}
	for _, f := range source.Files {
		if f.Role == "disk" {
			continue
		}
		if e = checkpoint("backup_copy_" + f.Role); e != nil {
			return "", "", e
		}
		file, e := virt.OpenStateFile(f)
		if e != nil {
			return "", "", e
		}
		e = stage.WriteArtifact(ctx, f.Role+".bin", file)
		file.Close()
		if e != nil {
			return "", "", e
		}
	}
	for i, d := range source.Disks {
		// Recheck all source stamps and domain state before every disk. Native VM
		// Manager has no shared lock; observed drift invalidates publication.
		fresh, e := c.captureBackup(ctx, source.VMID)
		if e != nil || fresh.Revision != source.Revision {
			return "", "", errors.New("backup source changed before disk copy")
		}
		if e = checkpoint(fmt.Sprintf("backup_copy_disk_%02d", i)); e != nil {
			return "", "", e
		}
		produce := func(ctx context.Context, f *os.File) error {
			if c.flatten != nil {
				return c.flatten(ctx, d.Path, d.Format, f)
			}
			converter, ok := c.Virt.Runner.(virt.FlattenRunner)
			if !ok {
				return errors.New("offline converter unavailable")
			}
			return converter.Flatten(ctx, d.Path, d.Format, f)
		}
		if e = stage.ProduceRaw(ctx, fmt.Sprintf("disk-%02d.raw", i), produce); e != nil {
			return "", "", e
		}
	}
	if e = checkpoint("backup_validate_sources"); e != nil {
		return "", "", e
	}
	fresh, e := c.captureBackup(ctx, source.VMID)
	if e != nil || fresh.Revision != source.Revision {
		return "", "", errors.New("backup sources changed during capture; incomplete set retained")
	}
	if e = checkpoint("backup_verify_and_publish"); e != nil {
		return "", "", e
	}
	m, e := stage.Publish(ctx)
	if e != nil {
		return "", "", e
	}
	if p.Change.Kind == "vm.export" {
		return "VM_EXPORTED", "Portable export completed and SHA-256 readback passed.", nil
	}
	keep, _ := strconv.Atoi(p.Before["keep"])
	return c.afterPublication(ctx, r, j, m, keep, checkpoint)
}
func (c *Coordinator) InspectWorkflow(ctx context.Context, j model.Job) (map[string]any, error) {
	if j.Plan.Change.Kind == cloudTestKind {
		return c.inspectCloudTest(ctx, j.Plan)
	}
	if incrementalAction(j.Plan.Change.Kind) {
		return c.inspectIncremental(ctx, j)
	}
	if fileAction(j.Plan.Change.Kind) {
		return c.inspectFiles(j.Plan)
	}
	if j.Plan.Change.Kind == "backup.retrieve" || j.Plan.Change.Kind == "backup.copy" && j.Plan.Change.Mode == "external" {
		return c.inspectExternal(ctx, j)
	}
	if j.Plan.Change.Kind == "backup.copy" {
		return c.inspectCopy(ctx, j)
	}
	if j.Plan.Change.Kind == "vm.create" {
		return c.inspectCreate(ctx, j.Plan)
	}
	if j.Plan.Change.Kind == "restore.boot-test" {
		return c.inspectBootTest(ctx, j.Plan)
	}
	if j.Plan.Change.Kind == "vm.clone" {
		return c.inspectClone(ctx, j)
	}
	if virt.ControlAction(j.Plan.Change.Kind) {
		return c.Virt.InspectControl(ctx, j.Plan)
	}
	if j.Plan.Change.Kind == "vm.relocate" {
		return c.inspectHostMove(ctx, j)
	}
	if j.Plan.Change.Kind == "disk.relocate" {
		return c.inspectMove(ctx, j.Plan)
	}
	if virt.ResourceAction(j.Plan.Change.Kind) {
		return c.Virt.InspectResource(ctx, j.Plan)
	}
	if j.Plan.Change.Kind == "vm.import" {
		return c.inspectImport(ctx, j)
	}
	if j.Plan.Change.Kind == maintenanceKind || j.Plan.Change.Kind == "startup.start" {
		return c.inspectStartup(ctx, j)
	}
	if templateAction(j.Plan.Change.Kind) {
		return c.inspectTemplate(ctx, j)
	}
	if j.Plan.Change.Kind == "snapshot.restore" {
		return c.inspectRollback(ctx, j)
	}
	if checkpointAction(j.Plan.Change.Kind) {
		return c.inspectCheckpoint(ctx, j)
	}
	if j.Plan.Change.Kind == "restore.define" {
		return c.inspectDefine(ctx, j)
	}
	if j.Plan.Change.Kind == "restore.stage" {
		return c.inspectRestore(ctx, j)
	}
	if j.Plan.Change.Kind == "backup.live" {
		return c.inspectLive(ctx, j)
	}
	return c.inspectBackup(ctx, j)
}
func (c *Coordinator) inspectBackup(ctx context.Context, j model.Job) (map[string]any, error) {
	if !c.SupportsWorkflow(j.Plan.Change.Kind) || !setID.MatchString(j.Plan.ID) || j.Plan.Before["repository"] == "" {
		return nil, errors.New("invalid backup recovery record")
	}
	r, e := c.repository(j.Plan.Before["repository"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	set, e := r.Read(j.Plan.ID)
	if os.IsNotExist(e) {
		set = Set{ID: j.Plan.ID, Status: "absent"}
	} else if e != nil {
		return nil, e
	}
	if set.Intent != nil && set.Intent.JobID != j.ID {
		return nil, errors.New("backup set belongs to another task")
	}
	outcomes := map[string]string{"backup": set.Status, "integrity": "not_established"}
	if j.Plan.Change.Mode == "graceful-full" {
		present, err := c.registered(ctx, j.Plan.Change.VMID)
		if err != nil {
			return nil, err
		}
		outcomes["vm"] = "absent"
		if present {
			vm, err := c.Virt.VM(ctx, j.Plan.Change.VMID)
			if err != nil {
				return nil, err
			}
			outcomes["vm"] = vm.State
		}
		outcomes["restart"] = "inspect the guest before any manual start"
	}
	for _, prefix := range []string{"retention_claim_", "retention_unlink_"} {
		if id, ok := strings.CutPrefix(j.Stage, prefix); ok && setID.MatchString(id) {
			q := ".avm-retire-" + id
			if _, e := r.root.Lstat(q); e == nil {
				outcomes["retention"] = "quarantine_present"
			} else if !os.IsNotExist(e) {
				return nil, e
			} else if _, e = r.root.Lstat("set-" + id); e == nil {
				outcomes["retention"] = "candidate_present"
			} else if os.IsNotExist(e) {
				outcomes["retention"] = "candidate_absent"
			} else {
				return nil, e
			}
			outcomes["candidate"] = id
		}
	}
	raw, _ := json.Marshal([]any{set, outcomes})
	return map[string]any{"revision": model.Revision(j.ID, string(raw)), "workflow": true, "setId": j.Plan.ID, "repository": j.Plan.Before["repository"], "outcomes": outcomes}, nil
}

func (c *Coordinator) applyRetention(p *model.Plan) error {
	policy := c.policy(p.Change.VMID)
	if policy.Keep != 0 {
		if policy.Keep < 1 || policy.Keep > 100 || !digest.MatchString(policy.Owner) {
			return errors.New("invalid retention settings")
		}
		p.Before["keep"] = strconv.Itoa(policy.Keep)
		p.Before["owner"] = policy.Owner
		p.Revision = model.Revision(p.Revision, policy.Owner, p.Before["keep"])
		p.Summary += fmt.Sprintf(" After verification, keep the latest %d managed sets, plus protected sets.", policy.Keep)
	}
	return nil
}
