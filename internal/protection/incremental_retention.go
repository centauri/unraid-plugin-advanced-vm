// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

const chainQuarantine = ".avm-chain-retire-"
const maxChainRetirement = 4 << 20

// Only complete, independent root groups can be retired. Branches belong to
// their root, so a recently continued old branch is protected as a whole.
type chainGroup struct {
	Root   incrementalRecord
	Points []incrementalRecord
	Latest time.Time
}
type chainSelection struct {
	Kept, Removed []incrementalRecord
	Revision      string
	Roots         int
}

func (r *Repository) incrementalEntries() ([]os.DirEntry, error) {
	if e := r.check(); e != nil {
		return nil, e
	}
	f, e := r.root.Open(".")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	entries, e := f.ReadDir(1001)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if len(entries) > 1000 {
		return nil, errors.New("Backup directory entry limit exceeded.")
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}
func (r *Repository) noChainRetirement(except string) error {
	entries, e := r.incrementalEntries()
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), chainQuarantine) && entry.Name() != chainQuarantine+except {
			return errors.New("An interrupted chain cleanup needs inspection before changing incremental backups.")
		}
	}
	return nil
}
func (r *Repository) selectChains(ctx context.Context, vm string, keep int) (chainSelection, error) {
	var out chainSelection
	if keep < 1 || keep > 16 {
		return out, errors.New("Keep between 1 and 16 complete incremental chains.")
	}
	if e := r.noChainRetirement(""); e != nil {
		return out, e
	}
	entries, e := r.incrementalEntries()
	if e != nil {
		return out, e
	}
	groups := map[string]*chainGroup{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "inc-") {
			continue
		}
		id := strings.TrimPrefix(entry.Name(), "inc-")
		if !setID.MatchString(id) {
			return out, errors.New("Unrecognized incremental directory. Cleanup is blocked.")
		}
		chain, e := r.incrementalChain(ctx, id)
		if e != nil {
			return out, errors.New("An incomplete or invalid incremental chain blocks cleanup. Preserve its files and inspect its task.")
		}
		if chain[0].Point.VMID != vm {
			continue
		}
		root := chain[0]
		m := chain[len(chain)-1]
		g := groups[root.Point.ID]
		if g == nil {
			g = &chainGroup{Root: root}
			groups[root.Point.ID] = g
		}
		g.Points = append(g.Points, m)
		if m.Point.Created.After(g.Latest) {
			g.Latest = m.Point.Created
		}
	}
	ranked := []*chainGroup{}
	for _, g := range groups {
		ranked = append(ranked, g)
	}
	slices.SortFunc(ranked, func(a, b *chainGroup) int {
		if n := b.Latest.Compare(a.Latest); n != 0 {
			return n
		}
		return strings.Compare(a.Root.Point.ID, b.Root.Point.ID)
	})
	var newestBase time.Time
	for _, g := range ranked[:min(keep, len(ranked))] {
		if g.Root.Point.Created.After(newestBase) {
			newestBase = g.Root.Point.Created
		}
	}
	for n, g := range ranked {
		if n >= keep && g.Latest.Before(newestBase) {
			out.Removed = append(out.Removed, g.Points...)
			out.Roots++
		} else {
			out.Kept = append(out.Kept, g.Points...)
		}
	}
	sortPoints(out.Kept)
	sortPoints(out.Removed)
	if len(out.Kept)+len(out.Removed) > 64 {
		return out, errors.New("Too many points for bounded chain cleanup.")
	}
	raw, _ := json.Marshal([]any{keep, out.Kept, out.Removed})
	out.Revision = model.Revision(string(raw))
	return out, nil
}
func sortPoints(points []incrementalRecord) {
	slices.SortFunc(points, func(a, b incrementalRecord) int {
		if n := a.Point.Created.Compare(b.Point.Created); n != 0 {
			return n
		}
		return strings.Compare(a.Point.ID, b.Point.ID)
	})
}

// Proofs are durable before the first directory move. An interrupted unlink can
// be resumed after inspection; only surviving files with these exact hashes may
// be removed. Missing files are permitted only inside the recorded quarantine.
type chainFileProof struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type chainPointProof struct {
	Record incrementalRecord `json:"record"`
	Files  []chainFileProof  `json:"files"`
}
type chainRetirement struct {
	Version int                 `json:"version"`
	ID      string              `json:"id"`
	JobID   string              `json:"jobId"`
	VMID    string              `json:"vmId"`
	Kept    []incrementalRecord `json:"kept"`
	Removed []chainPointProof   `json:"removed"`
}

func (m chainRetirement) validate() error {
	if m.Version != 1 || !setID.MatchString(m.ID) || !setID.MatchString(m.JobID) || !vmID.MatchString(m.VMID) || len(m.Kept) == 0 || len(m.Removed) == 0 || len(m.Kept)+len(m.Removed) > 64 {
		return errors.New("Invalid chain retirement record.")
	}
	records := map[string]incrementalRecord{}
	old := map[string]bool{}
	newest := time.Time{}
	for _, v := range m.Kept {
		if v.Point.Parent == "" && v.Point.Created.After(newest) {
			newest = v.Point.Created
		}
	}
	all := append([]incrementalRecord{}, m.Kept...)
	for _, v := range m.Removed {
		all = append(all, v.Record)
		old[v.Record.Point.ID] = true
		if !v.Record.Point.Created.Before(newest) {
			return errors.New("A newer independent full base is required before cleanup.")
		}
		expected := incFileLimits(v.Record)
		if len(v.Files) != len(expected) {
			return errors.New("Invalid cleanup file list.")
		}
		seen := map[string]bool{}
		for _, f := range v.Files {
			limit, ok := expected[f.Name]
			if !ok || seen[f.Name] || f.Bytes < 1 || f.Bytes > limit || !digest.MatchString(f.SHA256) {
				return errors.New("Invalid cleanup file proof.")
			}
			seen[f.Name] = true
		}
	}
	for _, v := range all {
		if e := v.validate(); e != nil {
			return e
		}
		if v.Point.VMID != m.VMID {
			return errors.New("Cleanup VM identity differs.")
		}
		if _, ok := records[v.Point.ID]; ok {
			return errors.New("Duplicate cleanup point.")
		}
		records[v.Point.ID] = v
	}
	for _, v := range all {
		path := []incremental.Point{}
		seen := map[string]bool{}
		at := v
		for {
			if seen[at.Point.ID] || old[v.Point.ID] != old[at.Point.ID] || at.SourceKey != v.SourceKey {
				return errors.New("Cleanup would split a dependency chain.")
			}
			seen[at.Point.ID] = true
			path = append(path, at.Point)
			if at.Point.Parent == "" {
				break
			}
			var ok bool
			at, ok = records[at.Point.Parent]
			if !ok {
				return errors.New("Cleanup ancestor is missing.")
			}
		}
		slices.Reverse(path)
		if _, e := incremental.ValidateChain(path); e != nil {
			return e
		}
	}
	return nil
}
func incFileLimits(m incrementalRecord) map[string]int64 {
	limits := map[string]int64{"intent.json": maxManifest, "point.json": maxManifest, "complete.json": maxManifest, "config.xml": m.ConfigBytes}
	for _, d := range m.Point.Disks {
		n := d.Bytes
		if d.Delta != nil {
			n = d.Delta.Seal.Bytes
		}
		limits[incArtifact(d)] = n
	}
	return limits
}
func incFiles(root *os.Root, m incrementalRecord, partial bool) ([]checkedFile, error) {
	limits := incFileLimits(m)
	f, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	entries, e := f.ReadDir(len(limits) + 1)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if !partial && len(entries) != len(limits) {
		return nil, errors.New("Incremental point contains missing or unrecognized files.")
	}
	out := []checkedFile{}
	for _, entry := range entries {
		limit, ok := limits[entry.Name()]
		if !ok {
			return nil, errors.New("Incremental point contains a hold or unrecognized file.")
		}
		f, e := regular(root, entry.Name(), limit)
		if e != nil {
			return nil, e
		}
		st, e := f.Stat()
		f.Close()
		if e != nil {
			return nil, e
		}
		if entry.Name() != "intent.json" && entry.Name() != "point.json" && entry.Name() != "complete.json" && st.Size() != limit {
			return nil, errors.New("Incremental artifact size changed.")
		}
		out = append(out, checkedFile{entry.Name(), st})
	}
	// Payloads first, identifying metadata last.
	slices.SortFunc(out, func(a, b checkedFile) int {
		am := strings.HasSuffix(a.name, ".json")
		bm := strings.HasSuffix(b.name, ".json")
		if am != bm {
			if am {
				return 1
			}
			return -1
		}
		return strings.Compare(a.name, b.name)
	})
	return out, nil
}
func sameRoot(parent *os.Root, name string, pinned *os.Root) bool {
	a, e := parent.Lstat(name)
	b, e2 := pinned.Stat(".")
	return e == nil && e2 == nil && privateDirectory(a) && os.SameFile(a, b)
}
func (r *Repository) readChainRetirement(id string) (chainRetirement, *os.Root, error) {
	var m chainRetirement
	if !setID.MatchString(id) {
		return m, nil, errors.New("Invalid retirement identity.")
	}
	if e := r.check(); e != nil {
		return m, nil, e
	}
	name := chainQuarantine + id
	st, e := r.root.Lstat(name)
	if e != nil {
		return m, nil, e
	}
	if !privateDirectory(st) {
		return m, nil, errors.New("Invalid retirement directory.")
	}
	root, e := r.root.OpenRoot(name)
	if e != nil {
		return m, nil, e
	}
	fail := func(e error) (chainRetirement, *os.Root, error) { root.Close(); return m, nil, e }
	if !sameRoot(r.root, name, root) {
		return fail(errors.New("Retirement path changed."))
	}
	if e = readChainRetirementDocument(root, &m); e != nil {
		return fail(e)
	}
	if e = m.validate(); e != nil {
		return fail(e)
	}
	if m.ID != id {
		return fail(errors.New("Retirement identity mismatch."))
	}
	return m, root, nil
}
func retirementDigest(m chainRetirement) string {
	raw, _ := json.Marshal(m)
	return model.Revision(string(raw))
}

func (r *Repository) checkRetirementMembership(m chainRetirement) error {
	if e := r.noChainRetirement(m.ID); e != nil {
		return e
	}
	known := map[string]bool{}
	for _, v := range m.Kept {
		known[v.Point.ID] = true
	}
	for _, v := range m.Removed {
		known[v.Record.Point.ID] = true
	}
	entries, e := r.incrementalEntries()
	if e != nil {
		return e
	}
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), "inc-")
		if !ok || known[id] {
			continue
		}
		point, e := r.readIncremental(id)
		if e != nil || point.Point.VMID == m.VMID {
			return errors.New("Incremental membership changed during cleanup. Preserve all remaining files.")
		}
	}
	return nil
}

func (c *Coordinator) reviewChainCleanup(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if ch.Mode != "whole-chains" && ch.Mode != "resume" {
		return p, errors.New("Select whole-chain cleanup or resume an inspected cleanup.")
	}
	path := c.BackupDirectory()
	r, identity, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	var selection chainSelection
	revision := ""
	count, roots := 0, 0
	if ch.Mode == "resume" {
		if ch.Value != "" || !setID.MatchString(ch.Target) {
			return p, errors.New("Invalid interrupted cleanup request.")
		}
		m, q, e := r.readChainRetirement(ch.Target)
		if e != nil {
			return p, e
		}
		q.Close()
		if m.VMID != ch.VMID {
			return p, errors.New("Cleanup belongs to another VM.")
		}
		if e = r.noChainRetirement(ch.Target); e != nil {
			return p, e
		}
		if e = r.checkRetirementMembership(m); e != nil {
			return p, e
		}
		revision = retirementDigest(m)
		count = len(m.Removed)
		selection.Kept = m.Kept
		for _, v := range m.Removed {
			selection.Removed = append(selection.Removed, v.Record)
		}
	} else {
		k, e := strconv.Atoi(ch.Value)
		if e != nil || ch.Target != "" {
			return p, errors.New("Choose a complete-chain retention count.")
		}
		selection, e = r.selectChains(ctx, ch.VMID, k)
		if e != nil {
			return p, e
		}
		if len(selection.Removed) == 0 {
			return p, errors.New("No older complete chain can be removed. Create and verify a newer full base first. Recent branches remain protected.")
		}
		revision = selection.Revision
		count = len(selection.Removed)
		roots = selection.Roots
	}
	source, e := c.Virt.CaptureLive(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if e = c.checkChainTracking(ctx, source, selection, ch.Mode == "resume"); e != nil {
		return p, e
	}
	resources := []string{"vm:" + ch.VMID, "storage-pool:" + pool, scope(path, ch.VMID)}
	for _, d := range source.Disks {
		resources = append(resources, "disk:"+d.Path)
	}
	p = model.Plan{ID: id, Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Revision: model.Revision(identity, revision, source.Revision), Resources: resources, BeforeScopes: map[string]model.ScopeValue{}, Before: map[string]string{"repository": path, "repositoryIdentity": identity, "selection": revision, "sourceRevision": source.Revision, "points": strconv.Itoa(count), "chains": strconv.Itoa(roots), "vmName": source.Name}, Summary: "Permanently remove only complete old incremental chains after checking every retained artifact. A newer independent full base and its descendants are preserved. Only owned backup checkpoints are deleted; the VM and native snapshots are not changed."}
	for label, points := range map[string][]incrementalRecord{"keptChains": selection.Kept, "removedChains": selection.Removed} {
		roots := []string{}
		for _, point := range points {
			if point.Point.Parent == "" {
				roots = append(roots, point.Point.ID+" ("+point.Point.Created.UTC().Format(time.RFC3339)+")")
			}
		}
		p.Before[label] = strings.Join(roots, ", ")
	}
	if ch.Mode == "resume" {
		p.Summary = "Finish an inspected chain cleanup. Remaining quarantined files are checked against the durable removal record; no checkpoint command is replayed."
	}
	return p, nil
}
func (c *Coordinator) checkChainTracking(ctx context.Context, source virt.BackupCapture, s chainSelection, resume bool) error {
	if e := c.Virt.CheckIncrementalSources(ctx, source); e != nil {
		return e
	}
	if e := c.Virt.IdleDomainJob(ctx, source.VMID); e != nil {
		return e
	}
	timeline, e := c.Virt.Snapshots(ctx, source.VMID)
	if e != nil || !timeline.Complete || len(timeline.Entries) != 0 {
		return errors.New("Chain cleanup requires a verified empty snapshot inventory. Existing snapshots are preserved.")
	}
	names, e := c.Virt.BackupCheckpoints(ctx, source.VMID)
	if e != nil {
		return e
	}
	all := map[string]incrementalRecord{}
	removed := map[string]bool{}
	for _, m := range s.Kept {
		all["avm-"+m.Point.ID] = m
	}
	for _, m := range s.Removed {
		all["avm-"+m.Point.ID] = m
		removed["avm-"+m.Point.ID] = true
	}
	sourceKey := incrementalSourceKey(source)
	for _, name := range names {
		m, ok := all[name]
		if !ok || m.SourceKey != sourceKey {
			return errors.New("A checkpoint has unknown ownership or its source changed. Cleanup is blocked.")
		}
		if resume && removed[name] {
			return errors.New("Retired checkpoint is still present. Inspect the interrupted task. No checkpoint is replayed.")
		}
		if e = c.Virt.VerifyBackupCheckpoint(ctx, source.VMID, name, source); e != nil {
			return e
		}
	}
	if len(s.Kept) == 0 {
		return errors.New("No retained chain.")
	}
	latest := s.Kept[0]
	for _, m := range s.Kept {
		if m.Point.Created.After(latest.Point.Created) {
			latest = m
		}
	}
	if !slices.Contains(names, "avm-"+latest.Point.ID) {
		return errors.New("The newest retained point cannot continue incremental capture. Preserve all chains.")
	}
	return nil
}

// The pinned survivor identities remain checked before each destructive step.
func (r *Repository) pinChainSurvivors(ctx context.Context, kept []incrementalRecord) (func() error, func(), error) {
	roots := map[string]*os.Root{}
	files := map[string][]checkedFile{}
	closeAll := func() {
		for _, root := range roots {
			root.Close()
		}
	}
	for _, m := range kept {
		now, e := r.readIncremental(m.Point.ID)
		if e != nil || incrementalRecordDigest(now) != incrementalRecordDigest(m) {
			closeAll()
			return nil, nil, errors.New("Retained chain metadata changed.")
		}
		root, e := r.incRoot(m.Point.ID)
		if e != nil {
			closeAll()
			return nil, nil, e
		}
		roots[m.Point.ID] = root
		files[m.Point.ID], e = incFiles(root, m, false)
		if e != nil {
			closeAll()
			return nil, nil, e
		}
		if e = r.verifyIncremental(ctx, m); e != nil {
			closeAll()
			return nil, nil, e
		}
	}
	guard := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := r.check(); e != nil {
			return e
		}
		for id, root := range roots {
			if e := r.checkInc(id, root); e != nil {
				return e
			}
			for _, f := range files[id] {
				if !matchingFile(root, f) {
					return errors.New("A verified retained artifact changed. Cleanup stopped.")
				}
			}
		}
		return nil
	}
	return guard, closeAll, guard()
}
func (r *Repository) proveChainRemoval(ctx context.Context, selection chainSelection, id, job, vm string) (chainRetirement, error) {
	m := chainRetirement{Version: 1, ID: id, JobID: job, VMID: vm, Kept: selection.Kept}
	for _, record := range selection.Removed {
		root, e := r.incRoot(record.Point.ID)
		if e != nil {
			return m, e
		}
		proof, e := func() (chainPointProof, error) {
			defer root.Close()
			p := chainPointProof{Record: record}
			files, e := incFiles(root, record, false)
			if e != nil {
				return p, e
			}
			if e = r.verifyIncremental(ctx, record); e != nil {
				return p, e
			}
			for _, f := range files {
				hash, e := hashArtifact(ctx, root, ArtifactSpec{Name: f.name, Bytes: f.info.Size()}, func() error { return r.checkInc(record.Point.ID, root) })
				if e != nil {
					return p, e
				}
				if !matchingFile(root, f) {
					return p, errors.New("Candidate changed during verification.")
				}
				p.Files = append(p.Files, chainFileProof{f.name, f.info.Size(), hash})
			}
			return p, nil
		}()
		if e != nil {
			return m, e
		}
		m.Removed = append(m.Removed, proof)
	}
	if e := m.validate(); e != nil {
		return m, e
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return m, e
	}
	if len(raw) > maxChainRetirement {
		return m, errors.New("Chain retirement record exceeds its bounded size limit.")
	}
	if e = r.space(uint64(len(raw)) + 65536); e != nil {
		return m, e
	}
	return m, nil
}
func (c *Coordinator) runChainCleanup(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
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
		return "", "", errors.New("Cleanup destination changed.")
	}
	guard := func() error {
		if p.Before["automaticPolicy"] != "" && p.Before["automaticPolicy"] != chainPolicyKey(c.chainPolicy(p.Change.VMID)) {
			return errors.New("Automatic chain policy changed.")
		}
		if c.BackupDirectory() != p.Before["repository"] || c.CheckIdle == nil || c.Unused == nil {
			return errors.New("Cleanup policy, storage or operation references unavailable.")
		}
		if e := c.CheckIdle(ctx, j.ID); e != nil {
			return e
		}
		return r.check()
	}
	if e = guard(); e != nil {
		return "", "", e
	}
	var m chainRetirement
	var q *os.Root
	var selection chainSelection
	if p.Change.Mode == "resume" {
		m, q, e = r.readChainRetirement(p.Change.Target)
	} else {
		keep, _ := strconv.Atoi(p.Change.Value)
		selection, e = r.selectChains(ctx, p.Change.VMID, keep)
		if e == nil && selection.Revision != p.Before["selection"] {
			e = errors.New("Chain membership changed after review.")
		}
		if e == nil {
			if e = cp("chain_verify_survivors"); e == nil {
				m, e = r.proveChainRemoval(ctx, selection, p.ID, j.ID, p.Change.VMID)
			}
		}
	}
	if e != nil {
		return "", "", e
	}
	if q != nil {
		defer q.Close()
	}
	survivor, closeSurvivor, e := r.pinChainSurvivors(ctx, m.Kept)
	if e != nil {
		return "", "", e
	}
	defer closeSurvivor()
	outerGuard := guard
	guard = func() error {
		if e := outerGuard(); e != nil {
			return e
		}
		if e := r.checkRetirementMembership(m); e != nil {
			return e
		}
		return survivor()
	}
	source, e := c.Virt.CaptureLive(ctx, p.Change.VMID)
	if e != nil || source.Revision != p.Before["sourceRevision"] {
		return "", "", errors.New("Cleanup source changed.")
	}
	if p.Change.Mode != "resume" {
		// Durable side-effect stages precede each non-idempotent libvirt call.
		names, e := c.Virt.BackupCheckpoints(ctx, p.Change.VMID)
		if e != nil {
			return "", "", e
		}
		for i := len(selection.Removed) - 1; i >= 0; i-- {
			record := selection.Removed[i]
			name := "avm-" + record.Point.ID
			if !slices.Contains(names, name) {
				continue
			}
			if e = guard(); e != nil {
				return "", "", e
			}
			if e = cp("chain_checkpoint_" + record.Point.ID); e != nil {
				return "", "", e
			}
			fresh, e := c.Virt.CaptureLive(ctx, p.Change.VMID)
			if e != nil || fresh.Revision != source.Revision {
				return "", "", errors.New("VM state changed before checkpoint retirement.")
			}
			if e = c.checkChainTracking(ctx, fresh, selection, false); e != nil {
				return "", "", e
			}
			if e = c.Virt.DeleteBackupCheckpoint(ctx, p.Change.VMID, name, source); e != nil {
				return "", "", e
			}
			after, e := c.Virt.BackupCheckpoints(ctx, p.Change.VMID)
			if e != nil {
				return "", "", e
			}
			expected := slices.DeleteFunc(slices.Clone(names), func(s string) bool { return s == name })
			slices.Sort(expected)
			slices.Sort(after)
			if !slices.Equal(expected, after) {
				return "", "", errors.New("Checkpoint retirement outcome needs inspection.")
			}
			names = after
		}
		if e = c.checkChainTracking(ctx, source, selection, true); e != nil {
			return "", "", e
		}
		if e = guard(); e != nil {
			return "", "", e
		}
		if e = cp("chain_quarantine_" + m.ID); e != nil {
			return "", "", e
		}
		if e = r.root.Mkdir(chainQuarantine+m.ID, 0700); e != nil {
			return "", "", e
		}
		q, e = r.root.OpenRoot(chainQuarantine + m.ID)
		if e != nil {
			return "", "", e
		}
		defer q.Close()
		if e = writeChainRetirement(q, m); e != nil {
			return "", "", e
		}
		if e = syncDirectory(r.root); e != nil {
			return "", "", e
		}
	}
	if e = c.finishChainFiles(ctx, r, p.Before["repository"], q, m, guard, cp); e != nil {
		return "", "", e
	}
	return "INCREMENTAL_PRUNED", fmt.Sprintf("Removed %d old incremental recovery points as complete chains. Retained artifacts were verified and the newest checkpoint remains available. VM disks and snapshots were preserved.", len(m.Removed)), nil
}
func (c *Coordinator) finishChainFiles(ctx context.Context, r *Repository, path string, q *os.Root, m chainRetirement, guard func() error, cp func(string) error) error {
	check := func() error {
		if e := guard(); e != nil {
			return e
		}
		if !sameRoot(r.root, chainQuarantine+m.ID, q) {
			return errors.New("Retirement directory changed.")
		}
		return nil
	}
	// No unknown children are silently erased, even during recovery.
	f, e := q.Open(".")
	if e != nil {
		return e
	}
	entries, e := f.ReadDir(len(m.Removed) + 2)
	f.Close()
	if e != nil && e != io.EOF {
		return e
	}
	allowed := map[string]bool{"retirement.json": true}
	for _, v := range m.Removed {
		allowed["inc-"+v.Record.Point.ID] = true
	}
	for _, v := range entries {
		if !allowed[v.Name()] {
			return errors.New("Unrecognized retirement content.")
		}
	}
	for _, proof := range m.Removed {
		name := "inc-" + proof.Record.Point.ID
		if e = check(); e != nil {
			return e
		}
		_, outside := r.root.Lstat(name)
		_, inside := q.Lstat(name)
		if outside == nil && inside == nil {
			return errors.New("Duplicate chain point inside and outside quarantine.")
		}
		if outside != nil && !os.IsNotExist(outside) {
			return outside
		}
		if inside != nil && !os.IsNotExist(inside) {
			return inside
		}
		if os.IsNotExist(outside) && os.IsNotExist(inside) {
			continue
		} // previously removed, durable record retained
		parent := q
		partial := true
		if outside == nil {
			parent = r.root
			partial = false
		}
		st, e := parent.Lstat(name)
		if e != nil || !privateDirectory(st) {
			return errors.New("Invalid cleanup point directory.")
		}
		root, e := parent.OpenRoot(name)
		if e != nil {
			return e
		}
		e = func() error {
			defer root.Close()
			if !sameRoot(parent, name, root) {
				return errors.New("Cleanup point path changed.")
			}
			files, e := incFiles(root, proof.Record, partial)
			if e != nil {
				return e
			}
			proofs := map[string]chainFileProof{}
			for _, v := range proof.Files {
				proofs[v.Name] = v
			}
			paths := []string{}
			for _, v := range files {
				want, ok := proofs[v.name]
				if !ok || want.Bytes != v.info.Size() {
					return errors.New("Retired file does not match its proof.")
				}
				hash, e := hashArtifact(ctx, root, ArtifactSpec{Name: v.name, Bytes: want.Bytes}, check)
				if e != nil || hash != want.SHA256 {
					return errors.New("Retired file checksum changed.")
				}
				if !matchingFile(root, v) {
					return errors.New("Retired file changed during readback.")
				}
				paths = append(paths, filepath.Join(path, name, v.name))
			}
			if outside == nil {
				if e = c.Unused(ctx, paths); e != nil {
					return e
				}
				if e = check(); e != nil {
					return e
				}
				if !sameRoot(parent, name, root) {
					return errors.New("Candidate directory changed.")
				}
				if e = cp("chain_move_" + proof.Record.Point.ID); e != nil {
					return e
				}
				if e = r.root.Rename(name, chainQuarantine+m.ID+"/"+name); e != nil {
					return e
				}
				if e = syncDirectory(q); e != nil {
					return e
				}
				if e = syncDirectory(r.root); e != nil {
					return e
				}
			}
			for i, v := range files {
				paths[i] = filepath.Join(path, chainQuarantine+m.ID, name, v.name)
			}
			if e = c.Unused(ctx, paths); e != nil {
				return e
			}
			if e = cp("chain_unlink_" + proof.Record.Point.ID); e != nil {
				return e
			}
			for _, v := range files {
				if e = check(); e != nil {
					return e
				}
				if !sameRoot(q, name, root) || !matchingFile(root, v) {
					return errors.New("Claimed file or directory changed.")
				}
				if e = cp("chain_file_" + proof.Record.Point.ID + "_" + v.name); e != nil {
					return e
				}
				if e = root.Remove(v.name); e != nil {
					return e
				}
			}
			if e = syncDirectory(root); e != nil {
				return e
			}
			if e = check(); e != nil {
				return e
			}
			if !sameRoot(q, name, root) {
				return errors.New("Claimed directory replaced.")
			}
			if e = q.Remove(name); e != nil {
				return e
			}
			return syncDirectory(q)
		}()
		if e != nil {
			return e
		}
	}
	if e = check(); e != nil {
		return e
	}
	if e = cp("chain_finish_" + m.ID); e != nil {
		return e
	}
	// Keep the durable journal and marker until payload removal has completed.
	if e = syncDirectory(q); e != nil {
		return e
	}
	if e = check(); e != nil {
		return e
	}
	if e = r.root.Rename(chainQuarantine+m.ID, ".avm-chain-retired-"+m.ID); e != nil {
		return e
	}
	return syncDirectory(r.root)
}

func (c *Coordinator) inspectChainCleanup(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	r, e := c.repository(p.Before["repository"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	id := p.ID
	if p.Change.Kind == "backup.incremental" {
		id = automaticRetirementID(j.ID)
	}
	if p.Change.Mode == "resume" {
		id = p.Change.Target
	}
	outcomes := map[string]string{"replay": "never", "cleanup": "not quarantined", "domainJob": "unknown"}
	canResolve := false
	m, q, e := r.readChainRetirement(id)
	if e == nil {
		defer q.Close()
		if m.VMID != p.Change.VMID {
			return nil, errors.New("Cleanup belongs to another VM.")
		}
		outcomes["cleanup"] = "quarantined; explicitly review Resume chain cleanup after resolving this task"
		s := chainSelection{Kept: m.Kept}
		for _, v := range m.Removed {
			s.Removed = append(s.Removed, v.Record)
		}
		source, e := c.Virt.CaptureLive(ctx, p.Change.VMID)
		if e == nil && c.checkChainTracking(ctx, source, s, true) == nil {
			outcomes["domainJob"] = "idle; retired checkpoints absent"
			canResolve = true
		}
	} else if _, markerErr := r.root.Lstat(chainQuarantine + id); markerErr == nil {
		outcomes["cleanup"] = "retirement record is incomplete or unreadable; preserve the directory for manual recovery inspection"
	} else if os.IsNotExist(e) {
		if c.Virt.IdleDomainJob(ctx, p.Change.VMID) == nil {
			outcomes["domainJob"] = "idle"
			outcomes["cleanup"] = "no retirement marker; review remaining complete chains again"
			canResolve = true
		}
	} else {
		return nil, e
	}
	raw, _ := json.Marshal(outcomes)
	guidance := "No deletion is replayed. Retained chains stay available. Resolve an idle interrupted task, then explicitly review cleanup again or select its interrupted cleanup entry in Backups."
	if !canResolve {
		guidance = "Cleanup remains blocked. Preserve all files and restore access to the original pool and retirement record before further recovery inspection."
	}
	return map[string]any{"workflow": true, "canResolve": canResolve, "revision": model.Revision(j.ID, string(raw)), "outcomes": outcomes, "guidance": guidance}, nil
}

func (c *Coordinator) chainPolicy(id string) incremental.Retention {
	if c.ChainPolicy == nil {
		return incremental.Retention{}
	}
	p := c.ChainPolicy(id)
	if p.Validate() != nil {
		return incremental.Retention{}
	}
	return p
}
func chainPolicyKey(p incremental.Retention) string { return fmt.Sprintf("%d/%d", p.Keep, p.BaseEvery) }
func automaticRetirementID(job string) string {
	return model.Revision("incremental-retirement", job)[:32]
}
func (c *Coordinator) afterIncrementalPublication(ctx context.Context, j model.Job, record incrementalRecord, cp func(string) error) (string, string, error) {
	good := "The disk recovery point passed artifact and reconstruction checks. Guest boot recovery has not been tested."
	policy := c.chainPolicy(record.Point.VMID)
	if j.Plan.Before["chainPolicy"] != chainPolicyKey(policy) {
		return "INCREMENTAL_COMPLETED", good + " Chain policy changed during capture. Cleanup was not run.", nil
	}
	if record.Point.Parent != "" || policy.Keep == 0 {
		return "INCREMENTAL_COMPLETED", good + " Its full ancestor chain is preserved.", nil
	}
	plan, e := c.reviewChainCleanup(ctx, model.Change{Kind: "backup.prune-chains", Mode: "whole-chains", VMID: record.Point.VMID, Value: strconv.Itoa(policy.Keep)}, automaticRetirementID(j.ID))
	if e != nil {
		return "INCREMENTAL_COMPLETED", good + " Chain cleanup was not run: " + e.Error(), nil
	}
	plan.Before["automaticPolicy"] = chainPolicyKey(policy)
	cleanup := j
	cleanup.Plan = plan
	touched := false
	_, message, e := c.runChainCleanup(ctx, cleanup, func(stage string) error {
		if e := cp(stage); e != nil {
			return e
		}
		if strings.HasPrefix(stage, "chain_checkpoint_") || strings.HasPrefix(stage, "chain_quarantine_") {
			touched = true
		}
		return nil
	})
	if e != nil {
		if touched {
			return "", "", fmt.Errorf("new full base retained; chain cleanup interrupted: %w", e)
		}
		return "INCREMENTAL_COMPLETED", good + " Chain cleanup paused: " + e.Error(), nil
	}
	return "INCREMENTAL_COMPLETED", good + " " + message, nil
}

// A whole-chain recovery record contains several point manifests. Keep it
// separately bounded; ordinary individual manifests retain their smaller cap.
func writeChainRetirement(root *os.Root, m chainRetirement) error {
	raw, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if len(raw) > maxChainRetirement {
		return errors.New("Chain retirement record exceeds its bounded size limit.")
	}
	return writeIncData(root, "retirement.json", raw)
}
func readChainRetirementDocument(root *os.Root, m *chainRetirement) error {
	f, e := regular(root, "retirement.json", maxChainRetirement)
	if e != nil {
		return e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return e
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxChainRetirement+1))
	if e != nil {
		return e
	}
	if len(raw) > maxChainRetirement || !matchingFile(root, checkedFile{"retirement.json", before}) {
		return errors.New("Retirement record changed or exceeded its bounded size limit.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(m); e != nil {
		return e
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return errors.New("Trailing retirement metadata.")
	}
	return nil
}
