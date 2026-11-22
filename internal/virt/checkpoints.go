// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type CheckpointDisk struct {
	Target, Base, Format, Overlay, BaseID, OverlayID string
	Bytes                                            int64
}
type Checkpoint struct {
	Version                         int
	ID, UUID, VM, Name, Description string
	Created                         int64
	Disks                           []CheckpointDisk
}

// MatchesSnapshot ties a timeline observation to the exact journalled checkpoint.
func (s Checkpoint) MatchesSnapshot(row model.Snapshot) bool {
	if row.Source != "native" || !row.Recognized || row.Name != s.Name || row.Created == nil || row.Created.Unix() != s.Created || len(s.Disks) == 0 {
		return false
	}
	overlays := make(map[string]string, len(s.Disks))
	for _, f := range row.Files {
		if f.Role == "overlay" {
			if _, duplicate := overlays[f.Target]; duplicate {
				return false
			}
			overlays[f.Target] = f.Path
		}
	}
	if len(overlays) != len(s.Disks) {
		return false
	}
	for _, d := range s.Disks {
		if overlays[d.Target] != d.Overlay {
			return false
		}
	}
	return true
}

var checkpointName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,47}$`)

var checkpointToken = regexp.MustCompile(`^[a-f0-9]{32}$`)
var checkpointVM = regexp.MustCompile(`^[a-zA-Z0-9 _.-]+$`)

func NewCheckpoint(source BackupCapture, id, name, description string) (Checkpoint, error) {
	s := Checkpoint{Version: 1, ID: id, UUID: source.VMID, VM: source.Name, Name: name, Description: description, Created: time.Now().Unix()}
	if !checkpointToken.MatchString(id) || !checkpointName.MatchString(name) || len(description) > 256 || strings.ContainsAny(description, "\x00\r\n<>&\"'") || !checkpointVM.MatchString(source.Name) || source.Name == "." || source.Name == ".." {
		return s, errors.New("unsupported snapshot or VM name")
	}
	for _, d := range source.Disks {
		base := d.Path
		if strings.ContainsAny(base, "'\"\n\r`$") {
			return s, errors.New("disk path is incompatible with the native snapshot catalogue")
		}
		ident, err := imageFileIdentity(base)
		if err != nil {
			return s, err
		}
		overlay := filepath.Join(filepath.Dir(base), "avm-"+id+"-"+d.Target+"."+name+"qcow2")
		s.Disks = append(s.Disks, CheckpointDisk{Target: d.Target, Base: base, Format: d.Format, Overlay: overlay, BaseID: ident, Bytes: d.Bytes})
	}
	return s, nil
}

// Validate both disk maps. Only a single directly observed overlay over its
// original independent base can be committed by this release.
func (c *Client) CheckDiskMap(ctx context.Context, s Checkpoint, d CheckpointDisk, over bool) error {
	a, raw, e := c.deviceDefinition(ctx, s.UUID, "live")
	if e != nil {
		return e
	}
	var jobs struct {
		Disks []struct {
			Mirror *struct{} `xml:"mirror"`
		} `xml:"devices>disk"`
	}
	if xml.Unmarshal([]byte(raw), &jobs) != nil {
		return errors.New("active block job inventory is unreadable")
	}
	for _, disk := range jobs.Disks {
		if disk.Mirror != nil {
			return errors.New("a block mirror is active")
		}
	}
	b, _, e := c.deviceDefinition(ctx, s.UUID, "config")
	if e != nil {
		return e
	}
	top, format := d.Base, d.Format
	if over {
		top, format = d.Overlay, "qcow2"
	}
	for _, def := range []model.Definition{a, b} {
		actual, e := findDisk(def, d.Target)
		if e != nil || actual.Source != top || actual.Format != format || actual.ReadOnly {
			return errors.New("active or saved snapshot disk mapping changed")
		}
	}
	active, _ := findDisk(a, d.Target)
	if !active.ChainKnown || over && (len(active.BackingFiles) != 1 || active.BackingFiles[0] != d.Base) || !over && len(active.BackingFiles) != 0 {
		return errors.New("snapshot needs a single exclusive base and the reviewed chain")
	}
	ident, e := imageFileIdentity(d.Base)
	if e != nil || ident != d.BaseID {
		return errors.New("snapshot base file or mount changed")
	}
	if over && d.OverlayID != "" {
		ident, e = imageFileIdentity(d.Overlay)
		if e != nil || ident != d.OverlayID {
			return errors.New("managed overlay file or mount changed")
		}
	}
	return nil
}
func (c *Client) CreateCheckpoint(ctx context.Context, s Checkpoint, quiesce bool) error {
	type disk struct {
		Name   string `xml:"name,attr"`
		Policy string `xml:"snapshot,attr"`
		Type   string `xml:"type,attr,omitempty"`
		Source *struct {
			File string `xml:"file,attr"`
		} `xml:"source,omitempty"`
		Driver *struct {
			Type string `xml:"type,attr"`
		} `xml:"driver,omitempty"`
	}
	var x struct {
		XMLName     xml.Name `xml:"domainsnapshot"`
		Name        string   `xml:"name"`
		Description string   `xml:"description"`
		Disks       []disk   `xml:"disks>disk"`
	}
	x.Name = s.Name
	x.Description = s.Description
	v, e := c.VM(ctx, s.UUID)
	if e != nil {
		return e
	}
	if v.Active == nil || len(v.Active.Disks) != len(s.Disks) {
		return errors.New("snapshot disk count changed")
	}
	for _, d := range s.Disks {
		if _, e = os.Lstat(d.Overlay); !os.IsNotExist(e) {
			return errors.New("snapshot overlay path already exists or is inaccessible")
		}
		x.Disks = append(x.Disks, disk{d.Target, "external", "file", &struct {
			File string `xml:"file,attr"`
		}{d.Overlay}, &struct {
			Type string `xml:"type,attr"`
		}{"qcow2"}})
	}
	for _, opt := range v.Active.Optical {
		x.Disks = append(x.Disks, disk{Name: opt.Target, Policy: "no"})
	}
	args := []string{"snapshot-create", s.UUID, "/dev/stdin", "--disk-only", "--atomic", "--no-metadata"}
	if quiesce {
		args = append(args, "--quiesce")
	}
	return c.inputXML(ctx, x, args...)
}
func (d *CheckpointDisk) PinOverlay() error {
	key, e := imageFileIdentity(d.Overlay)
	if e == nil {
		d.OverlayID = key
	}
	return e
}
func (c *Client) CommitCheckpoint(ctx context.Context, s Checkpoint, d CheckpointDisk) error {
	_, e := c.Call(ctx, "blockcommit", s.UUID, d.Target, "--active", "--shallow", "--top", d.Overlay, "--base", d.Base)
	return e
}
func (c *Client) mirror(ctx context.Context, s Checkpoint, d CheckpointDisk) (bool, error) {
	_, raw, e := c.deviceDefinition(ctx, s.UUID, "live")
	if e != nil {
		return false, e
	}
	var x struct {
		Disks []struct {
			Source struct {
				File string `xml:"file,attr"`
			} `xml:"source"`
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
			Mirror *struct {
				Job    string `xml:"job,attr"`
				Ready  string `xml:"ready,attr"`
				Source struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
			} `xml:"mirror"`
		} `xml:"devices>disk"`
	}
	if xml.Unmarshal([]byte(raw), &x) != nil {
		return false, errors.New("unreadable block job")
	}
	for _, disk := range x.Disks {
		if disk.Target.Dev == d.Target && disk.Source.File == d.Overlay && disk.Mirror != nil && disk.Mirror.Job == "active-commit" && disk.Mirror.Source.File == d.Base {
			return disk.Mirror.Ready == "yes", nil
		}
	}
	return false, errors.New("reviewed active commit is no longer present")
}
func (c *Client) PivotCheckpoint(ctx context.Context, s Checkpoint, d CheckpointDisk, guard func() error) error {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		if e := guard(); e != nil {
			return e
		}
		ok, e := c.mirror(ctx, s, d)
		if e != nil {
			return e
		}
		if ok {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	_, e := c.Call(ctx, "blockjob", s.UUID, d.Target, "--pivot")
	return e
}
func (c *Client) RemoveOverlay(ctx context.Context, d CheckpointDisk) error {
	if e := c.UnreferencedBackupFiles(ctx, []string{d.Overlay}); e != nil {
		return e
	}
	dir := filepath.Dir(d.Overlay)
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	key, e := imageFileIdentity(d.Overlay)
	if e != nil || d.OverlayID == "" || key != d.OverlayID {
		return errors.New("retired overlay identity changed")
	}
	st, e := root.Lstat(filepath.Base(d.Overlay))
	if e != nil {
		return e
	}
	now, e := os.Lstat(d.Overlay)
	if e != nil || !os.SameFile(st, now) {
		return errors.New("overlay directory changed")
	}
	if e = root.Remove(filepath.Base(d.Overlay)); e != nil {
		return e
	}
	f, e := root.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func (s Checkpoint) nativeEntry() (json.RawMessage, error) {
	type object = map[string]any
	attrs := func(k, v string) object { return object{"@attributes": map[string]string{k: v}} }
	disks := []object{}
	backing := map[string][]string{}
	for _, d := range s.Disks {
		disks = append(disks, object{"@attributes": map[string]string{"name": d.Target, "type": "file", "snapshot": "external"}, "source": attrs("file", d.Overlay), "driver": attrs("type", "qcow2")})
		backing[d.Target] = []string{d.Overlay, d.Base}
		backing["r"+d.Target] = []string{d.Base, d.Overlay}
	}
	return json.Marshal(object{"name": s.Name, "parent": "Base", "state": "disk-snapshot", "desc": s.Description, "creationtime": fmt.Sprint(s.Created), "method": "QEMU", "memory": attrs("snapshot", "no"), "backing": backing, "primarypath": filepath.Dir(s.Disks[0].Base), "disks": disks})
}
func (c *Client) CatalogueState(s Checkpoint) (string, bool, error) {
	root := c.referenceEnvironment().catalogue
	raw, e := readVMCatalogue(root, s.VM)
	if e != nil {
		return "", false, e
	}
	if _, e = nativeSnapshotReferences(raw); e != nil {
		return "", false, e
	}
	var m map[string]json.RawMessage
	if strings.TrimSpace(string(raw)) != "[]" {
		if e = json.Unmarshal(raw, &m); e != nil {
			return "", false, e
		}
	}
	entry, ok := m[s.Name]
	if ok {
		want, e := s.nativeEntry()
		var a, b any
		if e != nil || json.Unmarshal(entry, &a) != nil || json.Unmarshal(want, &b) != nil {
			return "", false, errors.New("invalid checkpoint entry")
		}
		aa, _ := json.Marshal(a)
		bb, _ := json.Marshal(b)
		if string(aa) != string(bb) {
			return "", false, errors.New("native snapshot name or metadata conflicts")
		}
	}
	return model.Revision(string(raw)), ok, nil
}
func (c *Client) CatalogueStorageIdentity() (string, error) {
	base := c.referenceEnvironment().catalogue
	parentBase := filepath.Dir(base)
	real, e := filepath.EvalSymlinks(parentBase)
	if e != nil || real != parentBase {
		return "", errors.New("native catalogue root unavailable")
	}
	if st, e := os.Lstat(base); e != nil && !os.IsNotExist(e) || e == nil && !st.IsDir() {
		return "", errors.New("invalid native catalogue directory")
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return "", e
	}
	mount, e := storage.Match(base, mounts)
	if e != nil {
		return "", e
	}
	backingKey := ""
	if base == "/etc/libvirt/qemu/snapshotdb" {
		if mount.Path != "/etc/libvirt" || mount.Root != "/" || mount.FS != "btrfs" {
			return "", errors.New("native snapshot catalogue requires the validated libvirt image mount")
		}
		source, e := storage.MountSource(mount)
		if e != nil || !loopDevice.MatchString(source) {
			return "", errors.New("libvirt filesystem has no validated loop device")
		}
		block, e := os.Lstat(source)
		if e != nil || block.Mode()&os.ModeDevice == 0 || block.Mode()&os.ModeCharDevice != 0 {
			return "", errors.New("libvirt device is not a block device")
		}
		file, e := os.ReadFile(filepath.Join("/sys/class/block", filepath.Base(source), "loop/backing_file"))
		if e != nil {
			return "", errors.New("libvirt image backing storage is unavailable")
		}
		path := strings.TrimSpace(string(file))
		if _, e = backupFile(path, "disk", mounts); e != nil {
			return "", errors.New("libvirt image backing storage is not a managed data mount")
		}
		backing, e := os.Stat(path)
		if e != nil {
			return "", e
		}
		real, e := filepath.EvalSymlinks(path)
		if e != nil {
			return "", e
		}
		fm, e := storage.Match(real, mounts)
		if e != nil {
			return "", e
		}
		st := backing.Sys().(*syscall.Stat_t)
		backingKey = model.Revision(source, real, fm.ID, fm.Device, fmt.Sprint(st.Dev, ":", st.Ino))
	} else if _, e = storage.VerifyPool(parentBase, mounts); e != nil {
		return "", e
	}
	parent, e := os.Stat(parentBase)
	if e != nil {
		return "", e
	}
	st := parent.Sys().(*syscall.Stat_t)
	return model.Revision(base, mount.ID, mount.Device, mount.Options, backingKey, fmt.Sprint(st.Dev, ":", st.Ino)), nil
}

var loopDevice = regexp.MustCompile(`^/dev/loop[0-9]+$`)

func (c *Client) CheckCatalogueStorage() error { _, e := c.CatalogueStorageIdentity(); return e }
func (c *Client) SyncChainCatalogue(vm string, before, after CheckpointChain, expected, expectedMount string) error {
	base := c.referenceEnvironment().catalogue
	container, e := os.OpenRoot(filepath.Dir(base))
	if e != nil {
		return e
	}
	defer container.Close()
	verifyMount := func() error {
		observed, e := c.CatalogueStorageIdentity()
		if e != nil {
			return e
		}
		if observed != expectedMount {
			return errors.New("native catalogue mount changed")
		}
		pinned, e := container.Stat(".")
		if e != nil {
			return e
		}
		visible, e := os.Stat(filepath.Dir(base))
		if e != nil || !os.SameFile(pinned, visible) {
			return errors.New("native catalogue parent changed")
		}
		return nil
	}
	if e = verifyMount(); e != nil {
		return e
	}
	leaf := filepath.Base(base)
	if e = container.Mkdir(leaf, 0755); e != nil && !os.IsExist(e) {
		return e
	} else if e == nil {
		dir, e := container.Open(".")
		if e != nil {
			return e
		}
		e = dir.Sync()
		dir.Close()
		if e != nil {
			return e
		}
	}
	next, e := c.CatalogueUpdate(vm, before, after, expected)
	if e != nil {
		return e
	}
	parent, e := container.OpenRoot(leaf)
	if e != nil {
		return e
	}
	defer parent.Close()
	if e = parent.Mkdir(vm, 0755); e != nil && !os.IsExist(e) {
		return e
	}
	dir, e := parent.OpenRoot(vm)
	if e != nil {
		return e
	}
	defer dir.Close()
	name := ".avm-" + model.ID()
	f, e := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer dir.Remove(name)
	_, e = f.Write(next)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	fresh, e := c.ChainCatalogue(vm, before, "")
	if e != nil || fresh != expected {
		return errors.New("native catalogue changed during preparation")
	}
	if e = verifyMount(); e != nil {
		return e
	}
	if e = dir.Rename(name, "snapshots.db"); e != nil {
		return e
	}
	for _, r := range []*os.Root{dir, parent} {
		f, e := r.Open(".")
		if e != nil {
			return e
		}
		e = f.Sync()
		f.Close()
		if e != nil {
			return e
		}
	}
	final, e := c.ChainCatalogue(vm, after, "")
	if e != nil || final != model.Revision(string(next)) {
		return errors.New("native catalogue update not verified")
	}
	return nil
}

func (s Checkpoint) Validate() error {
	if s.Version != 1 || !ValidUUID(s.UUID) || !checkpointToken.MatchString(s.ID) || !checkpointVM.MatchString(s.VM) || s.VM == "." || s.VM == ".." || !checkpointName.MatchString(s.Name) || len(s.Disks) == 0 || len(s.Disks) > 32 || s.Created <= 0 {
		return errors.New("invalid checkpoint identity")
	}
	seen := map[string]bool{}
	for _, d := range s.Disks {
		if !backupTarget.MatchString(d.Target) || !filepath.IsAbs(d.Base) || filepath.Clean(d.Base) != d.Base || d.Format != "raw" && d.Format != "qcow2" || d.BaseID == "" || d.Bytes <= 0 || d.Bytes > 1<<50 || d.Base == d.Overlay || d.Overlay != filepath.Join(filepath.Dir(d.Base), "avm-"+s.ID+"-"+d.Target+"."+s.Name+"qcow2") {
			return errors.New("invalid checkpoint disk record")
		}
		for _, key := range []string{d.Base, d.Overlay, d.Target, d.BaseID} {
			if seen[key] {
				return errors.New("duplicate checkpoint disk mapping")
			}
			seen[key] = true
		}
	}
	return nil
}
func (c *Client) RequireInstance(ctx context.Context, id, instance string) error {
	observed, e := c.liveID(ctx, id)
	if e != nil || observed != instance {
		return errors.New("running VM instance changed")
	}
	return nil
}
func (c *Client) WaitBase(ctx context.Context, s Checkpoint, d CheckpointDisk) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		err := c.CheckDiskMap(ctx, s, d, false)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(200 * time.Millisecond):
		}
	}
}
