// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

func (c *Coordinator) cloneDefinition(source virt.BackupCapture, id, name, folder string) (string, error) {
	mapping := map[string]string{}
	for i, d := range source.Disks {
		mapping[d.Target] = fmt.Sprintf("disk-%02d.raw", i)
	}
	for _, f := range source.Files {
		if f.Role != "disk" {
			return "", errors.New("Cloning requires a BIOS guest without firmware variables or TPM state.")
		}
	}
	return virt.TemplateDefinition(source.XML, id, name, folder, mapping)
}

func (c *Coordinator) reviewClone(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !vmID.MatchString(ch.VMID) || !setID.MatchString(id) || ch.Mode != "offline-full" || ch.Target != "" || ch.Extra != "" || ch.Format != "" || !provisionName.MatchString(ch.Value) || strings.TrimSpace(ch.Value) != ch.Value {
		return p, errors.New("Choose a valid name for the stopped clone.")
	}
	if c.InstanceDirectory == nil || c.InstanceDirectory() == "" {
		return p, errors.New("Choose a provisioned VM directory in Settings.")
	}
	source, e := c.captureBackup(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	dest := c.InstanceDirectory()
	r, identity, pool, e := c.destination(dest)
	if e != nil {
		return p, e
	}
	defer r.Close()
	uuid := restoreUUID(id)
	folder := "instance-" + id
	directory := filepath.Join(dest, folder)
	if e = requireAbsent(r.root, folder); e != nil {
		return p, e
	}
	if e = c.available(ctx, uuid, ch.Value); e != nil {
		return p, e
	}
	def, e := c.cloneDefinition(source, uuid, ch.Value, directory)
	if e != nil {
		return p, e
	}
	total := int64(4 << 20)
	for _, d := range source.Disks {
		if d.Bytes <= 0 || d.Bytes > (1<<62)-total {
			return p, errors.New("Invalid clone size.")
		}
		total += d.Bytes
	}
	if e = r.space(uint64(total)); e != nil {
		return p, e
	}
	p = model.Plan{ID: id, Change: ch, Revision: model.Revision(source.Revision, identity, def), Resources: []string{"vm:" + ch.VMID, "vm:" + uuid, "storage-pool:" + pool, "instance-name:" + ch.Value}, Summary: "Create a full offline clone with independent disks and disconnected network adapters.", Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{"sourceRevision": source.Revision, "identity": identity, "newVM": uuid, "directory": directory, "destination": dest, "bytes": fmt.Sprint(total)}}
	return p, nil
}

func (c *Coordinator) runClone(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	fresh, e := c.reviewClone(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("Clone source or destination changed.")
	}
	r, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if identity != p.Before["identity"] {
		return "", "", errors.New("Clone destination changed.")
	}
	capture := func() (virt.BackupCapture, error) {
		s, e := c.captureBackup(ctx, p.Change.VMID)
		if e == nil && s.Revision != p.Before["sourceRevision"] {
			e = errors.New("Clone source changed during the copy.")
		}
		return s, e
	}
	source, e := capture()
	if e != nil {
		return "", "", e
	}
	def, e := c.cloneDefinition(source, p.Before["newVM"], p.Change.Value, p.Before["directory"])
	if e != nil {
		return "", "", e
	}
	if e = cp("clone_allocate"); e != nil {
		return "", "", e
	}
	folder := filepath.Base(p.Before["directory"])
	if e = r.root.Mkdir(folder, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(r.root); e != nil {
		return "", "", e
	}
	root, e := r.root.OpenRoot(folder)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	dir, e := root.Stat(".")
	if e != nil {
		return "", "", e
	}
	stamps := map[string]os.FileInfo{}
	check := func() error {
		if e := r.check(); e != nil {
			return e
		}
		now, e := r.root.Lstat(folder)
		if e != nil || !privateDirectory(now) || !os.SameFile(now, dir) {
			return errors.New("Clone directory changed.")
		}
		for name, old := range stamps {
			now, e := root.Lstat(name)
			if e != nil || !os.SameFile(old, now) || artifactCTime(old) != artifactCTime(now) {
				return errors.New("Cloned disk changed before registration.")
			}
		}
		return nil
	}
	converter := c.flatten
	if converter == nil {
		runner, ok := c.Virt.Runner.(virt.FlattenRunner)
		if !ok {
			return "", "", errors.New("Offline converter unavailable.")
		}
		converter = runner.Flatten
	}
	for i, d := range source.Disks {
		if e = cp(fmt.Sprintf("clone_disk_%02d", i)); e != nil {
			return "", "", e
		}
		if _, e = capture(); e != nil {
			return "", "", e
		}
		if e = check(); e != nil {
			return "", "", e
		}
		name := fmt.Sprintf("disk-%02d.raw", i)
		f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return "", "", e
		}
		if e = f.Truncate(d.Bytes); e == nil {
			e = converter(ctx, d.Path, d.Format, f)
		}
		if e == nil {
			e = f.Sync()
		}
		st, statErr := f.Stat()
		closeErr := f.Close()
		if e != nil {
			return "", "", e
		}
		if statErr != nil {
			return "", "", statErr
		}
		if closeErr != nil {
			return "", "", closeErr
		}
		stamps[name] = st
		if e = check(); e != nil {
			return "", "", e
		}
		// A full comparison can exceed the normal inventory command timeout.
		compare := c.Virt.Runner
		if runner, ok := compare.(virt.ExecRunner); ok {
			runner.Timeout = 24 * time.Hour
			compare = runner
		}
		if _, e = compare.Run(ctx, "qemu-img", "compare", "-q", "-f", d.Format, "-F", "raw", d.Path, filepath.Join(p.Before["directory"], name)); e != nil {
			return "", "", errors.New("Cloned disk did not pass its content comparison.")
		}
	}
	if e = syncDirectory(root); e != nil {
		return "", "", e
	}
	if _, e = capture(); e != nil {
		return "", "", e
	}
	if e = cp("clone_define"); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	if e = c.Virt.DefineTemplate(ctx, def, p.Before["newVM"], p.Change.Value); e != nil {
		return "", "", e
	}
	good, e := c.Virt.VerifyTemplate(ctx, def)
	if e != nil || !good {
		return "", "", errors.New("Cloned VM registration could not be verified.")
	}
	return "INSTANCE_DEFINED", "Full clone verified with independent disks and a fresh VM identity.", nil
}
func (c *Coordinator) inspectClone(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	r, identity, _, e := c.destination(p.Before["destination"])
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if identity != p.Before["identity"] {
		return nil, errors.New("Restore the original clone destination.")
	}
	state := "incomplete"
	can := false
	st, e := r.root.Lstat(filepath.Base(p.Before["directory"]))
	if os.IsNotExist(e) {
		state = "absent"
	} else if e != nil {
		return nil, e
	} else if !privateDirectory(st) {
		return nil, errors.New("Unexpected clone directory.")
	}
	if c.available(ctx, p.Before["newVM"], p.Change.Value) == nil {
		can = true
	} else if src, e := c.captureBackup(ctx, p.Change.VMID); e == nil && src.Revision == p.Before["sourceRevision"] {
		def, e := c.cloneDefinition(src, p.Before["newVM"], p.Change.Value, p.Before["directory"])
		if e == nil {
			if ok, e := c.Virt.VerifyTemplate(ctx, def); ok && e == nil {
				state = "defined_stopped"
				can = true
			}
		}
	}
	return map[string]any{"outcomes": map[string]string{"clone": state, "retainedDirectory": p.Before["directory"]}, "canResolve": can, "revision": model.Revision(p.Revision, state, fmt.Sprint(can))}, nil
}
