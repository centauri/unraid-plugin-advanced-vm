// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type referenceEnvironment struct {
	catalogue string
	mounts    func() ([]storage.Mount, error)
}
type ownershipSnapshot struct {
	stateRefs []imageReference
	refs      []imageReference
	seal      string
}

func (c *Client) referenceEnvironment() referenceEnvironment {
	if c.referenceEnv != nil {
		return *c.referenceEnv
	}
	root := c.CatalogueRoot
	if root == "" {
		root = "/etc/libvirt/qemu/snapshotdb"
	}
	return referenceEnvironment{root, storage.SystemMounts}
}
func (c *Client) captureOwnership(ctx context.Context, root string, retiring bool, operation string) (ownershipSnapshot, error) {
	out := ownershipSnapshot{}
	seals := []string{}
	addAncillary := func(raw string) error {
		if !retiring {
			return nil
		}
		deps, err := retirementDependencies(raw)
		if err != nil {
			return err
		}
		out.refs = append(out.refs, deps...)
		return nil
	}
	budget := 0
	read := func(args ...string) (string, error) {
		b, e := c.Call(ctx, append([]string{"--readonly"}, args...)...)
		budget += len(b)
		if budget > 16<<20 {
			return "", errors.New("ownership XML budget exceeded")
		}
		return string(b), e
	}
	raw, e := read("list", "--all", "--uuid")
	if e != nil {
		return out, e
	}
	ids := strings.Fields(raw)
	sort.Strings(ids)
	if len(ids) > 1000 {
		return out, errors.New("ownership VM limit exceeded")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !ValidUUID(id) || seen[strings.ToLower(id)] {
			return out, errors.New("ownership VM identity is ambiguous")
		}
		seen[strings.ToLower(id)] = true
		state, e := read("domstate", id)
		if e != nil {
			return out, e
		}
		state = strings.TrimSpace(state)
		scopes := []string{"config"}
		instance := ""
		switch state {
		case "shut off":
		case "running", "paused", "in shutdown", "pmsuspended":
			scopes = append(scopes, "live")
			instance, e = c.liveID(ctx, id)
			if e != nil {
				return out, e
			}
		default:
			return out, errors.New("VM state prevents storage ownership inspection")
		}
		seals = append(seals, id, state, instance)
		for _, scope := range scopes {
			definition, raw, e := c.deviceDefinition(ctx, id, scope)
			if e != nil {
				return out, e
			}
			if operation == "disk.grow" {
				if e = nativeDiskLockPolicy(raw); e != nil {
					return out, e
				}
			}
			budget += len(raw)
			if budget > 16<<20 {
				return out, errors.New("ownership XML budget exceeded")
			}
			if e = addAncillary(raw); e != nil {
				return out, e
			}
			deps, e := firmwareStateReferences(raw, id, scope == "live")
			if e != nil {
				return out, e
			}
			out.stateRefs = append(out.stateRefs, deps...)
			refs, e := domainReferences(raw, id, scope == "live")
			if e != nil {
				return out, e
			}
			out.refs = append(out.refs, refs...)
			if scope == "live" && definition.Balloon && (operation == "disk.attach" || operation == "disk.detach") {
				raw = diskReviewXML(raw)
			}
			seals = append(seals, model.Revision(raw))
		}
		names, e := read("snapshot-list", id, "--name")
		if e != nil {
			return out, e
		}
		seals = append(seals, names)
		lines := strings.Split(strings.TrimSuffix(names, "\n"), "\n")
		if len(lines) > 512 {
			return out, errors.New("snapshot count exceeds limit")
		}
		for _, name := range lines {
			if name == "" {
				continue
			}
			if len(name) > 256 || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\x00\r\n") || strings.HasPrefix(name, "-") {
				return out, errors.New("snapshot name requires unsupported quoting")
			}
			raw, e := read("snapshot-dumpxml", id, name)
			if e != nil {
				return out, e
			}
			if e = addAncillary(raw); e != nil {
				return out, e
			}
			refs, e := snapshotReferences(raw, id, name)
			if e != nil {
				return out, e
			}
			out.refs = append(out.refs, refs...)
			seals = append(seals, model.Revision(raw))
		}
		if len(out.refs) > 4096 {
			return out, errors.New("storage reference limit exceeded")
		}
	}
	refs, seal, e := readNativeCatalogues(root)
	if e != nil {
		return out, e
	}
	out.refs = append(out.refs, refs...)
	if len(out.refs) > 4096 {
		return out, errors.New("storage reference limit exceeded")
	}
	seals = append(seals, seal)
	out.seal = model.Revision(seals...)
	return out, nil
}

type observedFile struct {
	path      string
	info      os.FileInfo
	mount     storage.Mount
	metadata  bool
	ancillary bool
}
type resolvedImage struct {
	format  string
	backing []imageReference
}
type referenceResolver struct {
	protected     map[string]os.FileInfo
	c             *Client
	ctx           context.Context
	candidate     string
	candidateInfo os.FileInfo
	mounts        []storage.Mount
	active        []imageReference
	files         map[string]observedFile
	cache         map[string]resolvedImage
	reads         int
}

// Unraid can stack immutable system layers at the same mountpoint. For a
// read-only firmware dependency outside /mnt, the open descriptor identifies
// the visible mount. Pool writes and disk-chain checks retain their stricter rules.
func dependencyMount(path string, info os.FileInfo, mounts []storage.Mount, ancillary bool) (storage.Mount, error) {
	m, err := storage.Match(path, mounts)
	if err == nil || !ancillary || storage.Within(path, "/mnt") {
		return m, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return m, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return m, errors.New("firmware file identity changed")
	}
	fd, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", f.Fd()))
	if err != nil {
		return m, err
	}
	for _, line := range strings.Split(string(fd), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "mnt_id:" {
			continue
		}
		for _, mount := range mounts {
			if mount.ID == fields[1] && storage.Within(path, mount.Path) {
				return mount, nil
			}
		}
	}
	return m, errors.New("visible firmware mount is unknown")
}

func (r *referenceResolver) file(path string, ancillary bool, directory bool) (observedFile, error) {
	if err := referencePath(path); err != nil {
		return observedFile{}, err
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil {
		return observedFile{}, errors.New("a referenced storage file is unavailable")
	}
	info, e := os.Stat(real)
	if e != nil || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return observedFile{}, errors.New("a storage reference is not an available regular file")
	}
	m, e := dependencyMount(real, info, r.mounts, ancillary)
	if e != nil {
		return observedFile{}, e
	}
	f := observedFile{path: real, info: info, mount: m, ancillary: ancillary}
	if old, ok := r.files[path]; ok {
		if old.path != real || !os.SameFile(old.info, info) || (old.metadata && (old.info.Size() != info.Size() || !old.info.ModTime().Equal(info.ModTime()))) {
			return f, errors.New("referenced image changed during ownership inspection")
		}
		return old, nil
	}
	if len(r.files) >= 4096 {
		return f, errors.New("storage file identity limit exceeded")
	}
	r.files[path] = f
	return f, nil
}
func (r *referenceResolver) same(a, b string) bool {
	if sameManagedPath(a, b, r.mounts) {
		return true
	}
	x, e := os.Stat(a)
	if e != nil {
		return false
	}
	y, e := os.Stat(b)
	return e == nil && os.SameFile(x, y)
}
func (r *referenceResolver) walk(ref imageReference, exempt bool, stack map[string]bool) error {
	if e := r.ctx.Err(); e != nil {
		return e
	}
	directory := ref.Format == "tpm-directory"
	f, e := r.file(ref.Path, ref.Format == "ancillary" || directory, directory)
	if e != nil {
		return e
	}
	if !exempt && (backupSamePath(r.candidate, f.path, r.mounts) || os.SameFile(r.candidateInfo, f.info)) {
		return errors.New("the image is referenced by another disk or recovery point")
	}
	for path, info := range r.protected {
		if backupSamePath(path, f.path, r.mounts) || os.SameFile(info, f.info) {
			return errors.New("a VM or snapshot references a backup artifact")
		}
	}
	if directory {
		// swtpm reads and writes files inside this dependency. Protect each inode,
		// including links to a candidate artifact, and recheck the directory.
		d, err := os.Open(f.path)
		if err != nil {
			return err
		}
		children, err := d.ReadDir(3)
		d.Close()
		if err != nil && err != io.EOF {
			return err
		}
		if len(children) == 0 || len(children) > 2 {
			return errors.New("unknown software TPM storage layout")
		}
		permanent := false
		for _, entry := range children {
			if !entry.Type().IsRegular() || (entry.Name() != TPMPermanent && entry.Name() != ".lock") {
				return errors.New("unknown software TPM state entry")
			}
			if entry.Name() == TPMPermanent {
				permanent = true
			}
			if err := r.walk(imageReference{Path: filepath.Join(f.path, entry.Name()), Format: "ancillary"}, false, stack); err != nil {
				return err
			}
		}
		if !permanent {
			return errors.New("software TPM state unavailable")
		}
		f.metadata = true
		r.files[ref.Path] = f
		return nil
	}
	if ref.Format == "direct" || ref.Format == "ancillary" {
		return nil
	}
	if len(stack) >= 64 || stack[f.path] {
		return errors.New("storage chain is cyclic or exceeds limit")
	}
	stack[f.path] = true
	defer delete(stack, f.path)
	// Each active reference contributes its own chain, even when another domain
	// opens the same top file with a different observed chain.
	if ref.Active {
		if len(ref.Layers) > 0 {
			layer := ref.Layers[0]
			layer.Layers = ref.Layers[1:]
			return r.walk(layer, false, stack)
		}
		return nil
	}
	// Active XML is authoritative for every open layer. Never open one with qemu-img.
	for _, active := range r.active {
		if r.same(f.path, active.Path) {
			if ref.Format != "" && ref.Format != active.Format {
				return errors.New("active and recorded disk formats disagree")
			}
			if len(active.Layers) > 0 {
				if e = r.walk(active.Layers[0], false, stack); e != nil {
					return e
				}
			}
			return nil
		}
	}
	if ref.Format == "raw" {
		return nil
	} // A domain's explicit RAW driver has no backing chain.
	image, ok := r.cache[f.path]
	if !ok {
		r.reads++
		if r.reads > 256 {
			return errors.New("offline image inspection limit exceeded")
		}
		raw, e := r.c.Runner.Run(r.ctx, "qemu-img", "info", "--output=json", f.path)
		if e != nil {
			return errors.New("offline image metadata could not be inspected without overriding locks")
		}
		image, e = parseReferencedImage(raw, f.path)
		if e != nil {
			return e
		}
		f.metadata = true
		r.files[ref.Path] = f
		r.cache[f.path] = image
		if _, e = r.file(ref.Path, ref.Format == "ancillary", false); e != nil {
			return e
		}
	}
	if ref.Format != "" && ref.Format != image.format {
		return errors.New("recorded and detected image formats disagree")
	}
	for _, layer := range image.backing {
		if e = r.walk(layer, false, stack); e != nil {
			return e
		}
	}
	return nil
}
func parseReferencedImage(raw []byte, path string) (resolvedImage, error) {
	var x struct {
		Format        string            `json:"format"`
		Size          int64             `json:"virtual-size"`
		Backing       string            `json:"backing-filename"`
		Full          string            `json:"full-backing-filename"`
		BackingFormat string            `json:"backing-filename-format"`
		Encrypted     bool              `json:"encrypted"`
		Dirty         bool              `json:"dirty-flag"`
		Snapshots     []json.RawMessage `json:"snapshots"`
		Specific      struct {
			Type string                     `json:"type"`
			Data map[string]json.RawMessage `json:"data"`
		} `json:"format-specific"`
	}
	if len(raw) > 2<<20 || json.Unmarshal(raw, &x) != nil || x.Size <= 0 || (x.Format != "raw" && x.Format != "qcow2") || x.Encrypted || x.Dirty {
		return resolvedImage{}, errors.New("referenced image metadata is unsupported")
	}
	if len(x.Snapshots) > 0 {
		return resolvedImage{}, internalSnapshotConflict(path, x.Snapshots)
	}
	if x.Format == "qcow2" && x.Specific.Type != "qcow2" {
		return resolvedImage{}, errors.New("QCOW2 reference metadata is incomplete")
	}
	for _, k := range []string{"data-file", "encrypt", "bitmaps"} {
		if _, ok := x.Specific.Data[k]; ok {
			return resolvedImage{}, errors.New("referenced image has unsupported dependencies")
		}
	}
	if v, ok := x.Specific.Data["corrupt"]; ok && string(v) != "false" {
		return resolvedImage{}, errors.New("referenced image is corrupt")
	}
	out := resolvedImage{format: x.Format}
	if x.Backing == "" {
		if x.Full != "" || x.BackingFormat != "" {
			return out, errors.New("incomplete backing reference")
		}
		return out, nil
	}
	if x.Format != "qcow2" || (x.BackingFormat != "" && x.BackingFormat != "raw" && x.BackingFormat != "qcow2") {
		return out, errors.New("unsupported backing format")
	}
	// Relative filenames resolve against this image, never the daemon working directory.
	backing := x.Backing
	if !filepath.IsAbs(backing) {
		if strings.Contains(backing, ":") {
			return out, errors.New("backing protocols are unsupported")
		}
		backing = filepath.Join(filepath.Dir(path), backing)
	}
	if referencePath(backing) != nil {
		return out, errors.New("invalid backing path")
	}
	if x.Full != "" && filepath.Clean(x.Full) != backing {
		return out, errors.New("backing path descriptions disagree")
	}
	out.backing = []imageReference{{Path: backing, Format: x.BackingFormat}}
	return out, nil
}
func (c *Client) diskOwnership(ctx context.Context, ch model.Change) error {
	return c.checkGraph(ctx, ch, nil, 0, nil)
}
func (c *Client) UnreferencedBackupFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 || len(paths) > 259 {
		return errors.New("invalid retention file inventory")
	}
	protected := map[string]os.FileInfo{}
	for _, path := range paths {
		if e := referencePath(path); e != nil {
			return e
		}
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		protected[path] = st
	}
	return c.checkGraph(ctx, model.Change{Value: paths[0]}, protected, 0, nil)
}
func (c *Client) checkGraph(ctx context.Context, ch model.Change, protected map[string]os.FileInfo, additionalRefs int, allow func(imageReference) bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	env := c.referenceEnvironment()
	mounts, e := env.mounts()
	if e != nil {
		return e
	}
	snapshot, e := c.captureOwnership(ctx, env.catalogue, protected != nil, ch.Kind)
	if e != nil {
		return e
	}
	if len(snapshot.refs)+additionalRefs > 4096 {
		return errors.New("new snapshot would exceed host storage reference limit")
	}
	st, e := os.Stat(ch.Value)
	if e != nil && !(ch.Kind == "disk.create" && os.IsNotExist(e)) {
		return e
	}
	r := referenceResolver{protected: protected, c: c, ctx: ctx, candidate: ch.Value, candidateInfo: st, mounts: mounts, files: map[string]observedFile{}, cache: map[string]resolvedImage{}}
	if ch.Kind == "disk.grow" || diskDeviceChange(ch) {
		var names []string
		for _, ref := range snapshot.refs {
			if ref.CatalogueEntry != "" && r.same(ref.Path, ch.Value) {
				names = appendUnique(names, boundedSnapshotText(ref.CatalogueEntry, 256))
			}
		}
		if len(names) > 0 {
			sort.Strings(names)
			return &snapshotFileConflict{ch.Value, names}
		}
	}
	for _, ref := range snapshot.refs {
		if ref.Active {
			r.active = append(r.active, ref)
			for i, layer := range ref.Layers {
				layer.Layers = ref.Layers[i+1:]
				r.active = append(r.active, layer)
			}
		}
	}
	for _, ref := range snapshot.refs {
		if allow != nil && allow(ref) {
			continue
		}
		exempt := strings.EqualFold(ref.Owner, ch.VMID) && ref.Target == ch.Target && ref.Path == ch.Value && ref.Format == ch.Format
		if e = r.walk(ref, exempt, map[string]bool{}); e != nil {
			return e
		}
	}
	after, e := c.captureOwnership(ctx, env.catalogue, protected != nil, ch.Kind)
	if e != nil {
		return e
	}
	if snapshot.seal != after.seal {
		return errors.New("VM or snapshot ownership changed during inspection")
	}
	afterMounts, e := env.mounts()
	if e != nil {
		return e
	}
	for path, old := range r.files {
		now, e := os.Stat(path)
		if e != nil || !os.SameFile(old.info, now) {
			return errors.New("referenced storage file identity changed")
		}
		real, e := filepath.EvalSymlinks(path)
		if e != nil || real != old.path {
			return errors.New("referenced path changed")
		}
		mount, e := dependencyMount(real, now, afterMounts, old.ancillary)
		if e != nil || mount != old.mount {
			return errors.New("referenced storage mount changed")
		}
		if old.metadata && (old.info.Size() != now.Size() || !old.info.ModTime().Equal(now.ModTime())) {
			return errors.New("offline image changed during inspection")
		}
	}
	return nil
}
