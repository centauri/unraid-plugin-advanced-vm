// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/transfer"

	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

const cloudTestKind = "restore.external-test"
const cloudReserve uint64 = 64 << 20

type cloudSource struct {
	target    backupcopy.Target
	store     backupcopy.Store
	transport ExternalTransport
	appliance appliance
	firmware  firmwareState
	required  uint64
}

func (c *Coordinator) cloudSource(ctx context.Context, ch model.Change) (*cloudSource, error) {
	t, s, e := c.externalTarget(ch.Value)
	if e != nil {
		return nil, e
	}
	success := false
	defer func() {
		if !success {
			s.Close()
		}
	}()
	if t.Kind != "s3" {
		return nil, errors.New("Select an S3 destination for this test.")
	}
	d, state, e := externalDescribe(ctx, s, ch.Target)
	if e != nil {
		return nil, e
	}
	if state != "completed" || !strings.EqualFold(d.Manifest.VMID, ch.VMID) {
		return nil, errors.New("Select a completed external backup for this VM.")
	}
	var config bytes.Buffer
	required := cloudReserve
	for i, spec := range d.Manifest.Artifacts {
		required += uint64(spec.Bytes)
		if spec.Role == "config" {
			if e = walkArtifact(ctx, s, d, i, &config); e != nil {
				return nil, e
			}
			if digestBytes(config.String()) != d.Manifest.Checksums[spec.Name] {
				return nil, errors.New("External configuration checksum mismatch.")
			}
		}
	}
	a, fw, e := readAppliance(config.String(), d.Manifest)
	if e != nil {
		return nil, e
	}
	if ch.Extra == "windows-secure" && (!fw.Secure || fw.TPM == nil || !fw.EFI) {
		return nil, errors.New("The Windows security check requires Secure Boot firmware, NVRAM and a software TPM backup.")
	}
	success = true
	return &cloudSource{t, s, d, a, fw, required}, nil
}

// Discover from the selected external repository even if the local backup has expired.
func (c *Coordinator) LatestRestoreSet(ctx context.Context, destination, vm string, now time.Time, maxDays int) (string, error) {
	t, s, err := c.externalTarget(destination)
	if err != nil {
		return "", err
	}
	defer s.Close()
	if t.Kind != "s3" || !vmID.MatchString(vm) || maxDays < 1 || maxDays > 365 {
		return "", errors.New("Invalid scheduled restore source.")
	}
	ids, err := s.ListSets(ctx)
	if err != nil {
		return "", err
	}
	var best Intent
	cutoff := now.Add(-time.Duration(maxDays) * 24 * time.Hour)
	for _, id := range ids {
		desc, state, err := externalDescribe(ctx, s, id)
		if err != nil {
			return "", err
		}
		m := desc.Manifest.Intent
		if state == "completed" && m.Mode == "stopped-full" && strings.EqualFold(m.VMID, vm) && !m.Created.After(now) && !m.Created.Before(cutoff) && (m.Created.After(best.Created) || m.Created.Equal(best.Created) && m.ID > best.ID) {
			best = m
		}
	}
	if best.ID == "" {
		return "", errors.New("No completed full backup for this VM falls within the selected age limit at this destination.")
	}
	return best.ID, nil
}

func cloudDirectory(id string) string { return "cloud-test-" + id }
func cloudName(id string) string      { return "AVM-restore-test-" + id }
func cloudDefinition(s *cloudSource, id, dir string) (string, error) {
	return portableDefinition(s.appliance, s.firmware, restoreUUID(id), cloudName(id), dir, "", true)
}

func (c *Coordinator) reviewCloudTest(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != cloudTestKind || ch.Mode != "external" || !vmID.MatchString(ch.VMID) || !setID.MatchString(ch.Target) || !backupcopy.ID.MatchString(ch.Value) || !setID.MatchString(id) || strings.EqualFold(ch.VMID, restoreUUID(id)) || (ch.Extra != "" && ch.Extra != "windows-secure") || ch.Format != "" || ch.NetworkType != "" || ch.AccessVLAN != 0 || ch.CapacityMiB != 0 || ch.LinkState != "" {
		return p, errors.New("Invalid cloud restore test.")
	}
	if c.RestoreDirectory == nil || c.RestoreDirectory() == "" {
		return p, errors.New("Select a restore directory in Storage settings.")
	}
	dest := c.RestoreDirectory()
	r, identity, pool, e := c.destination(dest)
	if e != nil {
		return p, e
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	src, e := c.cloudSource(ctx, ch)
	if e != nil {
		return p, e
	}
	defer src.store.Close()
	dir := cloudDirectory(id)
	if _, e = r.root.Lstat(dir); !os.IsNotExist(e) {
		return p, errors.New("Test directory already exists or cannot be inspected.")
	}
	if _, e = cloudDefinition(src, id, filepath.Join(dest, dir)); e != nil {
		return p, e
	}
	if e = c.Virt.RestoreIdentityAvailable(ctx, restoreUUID(id), cloudName(id)); e != nil {
		return p, e
	}
	available := storage.FreeBytes(dest)
	if e = r.space(src.required); e != nil {
		return p, fmt.Errorf("Insufficient restore pool space. Required %d MiB including reserve, available %d MiB.", (src.required+(1<<20)-1)>>20, available>>20)
	}
	if e = virt.RequireHostMemory(src.appliance.Memory); e != nil {
		return p, e
	}
	desc := digestBytes(string(transportBytes(src.transport)))
	return model.Plan{
		ID: id, Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute),
		Revision:  model.Revision(id, ch.Extra, src.store.Identity(), backupcopy.Revision(src.target), identity, dest, desc),
		Resources: []string{"storage-pool:" + pool, "vm:" + restoreUUID(id), "external-copy:" + backupcopy.Revision(src.target) + ":" + ch.Target},
		Before: map[string]string{
			"destination": dest, "poolIdentity": identity, "sourceSet": ch.Target,
			"newVM": restoreUUID(id), "newName": cloudName(id), "transport": desc,
			"storeIdentity": src.store.Identity(), "targetRevision": backupcopy.Revision(src.target),
			"requiredBytes": fmt.Sprint(src.required), "availableBytes": fmt.Sprint(available), "memoryMiB": fmt.Sprint(src.appliance.Memory),
		},
		Summary: "Download and verify a disposable copy. Boot it without network access, check the guest and remove its temporary files.",
	}, nil
}

func cloudFile(a ArtifactSpec) string {
	switch a.Role {
	case "disk":
		return a.Target + ".raw"
	case "tpm":
		return filepath.Join("swtpm", virt.TPMPermanent)
	case "config":
		return "config.xml"
	default:
		return a.Role + ".bin"
	}
}

type cloudTestFailure struct{ error }

func (e cloudTestFailure) ConfirmedFailure() (string, string) {
	return "CLOUD_RESTORE_TEST_FAILED", e.Error()
}

func (c *Coordinator) runCloudTest(ctx context.Context, p model.Plan, cp func(string) error) (code, msg string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	src, e := c.cloudSource(ctx, p.Change)
	if e != nil {
		return "", "", e
	}
	defer src.store.Close()
	dest := c.RestoreDirectory()
	r, identity, _, e := c.destination(dest)
	if e != nil {
		return "", "", e
	}
	defer r.Close()
	if dest != p.Before["destination"] || identity != p.Before["poolIdentity"] || backupcopy.Revision(src.target) != p.Before["targetRevision"] || src.store.Identity() != p.Before["storeIdentity"] || digestBytes(string(transportBytes(src.transport))) != p.Before["transport"] {
		return "", "", errors.New("Cloud restore resources changed.")
	}
	dir := cloudDirectory(p.ID)
	path := filepath.Join(dest, dir)
	definition, e := cloudDefinition(src, p.ID, path)
	if e != nil {
		return "", "", e
	}
	if e = r.space(src.required); e != nil {
		return "", "", cloudTestFailure{e}
	}
	meter := transfer.From(ctx)
	total := artifactOffset(src.transport.Manifest, len(src.transport.Manifest.Artifacts))
	meter.Phase("download", total)
	if e = cp("cloud_test_download"); e != nil {
		return "", "", e
	}
	if e = r.root.Mkdir(dir, 0700); e != nil {
		return "", "", e
	}
	root, e := r.root.OpenRoot(dir)
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	st, e := root.Stat(".")
	if e != nil {
		return "", "", e
	}
	check := func() error {
		if e := r.check(); e != nil {
			return e
		}
		now, e := r.root.Lstat(dir)
		if e != nil || !os.SameFile(st, now) || dest != c.RestoreDirectory() {
			return errors.New("Test directory identity changed.")
		}
		return nil
	}
	files := map[string]os.FileInfo{}
	launched := false
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if e := check(); e != nil {
			code, msg, err = "", "", e
			return
		}
		if launched {
			if e := c.stopCloudGuest(clean, p, definition); e != nil {
				code, msg, err = "", "", e
				return
			}
		}
		if e := c.removeCloudFiles(clean, r, root, dir, path, files, check); e != nil {
			code, msg, err = "", "", e
			return
		}
		if err != nil {
			err = cloudTestFailure{err}
		}
	}()
	if src.firmware.TPM != nil {
		if e = root.Mkdir("swtpm", 0700); e != nil {
			return "", "", e
		}
		files["swtpm"], e = root.Lstat("swtpm")
		if e != nil {
			return "", "", e
		}
	}
	remaining := src.required
	for i, a := range src.transport.Manifest.Artifacts {
		if e = check(); e != nil {
			return "", "", e
		}
		if e = r.space(remaining); e != nil {
			return "", "", e
		}
		name := cloudFile(a)
		f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", "", e
		}
		files[name], e = f.Stat()
		if e == nil {
			e = readArtifactParts(ctx, src.store, src.transport, i, f, check)
		}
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
		remaining -= uint64(a.Bytes)
		a.Name = name
		got, e := hashArtifact(ctx, root, a, check)
		if e != nil || got != src.transport.Manifest.Checksums[src.transport.Manifest.Artifacts[i].Name] {
			return "", "", errors.New("Downloaded restore artifact failed checksum verification.")
		}
		meter.Verified(a.Bytes)
	}
	fresh, state, e := externalDescribe(ctx, src.store, p.Change.Target)
	if e != nil || state != "completed" || digestBytes(string(transportBytes(fresh))) != p.Before["transport"] {
		return "", "", errors.New("Cloud backup changed during verification.")
	}
	meter.Phase("guest-check", total)
	meter.Mark(total)
	if e = cp("cloud_test_boot"); e != nil {
		return "", "", e
	}
	if e = check(); e != nil {
		return "", "", e
	}
	if e = c.Virt.RestoreIdentityAvailable(ctx, p.Before["newVM"], p.Before["newName"]); e != nil {
		return "", "", e
	}
	if e = virt.RequireHostMemory(src.appliance.Memory); e != nil {
		return "", "", e
	}
	runner, ok := c.Virt.Runner.(virt.InputRunner)
	if !ok {
		return "", "", errors.New("Transient guest creation unavailable.")
	}
	launched = true
	if _, e = runner.RunInput(ctx, "virsh", []byte(definition), "--connect", "qemu:///system", "--quiet", "create", "/dev/stdin", "--validate", "--paused"); e != nil {
		return "", "", errors.New("Libvirt could not create the temporary guest.")
	}
	instance, e := c.cloudGuest(ctx, p, definition)
	if e != nil || instance == "" {
		return "", "", errors.New("Could not verify the isolated guest before boot.")
	}
	if _, e = c.Virt.Call(ctx, "resume", instance); e != nil {
		return "", "", e
	}
	if e = cp("cloud_test_attest"); e != nil {
		return "", "", e
	}
	if e = c.attestCloudGuest(ctx, p.Before["newVM"], p.Change.Extra); e != nil {
		return "", "", e
	}
	again, e := c.cloudGuest(ctx, p, definition)
	if e != nil || again != instance {
		return "", "", errors.New("The temporary guest changed during boot verification.")
	}
	if e = cp("cloud_test_cleanup"); e != nil {
		return "", "", e
	}
	message := "Cloud copy verified, guest OS boot confirmed and temporary files removed."
	if p.Change.Extra == "windows-secure" {
		message = "Windows booted with Secure Boot, a ready TPM and its BitLocker OS volume unlocked and fully encrypted. The temporary guest and files were removed."
	}
	return "RESTORE_BOOT_TESTED", message, nil
}

// Return a numeric live instance only when this job owns the transient guest.
func (c *Coordinator) cloudGuest(ctx context.Context, p model.Plan, definition string) (string, error) {
	id := restoreUUID(p.ID)
	ids, e := c.Virt.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return "", e
	}
	found := false
	for _, v := range strings.Fields(string(ids)) {
		found = found || v == id
	}
	if !found {
		return "", nil
	}
	persistent, e := c.Virt.Call(ctx, "--readonly", "list", "--all", "--persistent", "--uuid")
	if e != nil {
		return "", e
	}
	for _, v := range strings.Fields(string(persistent)) {
		if v == id {
			return "", errors.New("Temporary identity now belongs to a persistent VM.")
		}
	}
	num, e := c.Virt.Call(ctx, "--readonly", "domid", id)
	if e != nil {
		return "", e
	}
	instance := strings.TrimSpace(string(num))
	n, e := strconv.ParseUint(instance, 10, 32)
	if e != nil || n == 0 {
		return "", errors.New("Invalid transient guest instance.")
	}
	raw, e := c.Virt.Call(ctx, "--readonly", "dumpxml", instance)
	if e != nil {
		return "", e
	}
	x, d, e := virt.Parse(string(raw))
	if e != nil {
		return "", e
	}
	_, want, e := virt.Parse(definition)
	if e != nil {
		return "", e
	}
	if x.UUID != id || x.Name != cloudName(p.ID) || len(d.NICs) != 0 || len(d.Disks) != len(want.Disks) || d.NVRAM != want.NVRAM {
		return "", errors.New("Temporary guest ownership or isolation changed.")
	}
	for i, disk := range d.Disks {
		if disk.Source != want.Disks[i].Source || disk.Format != "raw" || disk.Backing {
			return "", errors.New("Temporary guest disk ownership changed.")
		}
	}
	return instance, nil
}
func (c *Coordinator) stopCloudGuest(ctx context.Context, p model.Plan, definition string) error {
	n, e := c.cloudGuest(ctx, p, definition)
	if e != nil || n == "" {
		return e
	}
	if _, e = c.Virt.Call(ctx, "destroy", n); e != nil {
		return e
	}
	return c.Virt.RestoreIdentityAvailable(ctx, restoreUUID(p.ID), cloudName(p.ID))
}
func (c *Coordinator) removeCloudFiles(ctx context.Context, r *Repository, root *os.Root, dir, path string, files map[string]os.FileInfo, check func() error) error {
	// Inspect all files before unlinking any. Never recursively erase a directory.
	var paths, names []string
	for name, st := range files {
		now, e := root.Lstat(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || st == nil || !os.SameFile(st, now) {
			return errors.New("A temporary file was replaced. Inspect it before cleanup.")
		}
		if !now.IsDir() {
			paths = append(paths, filepath.Join(path, name))
			names = append(names, name)
		}
	}
	if len(paths) > 0 {
		if c.Unused == nil {
			return errors.New("Storage reference inspection unavailable.")
		}
		if e := c.Unused(ctx, paths); e != nil {
			return e
		}
	}
	if e := check(); e != nil {
		return e
	}
	for _, name := range names {
		st, e := root.Lstat(name)
		if e != nil || !os.SameFile(files[name], st) {
			return errors.New("Temporary file identity changed before removal.")
		}
		if e = root.Remove(name); e != nil {
			return e
		}
	}
	if st := files["swtpm"]; st != nil {
		now, e := root.Lstat("swtpm")
		if e == nil && os.SameFile(now, st) {
			lock, e := root.Lstat("swtpm/.lock")
			if e == nil && lock.Mode().IsRegular() && lock.Size() == 0 {
				if e = root.Remove("swtpm/.lock"); e != nil {
					return e
				}
			}
			if e = root.Remove("swtpm"); e != nil {
				return e
			}
		} else if !os.IsNotExist(e) {
			return errors.New("Temporary TPM directory changed.")
		}
	}
	if e := check(); e != nil {
		return e
	}
	return r.root.Remove(dir)
}
func (c *Coordinator) inspectCloudTest(ctx context.Context, p model.Plan) (map[string]any, error) {
	if !setID.MatchString(p.ID) || c.RestoreDirectory() != p.Before["destination"] {
		return nil, errors.New("Reviewed restore pool unavailable.")
	}
	r, identity, _, e := c.destination(c.RestoreDirectory())
	if e != nil {
		return nil, e
	}
	defer r.Close()
	if identity != p.Before["poolIdentity"] {
		return nil, errors.New("Reviewed restore pool identity changed.")
	}
	dir := cloudDirectory(p.ID)
	_, e = r.root.Lstat(dir)
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	absent := os.IsNotExist(e)
	guestGone := c.Virt.RestoreIdentityAvailable(ctx, restoreUUID(p.ID), cloudName(p.ID)) == nil
	return map[string]any{
		"canResolve": absent && guestGone,
		"revision":   model.Revision(p.Revision, fmt.Sprint(absent, guestGone)),
		"outcomes": map[string]string{
			"directory":       filepath.Join(c.RestoreDirectory(), dir),
			"directoryAbsent": strconv.FormatBool(absent), "guest": cloudName(p.ID), "guestAbsent": strconv.FormatBool(guestGone), "boot": "unverified",
		},
		"message": "Inspect the named disposable resources after interruption. Acknowledge only after both have been removed.",
	}, nil
}
