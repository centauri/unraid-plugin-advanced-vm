// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// A blank owner marks legacy/unmanaged sets. Only opted-in full backups from
// the same policy namespace participate; retained legacy sets never count toward N.
type RetentionPolicy struct {
	Owner string
	Keep  int
}

func (c *Coordinator) policy(id string) RetentionPolicy {
	if c.Retention == nil {
		return RetentionPolicy{}
	}
	return c.Retention(id)
}
func scope(path, id string) string { return "backup-scope:" + path + ":" + strings.ToLower(id) }

const restoreHold = "restore-hold.json"

type heldSource struct {
	Version int    `json:"version"`
	Set     string `json:"set"`
}

func holdForRestore(root *os.Root, id string) error {
	var h heldSource
	_, e := readDocument(root, restoreHold, &h)
	if os.IsNotExist(e) {
		return writeDocument(root, restoreHold, heldSource{1, id})
	}
	if e != nil || h != (heldSource{1, id}) {
		return errors.New("restore protection marker is invalid")
	}
	return nil
}

type managedSet struct {
	ID, Seal string
	Created  time.Time
}
type retirement struct {
	Candidates []managedSet
	Protected  int
}

func (r *Repository) retirement(ctx context.Context, replacement Intent, keep int) (retirement, error) {
	out := retirement{}
	if keep < 1 || keep > 100 || !digest.MatchString(replacement.RetentionOwner) {
		return out, errors.New("invalid retention policy")
	}
	dir, e := r.root.Open(".")
	if e != nil {
		return out, e
	}
	defer dir.Close()
	entries, e := dir.ReadDir(1001)
	if e != nil && e != io.EOF {
		return out, e
	}
	if len(entries) > 1000 {
		return out, errors.New("repository entry limit exceeded")
	}
	eligible := []managedSet{}
	found := false
	for _, entry := range entries {
		if e = ctx.Err(); e != nil {
			return out, e
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".avm-retire-") {
			return out, errors.New("an interrupted retirement needs inspection")
		}
		id, ok := strings.CutPrefix(name, "set-")
		if !ok || !setID.MatchString(id) {
			continue
		}
		set, e := r.Read(id)
		if e != nil {
			return out, e
		}
		if set.Status != "completed" || set.Manifest.RetentionOwner != replacement.RetentionOwner || !strings.EqualFold(set.Manifest.VMID, replacement.VMID) || set.Manifest.Mode != replacement.Mode {
			continue
		}
		if id == replacement.ID {
			found = true
		} else if !set.Manifest.Created.Before(replacement.Created) {
			return out, errors.New("replacement is not newer than the managed sets")
		}
		root, e := r.openSet(id)
		if e != nil {
			return out, e
		}
		_, copyErr := root.Lstat("copy-owner.json")
		if copyErr == nil {
			root.Close()
			out.Protected++
			continue
		}
		if !os.IsNotExist(copyErr) {
			root.Close()
			return out, copyErr
		}
		_, e = root.Lstat(restoreHold)
		root.Close()
		if e == nil {
			out.Protected++
			continue
		}
		if !os.IsNotExist(e) {
			return out, e
		}
		_, seal, e := r.reviewSet(ctx, id)
		if e != nil {
			return out, e
		}
		eligible = append(eligible, managedSet{id, seal, set.Manifest.Created})
	}
	if !found {
		return out, errors.New("completed replacement missing")
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].Created.Equal(eligible[j].Created) {
			return eligible[i].ID > eligible[j].ID
		}
		return eligible[i].Created.After(eligible[j].Created)
	})
	if len(eligible) > keep {
		out.Candidates = eligible[keep:]
		if len(out.Candidates) > 16 {
			out.Candidates = out.Candidates[len(out.Candidates)-16:]
		}
	}
	return out, r.check()
}

type checkedFile struct {
	name string
	info os.FileInfo
}

func matchingFile(root *os.Root, f checkedFile) bool {
	now, e := root.Lstat(f.name)
	return e == nil && os.SameFile(now, f.info) && now.Mode() == f.info.Mode() && now.Size() == f.info.Size() && now.ModTime().Equal(f.info.ModTime()) && artifactCTime(now) == artifactCTime(f.info)
}
func checkedContents(root *os.Root, m *Manifest) ([]checkedFile, error) {
	limits := map[string]int64{"intent.json": maxManifest, "manifest.json": maxManifest, "complete.json": maxManifest}
	expected := map[string]int64{}
	for _, a := range m.Artifacts {
		limits[a.Name] = a.Bytes
		expected[a.Name] = a.Bytes
	}
	d, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer d.Close()
	list, e := d.ReadDir(len(limits) + 1)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if len(list) != len(limits) {
		return nil, errors.New("backup contains missing, protected or unrecognized files")
	}
	files := []checkedFile{}
	for _, item := range list {
		name := item.Name()
		max, ok := limits[name]
		if !ok {
			return nil, errors.New("backup contains an unrecognized file")
		}
		f, e := regular(root, name, max)
		if e != nil {
			return nil, e
		}
		st, e := f.Stat()
		f.Close()
		if e != nil {
			return nil, e
		}
		if n, ok := expected[name]; ok && st.Size() != n {
			return nil, errors.New("backup artifact size changed")
		}
		files = append(files, checkedFile{name, st})
	}
	// Keep identifying metadata until after payload removal, for interrupted cleanup.
	sort.Slice(files, func(i, j int) bool {
		_, a := expected[files[i].name]
		_, b := expected[files[j].name]
		if a != b {
			return a
		}
		return files[i].name < files[j].name
	})
	return files, nil
}

// No recursive deletion. Claim an exclusive empty directory; move the reviewed set
// atomically into it, then unlink exactly the individually checked regular files.
func (r *Repository) retire(ctx context.Context, path string, old managedSet, latest Intent, keep int, guard func() error, unused func(context.Context, []string) error, cp func(string) error) (touched bool, err error) {
	if old.ID == latest.ID || !setID.MatchString(old.ID) {
		return false, errors.New("cannot retire replacement")
	}
	set, seal, e := r.reviewSet(ctx, old.ID)
	if e != nil {
		return false, e
	}
	m := set.Manifest
	if seal != old.Seal || m.RetentionOwner != latest.RetentionOwner || m.VMID != latest.VMID || !m.Created.Before(latest.Created) {
		return false, errors.New("candidate no longer matches review")
	}
	root, e := r.openSet(old.ID)
	if e != nil {
		return false, e
	}
	defer root.Close()
	files, e := checkedContents(root, m)
	if e != nil {
		return false, e
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, filepath.Join(path, "set-"+old.ID, f.name))
	}
	if e = unused(ctx, paths); e != nil {
		return false, e
	}
	check := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := guard(); e != nil {
			return e
		}
		return r.check()
	}
	if e = check(); e != nil {
		return false, e
	}
	if e = r.checkSet(old.ID, root); e != nil {
		return false, e
	}
	if _, now, e := r.reviewSet(ctx, old.ID); e != nil || now != seal {
		return false, errors.New("candidate changed during ownership check")
	}
	fresh, e := checkedContents(root, m)
	if e != nil || len(fresh) != len(files) {
		return false, errors.New("candidate contents changed")
	}
	for _, f := range files {
		if !matchingFile(root, f) {
			return false, errors.New("candidate file identity changed")
		}
	}
	surviving, e := r.Read(latest.ID)
	if e != nil || surviving.Status != "completed" || surviving.Manifest.JobID != latest.JobID {
		return false, errors.New("verified replacement is unavailable")
	}
	// Recount after the ownership scan so another missing or newly held survivor
	// cannot move this candidate inside the keep window unnoticed.
	ranked, e := r.retirement(ctx, latest, keep)
	if e != nil {
		return false, e
	}
	eligible := false
	for _, current := range ranked.Candidates {
		if current.ID == old.ID && current.Seal == old.Seal {
			eligible = true
			break
		}
	}
	if !eligible {
		return false, errors.New("candidate is now protected by the retention limit")
	}
	if e = cp("retention_claim_" + old.ID); e != nil {
		return false, e
	}
	q := ".avm-retire-" + old.ID
	if e = r.root.Mkdir(q, 0700); e != nil {
		return false, e
	}
	if e = syncDirectory(r.root); e != nil {
		return true, e
	}
	tomb, e := r.root.OpenRoot(q)
	if e != nil {
		return true, e
	}
	defer tomb.Close()
	same := func(parent *os.Root, name string, pinned *os.Root) bool {
		a, e := parent.Lstat(name)
		if e != nil || !privateDirectory(a) {
			return false
		}
		b, e := pinned.Stat(".")
		return e == nil && os.SameFile(a, b)
	}
	if e = check(); e != nil {
		return true, e
	}
	if !same(r.root, q, tomb) || !same(r.root, "set-"+old.ID, root) {
		return true, errors.New("retirement directory identity changed")
	}
	if e = r.root.Rename("set-"+old.ID, q+"/set"); e != nil {
		return true, e
	}
	if e = syncDirectory(tomb); e != nil {
		return true, e
	}
	if e = syncDirectory(r.root); e != nil {
		return true, e
	}
	if e = cp("retention_unlink_" + old.ID); e != nil {
		return true, e
	}
	// Recheck the private file identities against host references after the move.
	for i, f := range files {
		paths[i] = filepath.Join(path, q, "set", f.name)
	}
	if e = unused(ctx, paths); e != nil {
		return true, e
	}
	for _, f := range files {
		if e = check(); e != nil {
			return true, e
		}
		if !same(r.root, q, tomb) || !same(tomb, "set", root) || !matchingFile(root, f) {
			return true, errors.New("claimed file or directory changed")
		}
		if e = root.Remove(f.name); e != nil {
			return true, e
		}
	}
	if e = syncDirectory(root); e != nil {
		return true, e
	}
	if e = check(); e != nil {
		return true, e
	}
	if !same(r.root, q, tomb) || !same(tomb, "set", root) {
		return true, errors.New("quarantine changed")
	}
	if e = tomb.Remove("set"); e != nil {
		return true, e
	}
	if e = syncDirectory(tomb); e != nil {
		return true, e
	}
	if e = check(); e != nil {
		return true, e
	}
	if !same(r.root, q, tomb) {
		return true, errors.New("quarantine replaced")
	}
	if e = r.root.Remove(q); e != nil {
		return true, e
	}
	return true, syncDirectory(r.root)
}
func (c *Coordinator) afterPublication(ctx context.Context, r *Repository, j model.Job, m Manifest, keep int, cp func(string) error) (string, string, error) {
	good := "A standalone stopped-VM backup was published after artifact checksum readback."
	if m.Mode == "live-disks" {
		good = "All live disks were published after checksum verification. Consistency: " + m.Consistency + ". Firmware, TPM and guest memory are excluded."
	}
	if keep == 0 {
		return "BACKUP_COMPLETED", good + " VM restore has not been tested.", nil
	}
	policy := RetentionPolicy{m.RetentionOwner, keep}
	guard := func() error {
		if c.policy(m.VMID) != policy || c.BackupDirectory() != j.Plan.Before["repository"] {
			return errors.New("retention policy or storage changed")
		}
		if c.CheckIdle == nil {
			return errors.New("operation references unavailable")
		}
		return c.CheckIdle(ctx, j.ID)
	}
	count := 0
	deferred := func(e error) (string, string, error) {
		return "BACKUP_COMPLETED", fmt.Sprintf("%s Retention paused after removing %d set(s): %s", good, count, e), nil
	}
	if e := guard(); e != nil {
		return deferred(e)
	}
	plan, e := r.retirement(ctx, m.Intent, keep)
	if e != nil {
		return deferred(e)
	}
	if len(plan.Candidates) == 0 {
		return "BACKUP_COMPLETED", fmt.Sprintf("%s No eligible set exceeds the retention limit.", good), nil
	}
	survivor, e := r.openSet(m.ID)
	if e != nil {
		return deferred(e)
	}
	defer survivor.Close()
	stamps, e := checkedContents(survivor, &m)
	if e != nil {
		return deferred(e)
	}
	baseGuard := guard
	guard = func() error {
		if e := baseGuard(); e != nil {
			return e
		}
		if e := r.checkSet(m.ID, survivor); e != nil {
			return e
		}
		for _, f := range stamps {
			if !matchingFile(survivor, f) {
				return errors.New("verified replacement changed")
			}
		}
		return nil
	}
	for i := len(plan.Candidates) - 1; i >= 0; i-- {
		if c.Unused == nil {
			return deferred(errors.New("VM storage inspection unavailable"))
		}
		touched, e := r.retire(ctx, j.Plan.Before["repository"], plan.Candidates[i], m.Intent, keep, guard, c.Unused, cp)
		if e != nil {
			if touched {
				return "", "", fmt.Errorf("verified backup retained; retirement interrupted: %w", e)
			}
			return deferred(e)
		}
		count++
	}
	return "BACKUP_COMPLETED", fmt.Sprintf("%s Retention removed %d older set(s); %d restore-protected set(s) were excluded.", good, count, plan.Protected), nil
}
