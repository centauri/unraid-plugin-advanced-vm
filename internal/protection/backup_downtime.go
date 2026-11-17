// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func (c *Coordinator) reviewDowntime(ctx context.Context, ch model.Change) (model.Plan, error) {
	var p model.Plan
	if !vmID.MatchString(ch.VMID) || ch.Target != "" || ch.Value != "" || ch.Format != "" || ch.Extra != "" || c.BackupShutdownSeconds == nil {
		return p, errors.New("invalid full backup downtime request")
	}
	seconds := c.BackupShutdownSeconds(ch.VMID)
	if seconds < 1 || seconds > 1800 {
		return p, errors.New("this VM has no permission to shut down for backups")
	}
	path := c.BackupDirectory()
	r, identity, pool, err := c.destination(path)
	if err != nil {
		return p, err
	}
	defer r.Close()
	src, err := c.Virt.BackupBeforeShutdown(ctx, ch.VMID)
	if err != nil {
		return p, err
	}
	required := uint64(1 << 20)
	for _, a := range backupArtifacts(src) {
		required += uint64(a.Bytes)
	}
	if err = r.space(required); err != nil {
		return p, err
	}
	resources := []string{"vm:" + ch.VMID, "storage-pool:" + pool, scope(path, ch.VMID)}
	disks := map[string]string{}
	for _, f := range src.Files {
		if f.Role == "disk" {
			disks[f.Path] = f.Identity
		}
		resources = append(resources, "disk:"+f.Path)
	}
	encoded, err := json.Marshal(disks)
	if err != nil || len(disks) == 0 {
		return p, errors.New("running disk identities unavailable")
	}
	method := "acpi"
	if _, err := c.Virt.Call(ctx, "qemu-agent-command", ch.VMID, `{"execute":"guest-ping"}`, "--timeout", "2"); err == nil {
		method = "agent"
	}
	slices.Sort(resources)
	p = model.Plan{ID: model.ID(), Change: ch, Revision: model.Revision(src.Revision, identity, path, strconv.Itoa(seconds), method), Summary: "Request graceful shutdown of the reviewed running guest, make a complete backup and restart the guest after verifying its stopped configuration.", Resources: slices.Compact(resources), Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{"disks": string(encoded), "repository": path, "repositoryIdentity": identity, "sourceRevision": src.Revision, "savedXMLHash": model.Revision(strings.TrimSpace(src.XML)), "instance": src.VMRevision, "shutdownMode": method, "shutdownSeconds": strconv.Itoa(seconds), "bytes": fmt.Sprint(required)}, BeforeScopes: map[string]model.ScopeValue{}}
	err = c.applyRetention(&p)
	return p, err
}

func (c *Coordinator) cleanBackupStop(ctx context.Context, p model.Plan) error {
	id := p.Change.VMID
	reason, err := c.Virt.Call(ctx, "domstate", id, "--reason")
	if err != nil || strings.TrimSpace(string(reason)) != "shut off (shutdown)" {
		return errors.New("guest did not reach a verified graceful shutdown")
	}
	xml, err := c.Virt.StoppedSavedXML(ctx, id)
	if err != nil || model.Revision(strings.TrimSpace(xml)) != p.Before["savedXMLHash"] {
		return errors.New("reviewed stopped definition changed")
	}
	var disks map[string]string
	if err = json.Unmarshal([]byte(p.Before["disks"]), &disks); err != nil {
		return err
	}
	return virt.CheckShutdownDisks(disks)
}

func (c *Coordinator) runDowntime(ctx context.Context, j model.Job, mark func(string) error) (string, string, error) {
	p := j.Plan
	if err := c.CheckWorkflow(ctx, p); err != nil {
		return "", "", err
	}
	id, instance := p.Change.VMID, p.Before["instance"]
	if err := mark("backup_request_shutdown"); err != nil {
		return "", "", err
	}
	seconds, _ := strconv.Atoi(p.Before["shutdownSeconds"])
	if c.BackupShutdownSeconds(id) != seconds {
		return "", "", errors.New("backup downtime permission changed")
	}
	if err := c.Virt.RequireInstance(ctx, id, instance); err != nil {
		return "", "", err
	}
	// A numeric domain ID cannot follow this UUID to a newly started instance.
	if _, err := c.Virt.Call(ctx, "shutdown", instance, "--mode", p.Before["shutdownMode"]); err != nil {
		return "", "", err
	}
	wait, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	for {
		raw, err := c.Virt.Call(wait, "domstate", id)
		if err != nil {
			return "", "", err
		}
		state := strings.TrimSpace(string(raw))
		if state == "shut off" {
			break
		}
		if state != "running" && state != "in shutdown" {
			return "", "", errors.New("guest entered an unexpected state during shutdown")
		}
		if err = c.Virt.RequireInstance(wait, id, instance); err != nil {
			// Shutdown may have completed between the two reads.
			if c.cleanBackupStop(wait, p) == nil {
				break
			}
			return "", "", err
		}
		select {
		case <-wait.Done():
			return "", "", errors.New("graceful shutdown timed out")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if err := c.cleanBackupStop(ctx, p); err != nil {
		return "", "", err
	}
	if err := mark("backup_guest_stopped"); err != nil {
		return "", "", err
	}
	stopped := p.Change
	stopped.Mode = "stopped-full"
	offline, copyErr := c.reviewBackup(ctx, stopped)
	healthy := true
	copyMark := func(stage string) error {
		err := mark(stage)
		if err != nil {
			healthy = false
		}
		return err
	}
	var code, message string
	if copyErr == nil {
		for _, resource := range offline.Resources {
			if !slices.Contains(p.Resources, resource) {
				return "", "", errors.New("stopped backup requires an unreviewed resource")
			}
		}
		if offline.Before["repositoryIdentity"] != p.Before["repositoryIdentity"] || offline.Before["owner"] != p.Before["owner"] || offline.Before["keep"] != p.Before["keep"] {
			return "", "", errors.New("backup policy or pool changed after shutdown")
		}
		offline.ID = p.ID
		inner := j
		inner.Plan = offline
		code, message, copyErr = c.RunWorkflow(ctx, inner, copyMark)
	}
	if !healthy || ctx.Err() != nil {
		return "", "", errors.New("backup interrupted after graceful shutdown")
	}
	if err := c.cleanBackupStop(ctx, p); err != nil {
		return "", "", err
	}
	if revision := offline.Before["sourceRevision"]; revision != "" {
		observed, err := c.captureBackup(ctx, id)
		if err != nil || observed.Revision != revision {
			return "", "", errors.New("backup inputs changed before restarting the guest")
		}
	}
	if err := mark("backup_restart_guest"); err != nil {
		return "", "", err
	}
	if err := c.cleanBackupStop(ctx, p); err != nil {
		return "", "", err
	}
	if _, err := c.Virt.Call(ctx, "start", id); err != nil {
		return "", "", err
	}
	vm, err := c.Virt.VM(ctx, id)
	if err != nil || vm.State != "running" || vm.Active == nil {
		return "", "", errors.New("cannot verify guest restart")
	}
	if copyErr != nil {
		return "", "", copyErr
	}
	return code, message + " The previously running VM restarted.", nil
}
