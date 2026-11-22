// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/transfer"
)

type CloudRetentionRow struct {
	ID       string     `json:"id"`
	VMID     string     `json:"vmId,omitempty"`
	Name     string     `json:"name,omitempty"`
	Created  *time.Time `json:"created,omitempty"`
	Bytes    int64      `json:"bytes"`
	Decision string     `json:"decision"`
	Reason   string     `json:"reason"`
	objects  []backupcopy.Object
	desc     ExternalTransport
}
type CloudRetentionPreview struct {
	inventory      []backupcopy.Object
	Destination    string              `json:"destination"`
	Keep           int                 `json:"keep"`
	Automatic      bool                `json:"automatic"`
	Rows           []CloudRetentionRow `json:"rows"`
	Candidates     int                 `json:"candidates"`
	CandidateBytes int64               `json:"candidateBytes"`
	Blocked        string              `json:"blocked,omitempty"`
}

func (p *CloudRetentionPreview) block(reason string) {
	if p.Blocked == "" {
		p.Blocked = reason
	}
}
func localRestoreHold(repo *Repository, id string) (bool, error) {
	dir, err := repo.openSet(id)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	_, err = dir.Lstat(restoreHold)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
func matchParts(d ExternalTransport, objects []backupcopy.Object) bool {
	expected := 2
	for _, a := range d.Manifest.Artifacts {
		n := (a.Bytes-1)/d.ChunkBytes + 1
		if n > int64(len(objects)) {
			return false
		}
		expected += int(n)
	}
	if len(objects) != expected {
		return false
	}
	sizes := make(map[string]int64, len(objects))
	for _, o := range objects {
		sizes[o.Key] = o.Bytes
	}
	if sizes[externalKey(d.Manifest.ID, "transport.json")] <= 0 || sizes[externalKey(d.Manifest.ID, "complete.json")] <= 0 {
		return false
	}
	for idx, a := range d.Manifest.Artifacts {
		left := a.Bytes
		for part := 0; left > 0; part++ {
			want := min(left, d.ChunkBytes)
			if sizes[partKey(d.Manifest.ID, idx, part)] != want {
				return false
			}
			left -= want
		}
	}
	return true
}
func (c *Coordinator) CloudRetention(ctx context.Context, target, vm string, keep *int) (*CloudRetentionPreview, error) {
	if vm != "" && !vmID.MatchString(vm) {
		return nil, errors.New("Invalid VM identity.")
	}
	t, store, err := c.externalTarget(target)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	s, ok := store.(backupcopy.RetirementStore)
	if !ok || t.Kind != "s3" {
		return nil, errors.New("Select an S3 destination for retention.")
	}
	if keep != nil {
		if *keep < 0 || *keep > 100 {
			return nil, errors.New("Invalid retention limit.")
		}
		t.KeepCopies = *keep
	}
	repo, err := c.repository(c.BackupDirectory())
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	p, err := c.scanCloudRetention(ctx, t, s, repo, vm, "")
	return p, err
}

// All namespaces are inventoried before filtering by VM. An unknown descriptor
// could introduce shared objects or parent references outside the selected VM.
func (c *Coordinator) scanCloudRetention(ctx context.Context, t backupcopy.Target, s backupcopy.RetirementStore, repo *Repository, vm, currentJob string) (*CloudRetentionPreview, error) {
	out := &CloudRetentionPreview{Destination: t.ID, Keep: t.KeepCopies, Automatic: t.AutoPrune, Rows: []CloudRetentionRow{}}
	if !digest.MatchString(c.MoveHost) {
		return nil, errors.New("Local source host identity is unavailable.")
	}
	objects, err := s.Objects(ctx, "")
	if err != nil {
		return nil, err
	}
	out.inventory = objects
	groups := map[string][]backupcopy.Object{}
	var manifestBytes int64
	for _, o := range objects {
		part := strings.SplitN(o.Key, "/", 3)
		if len(part) != 3 || part[0] != "sets" || !setID.MatchString(part[1]) {
			out.block("Unknown objects in the destination may have dependencies.")
			continue
		}
		if part[2] == "transport.json" {
			manifestBytes += o.Bytes
			if manifestBytes > 12<<20 || o.Bytes > maxManifest {
				return nil, errors.New("The retention metadata exceeds the inspection limit.")
			}
		}
		if !backupcopy.KnownSetKey(o.Key) {
			out.block("Unknown objects in the destination may have dependencies.")
		}
		groups[part[1]] = append(groups[part[1]], o)
	}
	if len(groups) > 1000 {
		return nil, errors.New("The retention inventory exceeds 1000 backup sets.")
	}
	for id, objs := range groups {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		row := CloudRetentionRow{ID: id, Decision: "protected", objects: objs}
		d, state, err := externalDescribe(ctx, s, id)
		if err != nil || state == "absent" {
			row.Reason = "Unknown backup metadata or dependencies."
			out.block(row.Reason)
		} else {
			m := d.Manifest
			row.VMID = strings.ToLower(m.VMID)
			row.Name = m.VMName
			row.Created = &m.Created
			row.Bytes = artifactOffset(m, len(m.Artifacts))
			row.desc = d
			switch {
			case state != "completed":
				row.Reason = "Incomplete copy."
			case d.Source != c.MoveHost:
				row.Reason = "Copy belongs to another source host."
			case !matchParts(d, objs):
				row.Reason = "Missing, unexpected or differently sized objects."
			default:
				held, e := localRestoreHold(repo, id)
				if e != nil {
					return nil, e
				}
				if held {
					row.Reason = "Held for local recovery."
				} else {
					row.Decision = "keep"
				}
			}
		}
		if vm == "" || row.VMID == strings.ToLower(vm) || row.VMID == "" {
			out.Rows = append(out.Rows, row)
		}
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if a.VMID != b.VMID {
			return a.VMID < b.VMID
		}
		if (a.Created == nil) != (b.Created == nil) {
			return a.Created != nil
		}
		if a.Created != nil && b.Created != nil && !a.Created.Equal(*b.Created) {
			return a.Created.After(*b.Created)
		}
		return a.ID < b.ID
	})
	if t.KeepCopies == 0 {
		out.block("Retention is disabled for this destination.")
	}
	if c.CheckIdle == nil || c.CheckIdle(ctx, currentJob) != nil {
		out.block("An operation is active or its recovery state could not be cleared.")
	}
	if err := s.Unversioned(ctx); err != nil {
		out.block(err.Error())
	}
	rank := map[string]int{}
	hasFull := map[string]bool{}
	for i := range out.Rows {
		row := &out.Rows[i]
		if row.Decision != "keep" {
			continue
		}
		firstFull := row.desc.Manifest.Mode == "stopped-full" && !hasFull[row.VMID]
		if firstFull {
			hasFull[row.VMID] = true
		}
		rank[row.VMID]++
		switch {
		case out.Blocked != "":
			row.Decision = "protected"
			row.Reason = out.Blocked
		case rank[row.VMID] <= t.KeepCopies:
			row.Reason = "Within the per-VM retention limit."
		case firstFull:
			row.Reason = "Newest complete stopped-VM recovery point."
		default:
			row.Decision = "candidate"
			row.Reason = "Older than the retained copies."
			out.Candidates++
			out.CandidateBytes += row.Bytes
		}
	}
	return out, nil
}
func (c *Coordinator) pruneAfterCopy(ctx context.Context, t backupcopy.Target, s backupcopy.RetirementStore, r *Repository, j model.Job, cp func(string) error) (string, string, error) {
	const good = "External copy independently verified."
	if err := cp("external_copy_verified"); err != nil {
		return "", "", err
	}
	removed := 0
	deferred := func(e error) (string, string, error) {
		detail := good
		if removed > 0 {
			detail = fmt.Sprintf("%s Retention removed %d older external copies.", good, removed)
		}
		return "BACKUP_COPIED", detail + " Cleanup deferred: " + e.Error(), nil
	}
	// Preserve cancellation and the destination rate limit. Maintenance reads
	// belong to retention rather than the completed payload transfer's counters.
	ctx = transfer.WithoutMeter(ctx)
	report, e := c.scanCloudRetention(ctx, t, s, r, j.Plan.Change.VMID, j.ID)
	if e != nil {
		return deferred(e)
	}
	if report.Blocked != "" {
		return deferred(errors.New(report.Blocked))
	}
	if c.CloudRetentionEnabled != nil && !c.CloudRetentionEnabled() {
		return deferred(errors.New("External cleanup is disabled."))
	}
	if report.Candidates == 0 {
		return "BACKUP_COPIED", good, nil
	}
	candidates := []CloudRetentionRow{}
	keepers := []CloudRetentionRow{}
	trigger := j.Plan.Change.Target
	var triggerDate *time.Time
	for _, row := range report.Rows {
		if row.ID == trigger && row.Decision == "keep" {
			triggerDate = row.Created
		}
		if row.Decision == "keep" {
			keepers = append(keepers, row)
		}
	}
	if triggerDate == nil {
		return deferred(errors.New("The newly copied set is outside the retained window."))
	}
	for _, row := range report.Rows {
		if row.Decision == "candidate" && row.Created.Before(*triggerDate) {
			candidates = append(candidates, row)
		}
	}
	if len(candidates) == 0 {
		return "BACKUP_COPIED", good, nil
	}
	if e = s.ProveDelete(ctx, j.Plan.ID); e != nil {
		return deferred(e)
	}
	for _, row := range keepers {
		if e = verifyExternal(ctx, s, row.desc); e != nil {
			return deferred(errors.New("A retained copy failed independent read-back."))
		}
	}
	validPolicy := func() error {
		if c.CloudRetentionEnabled != nil && !c.CloudRetentionEnabled() {
			return errors.New("External cleanup is disabled.")
		}
		latest, err := backupcopy.Find(c.CopyTargets(), t.ID)
		if err != nil || latest.KeepCopies != t.KeepCopies || !latest.AutoPrune || backupcopy.Revision(latest) != backupcopy.Revision(t) || c.BackupDirectory() != j.Plan.Before["repository"] {
			return errors.New("Retention settings changed.")
		}
		if c.CheckIdle == nil {
			return errors.New("Recovery state is unavailable.")
		}
		if err = c.CheckIdle(ctx, j.ID); err != nil {
			return err
		}
		return r.check()
	}
	for _, row := range candidates {
		if e = validPolicy(); e != nil {
			return deferred(e)
		}
		if e = cp("external_retire_" + row.ID); e != nil {
			return "", "", e
		}
		// Match the entire original listing, minus the sets removed by this run.
		// A new dependency or a changed retained part invalidates the decision.
		observed, err := s.Objects(ctx, "")
		if err != nil {
			return deferred(err)
		}
		if !slices.Equal(observed, report.inventory) {
			return deferred(errors.New("The destination inventory changed during cleanup."))
		}
		if err = s.Unversioned(ctx); err != nil {
			return deferred(err)
		}
		held, err := localRestoreHold(r, row.ID)
		if err != nil {
			return deferred(err)
		}
		if held {
			return deferred(errors.New("Held for local recovery."))
		}
		list := row.objects
		// The completion marker sorts first. A partially removed set must never
		// advertise itself as a completed restore point. Remove the descriptor last.
		if len(list) < 3 || list[0].Key != externalKey(row.ID, "complete.json") || list[len(list)-1].Key != externalKey(row.ID, "transport.json") {
			return deferred(errors.New("Unexpected external object order."))
		}
		// Check once more after the durable checkpoint, before the first delete.
		if e = validPolicy(); e != nil {
			return deferred(e)
		}
		for i, o := range list {
			if e = s.DeleteMatch(ctx, o); e != nil {
				if i == 0 && (errors.Is(e, backupcopy.ErrDeleteDenied) || errors.Is(e, backupcopy.ErrObjectChanged)) {
					return deferred(e)
				}
				return "CLOUD_RETENTION_PARTIAL", good + " Cleanup was interrupted. Inspect the recorded candidate.", fmt.Errorf("external cleanup requires reconciliation: %w", e)
			}
		}
		prefix := externalKey(row.ID, "")
		report.inventory = slices.DeleteFunc(report.inventory, func(o backupcopy.Object) bool { return strings.HasPrefix(o.Key, prefix) })
		rest, err := s.Objects(ctx, row.ID)
		if err != nil || len(rest) != 0 {
			return "CLOUD_RETENTION_PARTIAL", good + " Inspect the recorded candidate.", errors.New("Could not verify removal of the external set.")
		}
		removed++
	}
	return "BACKUP_COPIED", fmt.Sprintf("%s Retention removed %d older external copies.", good, removed), nil
}
