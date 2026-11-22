// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/filerecovery"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/transfer"
	"unraid-advanced-vm/internal/virt"
)

// Coordinator routes existing VM operations unchanged and adds only read-only
// backup verification and a separate checkpointed stopped-backup workflow.
type Coordinator struct {
	MaintenanceJob                                          func(string) (model.Job, error)
	Transfers                                               *transfer.Manager
	ChainPolicy                                             func(string) incremental.Retention
	fileRun                                                 func(context.Context, *os.File, string, filerecovery.Request, io.Writer) (filerecovery.Reply, error)
	CopyTargets                                             func() []backupcopy.Target
	externalOpen                                            func(backupcopy.Target) (backupcopy.Store, error)
	CopyWritable                                            func() error
	copyTransport                                           func(context.Context, fleet.Peer, io.Reader) ([]byte, error)
	BackupShutdownSeconds                                   func(string) int
	registrationDir                                         string
	MoveWritable                                            func(string) error
	MoveHost                                                string
	MovePeers                                               func() []fleet.Peer
	moveTransport                                           func(context.Context, fleet.Peer, io.Reader) ([]byte, error)
	MaintenanceEnabled                                      func() bool
	StartupRules                                            func() startup.Rules
	TemplateDirectory, InstanceDirectory, TransferDirectory func() string
	SnapshotKeep                                            func(string) int
	StateDirectory                                          func() string
	SnapshotWritable                                        bool
	Retention                                               func(string) RetentionPolicy
	CloudRetentionEnabled                                   func() bool
	CheckIdle                                               func(context.Context, string) error
	Unused                                                  func(context.Context, []string) error
	Virt                                                    *virt.Client
	BackupDirectory                                         func() string
	RestoreDirectory                                        func() string
	restoreAvailable                                        func(context.Context, string, string) error
	restoreDefine                                           func(context.Context, string, string, string) error
	restoreVerify                                           func(context.Context, string) (bool, error)
	open                                                    func(string) (*Repository, error)
	capture                                                 func(context.Context, string) (virt.BackupCapture, error)
	flatten                                                 func(context.Context, string, string, *os.File) error
}

func (c *Coordinator) repository(path string) (*Repository, error) {
	if c.open != nil {
		return c.open(path)
	}
	return OpenRepository(path)
}
func (c *Coordinator) SupportsReadOnly(kind string) bool                   { return kind == "backup.verify" }
func (c *Coordinator) VM(ctx context.Context, id string) (model.VM, error) { return c.Virt.VM(ctx, id) }
func (c *Coordinator) Preview(ctx context.Context, ch model.Change) (model.Plan, error) {
	if ch.LinkState != "" && ch.Kind != "nic.attach" {
		return model.Plan{}, errors.New("Link state is only accepted when adding an adapter.")
	}
	if incrementalAction(ch.Kind) {
		return c.reviewIncremental(ctx, ch, model.ID())
	}
	if e := c.guardIncrementalGraph(ctx, ch); e != nil {
		return model.Plan{}, e
	}
	if fileAction(ch.Kind) {
		return c.reviewFiles(ctx, ch, model.ID())
	}
	if ch.CapacityMiB != 0 && ch.Kind != "disk.create" && ch.Kind != "vm.create" {
		return model.Plan{}, errors.New("A capacity is only accepted when creating a disk.")
	}
	if ch.Kind == cloudTestKind {
		return c.reviewCloudTest(ctx, ch, model.ID())
	}
	if ch.Kind == "backup.retrieve" || ch.Kind == "backup.copy" && ch.Mode == "external" {
		return c.reviewExternal(ctx, ch)
	}
	if ch.Kind == "backup.copy" {
		return c.reviewCopy(ctx, ch)
	}
	if c.SupportsWorkflow(ch.Kind) {
		if ch.Kind == "vm.create" {
			return c.reviewCreate(ctx, ch, model.ID())
		}
		if ch.Kind == "restore.boot-test" {
			return c.reviewBootTest(ctx, ch, model.ID())
		}
		if ch.Kind == "vm.clone" {
			return c.reviewClone(ctx, ch, model.ID())
		}
		if virt.ControlAction(ch.Kind) {
			return c.reviewControl(ctx, ch, model.ID())
		}
		if ch.Kind == "vm.relocate" {
			return c.reviewHostMove(ctx, ch, model.ID())
		}
		if ch.Kind == "disk.relocate" {
			return c.reviewMove(ctx, ch, model.ID())
		}
		if virt.ResourceAction(ch.Kind) {
			return c.Virt.ReviewResource(ctx, ch, model.ID())
		}
		if ch.Kind == "vm.import" {
			return c.reviewImport(ctx, ch, model.ID())
		}
		if ch.Kind == "vm.export" {
			return c.reviewBackup(ctx, ch)
		}
		if ch.Kind == maintenanceKind {
			return c.reviewMaintenance(ctx, ch, model.ID())
		}
		if ch.Kind == "startup.start" {
			return c.reviewStartup(ctx, ch, model.ID())
		}
		if templateAction(ch.Kind) {
			return c.reviewTemplate(ctx, ch, model.ID())
		}
		if ch.Kind == "snapshot.restore" {
			return c.reviewRollback(ctx, ch, model.ID())
		}
		if checkpointAction(ch.Kind) {
			return c.reviewCheckpoint(ctx, ch)
		}
		if ch.Kind == "backup.live" {
			return c.reviewLive(ctx, ch)
		}
		if ch.Kind == "restore.define" {
			return c.reviewDefine(ctx, ch)
		}
		if ch.Kind == "restore.stage" {
			return c.reviewRestore(ctx, ch, 0)
		}
		return c.reviewBackup(ctx, ch)
	}
	if c.SupportsReadOnly(ch.Kind) {
		return c.review(ctx, ch)
	}
	return c.Virt.Preview(ctx, ch)
}
func (c *Coordinator) Apply(ctx context.Context, ch model.Change, scope string) error {
	if e := c.guardIncrementalGraph(ctx, ch); e != nil {
		return e
	}
	return c.Virt.Apply(ctx, ch, scope)
}
func (c *Coordinator) Verify(ctx context.Context, ch model.Change, scope string) (bool, error) {
	return c.Virt.Verify(ctx, ch, scope)
}
func (c *Coordinator) ApplyPlan(ctx context.Context, p model.Plan, scope string) error {
	if e := c.guardIncrementalGraph(ctx, p.Change); e != nil {
		return e
	}
	return c.Virt.ApplyPlan(ctx, p, scope)
}
func (c *Coordinator) VerifyPlan(ctx context.Context, p model.Plan, scope string) (bool, error) {
	return c.Virt.VerifyPlan(ctx, p, scope)
}
func (r *Repository) reviewSet(ctx context.Context, id string) (Set, string, error) {
	if e := ctx.Err(); e != nil {
		return Set{}, "", e
	}
	before, e := r.openSet(id)
	if e != nil {
		return Set{}, "", e
	}
	defer before.Close()
	identity, e := before.Stat(".")
	if e != nil {
		return Set{}, "", e
	}
	result, e := r.Read(id)
	if e != nil {
		return result, "", e
	}
	if result.Status != "completed" {
		return result, "", errors.New("only completed backup sets can be verified")
	}
	if e = r.checkSet(id, before); e != nil {
		return result, "", e
	}
	stat, ok := identity.Sys().(*syscall.Stat_t)
	if !ok {
		return result, "", errors.New("backup identity unavailable")
	}
	parent, e := r.root.Stat(".")
	if e != nil {
		return result, "", e
	}
	parentStat, ok := parent.Sys().(*syscall.Stat_t)
	if !ok {
		return result, "", errors.New("repository identity unavailable")
	}
	raw, e := json.Marshal(result.Manifest)
	if e != nil {
		return result, "", e
	}
	return result, model.Revision(string(raw), fmt.Sprintf("%d:%d:%d:%d", parentStat.Dev, parentStat.Ino, stat.Dev, stat.Ino)), nil
}
func (c *Coordinator) review(ctx context.Context, ch model.Change) (model.Plan, error) {
	p := model.Plan{}
	if ch.Kind != "backup.verify" || ch.Mode != "verify" || !setID.MatchString(ch.Target) || !vmID.MatchString(ch.VMID) || ch.Value != "" || ch.Extra != "" || ch.Format != "" {
		return p, errors.New("invalid backup verification request")
	}
	path := c.BackupDirectory()
	if path == "" {
		return p, errors.New("select a backup directory in Settings")
	}
	r, e := c.repository(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	result, revision, e := r.reviewSet(ctx, ch.Target)
	if e != nil {
		return p, e
	}
	if !strings.EqualFold(result.Manifest.VMID, ch.VMID) {
		return p, errors.New("backup set belongs to another VM identity")
	}
	pool := path
	if c.open == nil {
		mounts, e := storage.SystemMounts()
		if e != nil {
			return p, e
		}
		mount, e := storage.Match(path, mounts)
		if e != nil {
			return p, e
		}
		pool = mount.Path
		revision = model.Revision(revision, mount.ID, mount.Device, mount.Root, mount.Path, mount.FS)
	}
	p = model.Plan{ID: model.ID(), Change: ch, Revision: revision, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Read all backup artifacts and verify their sizes and SHA-256 checksums. This does not test VM restore.", Resources: []string{scope(path, ch.VMID), "backup-set:" + path + ":" + ch.Target, "storage-pool:" + pool}, Before: map[string]string{"repository": path, "setRevision": revision}, BeforeScopes: map[string]model.ScopeValue{"verify": {Value: revision, Extra: path}}}
	return p, nil
}
func (c *Coordinator) CheckReadOnly(ctx context.Context, p model.Plan) error {
	if p.Before["repository"] == "" || p.Before["setRevision"] != p.Revision || c.BackupDirectory() != p.Before["repository"] {
		return errors.New("backup destination or plan identity changed")
	}
	fresh, e := c.review(ctx, p.Change)
	if e != nil {
		return e
	}
	if fresh.Revision != p.Revision || fresh.Before["repository"] != p.Before["repository"] {
		return errors.New("backup set changed after review")
	}
	return nil
}
func (c *Coordinator) RunReadOnly(ctx context.Context, p model.Plan) (string, string, error) {
	if e := c.CheckReadOnly(ctx, p); e != nil {
		return "", "", e
	}
	r, e := c.repository(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	result, e := r.Verify(ctx, p.Change.Target)
	if e != nil {
		return "", "", e
	}
	if result.Status != "integrity_checked" {
		return "", "", errors.New("verification did not establish integrity")
	}
	if e = c.CheckReadOnly(ctx, p); e != nil {
		return "", "", e
	}
	return "INTEGRITY_CHECKED", "All declared backup artifact sizes and SHA-256 checksums matched. This is an integrity observation, not a tested VM restore.", nil
}
func (c *Coordinator) InspectReadOnly(ctx context.Context, p model.Plan) (map[string]any, error) {
	if !c.SupportsReadOnly(p.Change.Kind) || !setID.MatchString(p.Change.Target) || p.Before["repository"] == "" {
		return nil, errors.New("invalid verification recovery record")
	}
	status := "metadata_unchanged"
	if e := c.CheckReadOnly(ctx, p); e != nil {
		status = "metadata_changed_or_unavailable"
	}
	// Never redo a potentially lengthy integrity check during task inspection.
	return map[string]any{"revision": model.Revision(p.Revision, status), "outcomes": map[string]string{"integrity": "not_established", "metadata": status}, "readOnly": true}, nil
}

func (c *Coordinator) reviewControl(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	if ch.Kind == "vm.start" && c.StartupRules != nil {
		if _, managed := c.StartupRules()[ch.VMID]; managed {
			return model.Plan{}, errors.New("Use Start with dependencies for this VM.")
		}
	}
	if ch.Kind == "vm.autostart" && ch.Value == "true" && c.StartupRules != nil {
		for owner, rule := range c.StartupRules() {
			if owner == ch.VMID || slices.Contains(rule.After, ch.VMID) {
				return model.Plan{}, errors.New("Startup dependencies already manage this VM.")
			}
		}
	}
	return c.Virt.ReviewControl(ctx, ch, id)
}
