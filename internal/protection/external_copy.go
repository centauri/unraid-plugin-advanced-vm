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
	"os"
	"strings"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/transfer"
)

type ExternalTransport struct {
	Version    int      `json:"version"`
	Source     string   `json:"source"`
	ChunkBytes int64    `json:"chunkBytes"`
	Manifest   Manifest `json:"manifest"`
}
type externalCompletion struct {
	Version         int    `json:"version"`
	TransportSHA256 string `json:"transportSHA256"`
}

func (d ExternalTransport) validate() error {
	if d.Version != 1 || d.ChunkBytes != backupcopy.ChunkBytes || !digest.MatchString(d.Source) || d.Manifest.Validate() != nil || d.Manifest.Mode == "template" {
		return errors.New("Unsupported external backup format.")
	}
	for _, a := range d.Manifest.Artifacts {
		if strings.HasPrefix(a.Name, "copy-") {
			return errors.New("Reserved backup artifact name.")
		}
	}
	return nil
}
func externalKey(id, name string) string { return "sets/" + id + "/" + name }
func partKey(id string, artifact, part int) string {
	return externalKey(id, fmt.Sprintf("part-%03d-%08d", artifact, part))
}
func transportBytes(d ExternalTransport) []byte { b, _ := json.Marshal(d); return b }
func readBlob(ctx context.Context, s backupcopy.Store, key string, limit int64) ([]byte, error) {
	f, e := s.Open(ctx, key)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, errors.New("External backup metadata exceeds limits.")
	}
	return b, s.Check()
}
func externalDescribe(ctx context.Context, s backupcopy.Store, id string) (ExternalTransport, string, error) {
	var d ExternalTransport
	raw, e := readBlob(ctx, s, externalKey(id, "transport.json"), maxManifest)
	if os.IsNotExist(e) {
		return d, "absent", nil
	}
	if e != nil {
		return d, "", e
	}
	if decodeDocument(raw, &d) != nil || d.validate() != nil || d.Manifest.ID != id {
		return d, "", errors.New("External backup metadata is invalid.")
	}
	complete, e := readBlob(ctx, s, externalKey(id, "complete.json"), 4096)
	if os.IsNotExist(e) {
		return d, "incomplete", nil
	}
	if e != nil {
		return d, "", e
	}
	var seal externalCompletion
	if decodeDocument(complete, &seal) != nil || seal.Version != 1 || seal.TransportSHA256 != digestBytes(string(transportBytes(d))) {
		return d, "", errors.New("External backup completion marker is invalid.")
	}
	return d, "completed", nil
}
func putDocument(ctx context.Context, s backupcopy.Store, key string, data []byte) error {
	old, e := readBlob(ctx, s, key, maxManifest)
	if e == nil {
		if !bytes.Equal(old, data) {
			return errors.New("Existing external metadata belongs to another copy.")
		}
		return nil
	}
	if !os.IsNotExist(e) {
		return e
	}
	if e = s.Put(ctx, key, data); e != nil && !errors.Is(e, backupcopy.ErrExists) {
		return e
	}
	old, e = readBlob(ctx, s, key, maxManifest)
	if e != nil || !bytes.Equal(old, data) {
		return errors.New("External metadata was not independently verified.")
	}
	return nil
}
func remoteChunk(ctx context.Context, s backupcopy.Store, key string, w io.Writer, want int64) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := s.Check(); e != nil {
		return e
	}
	f, e := s.Open(ctx, key)
	if e != nil {
		return e
	}
	defer f.Close()
	n, e := io.CopyBuffer(w, io.LimitReader(f, want+1), make([]byte, 64<<10))
	if e != nil {
		return e
	}
	if n != want {
		return errors.New("External backup chunk has an unexpected size.")
	}
	return s.Check()
}
func walkArtifact(ctx context.Context, s backupcopy.Store, d ExternalTransport, index int, w io.Writer) error {
	return readArtifactParts(ctx, s, d, index, w, nil)
}
func readArtifactParts(ctx context.Context, s backupcopy.Store, d ExternalTransport, index int, w io.Writer, beforePart func() error) error {
	base := artifactOffset(d.Manifest, index)
	remaining := d.Manifest.Artifacts[index].Bytes
	for part := 0; remaining > 0; part++ {
		if beforePart != nil {
			if e := beforePart(); e != nil {
				return e
			}
		}
		n := min(remaining, d.ChunkBytes)
		if e := remoteChunk(transfer.WithSpan(ctx, base, n, n), s, partKey(d.Manifest.ID, index, part), w, n); e != nil {
			return e
		}
		base += n
		remaining -= n
	}
	return nil
}
func artifactOffset(m Manifest, index int) int64 {
	var n int64
	for _, a := range m.Artifacts[:index] {
		n += a.Bytes
	}
	return n
}
func verifyExternal(ctx context.Context, s backupcopy.Store, d ExternalTransport) error {
	for i, a := range d.Manifest.Artifacts {
		h := sha256.New()
		if e := walkArtifact(ctx, s, d, i, h); e != nil {
			return e
		}
		if hex.EncodeToString(h.Sum(nil)) != d.Manifest.Checksums[a.Name] {
			return errors.New("External backup artifact checksum mismatch.")
		}
		transfer.From(ctx).Verified(a.Bytes)
	}
	return nil
}
func (c *Coordinator) externalTarget(id string) (backupcopy.Target, backupcopy.Store, error) {
	if c.CopyTargets == nil {
		return backupcopy.Target{}, nil, errors.New("Configure an external backup destination first.")
	}
	t, e := backupcopy.Find(c.CopyTargets(), id)
	if e != nil {
		return t, nil, e
	}
	if c.externalOpen != nil {
		s, e := c.externalOpen(t)
		return t, s, e
	}
	s, e := backupcopy.Open(t, c.StateDirectory())
	if client, ok := s.(*backupcopy.S3); ok {
		client.Budget = c.Transfers.Budget(id)
	}
	return t, s, e
}
func (c *Coordinator) reviewExternal(parent context.Context, ch model.Change) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "backup.copy" && ch.Kind != "backup.retrieve" || ch.Mode != "external" || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || !backupcopy.ID.MatchString(ch.Value) || ch.Extra != "" || ch.Format != "" || ch.CapacityMiB != 0 || !digest.MatchString(c.MoveHost) {
		return p, errors.New("Invalid external backup operation.")
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	t, s, e := c.externalTarget(ch.Value)
	if e != nil {
		return p, e
	}
	defer s.Close()
	d, state, e := externalDescribe(ctx, s, ch.Target)
	if e != nil {
		return p, e
	}
	var revision string
	var manifest Manifest
	if ch.Kind == "backup.copy" {
		r, set, rev, e := c.copySource(ctx, ch)
		if e != nil {
			return p, e
		}
		defer r.Close()
		revision = rev
		manifest = *set.Manifest
		want := ExternalTransport{1, c.MoveHost, backupcopy.ChunkBytes, manifest}
		if want.validate() != nil {
			return p, errors.New("Backup cannot be copied using this external format.")
		}
		if state != "absent" && !bytes.Equal(transportBytes(want), transportBytes(d)) {
			return p, errors.New("The external set belongs to another copy and will not be overwritten.")
		}
		d = want
	} else {
		if state != "completed" || !strings.EqualFold(d.Manifest.VMID, ch.VMID) {
			return p, errors.New("Choose a completed external backup for this VM.")
		}
		manifest = d.Manifest
		r, identity, _, e := c.destination(c.BackupDirectory())
		if e != nil {
			return p, e
		}
		defer r.Close()
		revision = identity
		if set, e := r.Read(ch.Target); e != nil && !os.IsNotExist(e) {
			return p, e
		} else if set.Status == "completed" {
			if manifestIdentity(*set.Manifest) != manifestIdentity(manifest) {
				return p, errors.New("A different local backup already uses this identity.")
			}
		} else if set.Status == "invalid" {
			return p, errors.New("Inspect the incomplete local copy before retrieval.")
		}
	}
	descriptor := digestBytes(string(transportBytes(d)))
	p = model.Plan{ID: model.ID(), Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Revision: model.Revision(revision, backupcopy.Revision(t), s.Identity(), descriptor, c.BackupDirectory()), Resources: []string{scope(c.BackupDirectory(), ch.VMID), "external-copy:" + backupcopy.Revision(t) + ":" + ch.Target}, Before: map[string]string{"repository": c.BackupDirectory(), "sourceRevision": revision, "targetRevision": backupcopy.Revision(t), "storeIdentity": s.Identity(), "transport": descriptor, "externalName": t.Name, "destination": t.Path, "copyState": state}, Summary: "Transfer a verified backup copy without changing a VM. Existing objects are never overwritten."}
	if t.Kind == "s3" {
		if ch.Kind == "backup.copy" && t.AutoPrune {
			p.Before["autoPruneKeep"] = fmt.Sprint(t.KeepCopies)
			p.Revision = model.Revision(p.Revision, p.Before["autoPruneKeep"])
		}
		p.Before["destination"] = t.Endpoint + "/" + t.Bucket + "/" + t.Prefix
	}
	return p, nil
}
func (c *Coordinator) runExternal(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	p := j.Plan
	t, s, e := c.externalTarget(p.Change.Value)
	if e != nil {
		return "", "", e
	}
	defer s.Close()
	if backupcopy.Revision(t) != p.Before["targetRevision"] || s.Identity() != p.Before["storeIdentity"] || c.BackupDirectory() != p.Before["repository"] {
		return "", "", errors.New("External destination or local repository changed.")
	}
	if p.Change.Kind == "backup.retrieve" {
		return c.retrieveExternal(ctx, p, s, cp)
	}
	r, set, rev, e := c.copySource(ctx, p.Change)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if rev != p.Before["sourceRevision"] {
		return "", "", errors.New("Source backup changed.")
	}
	d := ExternalTransport{1, c.MoveHost, backupcopy.ChunkBytes, *set.Manifest}
	if digestBytes(string(transportBytes(d))) != p.Before["transport"] {
		return "", "", errors.New("External copy identity changed.")
	}
	total := artifactOffset(d.Manifest, len(d.Manifest.Artifacts))
	meter := transfer.From(ctx)
	meter.Phase("copy", total)
	if e = cp("external_copy_begin"); e != nil {
		return "", "", e
	}
	if e = checkConditional(ctx, s, p.ID); e != nil {
		return "", "", e
	}
	if e = putDocument(ctx, s, externalKey(set.ID, "transport.json"), transportBytes(d)); e != nil {
		return "", "", e
	}
	root, e := r.openSet(set.ID)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	var offset int64
	buffer := make([]byte, backupcopy.ChunkBytes)
	for i, a := range d.Manifest.Artifacts {
		if e = cp("external_copy_" + a.Name); e != nil {
			return "", "", e
		}
		f, e := regular(root, a.Name, a.Bytes)
		if e != nil {
			return "", "", e
		}
		e = func() error {
			defer f.Close()
			remaining := a.Bytes
			for part := 0; remaining > 0; part++ {
				if e := r.checkSet(set.ID, root); e != nil {
					return e
				}
				n := min(remaining, int64(len(buffer)))
				data := buffer[:int(n)]
				if _, e := io.ReadFull(f, data); e != nil {
					return e
				}
				key := partKey(set.ID, i, part)
				want := sha256.Sum256(data)
				h := sha256.New()
				e := remoteChunk(transfer.WithSpan(ctx, offset, n, n), s, key, h, n)
				if os.IsNotExist(e) {
					if e = s.Put(transfer.WithSpan(ctx, offset, n/2, n), key, data); e != nil && !errors.Is(e, backupcopy.ErrExists) {
						return e
					}
					h.Reset()
					e = remoteChunk(transfer.WithSpan(ctx, offset+n/2, n-n/2, n), s, key, h, n)
				}
				if e != nil {
					return e
				}
				if !bytes.Equal(h.Sum(nil), want[:]) {
					return errors.New("Existing or received external chunk differs from the source; it will not be overwritten.")
				}
				offset += n
				meter.Mark(offset)
				remaining -= n
			}
			var extra [1]byte
			if n, e := f.Read(extra[:]); n != 0 || e != io.EOF {
				return errors.New("Source artifact size changed.")
			}
			return nil
		}()
		if e != nil {
			return "", "", e
		}
	}
	meter.Phase("verify-remote", total)
	if e = cp("external_verify_publish"); e != nil {
		return "", "", e
	}
	if e = verifyExternal(ctx, s, d); e != nil {
		return "", "", e
	}
	if _, current, e := r.reviewSet(ctx, set.ID); e != nil || current != p.Before["sourceRevision"] {
		return "", "", errors.New("Source backup metadata changed during copying.")
	}
	seal, _ := json.Marshal(externalCompletion{1, p.Before["transport"]})
	if e = putDocument(ctx, s, externalKey(set.ID, "complete.json"), seal); e != nil {
		return "", "", e
	}
	if _, state, e := externalDescribe(ctx, s, set.ID); e != nil || state != "completed" {
		return "", "", errors.New("External completion could not be verified.")
	}
	if t.AutoPrune && t.KeepCopies > 0 && p.Before["autoPruneKeep"] == fmt.Sprint(t.KeepCopies) {
		if retire, ok := s.(backupcopy.RetirementStore); ok {
			return c.pruneAfterCopy(ctx, t, retire, r, j, cp)
		}
		return "BACKUP_COPIED", "External copy independently verified. The destination does not support retention.", nil
	}
	return "BACKUP_COPIED", "External copy independently verified. The source backup and VM were retained.", nil
}
func (c *Coordinator) retrieveExternal(ctx context.Context, p model.Plan, s backupcopy.Store, cp func(string) error) (string, string, error) {
	d, state, e := externalDescribe(ctx, s, p.Change.Target)
	if e != nil {
		return "", "", e
	}
	if state != "completed" || digestBytes(string(transportBytes(d))) != p.Before["transport"] {
		return "", "", errors.New("External backup changed after review.")
	}
	r, identity, _, e := c.destination(c.BackupDirectory())
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["sourceRevision"] {
		return "", "", errors.New("Local backup repository changed.")
	}
	meter := transfer.From(ctx)
	total := artifactOffset(d.Manifest, len(d.Manifest.Artifacts))
	if existing, e := r.Read(p.Change.Target); e == nil && existing.Status == "completed" {
		if manifestIdentity(*existing.Manifest) != manifestIdentity(d.Manifest) {
			return "", "", errors.New("Existing local set differs.")
		}
		meter.Phase("verify-local", total)
		if e = cp("retrieve_verify_existing"); e != nil {
			return "", "", e
		}
		if _, e = r.Verify(ctx, p.Change.Target); e != nil {
			return "", "", e
		}
		meter.Mark(total)
		meter.Verified(total)
		return "BACKUP_RETRIEVED", "The matching local backup was independently verified.", nil
	}
	local := *c
	local.CopyWritable = func() error {
		if c.BackupDirectory() != p.Before["repository"] {
			return errors.New("Local backup destination changed.")
		}
		return r.check()
	}
	source := model.Revision("external-copy", p.Before["targetRevision"])
	q := copyRequest{Op: "begin", From: source, To: c.MoveHost, Storage: identity, Manifest: d.Manifest}
	meter.Phase("download", total)
	if e = cp("retrieve_begin"); e != nil {
		return "", "", e
	}
	reply, e := local.receiveCopy(ctx, source, q, bytes.NewReader(nil))
	if e != nil {
		return "", "", e
	}
	for i, a := range d.Manifest.Artifacts {
		received := false
		for _, n := range reply.Received {
			received = received || n == a.Name
		}
		if received {
			meter.Mark(artifactOffset(d.Manifest, i+1))
			continue
		}
		if e = cp("retrieve_" + a.Name); e != nil {
			return "", "", e
		}
		reader, writer := io.Pipe()
		done := make(chan error, 1)
		go func(index int) {
			err := walkArtifact(ctx, s, d, index, writer)
			writer.CloseWithError(err)
			done <- err
		}(i)
		q.Op, q.Artifact = "put", a.Name
		_, e = local.receiveCopy(ctx, source, q, reader)
		reader.CloseWithError(e)
		streamErr := <-done
		if e != nil {
			return "", "", e
		}
		if streamErr != nil {
			return "", "", streamErr
		}
	}
	meter.Phase("verify-local", total)
	if e = cp("retrieve_verify_publish"); e != nil {
		return "", "", e
	}
	fresh, state, e := externalDescribe(ctx, s, p.Change.Target)
	if e != nil || state != "completed" || digestBytes(string(transportBytes(fresh))) != p.Before["transport"] {
		return "", "", errors.New("External backup metadata changed during retrieval.")
	}
	q.Op, q.Artifact = "finish", ""
	reply, e = local.receiveCopy(ctx, source, q, bytes.NewReader(nil))
	if e != nil || reply.State != "verified" {
		return "", "", errors.New("Retrieved backup could not be verified.")
	}
	return "BACKUP_RETRIEVED", "External backup retrieved and independently verified on the local backup pool. Restore is a separate operation.", nil
}
func (c *Coordinator) inspectExternal(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	t, s, e := c.externalTarget(p.Change.Value)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	if backupcopy.Revision(t) != p.Before["targetRevision"] {
		return nil, errors.New("External destination settings changed.")
	}
	_, state, e := externalDescribe(ctx, s, p.Change.Target)
	if e != nil {
		return nil, e
	}
	if id, ok := strings.CutPrefix(j.Stage, "external_retire_"); ok && setID.MatchString(id) {
		_, candidate, e := externalDescribe(ctx, s, id)
		if e != nil {
			return nil, e
		}
		store, ok := s.(backupcopy.RetirementStore)
		if !ok {
			return nil, errors.New("The cleanup inventory is unavailable.")
		}
		remaining, e := store.Objects(ctx, id)
		if e != nil {
			return nil, e
		}
		return map[string]any{"revision": model.Revision(p.Revision, s.Identity(), state, id, candidate, model.Revision(fmt.Sprint(remaining))), "canResolve": true, "outcomes": map[string]string{"externalCopy": state, "retirementCandidate": id, "candidateState": candidate, "remainingObjects": fmt.Sprint(len(remaining))}, "message": "Inspect the recorded candidate and the retained external copy before acknowledging interrupted cleanup. Incomplete sets are protected."}, nil
	}
	return map[string]any{"revision": model.Revision(p.Revision, s.Identity(), state), "canResolve": true, "copyState": state, "outcomes": map[string]string{"externalCopy": state}, "message": "Metadata inspection does not establish current integrity. Acknowledge and review a new transfer to verify or resume the copy."}, nil
}

type ExternalInventory struct {
	Sets []Summary `json:"sets"`
	Next string    `json:"next,omitempty"`
}

// ExternalSet reads the two metadata objects for a journal link without listing the destination.
func (c *Coordinator) ExternalSet(ctx context.Context, target, vm, id string, chain bool) (*ExternalInventory, error) {
	if !vmID.MatchString(vm) || !setID.MatchString(id) {
		return nil, errors.New("Invalid external backup selection.")
	}
	_, store, err := c.externalTarget(target)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	result := &ExternalInventory{Sets: []Summary{}}
	if chain {
		p, err := readRemotePoint(ctx, store, id)
		if os.IsNotExist(err) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(p.Record.Point.VMID, vm) {
			result.Sets = append(result.Sets, remotePointSummary(p))
		}
		return result, nil
	}
	doc, state, err := externalDescribe(ctx, store, id)
	if err != nil {
		return nil, err
	}
	if state != "absent" && strings.EqualFold(doc.Manifest.VMID, vm) {
		result.Sets = append(result.Sets, externalSummary(doc, state))
	}
	return result, nil
}

func externalSummary(doc ExternalTransport, state string) Summary {
	m := doc.Manifest
	row := summarize(Set{ID: m.ID, Status: state, Intent: &m.Intent, Manifest: &m})
	row.RetentionManaged = false
	row.CopySource = doc.Source
	return row
}

func (c *Coordinator) ExternalInventory(ctx context.Context, id, vm, after string) (*ExternalInventory, error) {
	if vm != "" && !vmID.MatchString(vm) {
		return nil, errors.New("Invalid VM identity.")
	}
	_, s, e := c.externalTarget(id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	ids, e := s.ListSets(ctx)
	if e != nil {
		return nil, e
	}
	out := &ExternalInventory{Sets: []Summary{}}
	count := 0
	for idx, id := range ids {
		if id <= after {
			continue
		}
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		count++
		if count == 50 && idx < len(ids)-1 {
			out.Next = id
		}
		if count > 50 {
			break
		}
		d, state, e := externalDescribe(ctx, s, id)
		if e != nil {
			if vm == "" {
				out.Sets = append(out.Sets, Summary{ID: id, Status: "invalid", Message: "External backup metadata could not be verified."})
			}
			continue
		}
		if state == "absent" {
			continue
		}
		if vm != "" && !strings.EqualFold(vm, d.Manifest.VMID) {
			continue
		}
		out.Sets = append(out.Sets, externalSummary(d, state))
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return out, nil
}

// Probe only a task-owned random object. Never test overwrite semantics on a backup.
func checkConditional(ctx context.Context, s backupcopy.Store, id string) error {
	key := "probes/" + id + "/transport.json"
	first := []byte(id)
	if e := s.Put(ctx, key, first); e != nil {
		return e
	}
	if e := s.Put(ctx, key, []byte("conditional-write-test")); !errors.Is(e, backupcopy.ErrExists) {
		return errors.New("The destination did not enforce create-only writes. No backup payload was sent.")
	}
	actual, e := readBlob(ctx, s, key, 4096)
	if e != nil || !bytes.Equal(actual, first) {
		return errors.New("Destination conditional-write verification failed.")
	}
	return nil
}

// TestCopyDestination only accepts registered destinations. A probe is separate
// from a verified backup copy and never contributes a protection timestamp.
func (c *Coordinator) TestCopyDestination(ctx context.Context, kind, target string) error {
	switch kind {
	case "copy-external":
		_, s, err := c.externalTarget(target)
		if err != nil {
			return err
		}
		defer s.Close()
		if _, err = s.ListSets(ctx); err != nil {
			return err
		}
		return checkConditional(ctx, s, model.ID())
	case "copy-remote":
		peer, err := c.peer(target)
		if err != nil {
			return err
		}
		reply, err := c.copyExchange(ctx, peer, copyRequest{Op: "test-storage", From: c.MoveHost}, nil)
		if err != nil {
			return err
		}
		if reply.State != "storage-tested" {
			return errors.New("The paired host did not confirm a storage test.")
		}
		return nil
	default:
		return errors.New("Choose a configured external backup destination.")
	}
}
