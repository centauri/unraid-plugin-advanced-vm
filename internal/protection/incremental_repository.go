// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
)

// Dependent points never share the set-* namespace or its automatic retention.
// Full bases are owned by their chain; no legacy full set becomes an ancestor.
type incrementalRecord struct {
	Point        incremental.Point `json:"point"`
	Name         string            `json:"name"`
	JobID        string            `json:"jobId"`
	SourceKey    string            `json:"sourceKey"`
	ConfigSHA256 string            `json:"configSHA256"`
	ConfigBytes  int64             `json:"configBytes"`
}
type incrementalCompletion struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	SHA256  string `json:"sha256"`
}

func sameDevice(a, b os.FileInfo) bool {
	aa, ok := a.Sys().(*syscall.Stat_t)
	bb, ok2 := b.Sys().(*syscall.Stat_t)
	return ok && ok2 && aa.Dev == bb.Dev
}

func (m incrementalRecord) validate() error {
	if e := m.Point.Validate(); e != nil {
		return e
	}
	if !setID.MatchString(m.JobID) || !digest.MatchString(m.SourceKey) || !digest.MatchString(m.ConfigSHA256) || m.ConfigBytes < 1 || m.ConfigBytes > 2<<20 || len(m.Name) < 1 || len(m.Name) > 1024 {
		return errors.New("invalid incremental point metadata")
	}
	return nil
}
func incArtifact(d incremental.PointDisk) string {
	if d.Delta == nil {
		return d.Target + ".raw"
	}
	return d.Target + ".avmdelta"
}
func (r *Repository) incRoot(id string) (*os.Root, error) {
	if !setID.MatchString(id) {
		return nil, errors.New("invalid incremental point identity")
	}
	if e := r.check(); e != nil {
		return nil, e
	}
	name := "inc-" + id
	st, e := r.root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !privateDirectory(st) {
		return nil, errors.New("incremental point is not a private directory")
	}
	child, e := r.root.OpenRoot(name)
	if e != nil {
		return nil, e
	}
	now, e := child.Stat(".")
	parent, e2 := r.root.Stat(".")
	if e != nil || e2 != nil || !os.SameFile(st, now) || !sameDevice(parent, now) {
		child.Close()
		return nil, errors.New("incremental directory identity changed")
	}
	return child, nil
}
func (r *Repository) checkInc(id string, root *os.Root) error {
	if e := r.check(); e != nil {
		return e
	}
	st, e := r.root.Lstat("inc-" + id)
	opened, e2 := root.Stat(".")
	if e != nil || e2 != nil || !privateDirectory(st) || !os.SameFile(st, opened) {
		return errors.New("incremental point path changed")
	}
	return nil
}
func (r *Repository) readIncremental(id string) (incrementalRecord, error) {
	var m incrementalRecord
	root, e := r.incRoot(id)
	if e != nil {
		return m, e
	}
	defer root.Close()
	var complete incrementalCompletion
	if _, e = readDocument(root, "complete.json", &complete); e != nil {
		return m, e
	}
	raw, e := readDocument(root, "point.json", &m)
	if e != nil {
		return m, e
	}
	if complete.Version != 2 || complete.ID != id || complete.SHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) || m.Point.ID != id {
		return m, errors.New("incremental point completion does not match")
	}
	if e = m.validate(); e != nil {
		return m, e
	}
	return m, r.checkInc(id, root)
}
func (r *Repository) incrementalChain(ctx context.Context, id string) ([]incrementalRecord, error) {
	chain := []incrementalRecord{}
	seen := map[string]bool{}
	for id != "" {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if seen[id] || len(chain) >= 64 {
			return nil, errors.New("incremental chain is cyclic or requires consolidation")
		}
		seen[id] = true
		m, e := r.readIncremental(id)
		if e != nil {
			return nil, e
		}
		chain = append(chain, m)
		id = m.Point.Parent
	}
	slices.Reverse(chain)
	points := make([]incremental.Point, len(chain))
	for n, m := range chain {
		points[n] = m.Point
		if m.SourceKey != chain[0].SourceKey {
			return nil, errors.New("incremental source identity changed")
		}
	}
	if _, e := incremental.ValidateChain(points); e != nil {
		return nil, e
	}
	return chain, nil
}
func (r *Repository) verifyIncremental(ctx context.Context, m incrementalRecord) error {
	root, e := r.incRoot(m.Point.ID)
	if e != nil {
		return e
	}
	defer root.Close()
	check := func() error { return r.checkInc(m.Point.ID, root) }
	if got, e := hashArtifact(ctx, root, ArtifactSpec{Name: "config.xml", Bytes: m.ConfigBytes}, check); e != nil || got != m.ConfigSHA256 {
		return errors.New("incremental configuration checksum mismatch")
	}
	for _, d := range m.Point.Disks {
		n, hash := d.Bytes, d.FullSHA256
		if d.Delta != nil {
			n, hash = d.Delta.Seal.Bytes, d.Delta.Seal.SHA256
		}
		got, e := hashArtifact(ctx, root, ArtifactSpec{Name: incArtifact(d), Bytes: n}, check)
		if e != nil {
			return e
		}
		if got != hash {
			return errors.New("incremental disk artifact checksum mismatch")
		}
	}
	return check()
}
func (r *Repository) incrementalSummary(ctx context.Context, id string) Summary {
	out := Summary{ID: id, Status: "unavailable", Mode: "incremental", Message: "Incremental point could not be read. Preserve this directory and its ancestors."}
	m, e := r.readIncremental(id)
	if e != nil {
		if root, e := r.incRoot(id); e == nil {
			defer root.Close()
			var p model.Plan
			if _, e = readDocument(root, "intent.json", &p); e == nil && p.ID == id && vmID.MatchString(p.Change.VMID) {
				out.VMID = p.Change.VMID
				out.VMName = p.Before["vmName"]
				out.Status = "incomplete"
				out.Message = "Incremental capture is incomplete. Inspect its task before retrying."
			}
		}
		return out
	}
	out.VMID = m.Point.VMID
	out.VMName = m.Name
	out.Created = &m.Point.Created
	out.Consistency = m.Point.Consistency
	out.ParentSet = m.Point.Parent
	chain, e := r.incrementalChain(ctx, id)
	if e != nil {
		out.Message = "An incremental ancestor is unavailable or invalid. Keep the full chain."
		return out
	}
	out.Status = "completed"
	out.ChainLength = len(chain)
	out.Message = "All chain points are preserved. Materialize an independent full set for restore, file recovery or external copy."
	if out.ParentSet == "" {
		out.Mode = "incremental-base"
	}
	for _, d := range m.Point.Disks {
		out.DiskTargets = append(out.DiskTargets, d.Target)
		out.VirtualBytes += d.Bytes
		if d.Delta != nil {
			out.StoredBytes += d.Delta.Seal.Bytes
		} else {
			out.StoredBytes += d.Bytes
		}
	}
	out.StoredBytes += m.ConfigBytes
	return out
}

// Reconstruction uses task-owned scratch files and never overwrites an ancestor.
// Caller supplies an empty output; intermediates are removed only after a checked
// digest and a verified private-directory identity. Failed work remains private.
func (r *Repository) reconstructIncremental(ctx context.Context, chain []incrementalRecord, target string, work *os.Root, out *os.File, guard func() error) (string, error) {
	var parent *os.File
	var parentName string
	defer func() {
		if parent != nil {
			parent.Close()
		}
	}()
	lastHash := ""
	for index, m := range chain {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		if e := guard(); e != nil {
			return "", e
		}
		var disk *incremental.PointDisk
		for i := range m.Point.Disks {
			if m.Point.Disks[i].Target == target {
				disk = &m.Point.Disks[i]
				break
			}
		}
		if disk == nil {
			return "", errors.New("incremental disk target missing")
		}
		root, e := r.incRoot(m.Point.ID)
		if e != nil {
			return "", e
		}
		n := disk.Bytes
		if disk.Delta != nil {
			n = disk.Delta.Seal.Bytes
		}
		source, e := regular(root, incArtifact(*disk), n)
		if e != nil {
			root.Close()
			return "", e
		}
		before, e := source.Stat()
		if e != nil {
			source.Close()
			root.Close()
			return "", e
		}
		name := ""
		dest := out
		if index < len(chain)-1 {
			name = fmt.Sprintf("work-%s-%02d.raw", target, index)
			dest, e = work.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				source.Close()
				root.Close()
				return "", e
			}
		}
		if disk.Delta == nil {
			lastHash, e = copyIncrementalBase(ctx, source, dest, disk.Bytes, guard)
		} else if parent == nil {
			e = errors.New("incremental parent is absent")
		} else {
			lastHash, e = incremental.Apply(ctx, parent, source, dest, disk.Delta.Header, disk.Delta.Seal)
		}
		if e == nil && lastHash != disk.ImageSHA256 {
			e = errors.New("reconstructed image checksum differs from the point")
		}
		after, statErr := source.Stat()
		path, pathErr := root.Lstat(incArtifact(*disk))
		source.Close()
		if e == nil && (statErr != nil || pathErr != nil || !os.SameFile(before, path) || fileIdentity(before) != fileIdentity(after)) {
			e = errors.New("incremental source changed during reconstruction")
		}
		if e == nil {
			e = r.checkInc(m.Point.ID, root)
		}
		root.Close()
		if e == nil {
			e = guard()
		}
		if e != nil {
			if dest != out {
				dest.Close()
			}
			return "", e
		}
		if parent != nil {
			parent.Close()
			parent = nil
			if e = removeIncrementalWork(work, parentName, guard); e != nil {
				if dest != out {
					dest.Close()
				}
				return "", e
			}
		}
		if dest != out {
			parent = dest
			parentName = name
		}
	}
	return lastHash, nil
}
func copyIncrementalBase(ctx context.Context, source, target *os.File, size int64, guard func() error) (string, error) {
	st, e := target.Stat()
	if e != nil || st.Size() != 0 {
		return "", errors.New("incremental reconstruction output must be empty")
	}
	h := sha256.New()
	buffer := make([]byte, 1<<20)
	for offset := int64(0); offset < size; {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		if e = guard(); e != nil {
			return "", e
		}
		b := buffer[:min(int64(len(buffer)), size-offset)]
		if _, e = source.ReadAt(b, offset); e != nil {
			return "", e
		}
		h.Write(b)
		if _, e = target.WriteAt(b, offset); e != nil {
			return "", e
		}
		offset += int64(len(b))
	}
	if e = target.Sync(); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func removeIncrementalWork(root *os.Root, name string, guard func() error) error {
	if !strings.HasPrefix(name, "work-") || strings.ContainsAny(name, "/\\") {
		return errors.New("invalid owned working file")
	}
	if e := guard(); e != nil {
		return e
	}
	f, e := regular(root, name, 1<<50)
	if e != nil {
		return e
	}
	f.Close()
	if e = root.Remove(name); e != nil {
		return e
	}
	return syncDirectory(root)
}

// guardDuring interrupts long converters and socket reads if the pool disappears.
func guardDuring(ctx context.Context, guard func() error, run func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	watch := make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				watch <- nil
				return
			case <-ctx.Done():
				watch <- ctx.Err()
				return
			case <-tick.C:
				if e := guard(); e != nil {
					cancel()
					watch <- e
					return
				}
			}
		}
	}()
	e := run(ctx)
	close(done)
	observed := <-watch
	if e != nil {
		return e
	}
	if observed != nil {
		return observed
	}
	return guard()
}

// writeIncData is only used for finite internal streams, never uploaded paths.
func writeIncData(root *os.Root, name string, b []byte) error {
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return syncDirectory(root)
}
func (r *Repository) publishIncremental(ctx context.Context, root *os.Root, m incrementalRecord) error {
	if e := m.validate(); e != nil {
		return e
	}
	if e := r.verifyIncremental(ctx, m); e != nil {
		return e
	}
	if e := writeDocument(root, "point.json", m); e != nil {
		return e
	}
	raw, e := readDocument(root, "point.json", &incrementalRecord{})
	if e != nil {
		return e
	}
	if e = r.checkInc(m.Point.ID, root); e != nil {
		return e
	}
	return writeDocument(root, "complete.json", incrementalCompletion{2, m.Point.ID, fmt.Sprintf("%x", sha256.Sum256(raw))})
}

// Keep io available here for the bounded writer used by capture jobs.
var _ io.Writer = (*incrementalOutput)(nil)

type incrementalOutput struct {
	file      *os.File
	remaining int64
	guard     func() error
}

func (w *incrementalOutput) Write(b []byte) (int, error) {
	if int64(len(b)) > w.remaining {
		return 0, errors.New("incremental artifact exceeds reserved capacity")
	}
	if e := w.guard(); e != nil {
		return 0, e
	}
	n, e := w.file.Write(b)
	w.remaining -= int64(n)
	return n, e
}

func incrementalRecordDigest(m incrementalRecord) string {
	raw, _ := json.Marshal(m)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
