// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

// Reserve free endpoint slots, never move existing devices or repurpose ports.
func preparePCIeXML(raw string, d model.Definition, ch model.Change) (string, error) {
	want, err := integer(ch.Value, 1, 16)
	if err != nil || ch.Target != "" || ch.Extra != "" || ch.Mode != "config" {
		return "", errors.New("Choose between 1 and 16 free PCIe ports.")
	}
	if d.Machine != "q35" && !strings.HasPrefix(d.Machine, "pc-q35-") {
		return "", errors.New("PCIe reservation requires a Q35 VM.")
	}
	free, _, devices, reason := pciSlots(raw, d.Machine, true)
	if reason != "" {
		return "", errors.New(reason)
	}
	if len(d.NICSlots) >= int(want) {
		return "", errors.New("The requested PCIe capacity is already available.")
	}
	indices, chassis, ports := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, device := range devices {
		n := device.node
		if n.XMLName.Local != "controller" || n.Type != "pci" {
			continue
		}
		if n.Model != "pcie-root" && n.Model != "pcie-root-port" {
			return "", errors.New("Prepare mixed PCI bridge topologies in the native editor.")
		}
		idx, e := strconv.Atoi(n.Index)
		if e != nil {
			return "", e
		}
		indices[idx] = true
		var ctrl struct {
			Target struct {
				Chassis string `xml:"chassis,attr"`
				Port    string `xml:"port,attr"`
			} `xml:"target"`
		}
		if e = xml.Unmarshal([]byte(device.data), &ctrl); e != nil {
			return "", e
		}
		if n.Model == "pcie-root-port" {
			ci, ce := strconv.ParseUint(ctrl.Target.Chassis, 0, 16)
			pi, pe := strconv.ParseUint(ctrl.Target.Port, 0, 16)
			if ce != nil || pe != nil || chassis[int(ci)] || ports[int(pi)] {
				return "", errors.New("Existing PCIe port identifiers are ambiguous.")
			}
			chassis[int(ci)] = true
			ports[int(pi)] = true
		}
	}
	next := func(used map[int]bool, start int) int {
		for n := start; n < 256; n++ {
			if !used[n] {
				used[n] = true
				return n
			}
		}
		return -1
	}
	var addition strings.Builder
	need := int(want) - len(d.NICSlots)
	for _, address := range free {
		if need == 0 {
			break
		}
		if !strings.HasPrefix(address, "0000:00:") {
			continue
		}
		idx, c, p := next(indices, 1), next(chassis, 1), next(ports, 16)
		if idx < 0 || c < 0 || p < 0 {
			return "", errors.New("No unambiguous PCIe controller identifiers remain.")
		}
		fmt.Fprintf(&addition, `<controller type="pci" index="%d" model="pcie-root-port"><model name="pcie-root-port"/><target chassis="%d" port="0x%x" hotplug="on"/><address type="pci" domain="0x0000" bus="0x00" slot="0x%s" function="0x0"/></controller>`, idx, c, p, address[8:10])
		need--
	}
	if need != 0 {
		return "", errors.New("The Q35 root bus has insufficient free positions for this reservation.")
	}
	count := 0
	out, err := editElements(raw, map[string]elementChange{"domain/devices": func(s string, _ xml.StartElement) (string, error) {
		count++
		if !strings.HasSuffix(s, "</devices>") {
			return "", errors.New("Unsupported devices element.")
		}
		return strings.TrimSuffix(s, "</devices>") + addition.String() + "</devices>", nil
	}})
	if err != nil || count != 1 {
		return "", errors.New("PCIe preparation could not preserve the device layout.")
	}
	return out, nil
}
