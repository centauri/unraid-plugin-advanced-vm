// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unraid-advanced-vm/internal/model"
)

func controllerXML(d model.Definition, ch model.Change) (string, error) {
	index, e := integer(ch.Target, 0, 31)
	if e != nil || (ch.Value != "sata" && ch.Value != "scsi") || !slices.Contains(d.DiskSlots, ch.Extra) {
		return "", errors.New("Select a free controller index and guest PCI address.")
	}
	for _, ctrl := range d.Controllers {
		if ctrl.ID == ch.Value+":"+ch.Target {
			return "", errors.New("This controller index is already in use.")
		}
	}
	modelAttr := ""
	if ch.Value == "scsi" {
		modelAttr = ` model="virtio-scsi"`
	}
	return fmt.Sprintf(`<controller type="%s" index="%d"%s><address type="pci" domain="0x0000" bus="0x%s" slot="0x%s" function="0x0"/></controller>`, ch.Value, index, modelAttr, ch.Extra[5:7], ch.Extra[8:10]), nil
}
func (c *Client) reviewController(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	p := model.Plan{ID: id, Change: ch, Summary: ch.Kind, Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{}, Resources: []string{"vm:" + ch.VMID}}
	if ch.Mode != "config" || ch.Format != "" || ch.CapacityMiB != 0 || ch.NetworkType != "" || ch.AccessVLAN != 0 {
		return p, errors.New("Controllers can only be added to the saved configuration.")
	}
	vm, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if vm.State != "running" && vm.State != "shut off" {
		return p, errors.New("The VM must be running or fully stopped.")
	}
	if e = c.NoManagedSave(ctx, ch.VMID); e != nil {
		return p, e
	}
	spec, e := controllerXML(vm.Saved, ch)
	if e != nil {
		return p, e
	}
	p.Before["savedRevision"] = model.Revision(vm.SavedXML)
	p.Revision = model.Revision(vm.State, spec, p.Before["savedRevision"])
	return p, nil
}
func controllerPresent(d model.Definition, ch model.Change) bool {
	for _, ctrl := range d.Controllers {
		if ctrl.ID == ch.Value+":"+ch.Target && ctrl.PCI == ch.Extra && (ch.Value != "scsi" || ctrl.Model == "virtio-scsi") {
			return true
		}
	}
	return false
}
func (c *Client) runController(ctx context.Context, p model.Plan, mark func(string) error) (string, string, error) {
	if e := mark("attach_storage_controller"); e != nil {
		return "", "", e
	}
	fresh, e := c.reviewController(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("Controller review changed.")
	}
	d, raw, e := c.deviceDefinition(ctx, p.Change.VMID, "config")
	if e != nil || model.Revision(raw) != p.Before["savedRevision"] {
		return "", "", errors.New("Saved VM definition changed.")
	}
	spec, e := controllerXML(d, p.Change)
	if e != nil {
		return "", "", e
	}
	r, ok := c.Runner.(InputRunner)
	if !ok {
		return "", "", errors.New("Device input transport unavailable.")
	}
	if _, e = r.RunInput(ctx, "virsh", []byte(spec), "--connect", "qemu:///system", "--quiet", "attach-device", p.Change.VMID, "/dev/stdin", "--config"); e != nil {
		return "", "", e
	}
	d, _, e = c.deviceDefinition(ctx, p.Change.VMID, "config")
	if e != nil || !controllerPresent(d, p.Change) {
		return "", "", errors.New("Saved controller address could not be verified.")
	}
	return "STORAGE_DEVICE_VERIFIED", "Saved storage controller and PCI address verified.", nil
}
