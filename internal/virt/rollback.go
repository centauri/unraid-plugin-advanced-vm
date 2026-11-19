// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

// Read sensitive values only into process memory so redefining the VM preserves
// passwords and native metadata. Journal entries contain hashes and disk identities.
func (c *Client) StoppedSavedXML(ctx context.Context, id string) (string, error) {
	state, e := c.Call(ctx, "--readonly", "domstate", id)
	if e != nil {
		return "", e
	}
	if strings.TrimSpace(string(state)) != "shut off" {
		return "", errors.New("the VM must be fully shut down")
	}
	if e = c.NoManagedSave(ctx, id); e != nil {
		return "", e
	}
	raw, e := c.Call(ctx, "dumpxml", id, "--inactive", "--security-info")
	if e != nil {
		return "", e
	}
	x, _, e := Parse(string(raw))
	if e != nil || x.UUID != id {
		return "", errors.New("stopped domain identity unavailable")
	}
	return string(raw), nil
}
func (c *Client) StoppedXML(ctx context.Context, id string) (string, error) {
	raw, e := c.StoppedSavedXML(ctx, id)
	if e != nil {
		return "", e
	}
	_, d, e := Parse(raw)
	if e != nil {
		return "", e
	}
	if d.TPM || d.HostDevices != 0 {
		return "", errors.New("TPM state and passthrough devices cannot be restored from a disk-only checkpoint")
	}
	if _, e = retirementDependencies(string(raw)); e != nil {
		return "", e
	}
	return string(raw), nil
}

// Backing XML may override the logical image (for example with slices).
// Accept only the ordinary managed file chain before interpreting its paths.
type rollbackNode struct {
	XMLName  xml.Name
	Attr     []xml.Attr     `xml:",any,attr"`
	Text     string         `xml:",chardata"`
	Children []rollbackNode `xml:",any"`
}

func (n rollbackNode) hasAttribute(key, value string) bool {
	return len(n.Attr) == 1 && n.Attr[0].Name == (xml.Name{Local: key}) && n.Attr[0].Value == value
}
func (n rollbackNode) checkLayers(layers []checkpointLayer) bool {
	if n.XMLName != (xml.Name{Local: "backingStore"}) || strings.TrimSpace(n.Text) != "" {
		return false
	}
	if len(layers) == 0 {
		return len(n.Attr) == 0 && len(n.Children) == 0
	}
	if !n.hasAttribute("type", "file") {
		return false
	}
	var format, source, backing bool
	for _, child := range n.Children {
		switch child.XMLName {
		case xml.Name{Local: "source"}:
			if source || !child.hasAttribute("file", layers[0].path) {
				return false
			}
			source = true
		case xml.Name{Local: "format"}:
			if format || !child.hasAttribute("type", layers[0].format) {
				return false
			}
			format = true
		case xml.Name{Local: "backingStore"}:
			if backing || !child.checkLayers(layers[1:]) {
				return false
			}
			backing = true
			continue
		default:
			return false
		}
		if len(child.Children) != 0 || strings.TrimSpace(child.Text) != "" {
			return false
		}
	}
	return source && format && (backing || len(layers) == 1)
}

// Observe the exact stored ancestry and the content-sensitive file identities.
// QEMU image inspection follows the host reference check and uses normal image locks.
func (c *Client) OfflineCheckpoint(ctx context.Context, layout, catalogue CheckpointChain, seal string, adding bool) (BackupCapture, error) {
	var out BackupCapture
	if len(layout) == 0 {
		return out, errors.New("no managed snapshot chain")
	}
	root := layout[0]
	raw, e := c.StoppedXML(ctx, root.UUID)
	if e != nil {
		return out, e
	}
	x, _, e := Parse(raw)
	if e != nil || x.Name != root.VM {
		return out, errors.New("snapshot VM name changed")
	}
	if _, e = domainReferences(raw, root.UUID, false); e != nil {
		return out, e
	}
	if len(x.Devices.Disks) < len(root.Disks) {
		return out, errors.New("saved disk membership changed")
	}
	disks := map[string]string{}
	for _, d := range x.Devices.Disks {
		if d.Device == "cdrom" && d.ReadOnly != nil {
			continue
		}
		if d.Device != "disk" || d.Type != "file" || d.Driver.Type != "qcow2" || d.ReadOnly != nil || d.Shareable != nil {
			return out, errors.New("unsupported saved storage for snapshot restore")
		}
		disks[d.Target.Dev] = d.Source.File
	}
	if len(disks) != len(root.Disks) {
		return out, errors.New("saved disk count changed")
	}
	last := layout[len(layout)-1]
	layouts := make([]CheckpointChain, len(root.Disks))
	for i, d := range last.Disks {
		layouts[i] = layout
		if disks[d.Target] != d.Overlay {
			return out, errors.New("saved disk head differs from checkpoint ownership")
		}
	}
	var saved struct {
		Disks []struct {
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
			Backing []rollbackNode `xml:"backingStore"`
		} `xml:"devices>disk"`
	}
	if e = xml.Unmarshal([]byte(raw), &saved); e != nil {
		return out, e
	}
	for i, d := range root.Disks {
		for _, sd := range saved.Disks {
			if sd.Target.Dev != d.Target || len(sd.Backing) == 0 {
				continue
			}
			if len(sd.Backing) != 1 || !sd.Backing[0].checkLayers(layout.layers(i, d)[1:]) {
				return out, errors.New("explicit saved ancestry differs from the managed point or contains unsupported storage options")
			}
		}
	}
	if e = c.exclusiveCheckpointFiles(ctx, root, layouts, catalogue, seal, adding, false); e != nil {
		return out, e
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return out, e
	}
	parts := []string{raw}
	for i, d := range root.Disks {
		layers := layout.layers(i, d)
		for n, l := range layers {
			identity, e := imageFileIdentity(l.path)
			if e != nil || identity != l.id {
				return out, errors.New("checkpoint layer identity changed")
			}
			before, e := backupFile(l.path, "disk", mounts)
			if e != nil {
				return out, e
			}
			info, e := c.Runner.Run(ctx, "qemu-img", "info", "-f", l.format, "--output=json", l.path)
			if e != nil {
				return out, e
			}
			parsed, e := parseReferencedImage(info, l.path)
			var size struct {
				Bytes int64 `json:"virtual-size"`
			}
			if e != nil || json.Unmarshal(info, &size) != nil || size.Bytes != d.Bytes || parsed.format != l.format {
				return out, errors.New("offline layer format or capacity differs from the checkpoint")
			}
			if n+1 == len(layers) {
				if len(parsed.backing) != 0 {
					return out, errors.New("unexpected external backing file")
				}
			} else if len(parsed.backing) != 1 || parsed.backing[0].Path != layers[n+1].path || parsed.backing[0].Format != layers[n+1].format {
				return out, errors.New("offline backing chain differs from the checkpoint")
			}
			after, e := backupFile(l.path, "disk", mounts)
			if e != nil || after.Identity != before.Identity {
				return out, errors.New("offline source changed while reading its chain")
			}
			out.Files = append(out.Files, before)
			parts = append(parts, before.Identity)
		}
		head := last.Disks[i]
		out.Disks = append(out.Disks, BackupDisk{Target: d.Target, Path: head.Overlay, Format: "qcow2", Bytes: d.Bytes})
	}
	// All XML disk references, including mounted optical media, were examined by
	// the graph check. The mutation only replaces writable disk source leaves.
	after, e := c.StoppedXML(ctx, root.UUID)
	if e != nil || after != raw {
		return out, errors.New("domain changed during offline inspection")
	}
	out.XML = raw
	out.VMID = root.UUID
	out.Name = root.VM
	out.Revision = model.Revision(parts...)
	return out, nil
}

// Process a freshly dumped definition. Replacing only tested source leaves
// avoids decoding and reserializing native metadata and XML namespaces.
func RollbackDefinition(raw string, point Checkpoint, generation string) (string, error) {
	if e := point.Validate(); e != nil {
		return "", e
	}
	x, _, e := Parse(raw)
	if e != nil || x.UUID != point.UUID || x.Name != point.VM || !ValidUUID(generation) {
		return "", errors.New("invalid rollback domain identity")
	}
	files := map[string]CheckpointDisk{}
	for _, d := range point.Disks {
		files[d.Target] = d
	}
	result, e := editElements(raw, map[string]func(string, xml.StartElement) (string, error){
		"domain/genid": func(_ string, n xml.StartElement) (string, error) { return leafXML(n, generation, nil, nil) },
		"domain/devices/disk": func(disk string, _ xml.StartElement) (string, error) {
			var d struct {
				Device string `xml:"device,attr"`
				Target struct {
					Dev string `xml:"dev,attr"`
				} `xml:"target"`
				Source struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
				Backing *struct{} `xml:"backingStore"`
			}
			if e := xml.Unmarshal([]byte(disk), &d); e != nil {
				return "", e
			}
			if d.Device == "cdrom" {
				return disk, nil
			}
			entry, ok := files[d.Target.Dev]
			shape, e := editElements(disk, map[string]func(string, xml.StartElement) (string, error){"disk/backingStore": func(string, xml.StartElement) (string, error) { return "", nil }})
			if e != nil || !ok || d.Device != "disk" || !backupDiskShape(shape) || !simpleDiskXML(disk) || d.Source.File != entry.Base {
				return "", errors.New("unsupported disk XML or changed source for rollback")
			}
			delete(files, d.Target.Dev)
			return editElements(disk, map[string]func(string, xml.StartElement) (string, error){
				"disk/backingStore": func(old string, _ xml.StartElement) (string, error) {
					var path bytes.Buffer
					if e := xml.EscapeText(&path, []byte(entry.Base)); e != nil {
						return "", e
					}
					return "<backingStore type='file'><format type='qcow2'/><source file='" + path.String() + "'/>" + old + "</backingStore>", nil
				},
				"disk/source": func(_ string, n xml.StartElement) (string, error) {
					return leafXML(n, "", map[string]string{"file": entry.Overlay}, nil)
				}})
		}})
	if e != nil {
		return "", e
	}
	if len(files) != 0 {
		return "", errors.New("incomplete rollback definition")
	}
	return result, nil
}

// Compare the entire secure definition. Inside disk elements libvirt may
// normalize attribute quoting, empty tags and indentation.
func RollbackXMLRevision(raw string) (string, error) {
	normalized, e := editElements(raw, map[string]func(string, xml.StartElement) (string, error){
		"domain/devices/disk": func(value string, _ xml.StartElement) (string, error) {
			decoder := xml.NewDecoder(strings.NewReader(value))
			var tokens []string
			for {
				tok, e := decoder.RawToken()
				if e == io.EOF {
					break
				}
				if e != nil {
					return "", e
				}
				if chars, ok := tok.(xml.CharData); ok && strings.TrimSpace(string(chars)) == "" {
					continue
				}
				b, e := json.Marshal(tok)
				if e != nil {
					return "", e
				}
				tokens = append(tokens, fmt.Sprintf("%T %s", tok, b))
			}
			return model.Revision(tokens...), nil
		}})
	if e != nil {
		return "", e
	}
	return model.Revision(normalized), nil
}
func (c *Client) DefineRollback(ctx context.Context, id, oldXML, newXML string) error {
	current, e := c.StoppedXML(ctx, id)
	if e != nil || current != oldXML {
		return errors.New("saved definition drifted before rollback")
	}
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("validated domain input unavailable")
	}
	_, e = runner.RunInput(ctx, "virsh", []byte(newXML), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate")
	return e
}

// A new, exclusive descriptor is the only writable qemu-img target. The old
// active head becomes the backing of the recovery overlay and stays intact.
func PrepareRollbackDisk(ctx context.Context, point, selected CheckpointDisk, guard func() error) error {
	if point.Target != selected.Target || point.Bytes != selected.Bytes || point.Format != "qcow2" {
		return errors.New("rollback disk mapping changed")
	}
	if e := guard(); e != nil {
		return e
	}
	parent := filepath.Dir(point.Overlay)
	dir, e := os.OpenRoot(parent)
	if e != nil {
		return e
	}
	defer dir.Close()
	checkDir := func() error {
		base, e := dir.Stat(".")
		if e != nil {
			return e
		}
		visible, e := os.Stat(parent)
		if e != nil || !os.SameFile(visible, base) {
			return errors.New("rollback disk directory changed")
		}
		id, e := imageFileIdentity(point.Base)
		if e != nil || id != point.BaseID {
			return errors.New("rollback source mount or identity changed")
		}
		return nil
	}
	if e = checkDir(); e != nil {
		return e
	}
	name := filepath.Base(point.Overlay)
	f, e := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	check := func() error {
		if e := checkDir(); e != nil {
			return e
		}
		st, e := f.Stat()
		if e != nil {
			return e
		}
		now, e := dir.Lstat(name)
		if e != nil || !os.SameFile(st, now) {
			return errors.New("rollback staging file replaced")
		}
		return nil
	}
	run := func(op string, args ...string) error {
		if e := check(); e != nil {
			return e
		}
		cmd := exec.CommandContext(ctx, "/usr/bin/qemu-img", append([]string{op}, args...)...)
		cmd.ExtraFiles = []*os.File{f}
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
		out := &bounded{limit: 16 << 10}
		cmd.Stdout = out
		cmd.Stderr = out
		if err := cmd.Run(); err != nil || out.overflow {
			return fmt.Errorf("rollback image %s failed for disk %s", op, point.Target)
		}
		return check()
	}
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	const fd = "/proc/self/fd/3"
	if e = run("create", "-q", "-f", "qcow2", "-F", selected.Format, "-b", selected.Base, fd); e != nil {
		return e
	}
	if e = guard(); e != nil {
		return e
	}
	if e = run("rebase", "-q", "-f", "qcow2", "-F", point.Format, "-b", point.Base, fd); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	d, e := dir.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func (c *Client) rollbackVersions(point Checkpoint) ([]string, error) {
	mounts, e := storage.SystemMounts()
	if e != nil {
		return nil, e
	}
	versions := make([]string, 0, len(point.Disks))
	for _, d := range point.Disks {
		id, e := imageFileIdentity(d.Overlay)
		if e != nil || id != d.OverlayID {
			return nil, errors.New("staged rollback disk identity changed")
		}
		f, e := backupFile(d.Overlay, "disk", mounts)
		if e != nil {
			return nil, e
		}
		versions = append(versions, f.Identity)
	}
	return versions, nil
}
func (c *Client) CheckRollbackVersions(point Checkpoint, expected []string) error {
	observed, e := c.rollbackVersions(point)
	if e != nil {
		return e
	}
	if !slices.Equal(observed, expected) {
		return errors.New("verified rollback disk changed")
	}
	return nil
}
func (c *Client) VerifyRollbackDisks(ctx context.Context, point, selected Checkpoint) ([]string, error) {
	versions, e := c.rollbackVersions(point)
	if e != nil {
		return nil, e
	}
	for i, d := range point.Disks {
		if _, e = c.StoppedXML(ctx, point.UUID); e != nil {
			return nil, e
		}
		raw, e := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", "-f", "qcow2", d.Overlay)
		if e != nil {
			return nil, e
		}
		actual, e := parseReferencedImage(raw, d.Overlay)
		if e != nil || len(actual.backing) != 1 || actual.backing[0].Path != d.Base || actual.backing[0].Format != d.Format {
			return nil, errors.New("staged rollback disk has the wrong backing")
		}
		s := selected.Disks[i]
		if _, e = (ExecRunner{Timeout: 24 * time.Hour}).Run(ctx, "qemu-img", "compare", "-q", "-f", "qcow2", "-F", s.Format, d.Overlay, s.Base); e != nil {
			return nil, errors.New("staged disk differs from selected snapshot")
		}
	}
	return versions, c.CheckRollbackVersions(point, versions)
}
