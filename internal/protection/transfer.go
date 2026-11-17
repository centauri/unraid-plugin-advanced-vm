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
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type importOptions struct {
	CPUs   int    `json:"cpus,omitempty"`
	Memory int64  `json:"memoryMiB,omitempty"`
	Bridge string `json:"bridge,omitempty"`
}
type importInput struct {
	src, dst   *Repository
	set        *os.Root
	manifest   *Manifest
	files      map[string]*os.File
	stamps     map[string]string
	digests    map[string]string
	app        appliance
	fw         firmwareState
	definition string
	setSeal    string
	plan       model.Plan
}

func (in *importInput) close() {
	for _, f := range in.files {
		f.Close()
	}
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
func fileSeal(st os.FileInfo) string {
	s := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d:%d:%v:%v", s.Dev, s.Ino, st.Size(), st.Mode(), artifactCTime(st))
}
func (in *importInput) pin(name string, max int64) (*os.File, error) {
	if _, ok := in.files[name]; ok {
		return nil, errors.New("input file is duplicated")
	}
	f, e := openTransfer(in.src.root, name, max)
	if e != nil {
		return nil, e
	}
	in.files[name] = f
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	in.stamps[name] = fileSeal(st)
	return f, nil
}
func (in *importInput) check() error {
	if e := in.src.check(); e != nil {
		return e
	}
	if e := in.dst.check(); e != nil {
		return e
	}
	if in.set != nil {
		if e := in.src.checkSet(in.manifest.ID, in.set); e != nil {
			return e
		}
	}
	for n, want := range in.stamps {
		st, e := in.src.root.Lstat(n)
		if e != nil || fileSeal(st) != want {
			return errors.New("an import input changed")
		}
	}
	return nil
}
func (c *Coordinator) importInput(ctx context.Context, ch model.Change, id string) (in importInput, err error) {
	defer func() {
		if err != nil {
			in.close()
		}
	}()
	if ch.Kind != "vm.import" || ch.Mode != "offline" || ch.VMID != "" || !setID.MatchString(id) || !provisionName.MatchString(ch.Value) || strings.TrimSpace(ch.Value) != ch.Value || !inputName.MatchString(ch.Target) || inputFormat(ch.Target) != ch.Format || ch.Format == "" {
		return in, errors.New("invalid import source, type or VM name")
	}
	var opts importOptions
	if ch.Extra != "" {
		if len(ch.Extra) > 1024 || decodeDocument([]byte(ch.Extra), &opts) != nil {
			return in, errors.New("invalid import options")
		}
	}
	if c.TransferDirectory == nil || c.InstanceDirectory == nil {
		return in, errors.New("configure transfer and provisioned VM directories")
	}
	src, dst := c.TransferDirectory(), c.InstanceDirectory()
	if src == "" || dst == "" || src == dst {
		return in, errors.New("select separate transfer and instance directories")
	}
	in.src, err = c.repository(src)
	if err != nil {
		return in, err
	}
	var destID, pool string
	in.dst, destID, pool, err = c.destination(dst)
	if err != nil {
		return in, err
	}
	folder := "import-" + id
	directory := filepath.Join(dst, folder)
	vm := restoreUUID(id)
	if e := requireAbsent(in.dst.root, folder); e != nil {
		return in, e
	}
	if e := c.available(ctx, vm, ch.Value); e != nil {
		return in, e
	}
	in.files = map[string]*os.File{}
	in.stamps = map[string]string{}
	revision := ""
	var paths []string
	switch ch.Format {
	case "avm":
		set, seal, e := in.src.reviewSet(ctx, ch.Target[4:])
		if e != nil {
			return in, e
		}
		if set.Manifest.Mode != "stopped-full" {
			return in, errors.New("import requires a complete stopped portable set")
		}
		in.manifest = set.Manifest
		revision = seal
		in.setSeal = seal
		in.set, e = in.src.openSet(ch.Target[4:])
		if e != nil {
			return in, e
		}
		raw, e := readConfig(in.set, *in.manifest)
		if e != nil {
			return in, e
		}
		in.app, in.fw, e = readAppliance(raw, *in.manifest)
		if e != nil {
			return in, e
		}
		for _, a := range in.manifest.Artifacts {
			if a.Role == "config" && a.Name != "config.xml" {
				return in, errors.New("unexpected portable configuration filename")
			}
			if a.Role == "disk" {
				paths = append(paths, filepath.Join(src, ch.Target, a.Name))
			}
		}
	case "ovf":
		f, e := in.pin(ch.Target, 512<<10)
		if e != nil {
			return in, e
		}
		raw, e := io.ReadAll(io.LimitReader(f, 512<<10+1))
		if e != nil || len(raw) > 512<<10 {
			return in, errors.New("OVF descriptor exceeds limit")
		}
		in.app, e = parseOVF(raw)
		if e != nil {
			return in, e
		}
		if e := in.readSidecar(ch.Target); e != nil {
			return in, e
		}
	default:
		in.app = appliance{CPUs: 2, Memory: 2048, Machine: "q35", Networks: 1, Disks: []importDisk{{Source: ch.Target, Target: "vda", Bus: "virtio", Format: ch.Format}}}
		if opts.CPUs != 0 {
			in.app.CPUs = opts.CPUs
		}
		if opts.Memory != 0 {
			in.app.Memory = opts.Memory
		}
	}
	if (ch.Format == "avm" || ch.Format == "ovf") && (opts.CPUs != 0 || opts.Memory != 0) {
		return in, errors.New("CPU and memory are supplied by the package")
	}
	if opts.Bridge != "" {
		n, e := c.Virt.Networks(ctx)
		if e != nil {
			return in, e
		}
		if !slices.ContainsFunc(n.Interfaces, func(v model.NetworkInterface) bool { return v.Bridge && v.Name == opts.Bridge }) {
			return in, errors.New("selected destination bridge is unavailable")
		}
	}
	total := int64(4 << 20)
	if in.manifest == nil {
		for _, d := range in.app.Disks {
			paths = append(paths, filepath.Join(src, d.Source))
		}
	}
	if c.Unused != nil {
		err = c.Unused(ctx, paths)
	} else {
		err = c.Virt.UnreferencedBackupFiles(ctx, paths)
	}
	if err != nil {
		return in, err
	}
	if in.manifest != nil {
		for _, a := range in.manifest.Artifacts {
			total += a.Bytes
		}
	} else {
		for i, d := range in.app.Disks {
			f, e := in.pin(d.Source, 1<<50)
			if e != nil {
				return in, e
			}
			size, e := virt.ProbeImportImage(ctx, d.Format, f)
			if e != nil {
				return in, e
			}
			in.app.Disks[i].Bytes = size
			total += size
		}
	}
	if e := in.dst.space(uint64(total)); e != nil {
		return in, e
	}
	caps, err := c.Virt.Call(ctx, "--readonly", "capabilities")
	if err != nil {
		return in, errors.New("host machine capabilities unavailable")
	}
	in.app.Machine, err = resolveMachine(caps, in.app.Machine)
	if err != nil {
		return in, err
	}
	in.definition, err = importDefinition(in.app, in.fw, vm, ch.Value, directory, opts.Bridge)
	if err != nil {
		return in, err
	}
	if e := in.check(); e != nil {
		return in, e
	}
	stamps, _ := json.Marshal(in.stamps)
	digest := sha256.Sum256([]byte(in.definition))
	hash := hex.EncodeToString(digest[:])
	network := "No network adapters"
	if opts.Bridge != "" {
		network = fmt.Sprintf("%d disconnected VirtIO adapter(s) on %s", in.app.Networks, opts.Bridge)
	}
	before := map[string]string{"repository": src, "destination": dst, "directory": directory, "newVM": vm, "newName": ch.Value, "bytes": strconv.FormatInt(total, 10), "definitionSHA256": hash, "hardware": fmt.Sprintf("%d vCPU · %d MiB · %d disk(s) · %s", in.app.CPUs, in.app.Memory, len(in.app.Disks), in.app.Machine), "network": network, "notes": strings.Join(in.app.Notes, " · ")}
	if in.fw.TPM != nil {
		before["tpm"] = "The isolated import contains the original TPM identity."
	}
	if opts.Bridge != "" {
		before["bridge"] = opts.Bridge
	}
	resources := []string{"vm:" + vm, "instance-name:" + ch.Value, "storage-pool:" + pool, "transfer-source:" + filepath.Join(src, ch.Target)}
	for _, p := range paths {
		resources = append(resources, "disk:"+p)
	}
	in.plan = model.Plan{ID: id, Change: ch, Before: before, Summary: "Create and verify a new stopped VM from the selected input.", Resources: resources, Revision: model.Revision(src, dst, destID, ch.Target, ch.Format, id, revision, string(stamps), hash, ch.Extra), Expires: time.Now().UTC().Add(2 * time.Minute)}
	return in, nil
}
func (c *Coordinator) reviewImport(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	in, e := c.importInput(ctx, ch, id)
	if e != nil {
		return model.Plan{}, e
	}
	defer in.close()
	return in.plan, nil
}
func (c *Coordinator) importDefinitionMatches(ctx context.Context, p model.Plan, raw string) (bool, error) {
	if p.Before["bridge"] != "" {
		return c.Virt.VerifyTemplate(ctx, raw)
	}
	return c.Virt.VerifyIsolatedRestore(ctx, raw)
}
func (c *Coordinator) runImport(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	in, e := c.importInput(ctx, p.Change, p.ID)
	if e != nil {
		return "", "", e
	}
	defer in.close()
	if p.Revision != in.plan.Revision {
		return "", "", errors.New("import review changed")
	}
	folder := "import-" + p.ID
	if e = cp("import_allocate"); e != nil {
		return "", "", e
	}
	if e = in.dst.root.Mkdir(folder, 0700); e != nil {
		return "", "", e
	}
	if e = syncDirectory(in.dst.root); e != nil {
		return "", "", e
	}
	root, e := in.dst.root.OpenRoot(folder)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	check := func() error {
		if err := in.check(); err != nil {
			return err
		}
		a, err := in.dst.root.Lstat(folder)
		if err != nil {
			return err
		}
		b, err := root.Stat(".")
		if err != nil || !privateDirectory(a) || !os.SameFile(a, b) {
			return errors.New("import destination changed")
		}
		return nil
	}
	if len(in.digests) > 0 {
		if e = cp("import_verify_manifest"); e != nil {
			return "", "", e
		}
		for name, want := range in.digests {
			if e = verifyInputDigest(ctx, in.files[name], want, check); e != nil {
				return "", "", e
			}
		}
	}
	seals := map[string]string{}
	remember := func(name string) error {
		st, e := root.Lstat(name)
		if e == nil {
			seals[name] = fileSeal(st)
		}
		return e
	}
	if in.manifest != nil {
		for i, a := range in.manifest.Artifacts {
			if e = cp(fmt.Sprintf("import_copy_%02d", i)); e != nil {
				return "", "", e
			}
			name := a.Name
			if a.Role == "disk" {
				name = a.Target + ".raw"
			}
			if a.Role == "tpm" {
				if e = root.Mkdir("swtpm", 0700); e != nil {
					return "", "", e
				}
				name = "swtpm/" + virt.TPMPermanent
			}
			if e = copyRecoveryArtifactTo(ctx, in.set, root, a, name, in.manifest.Checksums[a.Name], check); e != nil {
				return "", "", e
			}
			if e = remember(name); e != nil {
				return "", "", e
			}
			if a.Role == "tpm" {
				sub, e := root.OpenRoot("swtpm")
				if e != nil {
					return "", "", e
				}
				e = syncDirectory(sub)
				sub.Close()
				if e != nil {
					return "", "", e
				}
				if e = remember("swtpm"); e != nil {
					return "", "", e
				}
			}
		}
	} else {
		for i, d := range in.app.Disks {
			if e = cp(fmt.Sprintf("import_convert_%02d", i)); e != nil {
				return "", "", e
			}
			if e = check(); e != nil {
				return "", "", e
			}
			name := d.Target + ".raw"
			out, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
			if e != nil {
				return "", "", e
			}
			work, cancel := context.WithCancel(ctx)
			watched := make(chan struct{})
			go func() {
				defer close(watched)
				tick := time.NewTicker(time.Second)
				defer tick.Stop()
				for {
					select {
					case <-work.Done():
						return
					case <-tick.C:
						if check() != nil {
							cancel()
							return
						}
					}
				}
			}()
			e = virt.ConvertImportImage(work, d.Format, in.files[d.Source], out, d.Bytes)
			cancel()
			<-watched
			st, statErr := out.Stat()
			out.Close()
			named, pathErr := root.Lstat(name)
			if statErr != nil || pathErr != nil || !os.SameFile(st, named) || named.Size() != d.Bytes {
				return "", "", errors.New("converted output changed")
			}
			if e != nil {
				return "", "", e
			}
			if e = remember(name); e != nil {
				return "", "", e
			}
		}
	}
	file, e := root.OpenFile("domain.xml", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", "", e
	}
	_, e = file.WriteString(in.definition)
	if e == nil {
		e = file.Sync()
	}
	file.Close()
	if e != nil {
		return "", "", e
	}
	if e = syncDirectory(root); e != nil {
		return "", "", e
	}
	if e = cp("import_define"); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	if in.manifest != nil {
		if _, seal, err := in.src.reviewSet(ctx, in.manifest.ID); err != nil || seal != in.setSeal {
			return "", "", errors.New("portable set changed during import")
		}
	}
	for n, seal := range seals {
		st, e := root.Lstat(n)
		if e != nil || fileSeal(st) != seal {
			return "", "", errors.New("staged import changed before registration")
		}
	}
	id := p.Before["newVM"]
	if p.Before["bridge"] != "" {
		e = c.Virt.DefineTemplate(ctx, in.definition, id, p.Change.Value)
	} else {
		e = c.Virt.DefineIsolatedRestore(ctx, in.definition, id, p.Change.Value)
	}
	if e != nil {
		return "", "", e
	}
	if e = cp("import_verify"); e != nil {
		return "", "", e
	}
	ok, e := c.importDefinitionMatches(ctx, p, in.definition)
	if e != nil || !ok {
		return "", "", errors.New("imported VM registration requires inspection")
	}
	return "VM_IMPORTED", "Imported disks and the new stopped VM were verified. Native autostart is disabled.", nil
}
func (c *Coordinator) inspectImport(ctx context.Context, j model.Job) (map[string]any, error) {
	p := j.Plan
	if c.InstanceDirectory() == "" || c.InstanceDirectory() != p.Before["destination"] {
		return nil, errors.New("restore access to the original import destination")
	}
	r, e := c.repository(c.InstanceDirectory())
	if e != nil {
		return nil, e
	}
	defer r.Close()
	available := c.available(ctx, p.Before["newVM"], p.Change.Value) == nil
	state := "unverified"
	can := false
	st, e := r.root.Lstat("import-" + p.ID)
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	if os.IsNotExist(e) && available {
		state = "absent"
		can = true
	} else if e == nil && privateDirectory(st) {
		if available {
			state = "files_retained_vm_absent"
			can = true
		} else {
			root, e := r.root.OpenRoot("import-" + p.ID)
			if e != nil {
				return nil, e
			}
			defer root.Close()
			f, e := regular(root, "domain.xml", 2<<20)
			if e == nil {
				b, er := io.ReadAll(io.LimitReader(f, 2<<20+1))
				f.Close()
				hash := sha256.Sum256(b)
				if er == nil && hex.EncodeToString(hash[:]) == p.Before["definitionSHA256"] {
					ok, e := c.importDefinitionMatches(ctx, p, string(b))
					if e == nil && ok {
						state = "defined_stopped"
						can = true
					}
				}
			}
		}
	}
	return map[string]any{"outcomes": map[string]string{"import": state}, "canResolve": can, "revision": model.Revision(p.Revision, j.Stage, state)}, nil
}
