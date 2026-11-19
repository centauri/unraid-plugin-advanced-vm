// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

type networkDevice struct {
	AdapterModel struct {
		Type string `xml:"type,attr"`
	} `xml:"model"`
	Device  string `xml:"device,attr"`
	XMLName xml.Name
	Type    string `xml:"type,attr"`
	Index   string `xml:"index,attr"`
	Model   string `xml:"model,attr"`
	Target  struct {
		Bus     string `xml:"bus,attr"`
		Dev     string `xml:"dev,attr"`
		Hotplug string `xml:"hotplug,attr"`
	} `xml:"target"`
	Address struct {
		XMLPCIAddress
		Port       string `xml:"port,attr"`
		Controller string `xml:"controller,attr"`
		Target     string `xml:"target,attr"`
		Unit       string `xml:"unit,attr"`
		Type       string `xml:"type,attr"`
	} `xml:"address"`
	Boot []struct{} `xml:"boot"`
	MAC  struct {
		Address string `xml:"address,attr"`
	} `xml:"mac"`
}
type deviceXML struct {
	data string
	node networkDevice
}

// Extract direct device children by byte offsets. Do not reserialize unknown XML.
func domainDevices(raw string) ([]deviceXML, error) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	out := []deviceXML{}
	start := int64(-1)
	for {
		offset := dec.InputOffset()
		token, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if len(stack) == 2 && stack[0] == "domain" && stack[1] == "devices" {
				start = offset
			}
			stack = append(stack, t.Name.Local)
		case xml.EndElement:
			if len(stack) == 3 && stack[0] == "domain" && stack[1] == "devices" && start >= 0 {
				data := raw[start:dec.InputOffset()]
				var node networkDevice
				if err := xml.Unmarshal([]byte(data), &node); err != nil {
					return nil, err
				}
				out = append(out, deviceXML{data, node})
				start = -1
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
}
func supportedSlots(raw string, machine string) ([]string, map[string]bool, []deviceXML, string) {
	return pciSlots(raw, machine, false)
}

func pciSlots(raw, machine string, includeCold bool) ([]string, map[string]bool, []deviceXML, string) {
	devices, err := domainDevices(raw)
	if err != nil {
		return nil, nil, nil, "PCI topology could not be read"
	}
	q35 := machine == "q35" || strings.HasPrefix(machine, "pc-q35-")
	legacy := machine == "pc" || strings.HasPrefix(machine, "pc-i440fx-")
	if !q35 && !legacy {
		return nil, nil, devices, "This machine type needs a separate hotplug workflow"
	}
	occupied := map[string]bool{}
	controllers := map[int]networkDevice{}
	for _, x := range devices {
		n := x.node
		if n.Address.Type == "pci" {
			address := pciAddress(n.Address.XMLPCIAddress)
			if address == "" || !strings.HasPrefix(address, "0000:") {
				return nil, nil, devices, "PCI addressing is incomplete or unsupported"
			}
			occupied[address[:10]] = true // Reserve all functions of an occupied slot.
		}
		if n.XMLName.Local == "controller" && n.Type == "pci" {
			index, e := strconv.Atoi(n.Index)
			if _, exists := controllers[index]; e != nil || index < 0 || index > 255 || exists {
				return nil, nil, devices, "PCI controller identity is ambiguous"
			}
			controllers[index] = n
		}
	}
	// Keys are assignable addresses. The value records hotplug support.
	all := map[string]bool{}
	free := []string{}
	if legacy {
		root, exists := controllers[0]
		if !exists || root.Model != "pci-root" || (!includeCold && root.Target.Hotplug == "off") {
			return nil, nil, devices, "A hotplug-capable PCI root is required"
		}
		// i440fx reserves 0 (host bridge) and 1 (PIIX). Slot 2 is a normal
		// PCI slot, often occupied by VGA or an Unraid network adapter.
		for slot := 2; slot <= 31; slot++ {
			all[fmt.Sprintf("0000:00:%02x.0", slot)] = root.Target.Hotplug != "off"
		}
	} else {
		root, exists := controllers[0]
		if !exists || root.Model != "pcie-root" {
			return nil, nil, devices, "A prepared PCIe root topology is required"
		}
		// Q35 root-bus endpoints are available at cold boot only.
		if includeCold {
			for slot := 3; slot < 31; slot++ {
				all[fmt.Sprintf("0000:00:%02x.0", slot)] = false
			}
		}
		for i := 1; i <= 255; i++ {
			n, exists := controllers[i]
			if exists && n.Model == "pcie-root-port" && (includeCold || n.Target.Hotplug != "off") {
				all[fmt.Sprintf("0000:%02x:00.0", i)] = n.Target.Hotplug != "off"
			}
		}
	}

	// Existing conventional PCI bridges expose hotpluggable downstream slots.
	// Require a rooted, unambiguous parent chain; never invent controllers.
	var rooted func(int, map[int]bool) bool
	rooted = func(index int, seen map[int]bool) bool {
		if index == 0 {
			return true
		}
		n, ok := controllers[index]
		if !ok || seen[index] || n.Address.Type != "pci" || (n.Model != "pci-bridge" && n.Model != "pcie-root-port" && n.Model != "pcie-to-pci-bridge" && n.Model != "dmi-to-pci-bridge") {
			return false
		}
		seen[index] = true
		address := pciAddress(n.Address.XMLPCIAddress)
		if address == "" {
			return false
		}
		parent, err := strconv.ParseInt(address[5:7], 16, 32)
		return err == nil && rooted(int(parent), seen)
	}
	for index, n := range controllers {
		if index == 0 || n.Model != "pci-bridge" || !rooted(index, map[int]bool{}) || (!includeCold && n.Target.Hotplug == "off") {
			continue
		}
		for slot := 1; slot <= 31; slot++ {
			all[fmt.Sprintf("0000:%02x:%02x.0", index, slot)] = n.Target.Hotplug != "off"
		}
	}
	for a := range all {
		if !occupied[a[:10]] {
			free = append(free, a)
		}
	}
	sort.Slice(free, func(i, j int) bool {
		left, right := free[i], free[j]
		if all[left] != all[right] {
			return all[left]
		}
		if left == "0000:00:02.0" {
			return false
		}
		if right == "0000:00:02.0" {
			return true
		}
		return left < right
	})
	reason := ""
	if len(free) == 0 {
		reason = "No free prepared PCI slot is available"
	}
	return free, all, devices, reason
}
func inspectNetworkTopology(raw string, d *model.Definition, live, networkBoot bool) {
	free, all, devices, reason := supportedSlots(raw, d.Machine)
	d.NICSlots = free
	if d.NICSlots == nil {
		d.NICSlots = []string{}
	}
	d.NICTopologyReason = reason
	slotCounts := map[string]int{}
	incompletePCI := false
	for _, x := range devices {
		if x.node.Address.Type == "pci" {
			a := pciAddress(x.node.Address.XMLPCIAddress)
			if a != "" {
				slotCounts[a[:10]]++
			} else {
				incompletePCI = true
			}
		}
	}
	counts := map[string]int{}
	for _, n := range d.NICs {
		counts[strings.ToLower(n.MAC)]++
	}
	for i := range d.NICs {
		n := &d.NICs[i]
		n.DetachReason = "The adapter could not be identified."
		for _, x := range devices {
			if x.node.XMLName.Local != "interface" || !strings.EqualFold(x.node.MAC.Address, n.MAC) {
				continue
			}
			if x.node.Address.Type == "pci" {
				n.Address = pciAddress(x.node.Address.XMLPCIAddress)
			}
			n.Fingerprint = model.Revision(x.data)
			if counts[strings.ToLower(n.MAC)] == 1 && validNewMAC(n.MAC) {
				n.BridgePort, _ = simpleBridgePort(x)
			}
			if counts[strings.ToLower(n.MAC)] != 1 || !validNewMAC(n.MAC) {
				n.SourceEditReason = "The saved adapter is absent or duplicated."
			} else if _, err := editableNetworkSource(x.data, n.Type); err != nil {
				n.SourceEditReason = err.Error()
			}
			slot, _, valid := strings.Cut(n.Address, ".")
			exclusive := !incompletePCI && valid && slotCounts[slot] == 1
			n.DetachReason = removalBlock(*n, counts[strings.ToLower(n.MAC)] == 1, exclusive, len(x.node.Boot) > 0 || networkBoot, live && !all[n.Address])
			if n.DetachReason == "" && n.Type == "direct" {
				if _, err := standardNetworkSource(x.data, n.Type, live); err != nil {
					n.DetachReason = err.Error()
				}
			}
			n.Detachable = n.DetachReason == ""
			n.ReconnectReason = reconnectProfile(x, *n, live)
			n.Reconnectable = n.ReconnectReason == ""
		}
	}
}
