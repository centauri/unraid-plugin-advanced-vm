// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unraid-advanced-vm/internal/model"
)

var gpuAddress = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[01][0-9a-f]\.[0-7]$`)

// Re-read the authoritative IOMMU group, driver and card identities for both
// review and execution. The plugin never binds a host driver.
func gpuGroup(sys string, selection string) ([]string, string, error) {
	members := strings.Split(selection, ",")
	if len(members) > 8 || !slices.IsSorted(members) {
		return nil, "", errors.New("Select a complete GPU IOMMU group.")
	}
	for _, id := range members {
		if !gpuAddress.MatchString(id) {
			return nil, "", errors.New("Invalid GPU PCI address.")
		}
	}
	devices := filepath.Join(sys, "bus", "pci", "devices")
	group, err := filepath.EvalSymlinks(filepath.Join(devices, members[0], "iommu_group"))
	if err != nil {
		return nil, "", errors.New("The GPU has no readable IOMMU group.")
	}
	entries, err := os.ReadDir(filepath.Join(group, "devices"))
	if err != nil || len(entries) != len(members) {
		return nil, "", errors.New("The IOMMU group membership has changed.")
	}
	fingerprint := []string{group}
	hasGPU := false
	for i, id := range members {
		if entries[i].Name() != id {
			return nil, "", errors.New("Select every function in this GPU group.")
		}
		p := filepath.Join(devices, id)
		driver, err := os.Readlink(filepath.Join(p, "driver"))
		if err != nil || filepath.Base(driver) != "vfio-pci" {
			return nil, "", errors.New("Bind each group member to vfio-pci in Unraid before assigning it.")
		}
		for _, attr := range []string{"class", "vendor", "device", "subsystem_vendor", "subsystem_device"} {
			val, err := os.ReadFile(filepath.Join(p, attr))
			if err != nil || len(val) > 16 {
				return nil, "", errors.New("PCI device identity is unavailable.")
			}
			v := strings.TrimSpace(string(val))
			fingerprint = append(fingerprint, id, attr, v)
			if attr == "class" {
				if strings.HasPrefix(v, "0x03") {
					hasGPU = true
				} else if !strings.HasPrefix(v, "0x0403") {
					return nil, "", errors.New("This group contains a device other than a GPU or its audio function.")
				}
			}
		}
	}
	if !hasGPU {
		return nil, "", errors.New("Select a group containing a display controller.")
	}
	return members, model.Revision(fingerprint...), nil
}
func customPCIArguments(raw string) bool {
	decoder := xml.NewDecoder(strings.NewReader(raw))
	for {
		t, e := decoder.Token()
		if e == io.EOF {
			return false
		}
		if e != nil {
			return true
		}
		n, ok := t.(xml.StartElement)
		if ok && n.Name.Space == "http://libvirt.org/schemas/domain/qemu/1.0" && (n.Name.Local == "commandline" || n.Name.Local == "override") {
			return true
		}
	}
}
func gpuAssigned(d model.Definition, id string) int {
	n := 0
	for _, device := range d.PCIDevices {
		if device.Address == id {
			n++
		}
	}
	return n
}
func patchGPU(raw string, ch model.Change, members []string) (string, error) {
	devices, err := domainDevices(raw)
	if err != nil {
		return "", err
	}
	var newXML strings.Builder
	for _, id := range members {
		matches := 0
		for _, dev := range devices {
			if hostdevSource(dev.data) == id && dev.node.XMLName.Local == "hostdev" {
				matches++
				if len(dev.node.Boot) > 0 {
					return "", errors.New("Remove the device from the boot order first.")
				}
			}
		}
		if ch.Value == "attach" && matches != 0 || ch.Value == "detach" && matches != 1 {
			return "", errors.New("The group is partially assigned or its assignment changed.")
		}
		if ch.Value == "attach" {
			fmt.Fprintf(&newXML, `<hostdev mode="subsystem" type="pci" managed="no"><source><address domain="0x%s" bus="0x%s" slot="0x%s" function="0x%s"/></source></hostdev>`, id[:4], id[5:7], id[8:10], id[11:])
		}
	}
	if ch.Value == "attach" {
		return insertHardwareChild(raw, "domain/devices", newXML.String())
	}
	return editElements(raw, map[string]elementChange{"domain/devices/hostdev": func(s string, _ xml.StartElement) (string, error) {
		if slices.Contains(members, hostdevSource(s)) {
			return "", nil
		}
		return s, nil
	}})
}
func (c *Client) gpuXML(ctx context.Context, v model.VM, ch model.Change) (string, string, error) {
	if v.State != "shut off" || ch.Mode != "config" || ch.Extra != "" || ch.Value != "attach" && ch.Value != "detach" {
		return "", "", errors.New("Fully stop the VM before changing PCI assignments.")
	}
	members, identity, err := gpuGroup("/sys", ch.Target)
	if err != nil {
		return "", "", err
	}
	list, err := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if err != nil {
		return "", "", err
	}
	ids := strings.Fields(string(list))
	if len(ids) > 1000 || !slices.Contains(ids, v.UUID) {
		return "", "", errors.New("PCI ownership inventory is incomplete.")
	}
	for _, id := range ids {
		if !ValidUUID(id) {
			return "", "", errors.New("Invalid PCI ownership inventory.")
		}
		for _, scope := range []string{"config", "live"} {
			if scope == "live" {
				state, err := c.Call(ctx, "--readonly", "domid", id)
				if err != nil {
					return "", "", err
				}
				if strings.TrimSpace(string(state)) == "-" {
					continue
				}
			}
			d, raw, err := c.deviceDefinition(ctx, id, scope)
			if err != nil {
				return "", "", err
			}
			if customPCIArguments(raw) {
				return "", "", errors.New("Custom QEMU passthrough arguments prevent reliable PCI ownership checks.")
			}
			for _, device := range d.PCIDevices {
				if device.Address == "" {
					return "", "", errors.New("PCI ownership inventory is incomplete.")
				}
			}
			for _, member := range members {
				want := 0
				if id == v.UUID && scope == "config" && ch.Value == "detach" {
					want = 1
				}
				if gpuAssigned(d, member) != want {
					return "", "", errors.New("A PCI group member is already assigned or has changed ownership.")
				}
			}
		}
	}
	out, err := patchGPU(v.SavedXML, ch, members)
	return out, identity, err
}
