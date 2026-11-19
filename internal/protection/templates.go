// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

var provisionName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9 ._-]{0,79}$")

func templateAction(k string) bool { return k == "template.create" || k == "template.deploy" }

type templateInput struct {
	src, dst   *Repository
	set        *os.Root
	manifest   Manifest
	definition string
	seed       map[string][]byte
	intent     Intent
	plan       model.Plan
}

func (in *templateInput) close() {
	if in.set != nil {
		in.set.Close()
	}
	if in.dst != nil {
		in.dst.Close()
	}
	if in.src != nil {
		in.src.Close()
	}
}

func (c *Coordinator) templateInput(ctx context.Context, ch model.Change, id string) (in templateInput, err error) {
	defer func() {
		if err != nil {
			in.close()
		}
	}()
	if !templateAction(ch.Kind) || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || !setID.MatchString(id) || !provisionName.MatchString(ch.Value) || ch.Value != strings.TrimSpace(ch.Value) || ch.Format != "" || (ch.Kind == "template.create" && ch.Extra != "") {
		return in, errors.New("invalid template request or name")
	}
	create := ch.Kind == "template.create"
	if create && ch.Mode != "generalized" || !create && ch.Mode != "offline-full" {
		return in, errors.New("invalid template operation mode")
	}
	if c.TemplateDirectory == nil || c.InstanceDirectory == nil {
		return in, errors.New("configure template storage in Settings")
	}
	source, dest := c.TemplateDirectory(), c.InstanceDirectory()
	if create {
		source, dest = c.BackupDirectory(), c.TemplateDirectory()
	}
	if source == "" || dest == "" || source == dest {
		return in, errors.New("select separate source and destination directories")
	}
	in.src, err = c.repository(source)
	if err != nil {
		return in, err
	}
	var identity, pool string
	in.dst, identity, pool, err = c.destination(dest)
	if err != nil {
		return in, err
	}
	set, rev, e := in.src.reviewSet(ctx, ch.Target)
	if e != nil {
		return in, e
	}
	m := *set.Manifest
	in.manifest = m
	if m.VMID != ch.VMID || create && m.Mode != "stopped-full" || !create && m.Mode != "template" {
		return in, errors.New("template source identity or type changed")
	}
	mapping, e := restoreMapping(m)
	if e != nil {
		return in, e
	}
	for _, a := range m.Artifacts {
		if a.Role != "config" && a.Role != "disk" {
			return in, errors.New("template provisioning requires a generalized BIOS image without firmware, TPM or secret state")
		}
	}
	in.set, e = in.src.openSet(ch.Target)
	if e != nil {
		return in, e
	}
	raw, e := readConfig(in.set, m)
	if e != nil {
		return in, e
	}
	x, _, _, e := virt.BackupDefinition(raw)
	if e != nil {
		return in, e
	}
	if x.UUID != m.VMID {
		return in, errors.New("template configuration identity mismatch")
	}
	folder := "instance-" + id
	if create {
		folder = "set-" + id
	}
	directory := filepath.Join(dest, folder)
	uuid := restoreUUID(id)
	if e = requireAbsent(in.dst.root, folder); e != nil {
		return in, e
	}
	if !create {
		if e = c.available(ctx, uuid, ch.Value); e != nil {
			return in, e
		}
	}
	in.definition, e = virt.TemplateDefinition(raw, uuid, ch.Value, directory, mapping)
	if e != nil {
		return in, e
	}
	if ch.Extra != "" {
		in.seed, e = cloudSeed(ch.Extra, uuid, in.definition)
		if e != nil {
			return in, e
		}
		if e = requireSeedTools(); e != nil {
			return in, e
		}
		in.definition, e = virt.WithNoCloudDisk(in.definition, directory)
		if e != nil {
			return in, e
		}
	}
	a := append([]ArtifactSpec(nil), m.Artifacts...)
	total := int64(4 << 20)
	if in.seed != nil {
		total += seedSize
	}
	for i, f := range a {
		if f.Role == "config" {
			a[i].Bytes = int64(len(in.definition))
		}
		total += a[i].Bytes
	}
	if e = in.dst.space(uint64(total)); e != nil {
		return in, e
	}
	resources := []string{"storage-pool:" + pool, "backup-set:" + source + ":" + ch.Target, "vm:" + uuid, "instance-name:" + ch.Value}
	in.intent = Intent{Version: ManifestVersion, ID: id, VMID: uuid, VMName: ch.Value, Mode: "template", Consistency: "generalized", Artifacts: a}
	in.plan = model.Plan{ID: id, Change: ch, Revision: model.Revision(ch.Kind, id, ch.VMID, ch.Target, ch.Value, source, dest, identity, rev, in.definition, ch.Extra), Expires: time.Now().UTC().Add(2 * time.Minute), Resources: resources, Summary: "Create verified independent files with a fresh identity.", Before: map[string]string{"repository": source, "destination": dest, "directory": directory, "newVM": uuid, "newName": ch.Value, "bytes": fmt.Sprint(total), "sourceRevision": rev}}
	return in, nil
}
func (c *Coordinator) reviewTemplate(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	in, e := c.templateInput(ctx, ch, id)
	if e != nil {
		return model.Plan{}, e
	}
	defer in.close()
	return in.plan, nil
}
func (c *Coordinator) runTemplate(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	in, e := c.templateInput(ctx, p.Change, p.ID)
	if e != nil {
		return "", "", e
	}
	defer in.close()
	if p.Revision != in.plan.Revision {
		return "", "", errors.New("template review changed")
	}
	sourceOK := func() error { return in.src.checkSet(p.Change.Target, in.set) }
	if e = cp("template_allocate"); e != nil {
		return "", "", e
	}
	if p.Change.Kind == "template.create" {
		in.intent.JobID = j.ID
		in.intent.Created = time.Now().UTC()
		stage, e := in.dst.Begin(in.intent)
		if e != nil {
			return "", "", e
		}
		defer stage.Close()
		for i, a := range in.intent.Artifacts {
			if e = cp(fmt.Sprintf("template_copy_%03d", i)); e != nil {
				return "", "", e
			}
			if e = sourceOK(); e != nil {
				return "", "", e
			}
			if a.Role == "config" {
				e = stage.WriteArtifact(ctx, a.Name, strings.NewReader(in.definition))
			} else {
				f, err := regular(in.set, a.Name, a.Bytes)
				if err != nil {
					return "", "", err
				}
				e = stage.WriteArtifact(ctx, a.Name, f)
				f.Close()
				if e == nil && stage.sums[a.Name] != in.manifest.Checksums[a.Name] {
					e = errors.New("template disk checksum mismatch")
				}
			}
			if e != nil {
				return "", "", e
			}
		}
		if e = sourceOK(); e != nil {
			return "", "", e
		}
		if e = cp("template_publish"); e != nil {
			return "", "", e
		}
		if _, e = stage.Publish(ctx); e != nil {
			return "", "", e
		}
		return "TEMPLATE_CREATED", "The generalized offline template is ready.", nil
	}
	dir := filepath.Base(p.Before["directory"])
	if e = in.dst.root.Mkdir(dir, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(in.dst.root); e != nil {
		return "", "", e
	}
	root, e := in.dst.root.OpenRoot(dir)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	check := func() error {
		if e := sourceOK(); e != nil {
			return e
		}
		if e := in.dst.check(); e != nil {
			return e
		}
		a, e := in.dst.root.Lstat(dir)
		if e != nil {
			return e
		}
		b, e := root.Stat(".")
		if e != nil || !privateDirectory(a) || !os.SameFile(a, b) {
			return errors.New("instance destination changed")
		}
		return nil
	}
	for i, a := range in.manifest.Artifacts {
		if a.Role == "config" {
			continue
		}
		if e = cp(fmt.Sprintf("instance_copy_%03d", i)); e != nil {
			return "", "", e
		}
		if e = copyRecoveryArtifact(ctx, in.set, root, a, in.manifest.Checksums[a.Name], check); e != nil {
			return "", "", e
		}
	}
	if e = check(); e != nil {
		return "", "", e
	}
	stamps := map[string]os.FileInfo{}
	if in.seed != nil {
		if e = cp("instance_seed"); e != nil {
			return "", "", e
		}
		if e = writeSeed(ctx, root, in.seed, check); e != nil {
			return "", "", e
		}
		st, err := root.Lstat("seed.img")
		if err != nil || !st.Mode().IsRegular() || st.Size() != seedSize {
			return "", "", errors.New("seed file changed")
		}
		stamps["seed.img"] = st
	}
	for _, a := range in.manifest.Artifacts {
		if a.Role == "disk" {
			st, e := root.Lstat(a.Name)
			if e != nil {
				return "", "", e
			}
			stamps[a.Name] = st
			sum, e := hashArtifact(ctx, root, a, check)
			if e != nil || sum != in.manifest.Checksums[a.Name] {
				return "", "", errors.New("staged instance checksum mismatch")
			}
		}
	}
	if e = cp("instance_define"); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	for n, st := range stamps {
		v, e := root.Lstat(n)
		if e != nil || !os.SameFile(v, st) || artifactCTime(v) != artifactCTime(st) {
			return "", "", errors.New("instance file changed before definition")
		}
	}
	if e = syncDirectory(root); e != nil {
		return "", "", e
	}
	if e = c.Virt.DefineTemplate(ctx, in.definition, in.intent.VMID, p.Change.Value); e != nil {
		return "", "", e
	}
	if e = cp("instance_verify"); e != nil {
		return "", "", e
	}
	ok, e := c.Virt.VerifyTemplate(ctx, in.definition)
	if e != nil || !ok {
		return "", "", errors.New("template instance requires inspection")
	}
	return "INSTANCE_DEFINED", "The new VM is stopped, with independent disks and disconnected network links.", nil
}
func (c *Coordinator) inspectTemplate(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	create := p.Change.Kind == "template.create"
	dest := c.InstanceDirectory()
	if create {
		dest = c.TemplateDirectory()
	}
	if dest == "" || dest != p.Before["destination"] {
		return nil, errors.New("restore access to the original template destination")
	}
	r, _, _, e := c.destination(dest)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	folder := filepath.Base(p.Before["directory"])
	st, e := r.root.Lstat(folder)
	state := "incomplete"
	can := false
	if os.IsNotExist(e) {
		state = "absent"
		can = create || c.available(ctx, p.Before["newVM"], p.Change.Value) == nil
	} else if e != nil {
		return nil, e
	} else if !privateDirectory(st) {
		return nil, errors.New("unexpected template directory")
	} else if create {
		set, e := r.Read(p.ID)
		if e != nil {
			return nil, e
		}
		state = set.Status
		can = true
	} else if c.available(ctx, p.Before["newVM"], p.Change.Value) == nil {
		state = "not_defined"
		can = true
	} else {
		// Reconstruct the reviewed instance from the sealed library entry. An
		// unrelated stopped guest with the same name/UUID is insufficient.
		if c.TemplateDirectory() != p.Before["repository"] {
			return nil, errors.New("original template library unavailable")
		}
		source, err := c.repository(c.TemplateDirectory())
		if err != nil {
			return nil, err
		}
		defer source.Close()
		set, seal, err := source.reviewSet(ctx, p.Change.Target)
		if err != nil || seal != p.Before["sourceRevision"] {
			return nil, errors.New("original template manifest changed")
		}
		root, err := source.openSet(p.Change.Target)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		raw, err := readConfig(root, *set.Manifest)
		if err != nil {
			return nil, err
		}
		disks, err := restoreMapping(*set.Manifest)
		if err != nil {
			return nil, err
		}
		definition, err := virt.TemplateDefinition(raw, p.Before["newVM"], p.Change.Value, p.Before["directory"], disks)
		if err != nil {
			return nil, err
		}
		if p.Change.Extra != "" {
			definition, err = virt.WithNoCloudDisk(definition, p.Before["directory"])
			if err != nil {
				return nil, err
			}
		}
		if ok, err := c.Virt.VerifyTemplate(ctx, definition); err == nil && ok {
			state = "defined_stopped"
			can = true
		}
	}
	return map[string]any{"outcomes": map[string]string{"provisioning": state}, "canResolve": can, "revision": model.Revision(j.ID, p.Revision, state)}, nil
}
