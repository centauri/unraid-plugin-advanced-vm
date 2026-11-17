// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/storage"
)

// Repository does not execute VM operations, delete sets or repair metadata.
// Only OpenRepository admits a production pool; tests use an isolated local root.
type Repository struct {
	root  *os.Root
	check func() error
	space func(uint64) error
	mu    sync.Mutex
}

func OpenRepository(path string) (*Repository, error) {
	guard, e := storage.Open(path)
	if e != nil {
		return nil, e
	}
	pinned, e := guard.Pin()
	if e != nil {
		return nil, e
	}
	defer pinned.Close()
	anchor := fmt.Sprintf("/proc/self/fd/%d", pinned.Fd())
	root, e := os.OpenRoot(anchor)
	if e != nil {
		return nil, e
	}
	r := &Repository{root: root, check: func() error {
		if e := guard.Check(); e != nil {
			return e
		}
		mounts, e := guard.ReadMounts()
		if e != nil {
			return e
		}
		return rejectNestedMounts(guard.Path, mounts)
	}, space: func(n uint64) error { return storage.RequireSpace(path, n) }}
	if e = r.check(); e != nil {
		root.Close()
		return nil, e
	}
	return r, nil
}
func (r *Repository) Close() error { return r.root.Close() }
func syncDirectory(root *os.Root) error {
	f, e := root.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func regular(root *os.Root, name string, max int64) (*os.File, error) {
	st, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() < 0 || st.Size() > max || !ok || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("backup artifact is not a private regular file")
	}
	parent, e := root.Stat(".")
	if e != nil {
		return nil, e
	}
	parentStat, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || parentStat.Dev != stat.Dev {
		return nil, errors.New("backup artifact crosses a filesystem boundary")
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, e
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		f.Close()
		return nil, errors.New("backup artifact changed while opening")
	}
	return f, nil
}
func readDocument(root *os.Root, name string, dst any) ([]byte, error) {
	f, e := regular(root, name, maxManifest)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if e != nil {
		return nil, e
	}
	after, statErr := f.Stat()
	path, pathErr := root.Lstat(name)
	if statErr != nil || pathErr != nil || !os.SameFile(before, path) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return nil, errors.New("backup metadata changed while reading")
	}
	if e = decodeDocument(raw, dst); e != nil {
		return nil, e
	}
	return raw, nil
}
func writeDocument(root *os.Root, name string, value any) error {
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return e
	}
	raw = append(raw, '\n')
	if len(raw) > maxManifest {
		return errors.New("backup metadata exceeds size limit")
	}
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(raw); e == nil {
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
func (r *Repository) openSet(id string) (*os.Root, error) {
	if !setID.MatchString(id) {
		return nil, errors.New("invalid backup set ID")
	}
	if e := r.check(); e != nil {
		return nil, e
	}
	name := "set-" + id
	st, e := r.root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !privateDirectory(st) {
		return nil, errors.New("backup set is not a private directory")
	}
	child, e := r.root.OpenRoot(name)
	if e != nil {
		return nil, e
	}
	opened, e := child.Stat(".")
	if e != nil || !os.SameFile(st, opened) {
		child.Close()
		return nil, errors.New("backup set changed while opening")
	}
	return child, nil
}

type Stage struct {
	repo     *Repository
	root     *os.Root
	identity os.FileInfo
	intent   Intent
	sums     map[string]string
	closed   bool
	sealed   bool
	failed   bool
	mu       sync.Mutex
}

func (r *Repository) Begin(intent Intent) (*Stage, error) {
	intent.Artifacts = slices.Clone(intent.Artifacts)
	if e := intent.Validate(); e != nil {
		return nil, e
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.check(); e != nil {
		return nil, e
	}
	var bytes uint64 = 1 << 20
	for _, a := range intent.Artifacts {
		bytes += uint64(a.Bytes)
	}
	if e := r.space(bytes); e != nil {
		return nil, e
	}
	name := "set-" + intent.ID
	if e := r.root.Mkdir(name, 0700); e != nil {
		return nil, e
	}
	if e := syncDirectory(r.root); e != nil {
		return nil, e
	}
	child, e := r.openSet(intent.ID)
	if e != nil {
		return nil, e
	}
	st, e := child.Stat(".")
	if e != nil {
		child.Close()
		return nil, e
	}
	if e = writeDocument(child, "intent.json", intent); e != nil {
		child.Close()
		return nil, e
	}
	return &Stage{repo: r, root: child, identity: st, intent: intent, sums: map[string]string{}}, nil
}
func (s *Stage) check() error {
	if s.closed || s.sealed || s.failed {
		return errors.New("backup stage is closed, failed or already published")
	}
	if e := s.repo.check(); e != nil {
		return e
	}
	now, e := s.repo.root.Lstat("set-" + s.intent.ID)
	if e != nil || !os.SameFile(s.identity, now) || !privateDirectory(now) {
		return errors.New("backup staging directory identity changed")
	}
	return nil
}
func (s *Stage) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.root.Close()
}

// WriteArtifact accepts exactly the reviewed number of bytes, fsyncs them, and
// records their digest in RAM. No heartbeat/progress counters are persisted.
func (s *Stage) WriteArtifact(ctx context.Context, name string, source io.Reader) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.check(); e != nil {
		return e
	}
	var spec *ArtifactSpec
	for i := range s.intent.Artifacts {
		if s.intent.Artifacts[i].Name == name {
			spec = &s.intent.Artifacts[i]
		}
	}
	if spec == nil {
		return errors.New("artifact was not declared in backup intent")
	}
	f, e := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			s.failed = true
		}
	}()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var total int64
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = s.check(); e != nil {
			return e
		}
		// One additional byte detects a producer that exceeds its declared size.
		want := int64(len(buf))
		if left := spec.Bytes - total + 1; left < want {
			want = left
		}
		n, readErr := source.Read(buf[:int(want)])
		if n > 0 {
			total += int64(n)
			if total > spec.Bytes {
				return errors.New("artifact producer exceeded declared size")
			}
			if _, e = f.Write(buf[:n]); e != nil {
				return e
			}
			h.Write(buf[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	if total != spec.Bytes {
		return errors.New("artifact producer ended before declared size")
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = s.check(); e != nil {
		return e
	}
	s.sums[name] = hex.EncodeToString(h.Sum(nil))
	success = true
	return nil
}
func hashArtifact(ctx context.Context, root *os.Root, a ArtifactSpec, check func() error) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	if e := check(); e != nil {
		return "", e
	}
	f, e := regular(root, a.Name, a.Bytes)
	if e != nil {
		return "", e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || before.Size() != a.Bytes {
		return "", errors.New("backup artifact size mismatch")
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var count int64
	nextCheck := time.Now().Add(time.Second)
	for {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		if !time.Now().Before(nextCheck) {
			if e = check(); e != nil {
				return "", e
			}
			nextCheck = time.Now().Add(time.Second)
		}
		n, err := f.Read(buf)
		if n > 0 {
			count += int64(n)
			if count > a.Bytes {
				return "", errors.New("backup artifact grew while reading")
			}
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, e := f.Stat()
	path, e2 := root.Lstat(a.Name)
	if e != nil || e2 != nil || count != a.Bytes || !os.SameFile(before, path) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", errors.New("backup artifact changed during verification")
	}
	// Descriptor pinning prevents fallback writes. Recheck the pool before any
	// successful result even when the entire read took less than one interval.
	if e = check(); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func (s *Stage) Publish(ctx context.Context) (Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := Manifest{Intent: s.intent, Checksums: maps.Clone(s.sums)}
	m.Artifacts = slices.Clone(m.Artifacts)
	if e := s.check(); e != nil {
		return m, e
	}
	if e := m.Validate(); e != nil {
		return m, e
	}
	// Independent readback catches corruption and never treats a successful copy
	// as proof of restore or application consistency.
	for _, a := range m.Artifacts {
		sum, e := hashArtifact(ctx, s.root, a, s.check)
		if e != nil {
			return m, e
		}
		if sum != s.sums[a.Name] {
			s.failed = true
			return m, errors.New("backup checksum readback mismatch")
		}
	}
	if e := s.check(); e != nil {
		return m, e
	}
	if e := ctx.Err(); e != nil {
		return m, e
	}
	var recorded Intent
	if _, e := readDocument(s.root, "intent.json", &recorded); e != nil {
		s.failed = true
		return m, e
	}
	expectedIntent, _ := json.Marshal(s.intent)
	actualIntent, _ := json.Marshal(recorded)
	if !bytes.Equal(expectedIntent, actualIntent) {
		s.failed = true
		return m, errors.New("backup intent changed before publication")
	}
	if e := writeDocument(s.root, "manifest.json", m); e != nil {
		s.failed = true
		return m, e
	}
	var parsed Manifest
	raw, e := readDocument(s.root, "manifest.json", &parsed)
	if e != nil || parsed.Validate() != nil {
		s.failed = true
		return m, errors.New("written manifest could not be verified")
	}
	expectedManifest, _ := json.Marshal(m)
	actualManifest, _ := json.Marshal(parsed)
	if !bytes.Equal(expectedManifest, actualManifest) {
		s.failed = true
		return m, errors.New("written manifest differs from verified artifacts")
	}
	sum := sha256.Sum256(raw)
	seal := Completion{Version: ManifestVersion, ID: m.ID, ManifestSHA256: hex.EncodeToString(sum[:])}
	if e = s.check(); e != nil {
		return m, e
	}
	if e = writeDocument(s.root, "complete.json", seal); e != nil {
		s.failed = true
		return m, e
	}
	s.sealed = true
	if e = s.repo.checkSet(s.intent.ID, s.root); e != nil {
		return m, e
	}
	return m, nil
}
func (r *Repository) Read(id string) (Set, error) {
	out := Set{ID: id, Status: "incomplete"}
	root, e := r.openSet(id)
	if e != nil {
		return out, e
	}
	defer root.Close()
	if e = r.checkSet(id, root); e != nil {
		return out, e
	}
	var intent Intent
	_, e = readDocument(root, "intent.json", &intent)
	if e != nil || intent.Validate() != nil || intent.ID != id {
		out.Status = "invalid"
		out.Message = "Backup intent is invalid or unsupported."
		return out, nil
	}
	out.Intent = &intent
	var seal Completion
	_, e = readDocument(root, "complete.json", &seal)
	if os.IsNotExist(e) {
		return out, nil
	}
	if e != nil || seal.Version != ManifestVersion || seal.ID != id || !digest.MatchString(seal.ManifestSHA256) {
		out.Status = "invalid"
		out.Message = "Backup completion record is invalid."
		return out, nil
	}
	var m Manifest
	raw, e := readDocument(root, "manifest.json", &m)
	sum := sha256.Sum256(raw)
	expected, _ := json.Marshal(intent)
	actual, _ := json.Marshal(m.Intent)
	if e != nil || m.Validate() != nil || string(expected) != string(actual) || seal.ManifestSHA256 != hex.EncodeToString(sum[:]) {
		out.Status = "invalid"
		out.Message = "Backup manifest does not match its completion record."
		return out, nil
	}
	if e = r.checkSet(id, root); e != nil {
		return out, e
	}
	out.Status = "completed"
	out.Manifest = &m
	return out, nil
}
func (r *Repository) Verify(ctx context.Context, id string) (Set, error) {
	result, e := r.Read(id)
	if e != nil {
		return result, e
	}
	if result.Status != "completed" {
		return result, errors.New("only completed backup sets can be integrity checked")
	}
	root, e := r.openSet(id)
	if e != nil {
		return result, e
	}
	defer root.Close()
	for _, a := range result.Manifest.Artifacts {
		sum, e := hashArtifact(ctx, root, a, func() error { return r.checkSet(id, root) })
		if e != nil {
			return result, e
		}
		if sum != result.Manifest.Checksums[a.Name] {
			return result, errors.New("backup artifact checksum mismatch")
		}
	}
	after, e := r.Read(id)
	if e != nil {
		return result, e
	}
	a, _ := json.Marshal(result.Manifest)
	b, _ := json.Marshal(after.Manifest)
	if after.Status != "completed" || string(a) != string(b) {
		return result, errors.New("backup manifest changed during integrity check")
	}
	result.Status = "integrity_checked"
	return result, nil
}
func (r *Repository) List(ctx context.Context) ([]Summary, error) {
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
		return nil, errors.New("backup directory entry limit exceeded")
	}
	out := []Summary{}
	for _, entry := range entries {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		if id, ok := strings.CutPrefix(entry.Name(), chainQuarantine); ok && setID.MatchString(id) {
			summary := Summary{ID: id, Mode: "incremental-retirement", Status: "incomplete", Message: "Interrupted chain cleanup. Inspect its task before explicitly resuming."}
			if m, q, e := r.readChainRetirement(id); e == nil {
				q.Close()
				summary.VMID = m.VMID
				summary.VMName = m.Kept[0].Name
			}
			out = append(out, summary)
			continue
		}
		if id, ok := strings.CutPrefix(entry.Name(), "inc-"); ok && setID.MatchString(id) {
			out = append(out, r.incrementalSummary(ctx, id))
			continue
		}
		if !strings.HasPrefix(entry.Name(), "set-") {
			continue
		}
		id := strings.TrimPrefix(entry.Name(), "set-")
		if !setID.MatchString(id) {
			continue
		}
		set, e := r.Read(id)
		if e != nil {
			set = Set{ID: id, Status: "unavailable", Message: "Backup set could not be read."}
		}
		summary := summarize(set)
		if root, err := r.openSet(id); err == nil {
			var owner copyOwner
			if _, err = readDocument(root, "copy-owner.json", &owner); err == nil && digest.MatchString(owner.Source) {
				summary.CopySource = owner.Source
				summary.RetentionManaged = false
			}
			root.Close()
		}
		if summary.Status == "completed" && summary.RetentionManaged {
			root, err := r.openSet(id)
			if err == nil {
				_, err = root.Lstat(restoreHold)
				root.Close()
				if err == nil {
					summary.hold = "restore_hold"
				} else if !os.IsNotExist(err) {
					summary.hold = "unknown"
				}
			} else {
				summary.hold = "unknown"
			}
		}
		out = append(out, summary)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if e = r.check(); e != nil {
		return nil, e
	}
	return out, nil
}

// Reject even same-device bind mounts below the repository. os.Root alone does
// not prevent crossing mount boundaries. Every critical stage repeats this check.
func rejectNestedMounts(path string, mounts []storage.Mount) error {
	for _, m := range mounts {
		if storage.Within(m.Path, path) {
			return errors.New("nested mounts in a backup repository are forbidden")
		}
	}
	return nil
}
func privateDirectory(st os.FileInfo) bool {
	stat, ok := st.Sys().(*syscall.Stat_t)
	return st.IsDir() && st.Mode().Perm()&0077 == 0 && ok && stat.Uid == uint32(os.Geteuid())
}
func (r *Repository) checkSet(id string, root *os.Root) error {
	if e := r.check(); e != nil {
		return e
	}
	path, e := r.root.Lstat("set-" + id)
	if e != nil {
		return e
	}
	opened, e := root.Stat(".")
	if e != nil {
		return e
	}
	if !os.SameFile(path, opened) || !privateDirectory(path) {
		return errors.New("backup set identity or ownership changed")
	}
	return nil
}
