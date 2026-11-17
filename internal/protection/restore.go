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
	"path/filepath"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type RestoreRecord struct {
	Mode             string `json:"mode,omitempty"`
	Version          int    `json:"version"`
	ID               string `json:"id"`
	JobID            string `json:"jobId"`
	SourceSet        string `json:"sourceSet"`
	SourceVM         string `json:"sourceVM"`
	NewVM            string `json:"newVM"`
	Name             string `json:"name"`
	Directory        string `json:"directory"`
	State            string `json:"state"`
	DefinitionSHA256 string `json:"definitionSHA256,omitempty"`
}

func restoreUUID(id string) string {
	return id[:8] + "-" + id[8:12] + "-4" + id[13:16] + "-8" + id[17:20] + "-" + id[20:]
}
func readConfig(root *os.Root, m Manifest) (string, error) {
	for _, a := range m.Artifacts {
		if a.Role != "config" {
			continue
		}
		f, e := regular(root, a.Name, a.Bytes)
		if e != nil {
			return "", e
		}
		raw, e := io.ReadAll(io.LimitReader(f, 2<<20+1))
		f.Close()
		h := sha256.Sum256(raw)
		if e != nil || int64(len(raw)) != a.Bytes || hex.EncodeToString(h[:]) != m.Checksums[a.Name] {
			return "", errors.New("backup configuration integrity mismatch")
		}
		return string(raw), nil
	}
	return "", errors.New("backup configuration absent")
}
func restoreMapping(m Manifest) (map[string]string, error) {
	mapping := map[string]string{}
	roles := map[string]int{}
	for _, a := range m.Artifacts {
		if a.Name == "domain.xml" || a.Name == "restore-intent.json" || a.Name == "restore-ready.json" || a.Name == "previous-registration.json" {
			return nil, errors.New("backup artifact uses a reserved restore filename")
		}
		roles[a.Role]++
		switch a.Role {
		case "disk":
			if a.Format != "raw" {
				return nil, errors.New("staged restore initially requires flattened RAW backups")
			}
			mapping[a.Target] = a.Name
		case "config":
		case "nvram", "firmware", "tpm":
			if a.Name != a.Role+".bin" || roles[a.Role] > 1 {
				return nil, errors.New("unsupported firmware backup mapping")
			}
		default:
			return nil, errors.New("this recovery dependency is not supported by isolated staging")
		}
	}
	return mapping, nil
}

// The same manifest-to-XML contract is checked at staging and at definition.
func recoveryConfig(m Manifest, raw string) (string, error) {
	x, loader, nvram, e := virt.BackupDefinition(raw)
	if e != nil {
		return "", e
	}
	if !strings.EqualFold(x.UUID, m.VMID) {
		return "", errors.New("backup configuration UUID does not match manifest")
	}
	if m.Mode == "live-disks" {
		if e = virt.CheckLiveRecoveryDefinition(raw); e != nil {
			return "", e
		}
	} else if m.Mode != "stopped-full" {
		return "", errors.New("unsupported backup recovery mode")
	}
	roles := map[string]bool{}
	for _, a := range m.Artifacts {
		roles[a.Role] = true
	}
	tpm, e := virt.SoftwareTPM(raw)
	if e != nil {
		return "", e
	}
	if (tpm != nil) != roles["tpm"] {
		return "", errors.New("software TPM artifact coverage is incomplete")
	}
	if (loader != "") != roles["firmware"] || (nvram != "") != roles["nvram"] {
		return "", errors.New("backup firmware coverage is incomplete")
	}
	return x.Name, nil
}
func (c *Coordinator) reviewRestore(ctx context.Context, ch model.Change, stagedBytes uint64) (model.Plan, error) {
	p := model.Plan{}
	if ch.Kind != "restore.stage" || (ch.Mode != "isolated-validation" && ch.Mode != originalIdentity) || !setID.MatchString(ch.Target) || !vmID.MatchString(ch.VMID) || ch.Value != "" || ch.Extra != "" || ch.Format != "" {
		return p, errors.New("invalid isolated restore request")
	}
	if c.RestoreDirectory == nil || c.RestoreDirectory() == "" {
		return p, errors.New("select a restore directory in Settings")
	}
	sourcePath, dest := c.BackupDirectory(), c.RestoreDirectory()
	if sourcePath == "" || sourcePath == dest {
		return p, errors.New("separate backup and restore directories are required")
	}
	r, e := c.repository(sourcePath)
	if e != nil {
		return p, e
	}
	defer r.Close()
	set, sourceSeal, e := r.reviewSet(ctx, ch.Target)
	if e != nil {
		return p, e
	}
	m := *set.Manifest
	if !strings.EqualFold(m.VMID, ch.VMID) {
		return p, errors.New("a completed backup with matching VM identity is required")
	}
	mapping, e := restoreMapping(m)
	if e != nil {
		return p, e
	}
	root, e := r.openSet(ch.Target)
	if e != nil {
		return p, e
	}
	defer root.Close()
	raw, e := readConfig(root, m)
	if e != nil {
		return p, e
	}
	sourceName, e := recoveryConfig(m, raw)
	if e != nil {
		return p, e
	}
	id := model.ID()
	newID := restoreUUID(id)
	nameRunes := []rune(sourceName)
	if len(nameRunes) > 80 {
		nameRunes = nameRunes[:80]
	}
	name := string(nameRunes) + " [restore " + id[:8] + "]"
	summary := "Stage an isolated recovery copy with a new VM identity and no network interfaces. Existing VM data is preserved. The VM is not defined or started."
	if ch.Mode == originalIdentity {
		if m.Mode != "stopped-full" || !validRegistrationName(sourceName) {
			return p, errors.New("original identity recovery requires a full stopped backup with a supported domain name")
		}
		newID, name = m.VMID, sourceName
		summary = "Stage independent recovery files with the original VM UUID, name and network interfaces. Registration requires a separate review."
	}
	directory := filepath.Join(dest, "restore-"+id)
	if _, e = recoveryDefinition(ch.Mode, id, raw, newID, name, directory, mapping); e != nil {
		return p, e
	}
	out, identity, pool, e := c.destination(dest)
	if e != nil {
		return p, e
	}
	defer out.Close()
	const metadataHeadroom = 4 << 20
	var artifactBytes uint64
	for _, a := range m.Artifacts {
		artifactBytes += uint64(a.Bytes)
	}
	if stagedBytes > artifactBytes {
		return p, errors.New("staged size exceeds the reviewed backup")
	}
	total := artifactBytes + metadataHeadroom
	if e = out.space(total - stagedBytes); e != nil {
		return p, e
	}
	revision := model.Revision(sourceSeal, sourcePath, dest, identity)
	return model.Plan{ID: id, Change: ch, Revision: revision, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: summary, Resources: []string{scope(sourcePath, ch.VMID), "backup-set:" + sourcePath + ":" + ch.Target, "storage-pool:" + pool}, Before: map[string]string{"repository": sourcePath, "destination": dest, "destinationIdentity": identity, "sourceRevision": sourceSeal, "newVM": newID, "newName": name, "directory": directory, "bytes": fmt.Sprint(total)}, BeforeScopes: map[string]model.ScopeValue{}}, nil
}
func (c *Coordinator) checkRestore(ctx context.Context, p model.Plan, stagedBytes uint64) error {
	if c.RestoreDirectory == nil || c.RestoreDirectory() != p.Before["destination"] || c.BackupDirectory() != p.Before["repository"] || !setID.MatchString(p.ID) || p.Before["newVM"] != recoveryID(p.Change, p.ID) || p.Before["directory"] != filepath.Join(p.Before["destination"], "restore-"+p.ID) {
		return errors.New("restore destination or identity changed")
	}
	fresh, e := c.reviewRestore(ctx, p.Change, stagedBytes)
	if e != nil {
		return e
	}
	if fresh.Revision != p.Revision {
		return errors.New("backup or restore destination changed after review")
	}
	return nil
}
func checkRestoreRoot(r *Repository, id string, root *os.Root) error {
	if e := r.check(); e != nil {
		return e
	}
	a, e := root.Stat(".")
	if e != nil {
		return e
	}
	b, e := r.root.Lstat("restore-" + id)
	if e != nil || !privateDirectory(b) || !os.SameFile(a, b) {
		return errors.New("restore staging directory changed")
	}
	return nil
}
func copyRecoveryArtifact(ctx context.Context, source, dest *os.Root, a ArtifactSpec, want string, check func() error) error {
	if e := check(); e != nil {
		return e
	}
	return copyRecoveryArtifactTo(ctx, source, dest, a, a.Name, want, check)
}
func copyRecoveryArtifactTo(ctx context.Context, source, dest *os.Root, a ArtifactSpec, name, want string, check func() error) error {
	in, e := regular(source, a.Name, a.Bytes)
	if e != nil {
		return e
	}
	defer in.Close()
	before, e := in.Stat()
	if e != nil || before.Size() != a.Bytes {
		return errors.New("backup source size mismatch")
	}
	out, e := dest.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer out.Close()
	if e = out.Truncate(a.Bytes); e != nil {
		return e
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var offset int64
	nextCheck := time.Now().Add(time.Second)
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		if !time.Now().Before(nextCheck) {
			if e = check(); e != nil {
				return e
			}
			nextCheck = time.Now().Add(time.Second)
		}
		n, readErr := in.Read(buf)
		if n > 0 {
			if offset+int64(n) > a.Bytes {
				return errors.New("backup source grew during restore")
			}
			h.Write(buf[:n])
			if bytes.Count(buf[:n], []byte{0}) != n {
				if _, e = out.WriteAt(buf[:n], offset); e != nil {
					return e
				}
			}
			offset += int64(n)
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
	now, e := in.Stat()
	path, e2 := source.Lstat(a.Name)
	if e != nil || e2 != nil || !os.SameFile(before, path) || now.Size() != before.Size() || !now.ModTime().Equal(before.ModTime()) || offset != a.Bytes || hex.EncodeToString(h.Sum(nil)) != want {
		return errors.New("backup artifact changed or failed checksum verification")
	}
	if e = out.Sync(); e != nil {
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	sum, e := hashArtifact(ctx, dest, ArtifactSpec{Name: name, Bytes: a.Bytes}, check)
	if e != nil {
		return e
	}
	if sum != want {
		return errors.New("restored artifact failed independent readback")
	}
	return nil
}
func (c *Coordinator) runRestore(ctx context.Context, j model.Job, checkpoint func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.checkRestore(ctx, p, 0); e != nil {
		return "", "", e
	}
	src, e := c.repository(p.Before["repository"])
	if e != nil {
		return "", "", e
	}
	defer src.Close()
	set, revision, e := src.reviewSet(ctx, p.Change.Target)
	if e != nil || revision != p.Before["sourceRevision"] {
		return "", "", errors.New("backup set changed")
	}
	m := *set.Manifest
	source, e := src.openSet(p.Change.Target)
	if e != nil {
		return "", "", e
	}
	defer source.Close()
	dst, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return "", "", e
	}
	defer dst.Close()
	if identity != p.Before["destinationIdentity"] {
		return "", "", errors.New("restore destination changed")
	}
	if e = checkpoint("restore_create_intent"); e != nil {
		return "", "", e
	}
	if m.RetentionOwner != "" {
		if e = src.checkSet(p.Change.Target, source); e != nil {
			return "", "", e
		}
		if e = holdForRestore(source, p.Change.Target); e != nil {
			return "", "", e
		}
	}
	folder := "restore-" + p.ID
	if e = dst.root.Mkdir(folder, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(dst.root); e != nil {
		return "", "", e
	}
	root, e := dst.root.OpenRoot(folder)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	check := func() error {
		if e := src.checkSet(p.Change.Target, source); e != nil {
			return e
		}
		return checkRestoreRoot(dst, p.ID, root)
	}
	if e = check(); e != nil {
		return "", "", e
	}
	record := RestoreRecord{Mode: p.Change.Mode, Version: 1, ID: p.ID, JobID: j.ID, SourceSet: p.Change.Target, SourceVM: p.Change.VMID, NewVM: p.Before["newVM"], Name: p.Before["newName"], Directory: p.Before["directory"], State: "incomplete"}
	if e = writeDocument(root, "restore-intent.json", record); e != nil {
		return "", "", e
	}
	var stagedBytes uint64
	for i, a := range m.Artifacts {
		if e = checkpoint(fmt.Sprintf("restore_copy_%03d", i)); e != nil {
			return "", "", e
		}
		if e = copyRecoveryArtifact(ctx, source, root, a, m.Checksums[a.Name], check); e != nil {
			return "", "", e
		}
		stagedBytes += uint64(a.Bytes)
	}
	for _, a := range m.Artifacts {
		if a.Role == "tpm" {
			if e = root.Mkdir("swtpm", 0700); e != nil {
				return "", "", e
			}
			if e = root.Rename(a.Name, stagedArtifact(a).Name); e != nil {
				return "", "", e
			}
			sub, e := root.OpenRoot("swtpm")
			if e != nil {
				return "", "", e
			}
			e = syncDirectory(sub)
			sub.Close()
			if e != nil {
				return "", "", e
			}
		}
	}
	if e = checkpoint("restore_prepare_definition"); e != nil {
		return "", "", e
	}
	raw, e := readConfig(source, m)
	if e != nil {
		return "", "", e
	}
	mapping, e := restoreMapping(m)
	if e != nil {
		return "", "", e
	}
	definition, e := recoveryDefinition(p.Change.Mode, p.ID, raw, record.NewVM, record.Name, record.Directory, mapping)
	if e != nil {
		return "", "", e
	}
	f, e := root.OpenFile("domain.xml", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", "", e
	}
	_, e = f.WriteString(definition)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return "", "", e
	}
	if ce != nil {
		return "", "", ce
	}
	if e = c.checkRestore(ctx, p, stagedBytes); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	if e = checkpoint("restore_publish_ready"); e != nil {
		return "", "", e
	}
	sum := sha256.Sum256([]byte(definition))
	record.DefinitionSHA256 = hex.EncodeToString(sum[:])
	actual, e := hashArtifact(ctx, root, ArtifactSpec{Name: "domain.xml", Role: "config", Bytes: int64(len(definition))}, check)
	if e != nil {
		return "", "", e
	}
	if actual != record.DefinitionSHA256 {
		return "", "", errors.New("restored definition failed readback")
	}
	record.State = "files_ready"
	if e = writeDocument(root, "restore-ready.json", record); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	if p.Change.Mode == originalIdentity {
		return "RESTORE_STAGED", "The verified recovery files are ready for review under the original UUID.", nil
	}
	return "RESTORE_STAGED", "Recovery files passed checksums and readback. An isolated definition was prepared. No VM was defined or started; boot recovery remains untested.", nil
}
func (c *Coordinator) inspectRestore(ctx context.Context, j model.Job) (map[string]any, error) {
	if !setID.MatchString(j.Plan.ID) || j.Plan.Before["destination"] == "" {
		return nil, errors.New("invalid restore recovery record")
	}
	r, e := c.repository(j.Plan.Before["destination"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	state := "absent"
	var record RestoreRecord
	root, e := r.root.OpenRoot("restore-" + j.Plan.ID)
	if e == nil {
		defer root.Close()
		if e = checkRestoreRoot(r, j.Plan.ID, root); e != nil {
			return nil, e
		}
		state = "incomplete"
		_, e = readDocument(root, "restore-ready.json", &record)
		if e == nil {
			if record.Version != 1 || record.ID != j.Plan.ID || record.JobID != j.ID || record.NewVM != j.Plan.Before["newVM"] || record.State != "files_ready" {
				return nil, errors.New("restore record identity mismatch")
			}
			state = "files_ready"
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	raw, _ := json.Marshal(record)
	return map[string]any{"revision": model.Revision(j.ID, state, string(raw)), "workflow": true, "setId": j.Plan.ID, "repository": j.Plan.Before["destination"], "outcomes": map[string]string{"backup": state, "integrity": "not_established"}}, nil
}

func stagedArtifact(a ArtifactSpec) ArtifactSpec {
	if a.Role == "tpm" {
		a.Name = filepath.Join("swtpm", virt.TPMPermanent)
	}
	return a
}
