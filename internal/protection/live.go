// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

func liveSocket(token string) string { return filepath.Join("/tmp", "avm-nbd-"+token, "backup.sock") }
func (c *Coordinator) reviewLive(ctx context.Context, ch model.Change) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "backup.live" || ch.Mode != "live-disks" || !vmID.MatchString(ch.VMID) || (ch.Value != "crash" && ch.Value != "filesystem") || ch.Target != "" || ch.Extra != "" || ch.Format != "" {
		return p, errors.New("invalid live backup request")
	}
	source, e := c.Virt.CaptureLive(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if e = c.Virt.IdleDomainJob(ctx, ch.VMID); e != nil {
		return p, e
	}
	if ch.Value == "filesystem" {
		s, e := c.Virt.FreezeStatus(ctx, ch.VMID)
		if e != nil || s != "thawed" {
			return p, errors.New("filesystem consistency requires a responding, thawed guest agent")
		}
	}
	path := c.BackupDirectory()
	r, ident, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	var bytes uint64 = 32 << 20
	resources := []string{"vm:" + strings.ToLower(ch.VMID), "storage-pool:" + pool, scope(path, ch.VMID)}
	for _, d := range source.Disks {
		bytes += uint64(d.Bytes)*2 + 16<<20
		resources = append(resources, "disk:"+d.Path)
	}
	if e = r.space(bytes); e != nil {
		return p, e
	}
	p = model.Plan{ID: model.ID(), Change: ch, Revision: model.Revision(source.Revision, ident, path, ch.Value), Expires: time.Now().UTC().Add(2 * time.Minute), Resources: resources, BeforeScopes: map[string]model.ScopeValue{}, Before: map[string]string{"repository": path, "repositoryIdentity": ident, "sourceRevision": source.Revision, "instance": source.VMRevision, "bytes": fmt.Sprint(bytes), "disks": fmt.Sprint(len(source.Disks))}, Summary: "Copy all writable disks from one live backup boundary. Firmware, TPM and guest memory are excluded."}
	err := c.applyRetention(&p)
	return p, err
}
func (c *Coordinator) runLive(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	id := p.Change.VMID
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	src, e := c.Virt.CaptureLive(ctx, id)
	if e != nil || src.Revision != p.Before["sourceRevision"] {
		return "", "", errors.New("reviewed live source changed")
	}
	path := p.Before["repository"]
	r, ident, _, e := c.destination(path)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if ident != p.Before["repositoryIdentity"] {
		return "", "", errors.New("backup repository changed")
	}
	i := Intent{RetentionOwner: p.Before["owner"], Version: ManifestVersion, ID: p.ID, JobID: j.ID, VMID: id, VMName: src.Name, Created: time.Now().UTC(), Mode: "live-disks", Consistency: p.Change.Value, Artifacts: backupArtifacts(virt.BackupCapture{XML: src.XML, Disks: src.Disks})}
	if e = cp("live_prepare"); e != nil {
		return "", "", e
	}
	stage, e := r.Begin(i)
	if e != nil {
		return "", "", e
	}
	defer stage.Close()
	if e = stage.WriteArtifact(ctx, "config.xml", strings.NewReader(src.XML)); e != nil {
		return "", "", e
	}
	socket := liveSocket(p.ID)
	dir := filepath.Dir(socket)
	if e = storage.Runtime(dir); e != nil {
		return "", "", e
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		return "", "", e
	}
	defer os.Remove(dir) // Only removes an empty task-owned directory.
	boundary, e := virt.NewBoundary(src, filepath.Join(path, "set-"+p.ID), socket, p.ID)
	if e != nil {
		return "", "", e
	}
	if e = cp("live_establish_boundary"); e != nil {
		return "", "", e
	}
	begin := func(ctx context.Context) error {
		if e := stage.check(); e != nil {
			return e
		}
		return c.Virt.BeginPull(ctx, id, boundary)
	}
	if p.Change.Value == "filesystem" {
		e = virt.WithFreeze(ctx, id, src.VMRevision, begin)
	} else {
		e = begin(ctx)
	}
	// Never abort an unrelated domain operation on an uncertain submission.
	if e != nil {
		c.endOwnedPull(id, src.VMRevision, boundary)
		return "", "", e
	}
	ended := false
	defer func() {
		if !ended {
			c.endOwnedPull(id, src.VMRevision, boundary)
		}
	}()
	if e = c.Virt.CheckPull(ctx, id, src.VMRevision, boundary); e != nil {
		return "", "", e
	}
	for idx, d := range src.Disks {
		if e = cp(fmt.Sprintf("live_copy_disk_%02d", idx)); e != nil {
			return "", "", e
		}
		if e = c.Virt.CheckPull(ctx, id, src.VMRevision, boundary); e != nil {
			return "", "", e
		}
		e = stage.ProduceRaw(ctx, fmt.Sprintf("disk-%02d.raw", idx), func(ctx context.Context, f *os.File) error {
			return virt.CopyExport(ctx, socket, "avm-"+p.ID+"-"+d.Target, f)
		})
		if e != nil {
			return "", "", e
		}
	}
	if e = cp("live_end_export"); e != nil {
		return "", "", e
	}
	// Mark before submitting teardown. A lost response must never cause a replay.
	ended = true
	if e = c.Virt.EndPull(ctx, id, src.VMRevision, boundary); e != nil {
		return "", "", e
	}
	for _, disk := range boundary.Disks {
		if disk.Scratch != nil {
			if _, err := stage.root.Lstat(filepath.Base(disk.Scratch.File)); !os.IsNotExist(err) {
				return "", "", errors.New("backup scratch cleanup is incomplete")
			}
		}
	}
	fresh, e := c.Virt.CaptureLive(ctx, id)
	if e != nil || fresh.Revision != src.Revision {
		return "", "", errors.New("live disk configuration changed during backup")
	}
	if e = cp("live_verify_publish"); e != nil {
		return "", "", e
	}
	m, e := stage.Publish(ctx)
	if e != nil {
		return "", "", e
	}
	keep, _ := strconv.Atoi(p.Before["keep"])
	return c.afterPublication(ctx, r, j, m, keep, cp)
}
func (c *Coordinator) endOwnedPull(id, instance string, b virt.PullBoundary) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	_ = c.Virt.EndPull(ctx, id, instance, b)
}
func (c *Coordinator) inspectLive(ctx context.Context, j model.Job) (map[string]any, error) {
	out, e := c.inspectBackup(ctx, j)
	if e != nil {
		return nil, e
	}
	outcomes := out["outcomes"].(map[string]string)
	idle := c.Virt.IdleDomainJob(ctx, j.Plan.Change.VMID) == nil
	if idle {
		outcomes["domainJob"] = "idle"
	} else {
		outcomes["domainJob"] = "active_or_unknown"
	}
	ready := idle
	if previous, exists := out["canResolve"].(bool); exists {
		ready = ready && previous
	}
	if j.Plan.Change.Value == "filesystem" {
		state, e := c.Virt.FreezeStatus(ctx, j.Plan.Change.VMID)
		if e != nil {
			state = "unknown"
		}
		outcomes["guestFilesystems"] = state
		ready = ready && state == "thawed"
	}
	raw, _ := json.Marshal(outcomes)
	out["revision"] = model.Revision(out["revision"].(string), string(raw))
	out["canResolve"] = ready
	return out, nil
}
