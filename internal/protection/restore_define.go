// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type preparedRestore struct {
	record           RestoreRecord
	manifest         Manifest
	definition, seal string
}

func (c *Coordinator) available(ctx context.Context, id, name string) error {
	if c.restoreAvailable != nil {
		return c.restoreAvailable(ctx, id, name)
	}
	return c.Virt.RestoreIdentityAvailable(ctx, id, name)
}
func (c *Coordinator) prepared(ctx context.Context, ch model.Change) (preparedRestore, error) {
	out := preparedRestore{}
	if ch.Kind != "restore.define" || (ch.Mode != "isolated-validation" && ch.Mode != originalIdentity) || !setID.MatchString(ch.Target) || !vmID.MatchString(ch.VMID) || ch.Value != "" || (ch.Extra != "" && (ch.Mode != originalIdentity || ch.Extra != retiredSource)) || ch.Format != "" || c.RestoreDirectory == nil || c.RestoreDirectory() == "" {
		return out, errors.New("invalid recovery definition request")
	}
	dst, identity, _, e := c.destination(c.RestoreDirectory())
	if e != nil {
		return out, e
	}
	defer dst.Close()
	root, e := dst.root.OpenRoot("restore-" + ch.Target)
	if e != nil {
		return out, e
	}
	defer root.Close()
	if e = checkRestoreRoot(dst, ch.Target, root); e != nil {
		return out, e
	}
	raw, e := readDocument(root, "restore-ready.json", &out.record)
	if e != nil {
		return out, e
	}
	r := out.record
	if r.Version != 1 || r.ID != ch.Target || r.State != "files_ready" || r.SourceVM != ch.VMID || r.NewVM != recoveryID(ch, ch.Target) || (r.Mode != ch.Mode && !(r.Mode == "" && ch.Mode == "isolated-validation")) || r.Directory != filepath.Join(c.RestoreDirectory(), "restore-"+ch.Target) || !digest.MatchString(r.DefinitionSHA256) || !setID.MatchString(r.SourceSet) {
		return out, errors.New("ready record does not match isolated restore identity")
	}
	source, e := c.repository(c.BackupDirectory())
	if e != nil {
		return out, e
	}
	defer source.Close()
	set, sourceSeal, e := source.reviewSet(ctx, r.SourceSet)
	if e != nil {
		return out, e
	}
	out.manifest = *set.Manifest
	if out.manifest.VMID != r.SourceVM {
		return out, errors.New("original backup manifest does not match restore")
	}
	original, e := readConfig(root, out.manifest)
	if e != nil {
		return out, e
	}
	if _, e = recoveryConfig(out.manifest, original); e != nil {
		return out, e
	}
	mapping, e := restoreMapping(out.manifest)
	if e != nil {
		return out, e
	}
	expected, e := recoveryDefinition(ch.Mode, r.ID, original, r.NewVM, r.Name, r.Directory, mapping)
	if e != nil {
		return out, e
	}
	f, e := regular(root, "domain.xml", 2<<20)
	if e != nil {
		return out, e
	}
	bytes, e := io.ReadAll(io.LimitReader(f, 2<<20+1))
	f.Close()
	sum := sha256.Sum256(bytes)
	if e != nil || string(bytes) != expected || hex.EncodeToString(sum[:]) != r.DefinitionSHA256 {
		return out, errors.New("prepared VM definition changed")
	}
	if e = checkRestoreRoot(dst, ch.Target, root); e != nil {
		return out, e
	}
	out.definition = expected
	out.seal = model.Revision(string(raw), sourceSeal, identity, c.RestoreDirectory(), c.BackupDirectory())
	return out, nil
}
func (c *Coordinator) reviewDefine(ctx context.Context, ch model.Change) (model.Plan, error) {
	p := model.Plan{}
	prepared, e := c.prepared(ctx, ch)
	if e != nil {
		return p, e
	}
	r := prepared.record
	if ch.Mode == originalIdentity {
		return c.reviewReplacement(ctx, ch, prepared)
	}
	if e = c.available(ctx, r.NewVM, r.Name); e != nil {
		return p, e
	}
	return model.Plan{ID: model.ID(), Change: ch, Revision: prepared.seal, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Verify all staged files and define the isolated recovery VM. No existing VM is replaced and the recovery VM remains stopped with autostart disabled.", Resources: []string{scope(c.BackupDirectory(), ch.VMID), "vm:" + strings.ToLower(r.NewVM), "restore-set:" + r.Directory, "backup-set:" + c.BackupDirectory() + ":" + r.SourceSet}, Before: map[string]string{"destination": c.RestoreDirectory(), "repository": c.BackupDirectory(), "newVM": r.NewVM, "newName": r.Name, "directory": r.Directory}, BeforeScopes: map[string]model.ScopeValue{}}, nil
}
func (c *Coordinator) checkDefine(ctx context.Context, p model.Plan) error {
	if c.RestoreDirectory == nil || c.RestoreDirectory() != p.Before["destination"] || c.BackupDirectory() != p.Before["repository"] {
		return errors.New("recovery storage changed")
	}
	fresh, e := c.reviewDefine(ctx, p.Change)
	if e != nil {
		return e
	}
	if fresh.Revision != p.Revision || fresh.Before["newVM"] != p.Before["newVM"] {
		return errors.New("prepared recovery definition changed")
	}
	return nil
}
func (c *Coordinator) verifyDefined(ctx context.Context, definition string) (bool, error) {
	if c.restoreVerify != nil {
		return c.restoreVerify(ctx, definition)
	}
	return c.Virt.VerifyIsolatedRestore(ctx, definition)
}
func (c *Coordinator) runDefine(ctx context.Context, j model.Job, checkpoint func(string) error) (string, string, error) {
	p := j.Plan
	if e := c.checkDefine(ctx, p); e != nil {
		return "", "", e
	}
	prepared, e := c.prepared(ctx, p.Change)
	if e != nil {
		return "", "", e
	}
	dst, e := c.repository(p.Before["destination"])
	if e != nil {
		return "", "", e
	}
	defer dst.Close()
	root, e := dst.root.OpenRoot("restore-" + p.Change.Target)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	check := func() error { return checkRestoreRoot(dst, p.Change.Target, root) }
	if e = checkpoint("restore_verify_before_definition"); e != nil {
		return "", "", e
	}
	identities := map[string]os.FileInfo{}
	for _, a := range prepared.manifest.Artifacts {
		a = stagedArtifact(a)
		if a.Role == "tpm" {
			st, e := root.Lstat("swtpm")
			if e != nil || !privateDirectory(st) {
				return "", "", errors.New("private staged TPM directory changed")
			}
			identities["swtpm"] = st
			entries, e := root.Open("swtpm")
			if e != nil {
				return "", "", e
			}
			names, e := entries.Readdirnames(2)
			entries.Close()
			if e != nil || len(names) != 1 || names[0] != virt.TPMPermanent {
				return "", "", errors.New("staged TPM directory contains unexpected state")
			}
		}
		f, err := regular(root, a.Name, a.Bytes)
		if err != nil {
			return "", "", err
		}
		st, err := f.Stat()
		f.Close()
		if err != nil {
			return "", "", err
		}
		identities[a.Name] = st
	}
	checkFiles := func() error {
		if err := check(); err != nil {
			return err
		}
		for name, before := range identities {
			now, err := root.Lstat(name)
			if err != nil || !os.SameFile(before, now) || before.Size() != now.Size() || !before.ModTime().Equal(now.ModTime()) || artifactCTime(before) != artifactCTime(now) {
				return errors.New("staged recovery artifact changed during definition")
			}
		}
		return nil
	}
	for _, a := range prepared.manifest.Artifacts {
		sum, e := hashArtifact(ctx, root, stagedArtifact(a), check)
		if e != nil {
			return "", "", e
		}
		if sum != prepared.manifest.Checksums[a.Name] {
			return "", "", errors.New("staged recovery file failed verification")
		}
	}
	if e = c.checkDefine(ctx, p); e != nil {
		return "", "", e
	}
	if e = checkFiles(); e != nil {
		return "", "", e
	}
	if e = checkpoint("restore_define_vm"); e != nil {
		return "", "", e
	}
	if p.Change.Mode == originalIdentity {
		return c.registerReplacement(ctx, p, prepared, root, checkpoint, checkFiles)
	}
	if c.restoreDefine != nil {
		e = c.restoreDefine(ctx, prepared.definition, prepared.record.NewVM, prepared.record.Name)
	} else {
		e = c.Virt.DefineIsolatedRestore(ctx, prepared.definition, prepared.record.NewVM, prepared.record.Name)
	}
	if e != nil {
		return "", "", e
	}
	if e = checkpoint("restore_verify_definition"); e != nil {
		return "", "", e
	}
	valid, e := c.verifyDefined(ctx, prepared.definition)
	if e != nil {
		return "", "", e
	}
	if !valid {
		return "", "", errors.New("defined recovery VM did not match the isolated stopped configuration")
	}
	if e = checkFiles(); e != nil {
		return "", "", e
	}
	if c.restoreDefine == nil {
		seal, err := c.bootSeal(ctx, prepared, root)
		if err != nil {
			return "", "", err
		}
		if err = checkFiles(); err != nil {
			return "", "", err
		}
		if err = writeDocument(root, "boot-baseline.json", bootBaseline{prepared.record.NewVM, seal}); err != nil {
			return "", "", err
		}
		if err = syncDirectory(root); err != nil {
			return "", "", err
		}
	}
	return "RESTORE_DEFINED", "The isolated recovery VM was defined and verified stopped, with no network interfaces and no native autostart. Boot recovery remains untested.", nil
}
func (c *Coordinator) inspectDefine(ctx context.Context, j model.Job) (map[string]any, error) {
	prepared, e := c.prepared(ctx, j.Plan.Change)
	if e != nil {
		return nil, e
	}
	if j.Plan.Change.Mode == originalIdentity {
		return c.inspectReplacement(ctx, j, prepared)
	}
	state := "unknown"
	valid, e := c.verifyDefined(ctx, prepared.definition)
	if e == nil && valid {
		state = "defined_stopped"
	} else if c.available(ctx, prepared.record.NewVM, prepared.record.Name) == nil {
		state = "not_defined"
	}
	observedRevision := ""
	if c.Virt != nil {
		v, err := c.Virt.VM(ctx, prepared.record.NewVM)
		if err == nil {
			observedRevision = v.Revision
		} else {
			observedRevision = "unavailable"
		}
	}
	raw, _ := json.Marshal(prepared.record)
	return map[string]any{"revision": model.Revision(j.ID, prepared.seal, state, string(raw), observedRevision), "workflow": true, "setId": j.Plan.Change.Target, "repository": j.Plan.Before["destination"], "outcomes": map[string]string{"backup": state, "integrity": "not_established"}}, nil
}
