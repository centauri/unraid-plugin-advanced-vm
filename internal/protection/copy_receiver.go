// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/transfer"
)

type copyRequest struct {
	Op       string   `json:"op"`
	From     string   `json:"from"`
	To       string   `json:"to,omitempty"`
	Storage  string   `json:"storage,omitempty"`
	Artifact string   `json:"artifact,omitempty"`
	Manifest Manifest `json:"manifest"`
}
type copyReply struct {
	Host      string   `json:"host"`
	Storage   string   `json:"storage"`
	Directory string   `json:"directory"`
	State     string   `json:"state"`
	Received  []string `json:"received"`
	Error     string   `json:"error,omitempty"`
}
type copyOwner struct {
	Source   string `json:"source"`
	Manifest string `json:"manifest"`
}

func manifestIdentity(m Manifest) string { b, _ := json.Marshal(m); return digestBytes(string(b)) }
func frameCopy(q copyRequest, data io.Reader) (io.Reader, error) {
	b, e := json.Marshal(q)
	if e != nil {
		return nil, e
	}
	if len(b) > maxManifest {
		return nil, errors.New("backup copy header exceeds limits")
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	if data == nil {
		data = bytes.NewReader(nil)
	}
	return io.MultiReader(bytes.NewReader(n[:]), bytes.NewReader(b), data), nil
}

// ServeCopy accepts no paths, executable XML, VM commands, deletion or shell operation.
func (c *Coordinator) ServeCopy(ctx context.Context, source string, in io.Reader, out io.Writer) error {
	var n [4]byte
	if _, e := io.ReadFull(in, n[:]); e != nil {
		return e
	}
	size := binary.BigEndian.Uint32(n[:])
	if size == 0 || size > maxManifest {
		return errors.New("invalid backup copy frame")
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(in, b); e != nil {
		return e
	}
	var q copyRequest
	if e := decodeDocument(b, &q); e != nil {
		return errors.New("invalid backup copy header")
	}
	reply, e := c.receiveCopy(ctx, source, q, in)
	if e != nil {
		reply.Error = e.Error()
		if len(reply.Error) > 768 {
			reply.Error = "backup copy could not be verified"
		}
	}
	return json.NewEncoder(out).Encode(reply)
}
func (c *Coordinator) receiveCopy(ctx context.Context, source string, q copyRequest, in io.Reader) (copyReply, error) {
	reply := copyReply{Received: []string{}}
	if !digest.MatchString(source) || q.From != source || !digest.MatchString(c.MoveHost) || source == c.MoveHost || (q.Op != "test-storage" && (q.Manifest.Validate() != nil || q.Manifest.Mode == "template" || !slices.Contains([]string{"probe", "begin", "put", "finish", "verify"}, q.Op))) {
		return reply, errors.New("invalid backup copy request")
	}
	for _, a := range q.Manifest.Artifacts {
		if a.Name == "copy-owner.json" || strings.HasPrefix(a.Name, "copy-") {
			return reply, errors.New("backup artifact uses a reserved copy name")
		}
	}
	if q.Op != "put" && q.Artifact != "" {
		return reply, errors.New("artifact is only accepted for a transfer")
	}
	if c.CopyWritable == nil {
		return reply, errors.New("receiving backup copies is disabled")
	}
	if e := c.CopyWritable(); e != nil {
		return reply, e
	}
	path := c.BackupDirectory()
	r, identity, _, e := c.destination(path)
	if e != nil {
		return reply, e
	}
	defer r.Close()
	guard := r.check
	r.check = func() error {
		if e := c.CopyWritable(); e != nil {
			return e
		}
		return guard()
	}
	reply.Host, reply.Storage, reply.Directory = c.MoveHost, identity, path
	if (q.Op != "probe" && q.Op != "test-storage" && (q.To == "" || q.Storage == "")) || (q.To != "" && q.To != reply.Host) || (q.Storage != "" && q.Storage != identity) {
		return reply, errors.New("destination host or pool changed")
	}
	lock, e := r.root.Open(".")
	if e != nil {
		return reply, e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return reply, errors.New("another incoming copy is using this repository")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if q.Op == "test-storage" {
		if e = r.check(); e != nil {
			return reply, e
		}
		id := model.ID()
		name := ".avm-copy-test-" + id
		f, err := r.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return reply, err
		}
		defer func() {
			if r.check() == nil {
				_ = r.root.Remove(name)
			}
		}()
		_, err = f.WriteString(id)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return reply, err
		}
		if closeErr != nil {
			return reply, closeErr
		}
		read, err := regular(r.root, name, int64(len(id)))
		if err != nil {
			return reply, err
		}
		defer read.Close()
		value, err := io.ReadAll(io.LimitReader(read, int64(len(id)+1)))
		if err != nil || string(value) != id {
			return reply, errors.New("Destination read-back failed.")
		}
		reply.State = "storage-tested"
		return reply, r.check()
	}
	id := q.Manifest.ID
	root, e := r.openSet(id)
	if os.IsNotExist(e) {
		reply.State = "absent"
		if q.Op == "probe" {
			return reply, nil
		}
		if q.Op != "begin" {
			return reply, errors.New("review and begin the copy before transferring data")
		}
		stage, err := r.Begin(q.Manifest.Intent)
		if err != nil {
			return reply, err
		}
		if err = writeDocument(stage.root, "copy-owner.json", copyOwner{source, manifestIdentity(q.Manifest)}); err != nil {
			stage.Close()
			return reply, err
		}
		stage.Close()
		root, e = r.openSet(id)
	}
	if e != nil {
		return reply, e
	}
	defer root.Close()
	check := func() error {
		if e := c.CopyWritable(); e != nil {
			return e
		}
		return r.checkSet(id, root)
	}
	var owner copyOwner
	if _, e = readDocument(root, "copy-owner.json", &owner); e != nil || owner != (copyOwner{source, manifestIdentity(q.Manifest)}) {
		return reply, errors.New("destination set belongs to another copy; it will not be overwritten")
	}
	var intent Intent
	if _, e = readDocument(root, "intent.json", &intent); e != nil {
		return reply, e
	}
	ib, _ := json.Marshal(intent)
	want, _ := json.Marshal(q.Manifest.Intent)
	if !bytes.Equal(ib, want) {
		return reply, errors.New("copy intent changed")
	}
	set, e := r.Read(id)
	if e != nil {
		return reply, e
	}
	reply.State = set.Status
	if set.Status == "invalid" {
		return reply, errors.New("destination metadata is invalid; manual inspection is required")
	}
	for _, a := range q.Manifest.Artifacts {
		f, err := regular(root, a.Name, a.Bytes)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return reply, err
		}
		st, err := f.Stat()
		f.Close()
		if err != nil || st.Size() != a.Bytes {
			return reply, errors.New("received artifact size changed")
		}
		reply.Received = append(reply.Received, a.Name)
	}
	if q.Op == "probe" || q.Op == "begin" {
		return reply, check()
	}
	if q.Op == "put" {
		if set.Status == "completed" {
			return reply, errors.New("completed copies are immutable")
		}
		var spec *ArtifactSpec
		for i := range q.Manifest.Artifacts {
			if q.Manifest.Artifacts[i].Name == q.Artifact {
				spec = &q.Manifest.Artifacts[i]
			}
		}
		if spec == nil || slices.Contains(reply.Received, q.Artifact) {
			return reply, errors.New("artifact is unknown or already received; review the copy again")
		}
		// Only this authenticated copy's disposable partial file can be replaced.
		partial := "copy-" + spec.Name + ".part"
		if f, err := regular(root, partial, spec.Bytes); err == nil {
			f.Close()
			if e = check(); e != nil {
				return reply, e
			}
			if e = root.Remove(partial); e != nil {
				return reply, e
			}
		} else if !os.IsNotExist(err) {
			return reply, err
		}
		if e = r.space(uint64(spec.Bytes) + (1 << 20)); e != nil {
			return reply, e
		}
		st, e := root.Stat(".")
		if e != nil {
			return reply, e
		}
		tmp := *spec
		tmp.Name = partial
		s := &Stage{repo: r, root: root, identity: st, intent: Intent{ID: id, Artifacts: []ArtifactSpec{tmp}}, sums: map[string]string{}}
		if e = s.WriteArtifact(ctx, partial, in); e != nil {
			return reply, e
		}
		if s.sums[partial] != q.Manifest.Checksums[spec.Name] {
			return reply, errors.New("received artifact checksum mismatch")
		}
		if e = check(); e != nil {
			return reply, e
		}
		if _, e = root.Lstat(spec.Name); !os.IsNotExist(e) {
			return reply, errors.New("destination artifact appeared during transfer")
		}
		if e = root.Rename(partial, spec.Name); e != nil {
			return reply, e
		}
		if e = syncDirectory(root); e != nil {
			return reply, e
		}
		reply.Received = append(reply.Received, spec.Name)
		return reply, check()
	}
	var verified int64
	// A new independent read is required even when the completion reply was lost.
	for _, a := range q.Manifest.Artifacts {
		sum, err := hashArtifact(ctx, root, a, check)
		if err != nil {
			return reply, err
		}
		if sum != q.Manifest.Checksums[a.Name] {
			return reply, errors.New("destination integrity check failed")
		}
		meter := transfer.From(ctx)
		meter.Verified(a.Bytes)
		meter.Mark(verified + a.Bytes)
		verified += a.Bytes
	}
	if e = check(); e != nil {
		return reply, e
	}
	if set.Status == "completed" {
		if manifestIdentity(*set.Manifest) != manifestIdentity(q.Manifest) {
			return reply, errors.New("completed manifest changed")
		}
		reply.State = "verified"
		return reply, nil
	}
	if q.Op == "verify" {
		return reply, nil
	}
	if e = copyDocument(root, "manifest.json", q.Manifest); e != nil {
		return reply, e
	}
	var parsed Manifest
	raw, e := readDocument(root, "manifest.json", &parsed)
	if e != nil || manifestIdentity(parsed) != manifestIdentity(q.Manifest) {
		return reply, errors.New("destination manifest changed")
	}
	if e = check(); e != nil {
		return reply, e
	}
	if e = copyDocument(root, "complete.json", Completion{ManifestVersion, id, digestBytes(string(raw))}); e != nil {
		return reply, e
	}
	reply.State = "verified"
	return reply, check()
}

// An interrupted metadata publication may be reused only byte-for-byte semantically.
func copyDocument(root *os.Root, name string, value any) error {
	b, _ := json.MarshalIndent(value, "", "  ")
	b = append(b, '\n')
	f, e := regular(root, name, maxManifest)
	if os.IsNotExist(e) {
		return writeDocument(root, name, value)
	}
	if e != nil {
		return e
	}
	defer f.Close()
	old, e := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if e != nil {
		return e
	}
	if !bytes.Equal(b, old) {
		return fmt.Errorf("existing %s differs from the copy", name)
	}
	return nil
}
