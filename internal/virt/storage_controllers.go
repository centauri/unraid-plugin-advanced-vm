// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"fmt"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

// Disk target names and filenames are not attachment addresses. Use the
// controller index and explicit drive or PCI address in each definition.
func inspectStorageControllers(d *model.Definition, devices []deviceXML) {
	positions := map[string]model.StoragePort{}
	counts := map[string]int{}
	used := map[string]bool{}
	uncertain := map[string]bool{}
	inventory := map[string]int{}
	for _, item := range devices {
		n := item.node
		if n.XMLName.Space != "" {
			continue
		}
		if n.XMLName.Local == "controller" {
			switch n.Type {
			case "sata", "ide", "scsi", "fdc", "pci", "usb":
			default:
				continue
			}
			idx, e := strconv.ParseUint(n.Index, 10, 16)
			if e != nil {
				continue
			}
			key := fmt.Sprintf("%s:%d", n.Type, idx)
			if _, dup := inventory[key]; dup {
				uncertain[key] = true
				continue
			}
			pci := ""
			if n.Address.Type == "pci" {
				pci = pciAddress(n.Address.XMLPCIAddress)
			}
			inventory[key] = len(d.Controllers)
			d.Controllers = append(d.Controllers, model.StorageController{ID: key, Bus: n.Type, Model: n.Model, PCI: pci})
			continue
		}
		if n.XMLName.Local != "disk" && n.XMLName.Local != "hostdev" {
			continue
		}
		a := n.Address
		port := model.StoragePort{}
		switch a.Type {
		case "drive":
			bus := n.Target.Bus
			if n.XMLName.Local == "hostdev" && n.Type == "scsi" {
				bus = "scsi"
			}
			parts := []string{a.Controller, a.Bus, a.Target, a.Unit}
			valid := true
			for i, s := range parts {
				if s == "" {
					s = "0"
				}
				v, e := strconv.ParseUint(s, 10, 32)
				if e != nil {
					valid = false
					break
				}
				parts[i] = strconv.FormatUint(v, 10)
			}
			if valid {
				port = model.StoragePort{Controller: bus + ":" + parts[0], Position: strings.Join(parts[1:], ":")}
			} else {
				uncertain[bus] = true
			}
		case "pci":
			addr := pciAddress(a.XMLPCIAddress)
			if addr != "" {
				idx, _ := strconv.ParseUint(addr[5:7], 16, 8)
				port = model.StoragePort{Controller: fmt.Sprintf("pci:%d", idx), Position: addr}
			}
		case "usb":
			port.Controller = "usb:" + a.Bus
			port.Position = a.Port
		default:
			uncertain[n.Target.Bus] = true
		}
		if port.Position != "" {
			used[port.Controller+"/"+port.Position] = true
		}
		if n.XMLName.Local == "disk" {
			counts[n.Target.Dev]++
			positions[n.Target.Dev] = port
		}
	}
	for i := range d.Disks {
		if counts[d.Disks[i].Target] == 1 {
			d.Disks[i].StoragePort = positions[d.Disks[i].Target]
		}
	}
	for i := range d.OtherStorage {
		if counts[d.OtherStorage[i].Target] == 1 {
			d.OtherStorage[i].StoragePort = positions[d.OtherStorage[i].Target]
		}
	}
	for i := range d.Optical {
		if counts[d.Optical[i].Target] == 1 {
			d.Optical[i].StoragePort = positions[d.Optical[i].Target]
		}
	}
	d.StorageTargets = map[string][]string{}
	for _, prefix := range []string{"hd", "sd", "vd"} {
		for ch := 'a'; ch <= 'z'; ch++ {
			target := prefix + string(ch)
			if counts[target] == 0 {
				d.StorageTargets[prefix] = append(d.StorageTargets[prefix], target)
			}
		}
	}
	for i := range d.Controllers {
		ctrl := &d.Controllers[i]
		if uncertain[ctrl.ID] || uncertain[ctrl.Bus] {
			continue
		}
		buses, units := 1, 0
		switch ctrl.Bus {
		case "sata":
			units = 6
		case "ide":
			buses, units = 2, 2
		case "scsi":
			if ctrl.Model == "virtio-scsi" || ctrl.Model == "virtio-scsi-non-transitional" || ctrl.Model == "virtio-scsi-transitional" {
				units = 16
			}
		case "pci":
			for _, addr := range d.DiskSlots {
				idx, _ := strconv.ParseUint(addr[5:7], 16, 8)
				if fmt.Sprintf("pci:%d", idx) == ctrl.ID {
					ctrl.Free = append(ctrl.Free, addr)
				}
			}
		}
		for b := 0; b < buses; b++ {
			for u := 0; u < units; u++ {
				pos := fmt.Sprintf("%d:0:%d", b, u)
				if ctrl.Bus == "scsi" {
					pos = fmt.Sprintf("0:%d:0", u)
				}
				if !used[ctrl.ID+"/"+pos] {
					ctrl.Free = append(ctrl.Free, pos)
				}
			}
		}
	}
}
