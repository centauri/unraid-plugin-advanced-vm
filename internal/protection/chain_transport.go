// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"time"

	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/transfer"
)

const copyChain = "backup.copy-chain"
const retrieveChain = "backup.retrieve-chain"

// Chain objects deliberately live outside the independent full-set retirement namespace.
type remotePoint struct {
	Version          int               `json:"version"`
	Source           string            `json:"source"`
	Record           incrementalRecord `json:"record"`
	ParentDescriptor string            `json:"parentDescriptor,omitempty"`
}

func chainKey(id, name string) string { return "chains/" + id + "/" + name }
func chainChunk(id string, artifact, part int) string {
	return chainKey(id, fmt.Sprintf("part-%03d-%08d", artifact, part))
}
func descriptorHash(p remotePoint) string {
	raw, _ := json.Marshal(p)
	return digestBytes(string(raw))
}
func readRemotePoint(ctx context.Context, s backupcopy.Store, id string) (remotePoint, error) {
	var p remotePoint
	raw, e := readBlob(ctx, s, chainKey(id, "transport.json"), maxManifest)
	if e != nil {
		return p, e
	}
	if decodeDocument(raw, &p) != nil || p.Version != 1 || !digest.MatchString(p.Source) || p.Record.validate() != nil || p.Record.Point.ID != id || (p.Record.Point.Parent == "" && p.ParentDescriptor != "") || (p.Record.Point.Parent != "" && !digest.MatchString(p.ParentDescriptor)) {
		return p, errors.New("Invalid remote incremental descriptor.")
	}
	marker, e := readBlob(ctx, s, chainKey(id, "complete.json"), 4096)
	if e != nil {
		return p, e
	}
	var seal externalCompletion
	if decodeDocument(marker, &seal) != nil || seal.Version != 1 || seal.TransportSHA256 != descriptorHash(p) {
		return p, errors.New("Invalid remote incremental completion marker.")
	}
	return p, nil
}
func readRemoteChain(ctx context.Context, s backupcopy.Store, id string) ([]remotePoint, error) {
	var chain []remotePoint
	seen := map[string]bool{}
	for id != "" {
		if seen[id] || len(chain) >= 64 {
			return nil, errors.New("Invalid or excessive remote incremental chain.")
		}
		seen[id] = true
		p, e := readRemotePoint(ctx, s, id)
		if e != nil {
			return nil, e
		}
		if len(chain) > 0 {
			child := chain[len(chain)-1]
			if child.Source != p.Source || child.Record.SourceKey != p.Record.SourceKey || child.ParentDescriptor != descriptorHash(p) {
				return nil, errors.New("The remote ancestor differs from the referenced recovery point.")
			}
		}
		chain = append(chain, p)
		id = p.Record.Point.Parent
	}
	slices.Reverse(chain)
	points := make([]incremental.Point, len(chain))
	for i, p := range chain {
		points[i] = p.Record.Point
	}
	_, e := incremental.ValidateChain(points)
	return chain, e
}

type chainFile struct {
	name string
	size int64
	hash string
}

func pointFiles(m incrementalRecord) []chainFile {
	files := []chainFile{{"config.xml", m.ConfigBytes, m.ConfigSHA256}}
	for _, d := range m.Point.Disks {
		f := chainFile{incArtifact(d), d.Bytes, d.FullSHA256}
		if d.Delta != nil {
			f.size = d.Delta.Seal.Bytes
			f.hash = d.Delta.Seal.SHA256
		}
		files = append(files, f)
	}
	return files
}
func (c *Coordinator) chainForTransfer(ctx context.Context, ch model.Change, repo *Repository, s backupcopy.Store) ([]remotePoint, error) {
	if ch.Kind == retrieveChain {
		return readRemoteChain(ctx, s, ch.Target)
	}
	records, e := repo.incrementalChain(ctx, ch.Target)
	if e != nil {
		return nil, e
	}
	if !digest.MatchString(c.MoveHost) {
		return nil, errors.New("Source host identity unavailable.")
	}
	var chain []remotePoint
	var parent string
	for _, m := range records {
		p := remotePoint{1, c.MoveHost, m, parent}
		chain = append(chain, p)
		parent = descriptorHash(p)
	}
	return chain, nil
}
func (c *Coordinator) reviewChainTransfer(parent context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if (ch.Kind != copyChain && ch.Kind != retrieveChain) || ch.Mode != "external" || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || !backupcopy.ID.MatchString(ch.Value) || ch.Extra != "" || ch.Format != "" || ch.CapacityMiB != 0 {
		return p, errors.New("Choose an incremental point and an external destination.")
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	t, s, e := c.externalTarget(ch.Value)
	if e != nil {
		return p, e
	}
	defer s.Close()
	path := c.BackupDirectory()
	r, identity, pool, e := c.destination(path)
	if e != nil {
		return p, e
	}
	defer r.Close()
	chain, e := c.chainForTransfer(ctx, ch, r, s)
	if e != nil {
		return p, e
	}
	tip := chain[len(chain)-1]
	if tip.Record.Point.VMID != ch.VMID {
		return p, errors.New("Incremental point belongs to a different VM.")
	}
	// A restore keeps the final images plus at most two full-sized working images.
	var size, maxDisk uint64
	for _, disk := range tip.Record.Point.Disks {
		size += uint64(disk.Bytes)
		maxDisk = max(maxDisk, uint64(disk.Bytes))
	}
	size += 2*maxDisk + uint64(tip.Record.ConfigBytes) + (32 << 20)
	if ch.Kind == retrieveChain {
		if e = r.space(size); e != nil {
			return p, e
		}
	}
	sum := descriptorHash(tip)
	return model.Plan{ID: id, Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Revision: model.Revision(identity, path, backupcopy.Revision(t), s.Identity(), sum), Resources: []string{scope(path, ch.VMID), "storage-pool:" + pool, "external-chain:" + backupcopy.Revision(t) + ":" + ch.VMID}, Before: map[string]string{"repository": path, "repositoryIdentity": identity, "targetRevision": backupcopy.Revision(t), "storeIdentity": s.Identity(), "descriptor": sum, "externalName": t.Name, "points": strconv.Itoa(len(chain)), "bytes": strconv.FormatUint(size, 10)}, Summary: "Transfer the selected disk recovery point and verify its dependencies."}, nil
}

// Existing chunks must match. No overwrite or delete operation is available here.
func uploadPoint(ctx context.Context, s backupcopy.Store, r *Repository, p remotePoint, buffer []byte, meter *transfer.Meter, offset *int64) error {
	m := p.Record
	id := m.Point.ID
	data, e := json.Marshal(p)
	if e != nil {
		return e
	}
	if e = putDocument(ctx, s, chainKey(id, "transport.json"), data); e != nil {
		return e
	}
	root, e := r.incRoot(id)
	if e != nil {
		return e
	}
	defer root.Close()
	for i, a := range pointFiles(m) {
		f, e := regular(root, a.name, a.size)
		if e != nil {
			return e
		}
		e = func() error {
			defer f.Close()
			h := sha256.New()
			for left, part := a.size, 0; left > 0; part++ {
				if err := r.checkInc(id, root); err != nil {
					return err
				}
				n := min(left, int64(len(buffer)))
				b := buffer[:n]
				if _, err := io.ReadFull(f, b); err != nil {
					return err
				}
				h.Write(b)
				key := chainChunk(id, i, part)
				remoteHash := sha256.New()
				chunkCtx := transfer.WithSpan(ctx, *offset, n, n)
				err := remoteChunk(chunkCtx, s, key, remoteHash, n)
				if os.IsNotExist(err) {
					if err = s.Put(transfer.WithSpan(ctx, *offset, n/2, n), key, b); err != nil && !errors.Is(err, backupcopy.ErrExists) {
						return err
					}
					remoteHash.Reset()
					err = remoteChunk(chunkCtx, s, key, remoteHash, n)
				}
				if err != nil {
					return err
				}
				if fmt.Sprintf("%x", sha256.Sum256(b)) != hex.EncodeToString(remoteHash.Sum(nil)) {
					return errors.New("Remote incremental chunk differs from the source.")
				}
				left -= n
				*offset += n
				meter.Mark(*offset)
			}
			if stat, err := f.Stat(); err != nil || stat.Size() != a.size || hex.EncodeToString(h.Sum(nil)) != a.hash {
				return errors.New("Local incremental artifact changed during transfer.")
			}
			meter.Verified(a.size)
			return r.checkInc(id, root)
		}()
		if e != nil {
			return e
		}
	}
	seal, _ := json.Marshal(externalCompletion{1, descriptorHash(p)})
	return putDocument(ctx, s, chainKey(id, "complete.json"), seal)
}
func readPointFile(ctx context.Context, s backupcopy.Store, p remotePoint, index int, w io.Writer, guard func() error) error {
	a := pointFiles(p.Record)[index]
	h := sha256.New()
	for left, part := a.size, 0; left > 0; part++ {
		if e := guard(); e != nil {
			return e
		}
		n := min(left, int64(backupcopy.ChunkBytes))
		start := transfer.From(ctx).Position()
		chunkCtx := transfer.WithSpan(ctx, start, n, n)
		if e := remoteChunk(chunkCtx, s, chainChunk(p.Record.Point.ID, index, part), io.MultiWriter(w, h), n); e != nil {
			return e
		}
		transfer.From(ctx).Mark(start + n)
		left -= n
	}
	if hex.EncodeToString(h.Sum(nil)) != a.hash {
		return errors.New("Remote incremental artifact checksum mismatch.")
	}
	transfer.From(ctx).Verified(a.size)
	return guard()
}

// Both ends close on error, including an invalid delta that ends before its input.
func streamPointFile(ctx context.Context, s backupcopy.Store, p remotePoint, index int, guard func() error, consume func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rd, wr := io.Pipe()
	done := make(chan error, 1)
	go func() { e := readPointFile(ctx, s, p, index, wr, guard); wr.CloseWithError(e); done <- e }()
	e := consume(rd)
	rd.CloseWithError(e)
	if e != nil {
		cancel()
	}
	producer := <-done
	if e != nil {
		return e
	}
	return producer
}
func rebuildRemoteDisk(ctx context.Context, s backupcopy.Store, chain []remotePoint, index int, stage *Stage, out *os.File) error {
	if e := out.Truncate(0); e != nil {
		return e
	}
	var previous *os.File
	var previousName string
	defer func() {
		if previous != nil {
			previous.Close()
		}
	}()
	for n, p := range chain {
		d := p.Record.Point.Disks[index]
		target := out
		name := fmt.Sprintf("work-remote-%02d-%02d.raw", index, n)
		if n < len(chain)-1 {
			var e error
			target, e = stage.root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
		}
		e := streamPointFile(ctx, s, p, index+1, stage.check, func(input io.Reader) error {
			if d.Delta == nil {
				_, err := io.CopyN(target, input, d.Bytes)
				return err
			}
			sum, err := incremental.Apply(ctx, previous, input, target, d.Delta.Header, d.Delta.Seal)
			if err == nil && sum != d.ImageSHA256 {
				return errors.New("Reconstructed incremental disk checksum mismatch.")
			}
			return err
		})
		if e != nil {
			if target != out {
				target.Close()
			}
			return e
		}
		if previous != nil {
			previous.Close()
			previous = nil
			if e = removeIncrementalWork(stage.root, previousName, stage.check); e != nil {
				if target != out {
					target.Close()
				}
				return e
			}
		}
		if target != out {
			previous = target
			previousName = name
		}
	}
	return nil
}
func (c *Coordinator) runChainTransfer(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.CheckWorkflow(ctx, p); e != nil {
		return "", "", e
	}
	t, s, e := c.externalTarget(p.Change.Value)
	if e != nil {
		return "", "", e
	}
	defer s.Close()
	r, identity, _, e := c.destination(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["repositoryIdentity"] || backupcopy.Revision(t) != p.Before["targetRevision"] || s.Identity() != p.Before["storeIdentity"] {
		return "", "", errors.New("Incremental transfer destination changed.")
	}
	chain, e := c.chainForTransfer(ctx, p.Change, r, s)
	if e != nil {
		return "", "", e
	}
	tip := chain[len(chain)-1]
	if descriptorHash(tip) != p.Before["descriptor"] {
		return "", "", errors.New("The selected chain changed after review.")
	}
	meter := transfer.From(ctx)
	var total, offset int64
	for _, p := range chain {
		for _, f := range pointFiles(p.Record) {
			if f.size > 1<<60-total {
				return "", "", errors.New("Remote chain exceeds the transfer size limit.")
			}
			total += f.size
		}
	}
	if p.Change.Kind == copyChain {
		if e = cp("external_chain_copy"); e != nil {
			return "", "", e
		}
		if e = checkConditional(ctx, s, p.ID); e != nil {
			return "", "", e
		}
		meter.Phase("copy", total)
		b := make([]byte, backupcopy.ChunkBytes)
		for _, point := range chain {
			if e = uploadPoint(ctx, s, r, point, b, meter, &offset); e != nil {
				return "", "", e
			}
		}
		final, err := readRemoteChain(ctx, s, p.Change.Target)
		if err != nil {
			return "", "", err
		}
		if descriptorHash(final[len(final)-1]) != descriptorHash(tip) {
			return "", "", errors.New("Remote chain changed before publication.")
		}
		return "EXTERNAL_CHAIN_VERIFIED", "External incremental point and its ancestors were independently verified.", nil
	}
	meter.Phase("download", total)
	if e = cp("external_chain_stage"); e != nil {
		return "", "", e
	}
	m := tip.Record
	intent := Intent{Version: ManifestVersion, ID: p.ID, JobID: j.ID, VMID: m.Point.VMID, VMName: m.Name, Created: time.Now().UTC(), Mode: "live-disks", Consistency: m.Point.Consistency, Artifacts: []ArtifactSpec{{Name: "config.xml", Role: "config", Bytes: m.ConfigBytes}}}
	for i, d := range m.Point.Disks {
		intent.Artifacts = append(intent.Artifacts, ArtifactSpec{Name: fmt.Sprintf("disk-%02d.raw", i), Role: "disk", Target: d.Target, Format: "raw", Bytes: d.Bytes})
	}
	stage, e := r.Begin(intent)
	if e != nil {
		return "", "", e
	}
	defer stage.Close()
	if e = streamPointFile(ctx, s, tip, 0, stage.check, func(rd io.Reader) error { return stage.WriteArtifact(ctx, "config.xml", rd) }); e != nil {
		return "", "", e
	}
	for i, d := range m.Point.Disks {
		name := intent.Artifacts[i+1].Name
		if e = stage.ProduceRaw(ctx, name, func(ctx context.Context, out *os.File) error {
			return guardDuring(ctx, stage.check, func(ctx context.Context) error { return rebuildRemoteDisk(ctx, s, chain, i, stage, out) })
		}); e != nil {
			return "", "", e
		}
		if stage.sums[name] != d.ImageSHA256 {
			return "", "", errors.New("Reconstructed incremental disk checksum mismatch.")
		}
	}
	for _, ancestor := range chain[:len(chain)-1] {
		if e = readPointFile(ctx, s, ancestor, 0, io.Discard, stage.check); e != nil {
			return "", "", e
		}
	}
	final, e := readRemoteChain(ctx, s, p.Change.Target)
	if e != nil {
		return "", "", e
	}
	if descriptorHash(final[len(final)-1]) != descriptorHash(tip) {
		return "", "", errors.New("Remote chain changed before publication.")
	}
	if e = cp("external_chain_publish"); e != nil {
		return "", "", e
	}
	if _, e = stage.Publish(ctx); e != nil {
		return "", "", e
	}
	return "INCREMENTAL_MATERIALIZED", "A standalone disk backup was recovered from the external chain and verified.", nil
}

func remotePointSummary(p remotePoint) Summary {
	m := p.Record
	return Summary{ID: m.Point.ID, VMID: m.Point.VMID, VMName: m.Name, Mode: "incremental", Status: "completed", Created: &m.Point.Created, ParentSet: m.Point.Parent}
}

func (c *Coordinator) ExternalChains(ctx context.Context, target, vm, after string) (*ExternalInventory, error) {
	_, s, e := c.externalTarget(target)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	catalog, ok := s.(interface {
		ListChainPoints(context.Context) ([]string, error)
	})
	if !ok {
		return nil, errors.New("This destination cannot list incremental recovery points.")
	}
	ids, e := catalog.ListChainPoints(ctx)
	if e != nil {
		return nil, e
	}
	result := &ExternalInventory{Sets: []Summary{}}
	read := 0
	for i, id := range ids {
		if id <= after {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := readRemotePoint(ctx, s, id)
		if err == nil && (vm == "" || p.Record.Point.VMID == vm) {
			result.Sets = append(result.Sets, remotePointSummary(p))
		} else if err != nil && vm == "" {
			result.Sets = append(result.Sets, Summary{ID: id, Status: "unavailable", Message: "The incremental point is incomplete or unavailable."})
		}
		read++
		if read == 50 && i+1 < len(ids) {
			result.Next = id
			break
		}
	}
	return result, ctx.Err()
}
