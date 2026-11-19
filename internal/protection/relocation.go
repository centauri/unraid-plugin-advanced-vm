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

func (c *Coordinator) reviewMove(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "disk.relocate" || ch.Mode != "both" || ch.Format != "" || ch.Extra != "" || !diskName.MatchString(ch.Target) || !setID.MatchString(id) || !filepath.IsAbs(ch.Value) || ch.Value != filepath.Clean(ch.Value) || len(ch.Value) > 3800 || strings.ContainsAny(ch.Value, "\x00\r\n") {
		return p, errors.New("invalid live relocation request")
	}
	for _, setting := range []func() string{c.StateDirectory, c.BackupDirectory, c.RestoreDirectory, c.TemplateDirectory, c.TransferDirectory} {
		if setting != nil {
			path := setting()
			if path != "" && (storage.Within(ch.Value, path) || storage.Within(path, ch.Value)) {
				return p, errors.New("select a directory separate from plugin state and recovery storage")
			}
		}
	}
	r, rootID, pool, e := c.destination(ch.Value)
	if e != nil {
		return p, e
	}
	defer r.Close()
	dir := "move-" + id
	if e = requireAbsent(r.root, dir); e != nil {
		return p, e
	}
	v, d, sourceID, e := c.Virt.MoveSource(ctx, ch.VMID, ch.Target)
	if e != nil {
		return p, e
	}
	instance, e := c.Virt.MoveInstance(ctx, v.UUID)
	if e != nil {
		return p, e
	}
	if e = r.space(uint64(d.Capacity) + (16 << 20)); e != nil {
		return p, e
	}
	destination := filepath.Join(ch.Value, dir, d.Target+".raw")
	b := map[string]string{"vm": v.Name, "source": d.Source, "format": d.Format, "sourceID": sourceID, "destination": destination, "directoryID": rootID, "instance": instance, "savedRevision": model.Revision(v.SavedXML), "bytes": strconv.FormatInt(d.Capacity, 10)}
	verified, origin, e := virt.MoveSourceIdentity(d.Source)
	if e != nil || verified != sourceID {
		return p, errors.New("source identity changed during review")
	}
	locks := []string{"vm:" + v.UUID, "disk:" + d.Source, "disk:" + destination, "storage-pool:" + pool}
	if origin != pool {
		locks = append(locks, "storage-pool:"+origin)
	}
	return model.Plan{ID: id, Change: ch, Before: b, Resources: locks, Revision: model.Revision(v.Revision, instance, sourceID, rootID, destination, b["bytes"]), Summary: "Mirror the selected disk into an independent RAW file, pivot and verify its restart path. Retain the source.", Expires: time.Now().UTC().Add(2 * time.Minute)}, nil
}

type moveIdentity struct {
	Version    int
	Plan, File string
}

func (c *Coordinator) runMove(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	fresh, e := c.reviewMove(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("relocation review changed")
	}
	r, id, _, e := c.destination(p.Change.Value)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if id != p.Before["directoryID"] {
		return "", "", errors.New("destination directory changed")
	}
	if e = cp("move_allocate"); e != nil {
		return "", "", e
	}
	dir := "move-" + p.ID
	if e = r.root.Mkdir(dir, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(r.root); e != nil {
		return "", "", e
	}
	child, e := r.root.OpenRoot(dir)
	if e != nil {
		return "", "", e
	}
	defer child.Close()
	name := filepath.Base(p.Before["destination"])
	f, e := child.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return "", "", e
	}
	defer f.Close()
	bytes, _ := strconv.ParseInt(p.Before["bytes"], 10, 64)
	if e = f.Truncate(bytes); e == nil {
		e = f.Sync()
	}
	if e != nil {
		return "", "", e
	}
	destID, e := virt.ImageIdentity(p.Before["destination"])
	if e != nil {
		return "", "", e
	}
	record := moveIdentity{1, p.ID, destID}
	if e = writeDocument(child, "identity.json", record); e != nil {
		return "", "", e
	}
	if e = syncDirectory(child); e != nil {
		return "", "", e
	}
	guard := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := r.check(); e != nil {
			return e
		}
		held, e := f.Stat()
		if e != nil {
			return e
		}
		named, e := os.Lstat(p.Before["destination"])
		if e != nil || !os.SameFile(held, named) {
			return errors.New("destination inode changed")
		}
		source, _, e := virt.MoveSourceIdentity(p.Before["source"])
		if e != nil || source != p.Before["sourceID"] {
			return errors.New("relocation source changed")
		}
		target, e := virt.ImageIdentity(p.Before["destination"])
		if e != nil || target != destID {
			return errors.New("relocation destination changed")
		}
		return nil
	}
	if e = cp("move_start_mirror"); e != nil {
		return "", "", e
	}
	v, _, sid, e := c.Virt.MoveSource(ctx, p.Change.VMID, p.Change.Target)
	if e != nil || sid != p.Before["sourceID"] || model.Revision(v.SavedXML) != p.Before["savedRevision"] {
		return "", "", errors.New("source changed before mirror")
	}
	instance, e := c.Virt.MoveInstance(ctx, v.UUID)
	if e != nil || instance != p.Before["instance"] {
		return "", "", errors.New("VM restarted before mirror")
	}
	if e = guard(); e != nil {
		return "", "", e
	}
	_, e = c.Virt.Call(ctx, "blockcopy", v.UUID, p.Change.Target, "--dest", p.Before["destination"], "--format", "raw", "--reuse-external", "--transient-job")
	if e != nil {
		return "", "", e
	}
	if e = cp("move_mirroring"); e != nil {
		return "", "", e
	}
	for {
		if e = guard(); e != nil {
			return "", "", e
		}
		s, e := c.Virt.MoveState(ctx, v.UUID, p.Change.Target)
		if e != nil {
			return "", "", e
		}
		if s.Instance != instance || s.SavedRevision != p.Before["savedRevision"] || s.Live != p.Before["source"] || s.Mirror != p.Before["destination"] {
			return "", "", errors.New("mirror identity or VM mapping changed")
		}
		if s.Ready {
			break
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if e = cp("move_pivot"); e != nil {
		return "", "", e
	}
	if e = c.Virt.MovePivot(ctx, p, guard); e != nil {
		return "", "", e
	}
	if e = cp("move_persist"); e != nil {
		return "", "", e
	}
	if e = guard(); e != nil {
		return "", "", e
	}
	if e = c.Virt.SaveMove(ctx, p); e != nil {
		return "", "", e
	}
	if e = cp("move_verify"); e != nil {
		return "", "", e
	}
	s, e := c.Virt.MoveState(ctx, v.UUID, p.Change.Target)
	if e != nil || s.Instance != instance || s.Mirror != "" || s.Live != p.Before["destination"] || s.Saved != s.Live || s.SavedFormat != "raw" || s.LiveFormat != "raw" {
		return "", "", errors.New("live or persistent path requires inspection")
	}
	cap, e := c.Virt.Capacity(ctx, v.UUID, p.Change.Target)
	if e != nil || cap != bytes {
		return "", "", errors.New("relocated capacity mismatch")
	}
	if e = f.Sync(); e != nil {
		return "", "", e
	}
	if e = guard(); e != nil {
		return "", "", e
	}
	return "DISK_RELOCATED", fmt.Sprintf("Verified live and saved %s on %s. Original retained at %s.", p.Change.Target, s.Live, p.Before["source"]), nil
}
func (c *Coordinator) inspectMove(ctx context.Context, p model.Plan) (map[string]any, error) {
	r, id, _, e := c.destination(p.Change.Value)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if id != p.Before["directoryID"] {
		return nil, errors.New("restore the original destination mount")
	}
	s, e := c.Virt.MoveState(ctx, p.Change.VMID, p.Change.Target)
	if e != nil {
		return nil, e
	}
	outcomes := map[string]string{"active": s.Live, "saved": s.Saved, "mirror": s.Mirror, "original": p.Before["source"], "destination": p.Before["destination"]}
	src, _, e := virt.MoveSourceIdentity(p.Before["source"])
	sourceOK := e == nil && src == p.Before["sourceID"]
	destOK := false
	dir, e := r.root.OpenRoot("move-" + p.ID)
	if e == nil {
		defer dir.Close()
		var seal moveIdentity
		if _, e = readDocument(dir, "identity.json", &seal); e == nil && seal.Version == 1 && seal.Plan == p.ID {
			file, e := virt.ImageIdentity(p.Before["destination"])
			destOK = e == nil && file == seal.File
		}
	}
	consistent := s.Live == "" || s.Saved == s.Live
	ready := s.Mirror == "" && consistent && ((s.Saved == p.Before["source"] && sourceOK) || (s.Saved == p.Before["destination"] && destOK))
	action := ""
	origin, target := p.Before["source"], p.Before["destination"]
	if sourceOK && destOK && s.Instance == p.Before["instance"] && s.SavedRevision == p.Before["savedRevision"] && s.Saved == origin && s.SavedFormat == p.Before["format"] {
		if s.Live == origin && s.LiveFormat == p.Before["format"] && s.Mirror == target {
			action = "cancel_mirror"
		} else if s.Live == target && s.LiveFormat == "raw" && s.Mirror == "" {
			action = "save_pivot"
		}
	}
	if s.Instance != "" {
		info, e := c.Virt.Call(ctx, "--readonly", "blockjob", p.Change.VMID, p.Change.Target, "--info", "--raw")
		if e != nil || strings.TrimSpace(string(info)) != "" {
			ready = false
			if action != "cancel_mirror" || e != nil {
				action = ""
			}
		} else if action == "cancel_mirror" {
			action = ""
		}
		if s.Live == target {
			size, err := c.Virt.Capacity(ctx, p.Change.VMID, p.Change.Target)
			if err != nil || strconv.FormatInt(size, 10) != p.Before["bytes"] || s.LiveFormat != "raw" {
				ready = false
				action = ""
			}
		}
	}
	outcomes["sourceIdentityVerified"] = strconv.FormatBool(sourceOK)
	outcomes["destinationIdentityVerified"] = strconv.FormatBool(destOK)
	b, _ := json.Marshal(outcomes)
	return map[string]any{"outcomes": outcomes, "canResolve": ready, "moveAction": action, "revision": model.Revision(p.ID, action, s.Instance, s.SavedRevision, string(b), strconv.FormatBool(ready))}, r.check()
}

func (c *Coordinator) ReconcileMove(ctx context.Context, j model.Job, revision, action string) error {
	p := j.Plan
	inspected, err := c.inspectMove(ctx, p)
	if err != nil {
		return err
	}
	if inspected["revision"] != revision || inspected["moveAction"] != action {
		return errors.New("relocation changed; inspect again")
	}
	switch action {
	case "cancel_mirror":
		_, err = c.Virt.Call(ctx, "blockjob", p.Change.VMID, p.Change.Target, "--abort")
	case "save_pivot":
		err = c.Virt.SaveMove(ctx, p)
	default:
		return errors.New("unsupported relocation recovery")
	}
	if err != nil {
		return err
	}
	after, err := c.inspectMove(ctx, p)
	if err != nil {
		return err
	}
	paths := after["outcomes"].(map[string]string)
	want := p.Before["source"]
	if action == "save_pivot" {
		want = p.Before["destination"]
	}
	if after["canResolve"] != true || paths["active"] != want || paths["saved"] != want || paths["sourceIdentityVerified"] != "true" || paths["destinationIdentityVerified"] != "true" {
		return errors.New("recovery outcome requires inspection")
	}
	return nil
}
