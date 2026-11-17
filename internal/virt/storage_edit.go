// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

func StorageEdit(kind string) bool {
	switch kind {
	case "disk.disconnect", "disk.replug", "media.remove", "controller.remove":
		return true
	}
	return false
}

func selectedStorageNode(raw string, ch model.Change) (deviceXML, error) {
	items, e := domainDevices(raw)
	if e != nil {
		return deviceXML{}, e
	}
	var found []deviceXML
	for _, item := range items {
		n := item.node
		if n.XMLName.Space != "" {
			continue
		}
		if ch.Kind == "controller.remove" {
			if n.XMLName.Local == "controller" && n.Type+":"+n.Index == ch.Target {
				found = append(found, item)
			}
		} else if n.XMLName.Local == "disk" && n.Target.Dev == ch.Target {
			found = append(found, item)
		}
	}
	if len(found) != 1 {
		return deviceXML{}, errors.New("The selected attachment is missing or ambiguous.")
	}
	return found[0], nil
}

func removableController(raw string, d model.Definition, key string) error {
	var ctrl *model.StorageController
	for i := range d.Controllers {
		if d.Controllers[i].ID == key {
			ctrl = &d.Controllers[i]
			break
		}
	}
	if ctrl == nil {
		return errors.New("The selected controller is missing.")
	}
	if ctrl.PCI == "" || (ctrl.Bus != "sata" && ctrl.Bus != "scsi") || (ctrl.Bus == "sata" && key == "sata:0" && strings.Contains(d.Machine, "q35")) {
		return errors.New("This controller is built into the machine or uses an unsupported bus.")
	}
	items, e := domainDevices(raw)
	if e != nil {
		return e
	}
	for _, item := range items {
		n := item.node
		if n.Address.Type == "drive" {
			idx := n.Address.Controller
			if idx == "" {
				idx = "0"
			}
			bus := n.Target.Bus
			if n.XMLName.Local == "hostdev" && n.Type == "scsi" {
				bus = "scsi"
			}
			if (bus == "" || bus == ctrl.Bus) && idx == strings.TrimPrefix(key, ctrl.Bus+":") {
				return errors.New("A drive or passthrough device still uses this controller.")
			}
		} else if n.XMLName.Local == "disk" && n.Target.Bus == ctrl.Bus && n.Address.Type == "" {
			return errors.New("A drive has an unresolved controller address.")
		}
	}
	return nil
}

func movedDiskXML(fragment string, d model.Definition, dest string) (string, error) {
	key, pos, ok := strings.Cut(dest, "/")
	if !ok {
		return "", errors.New("Select a destination controller and port.")
	}
	for _, ctrl := range d.Controllers {
		if ctrl.ID != key || (ctrl.Bus != "sata" && ctrl.Bus != "scsi") || !slices.Contains(ctrl.Free, pos) {
			continue
		}
		idx := strings.TrimPrefix(key, ctrl.Bus+":")
		v := strings.Split(pos, ":")
		if len(v) != 3 {
			break
		}
		target, address := 0, 0
		updated, e := editElements(fragment, map[string]elementChange{
			"disk/target": func(s string, n xml.StartElement) (string, error) {
				target++
				return replaceDiskAttribute(s, "bus", ctrl.Bus)
			},
			"disk/address": func(s string, n xml.StartElement) (string, error) {
				address++
				return leafXML(n, "", map[string]string{"controller": idx, "bus": v[0], "target": v[1], "unit": v[2]}, nil)
			},
		})
		if e != nil {
			return "", e
		}
		if target != 1 || address != 1 {
			break
		}
		return updated, nil
	}
	return "", errors.New("The selected destination is occupied, unresolved or incompatible.")
}

func (c *Client) reviewStorageEdit(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	p := model.Plan{ID: id, Change: ch, Resources: []string{"vm:" + ch.VMID}, Summary: ch.Kind, Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{}}
	if !StorageEdit(ch.Kind) || !ValidUUID(ch.VMID) || ch.Mode != "config" || len(ch.Target) > 64 || len(ch.Extra) > 128 || ch.CapacityMiB != 0 || ch.NetworkType != "" || ch.AccessVLAN != 0 || ch.Kind != "disk.replug" && ch.Extra != "" {
		return p, errors.New("Invalid saved storage change.")
	}
	vm, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if vm.State != "shut off" && vm.State != "running" {
		return p, errors.New("The VM must be running or fully stopped.")
	}
	if e = c.NoManagedSave(ctx, vm.UUID); e != nil {
		return p, e
	}
	node, e := selectedStorageNode(vm.SavedXML, ch)
	if e != nil {
		return p, e
	}
	p.Before["fragment"] = model.Revision(node.data)
	p.Before["saved"] = model.Revision(vm.SavedXML)
	if nativeDiskLockPolicy(vm.SavedXML) != nil {
		return p, errors.New("Custom QEMU extensions require native review before changing storage attachments.")
	}
	switch ch.Kind {
	case "controller.remove":
		if ch.Value != "" || ch.Format != "" {
			return p, errors.New("Unexpected controller parameters.")
		}
		if e = removableController(vm.SavedXML, vm.Saved, ch.Target); e != nil {
			return p, e
		}
		if vm.Active != nil {
			for _, ctrl := range vm.Active.Controllers {
				if ctrl.ID == ch.Target {
					if e = removableController(vm.ActiveXML, *vm.Active, ch.Target); e != nil {
						return p, e
					}
				}
			}
		}
	case "media.remove":
		drive, e := medium(vm.Saved, ch.Target)
		if e != nil || drive.Source != ch.Value || ch.Format != "" {
			return p, errors.New("Choose a supported saved optical drive.")
		}
		_, order, perDevice, err := bootConfig(vm.SavedXML)
		if err != nil {
			return p, err
		}
		if len(order) > 0 && (perDevice && order[0] == ch.Target ||
			!perDevice && order[0] == "cdrom" && len(vm.Saved.Optical) > 0 && vm.Saved.Optical[0].Target == ch.Target) {
			return p, errors.New("This optical drive is protected by the VM boot order.")
		}
		p.Before["from"] = drive.Controller + "/" + drive.Position
	default:
		disk, e := findDisk(vm.Saved, ch.Target)
		if e != nil {
			return p, e
		}
		if disk.DetachReason == "This disk is protected by the VM boot order." {
			return p, errors.New(disk.DetachReason)
		}
		names, e := c.diskSnapshotBlockers(ctx, vm, disk)
		if e != nil {
			return p, e
		}
		if len(names) > 0 {
			return p, fmt.Errorf("Disk is referenced by snapshots: %s", strings.Join(names, ", "))
		}
		if (disk.Bus != "sata" && disk.Bus != "scsi") || !disk.OfflineGrow || disk.Source != ch.Value || disk.Format != ch.Format || disk.Position == "" || !strings.HasPrefix(disk.Controller, disk.Bus+":") {
			return p, errors.New("Select an independent writable SATA or SCSI image with a known drive address.")
		}
		if e = c.diskOwnership(ctx, ch); e != nil {
			return p, e
		}
		ident, e := imageFileIdentity(disk.Source)
		if e != nil {
			return p, e
		}
		p.Before["image"] = ident
		p.Resources = append(p.Resources, "disk:"+disk.Source, "file:"+strings.SplitN(ident, "/", 2)[0])
		inUse := false
		if vm.Active != nil {
			for _, a := range vm.Active.Disks {
				if a.Target == disk.Target || a.Source == disk.Source {
					if a.Target != disk.Target || a.Source != disk.Source || a.Format != disk.Format || a.Backing || !a.ChainKnown {
						return p, errors.New("Active and saved disk identities differ.")
					}
					inUse = true
				}
			}
		}
		if !inUse {
			info, e := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", ch.Value)
			if e != nil {
				return p, e
			}
			if e = validateImageInfo(info, ch.Format); e != nil {
				return p, e
			}
		}
		p.Before["from"] = disk.Controller + "/" + disk.Position
		if ch.Kind == "disk.replug" {
			if vm.State != "shut off" {
				return p, errors.New("Fully stop the VM before moving a disk to another controller or port.")
			}
			raw, e := c.StoppedSavedXML(ctx, ch.VMID)
			if e != nil {
				return p, e
			}
			p.Before["secure"] = model.Revision(raw)
			if _, e = movedDiskXML(node.data, vm.Saved, ch.Extra); e != nil {
				return p, e
			}
		}
	}
	p.Revision = model.Revision(vm.State, p.Before["saved"], p.Before["secure"], p.Before["image"], p.Before["from"], ch.Kind, ch.Target, ch.Value, ch.Format, ch.Extra)
	return p, nil
}

func storageEditApplied(d model.Definition, ch model.Change) bool {
	if ch.Kind == "controller.remove" {
		for _, ctrl := range d.Controllers {
			if ctrl.ID == ch.Target {
				return false
			}
		}
		return true
	}
	for _, other := range d.OtherStorage {
		if other.Target == ch.Target {
			return false
		}
	}
	for _, drive := range d.Optical {
		if drive.Target == ch.Target {
			return false
		}
	}
	for _, disk := range d.Disks {
		if disk.Target == ch.Target {
			return ch.Kind == "disk.replug" && disk.Source == ch.Value && disk.Format == ch.Format && disk.Controller+"/"+disk.Position == ch.Extra
		}
	}
	return ch.Kind != "disk.replug"
}
func (c *Client) runStorageEdit(ctx context.Context, p model.Plan, mark func(string) error) (string, string, error) {
	ch := p.Change
	if e := mark("save_storage_attachment"); e != nil {
		return "", "", e
	}
	fresh, e := c.reviewStorageEdit(ctx, ch, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("Storage attachment changed after review.")
	}
	_, raw, e := c.deviceDefinition(ctx, ch.VMID, "config")
	if e != nil || model.Revision(raw) != p.Before["saved"] {
		return "", "", errors.New("Saved definition changed after review.")
	}
	node, e := selectedStorageNode(raw, ch)
	if e != nil {
		return "", "", e
	}
	if ch.Kind == "disk.replug" {
		secure, e := c.StoppedSavedXML(ctx, ch.VMID)
		if e != nil || model.Revision(secure) != p.Before["secure"] {
			return "", "", errors.New("Stopped definition changed after review.")
		}
		_, d, e := Parse(secure)
		if e != nil {
			return "", "", e
		}
		source, e := selectedStorageNode(secure, ch)
		if e != nil {
			return "", "", e
		}
		replacement, e := movedDiskXML(source.data, d, ch.Extra)
		if e != nil {
			return "", "", e
		}
		count := 0
		updated, e := editElements(secure, map[string]elementChange{"domain/devices/disk": func(s string, n xml.StartElement) (string, error) {
			if n.Name.Space == "" && s == source.data {
				count++
				return replacement, nil
			}
			return s, nil
		}})
		if e != nil || count != 1 {
			return "", "", errors.New("Could not patch the selected disk uniquely.")
		}
		now, e := c.StoppedSavedXML(ctx, ch.VMID)
		if e != nil || now != secure {
			return "", "", errors.New("Stopped definition changed before saving.")
		}
		if e = c.typedInput(ctx, updated, "define", "/dev/stdin", "--validate"); e != nil {
			return "", "", e
		}
	} else if e = c.typedInput(ctx, node.data, "detach-device", ch.VMID, "/dev/stdin", "--config"); e != nil {
		return "", "", e
	}
	d, _, e := c.deviceDefinition(ctx, ch.VMID, "config")
	if e != nil || !storageEditApplied(d, ch) {
		return "", "", errors.New("The requested storage topology could not be verified.")
	}
	if p.Before["image"] != "" {
		current, e := imageFileIdentity(ch.Value)
		if e != nil || current != p.Before["image"] {
			return "", "", errors.New("The retained disk file identity changed.")
		}
	}
	return "STORAGE_DEVICE_VERIFIED", "Saved storage attachment verified.", nil
}
func (c *Client) inspectStorageEdit(ctx context.Context, p model.Plan) (map[string]any, error) {
	vm, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return nil, e
	}
	matches := storageEditApplied(vm.Saved, p.Change)
	result := map[string]string{"source": p.Change.Value, "originalPort": p.Before["from"], "savedChangeObserved": fmt.Sprint(matches)}
	if vm.Active != nil {
		result["activeChangeObserved"] = fmt.Sprint(storageEditApplied(*vm.Active, p.Change))
	}
	if p.Before["image"] != "" {
		cur, e := imageFileIdentity(p.Change.Value)
		result["originalFilePresent"] = fmt.Sprint(e == nil && cur == p.Before["image"])
	}
	return map[string]any{"outcomes": result, "revision": model.Revision(vm.Revision, fmt.Sprint(result)), "canResolve": true}, nil
}
