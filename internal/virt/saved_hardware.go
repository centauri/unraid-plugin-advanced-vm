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

func savedHardwareAction(k string) bool {
	return k == "numa.layout" || k == "platform.prepare" || k == "pci.group" || k == "cpu.feature" || k == "hardware.edit" || k == "pcie.prepare" || k == "boot.first" || k == "memory.assign" || k == "nic.source" || k == "cpu.assign"
}

func memoryLayoutAllowsEdit(raw string, d model.Definition) error {
	layout, _ := resourceLayout(raw, d)
	if len(layout.DIMMs) > 0 || layout.CPU != nil && len(layout.CPU.Cells) > 0 {
		return errors.New("This VM assigns memory to NUMA cells or memory devices. Edit its memory layout in Unraid.")
	}
	return nil
}

func fixedCPUConfig(raw string, d model.Definition) error {
	var limits struct {
		VCPUs     *struct{} `xml:"vcpus"`
		NUMA      *struct{} `xml:"cpu>numa"`
		Scheduler *struct{} `xml:"cputune>vcpusched"`
		Cache     *struct{} `xml:"cputune>cachetune"`
		Memory    *struct{} `xml:"cputune>memorytune"`
	}
	if err := xml.Unmarshal([]byte(raw), &limits); err != nil {
		return err
	}
	if d.VCPUs != d.MaxVCPUs || limits.VCPUs != nil || limits.NUMA != nil || limits.Scheduler != nil || limits.Cache != nil || limits.Memory != nil {
		return errors.New("Use hotplug or the Unraid editor for this per-vCPU layout.")
	}
	return nil
}

func assignedCPUXML(raw string, d model.Definition, ch model.Change) (string, error) {
	count, err := integer(ch.Value, 1, 256)
	if err != nil || ch.Extra != "" || ch.Target != "" {
		return "", errors.New("Choose a vCPU count from 1 to 256.")
	}
	if err = fixedCPUConfig(raw, d); err != nil {
		return "", err
	}
	if int(count) == d.VCPUs {
		return "", errors.New("No change to save.")
	}
	for _, pin := range d.VCPUPins {
		if pin.ID >= int(count) {
			return "", errors.New("A removed vCPU still has a pinning assignment. Edit its mapping in Unraid.")
		}
	}
	cores := int(count)
	if top := d.Topology; top != nil {
		group := top.Sockets * max(top.Dies, 1) * max(top.Clusters, 1) * top.Threads
		if group < 1 || group*top.Cores != d.MaxVCPUs || int(count)%group != 0 {
			return "", errors.New("The new vCPU count must fit the existing sockets and threads.")
		}
		cores = int(count) / group
	}
	return editElements(raw, map[string]elementChange{
		"domain/vcpu": func(_ string, n xml.StartElement) (string, error) {
			attrs := map[string]string{}
			for _, a := range n.Attr {
				if a.Name.Local == "current" {
					attrs["current"] = fmt.Sprint(count)
				}
			}
			return leafXML(n, fmt.Sprint(count), attrs, nil)
		},
		"domain/cpu/topology": func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, "", map[string]string{"cores": fmt.Sprint(cores)}, nil)
		},
	})
}

func assignedMemoryXML(raw string, d model.Definition, ch model.Change) (string, error) {
	initial, e := integer(ch.Value, 1, 1<<30)
	if e != nil {
		return "", e
	}
	total, e := integer(ch.Extra, initial, 1<<30)
	if e != nil || ch.Target != "" {
		return "", errors.New("Maximum memory must be at least the startup memory.")
	}
	if e = memoryLayoutAllowsEdit(raw, d); e != nil {
		return "", e
	}
	if d.Hotplug.LimitKiB > 0 && total > d.Hotplug.LimitKiB/1024 {
		return "", errors.New("The assigned memory exceeds the reserved hotplug ceiling.")
	}
	if initial*1024 == d.MemoryKiB && total*1024 == d.MaxMemoryKiB {
		return "", errors.New("No change to save.")
	}
	count, current := 0, 0
	set := func(n xml.StartElement, mib int64) (string, error) {
		for _, attr := range n.Attr {
			if attr.Name.Space != "" || (attr.Name.Local != "unit" && attr.Name.Local != "dumpCore") {
				return "", errors.New("Unsupported memory element attributes.")
			}
		}
		return leafXML(n, fmt.Sprint(mib*1024), map[string]string{"unit": "KiB"}, nil)
	}
	out, e := editElements(raw, map[string]elementChange{
		"domain/memory":        func(_ string, n xml.StartElement) (string, error) { count++; return set(n, total) },
		"domain/currentMemory": func(_ string, n xml.StartElement) (string, error) { current++; return set(n, initial) },
	})
	if e != nil {
		return "", e
	}
	if count != 1 || current > 1 {
		return "", errors.New("Ambiguous saved memory definition.")
	}
	if current == 0 && initial != total {
		return editElements(out, map[string]elementChange{"domain/memory": func(s string, _ xml.StartElement) (string, error) {
			return s + fmt.Sprintf("<currentMemory unit='KiB'>%d</currentMemory>", initial*1024), nil
		}})
	}
	return out, nil
}

func editableNetworkSource(fragment, kind string) (string, error) {
	return standardNetworkSource(fragment, kind, false)
}

func standardNetworkSource(fragment, kind string, liveDirect bool) (string, error) {
	var n struct {
		Source []struct {
			Attrs []xml.Attr `xml:",any,attr"`
			Inner string     `xml:",innerxml"`
		} `xml:"source"`
		Vlan   *struct{} `xml:"vlan"`
		Port   *struct{} `xml:"virtualport"`
		Script *struct{} `xml:"script"`
		Target *struct {
			Attrs []xml.Attr `xml:",any,attr"`
		} `xml:"target"`
		Backend *struct{} `xml:"backend"`
	}
	if err := xml.Unmarshal([]byte(fragment), &n); err != nil {
		return "", err
	}
	if (kind != "bridge" && kind != "direct") || len(n.Source) != 1 || strings.TrimSpace(n.Source[0].Inner) != "" {
		return "", errors.New("This adapter uses a custom network source. Edit it in Unraid.")
	}
	customTarget := n.Target != nil
	if liveDirect && kind == "direct" && n.Target != nil && len(n.Target.Attrs) == 1 {
		attr := n.Target.Attrs[0]
		customTarget = attr.Name != (xml.Name{Local: "dev"}) || !generatedMacvtap.MatchString(attr.Value)
	}
	if n.Vlan != nil || n.Port != nil || n.Script != nil || customTarget || n.Backend != nil {
		return "", errors.New("This adapter has a custom VLAN, port or tap configuration. Edit it in Unraid.")
	}
	source, mode := "", ""
	for _, attr := range n.Source[0].Attrs {
		switch {
		case attr.Name.Space != "":
			return "", errors.New("Unsupported network source attributes.")
		case kind == "bridge" && attr.Name.Local == "bridge", kind == "direct" && attr.Name.Local == "dev":
			source = attr.Value
		case kind == "direct" && attr.Name.Local == "mode":
			mode = attr.Value
		default:
			return "", errors.New("Unsupported network source attributes.")
		}
	}
	if kind == "direct" && mode != "bridge" {
		return "", errors.New("Edit this direct adapter mode in Unraid.")
	}
	if source == "" {
		return "", errors.New("Missing network source.")
	}
	return source, nil
}

func networkSourceXML(raw string, ch model.Change) (string, error) {
	if !validNewMAC(ch.Target) || !interfaceName.MatchString(ch.Value) || (ch.Extra != "direct" && ch.Extra != "bridge") {
		return "", errors.New("Select an existing direct interface or bridge.")
	}
	found := 0
	out, e := editElements(raw, map[string]elementChange{"domain/devices/interface": func(fragment string, node xml.StartElement) (string, error) {
		var ident networkDevice
		if err := xml.Unmarshal([]byte(fragment), &ident); err != nil {
			return "", err
		}
		if !strings.EqualFold(ident.MAC.Address, ch.Target) {
			return fragment, nil
		}
		found++
		old, err := editableNetworkSource(fragment, ident.Type)
		if err != nil {
			return "", err
		}
		if old == ch.Value && ident.Type == ch.Extra {
			return "", errors.New("No change to save.")
		}
		source := "<source bridge='" + ch.Value + "'/>"
		if ch.Extra == "direct" {
			source = "<source dev='" + ch.Value + "' mode='bridge'/>"
		}
		updated, err := editElements(fragment, map[string]elementChange{"interface/source": func(string, xml.StartElement) (string, error) { return source, nil }})
		if err != nil || ident.Type == ch.Extra {
			return updated, err
		}
		// Rebuild only the interface opening tag. Preserve all device children verbatim.
		for _, a := range node.Attr {
			if a.Name.Space != "" {
				return "", errors.New("Unsupported network interface namespace.")
			}
		}
		head, err := leafXML(node, "", map[string]string{"type": ch.Extra}, nil)
		if err != nil {
			return "", err
		}
		dec := xml.NewDecoder(strings.NewReader(updated))
		if _, err = dec.Token(); err != nil {
			return "", err
		}
		return strings.TrimSuffix(head, "</interface>") + updated[dec.InputOffset():], nil
	}})
	if e == nil && found != 1 {
		return "", errors.New("The saved adapter is absent or duplicated.")
	}
	return out, e
}

func (c *Client) savedHardwareXML(ctx context.Context, v model.VM, ch model.Change) (string, string, error) {
	if ch.Kind == "numa.layout" {
		raw, e := numaXML(v, ch)
		return raw, "", e
	}
	if ch.Kind == "platform.prepare" {
		return c.platformXML(ctx, v, ch)
	}
	if ch.Kind == "pci.group" {
		return c.gpuXML(ctx, v, ch)
	}
	if ch.Kind == "cpu.feature" {
		return c.cpuFeatureXML(ctx, v, ch)
	}
	if ch.Kind == "hardware.edit" {
		return c.reviewHardwareFields(ctx, v, ch)
	}
	if ch.Kind == "pcie.prepare" {
		if v.State != "shut off" {
			return "", "", errors.New("Stop the VM before reserving PCIe ports.")
		}
		raw, err := preparePCIeXML(v.SavedXML, v.Saved, ch)
		return raw, "", err
	}
	if ch.Kind == "boot.first" {
		if ch.Target != "" || ch.Extra != "" {
			return "", "", errors.New("Invalid boot parameters.")
		}
		raw, e := bootFirstXML(v.SavedXML, ch.Value)
		return raw, "", e
	}
	if ch.Kind == "cpu.assign" {
		raw, e := assignedCPUXML(v.SavedXML, v.Saved, ch)
		return raw, "", e
	}
	if ch.Kind == "memory.assign" {
		raw, e := assignedMemoryXML(v.SavedXML, v.Saved, ch)
		return raw, "", e
	}
	raw, e := networkSourceXML(v.SavedXML, ch)
	if e != nil {
		return "", "", e
	}
	hosts, e := c.Networks(ctx)
	if e != nil {
		return "", "", e
	}
	for _, n := range hosts.Interfaces {
		if n.Name == ch.Value && n.Index > 0 && (ch.Extra == "bridge" && n.Bridge || ch.Extra == "direct" && n.Direct) {
			return raw, model.Revision(n.Name, n.MAC, fmt.Sprint(n.Index, n.VLAN), n.Parent, ch.Extra), nil
		}
	}
	return "", "", errors.New("The selected host bridge or direct interface is unavailable.")
}

func (c *Client) reviewSavedHardware(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !ValidUUID(ch.VMID) || ch.Mode != "config" || ch.Format != "" {
		return p, errors.New("Select the saved configuration for this operation.")
	}
	v, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if !v.Capabilities[ch.Kind].Available {
		return p, errors.New(v.Capabilities[ch.Kind].Reason)
	}
	if e = c.NoManagedSave(ctx, v.UUID); e != nil {
		return p, e
	}
	raw, link, e := c.savedHardwareXML(ctx, v, ch)
	if e != nil {
		return p, e
	}
	_, parsed, e := Parse(raw)
	if e != nil || !savedHardwareApplied(parsed, ch) {
		return p, errors.New("Saved hardware edit could not be verified before application.")
	}
	before := map[string]string{"change": ch.Kind + " → " + ch.Value, "savedRevision": model.Revision(v.SavedXML), "definition": model.Revision(raw), "hostInterface": link}
	if ch.Kind == "hardware.edit" {
		if target, ok := strings.CutPrefix(ch.Target, "disk:"); ok {
			if disk, err := findDisk(v.Saved, target); err == nil {
				before["source"] = disk.Source
			}
		}
		if address, ok := strings.CutPrefix(ch.Target, "nic:"); ok {
			for _, item := range v.Saved.NICs {
				if item.Address == address {
					before["originalMAC"] = item.MAC
				}
			}
			for _, item := range parsed.NICs {
				if item.Address == address {
					before["resultMAC"] = item.MAC
				}
			}
		}
	}
	if ch.Kind == "boot.first" {
		before["change"] = strings.Join(v.Saved.BootOrder, ", ") + " → " + ch.Value
	}
	if ch.Kind == "memory.assign" {
		before["change"] = fmt.Sprintf("Startup RAM %d → %s MiB. Maximum RAM %d → %s MiB.", v.Saved.MemoryKiB/1024, ch.Value, v.Saved.MaxMemoryKiB/1024, ch.Extra)
	} else if ch.Kind == "cpu.assign" {
		before["change"] = fmt.Sprintf("vCPU %d → %s", v.Saved.VCPUs, ch.Value)
	} else if ch.Kind == "nic.source" {
		n, e := findNIC(v.Saved, ch.Target)
		if e != nil {
			return p, e
		}
		before["change"] = fmt.Sprintf("%s · %s %s → %s %s", ch.Target, n.Type, n.Bridge+n.HostDevice, ch.Extra, ch.Value)
	}
	resources := []string{"vm:" + v.UUID}
	if ch.Kind == "pci.group" {
		for _, id := range strings.Split(ch.Target, ",") {
			resources = append(resources, "pci:"+id)
		}
		before["change"] = ch.Value + " · " + ch.Target
	}
	return model.Plan{ID: id, Change: ch, Resources: resources, Summary: before["change"], Before: before, Expires: time.Now().UTC().Add(2 * time.Minute), Revision: model.Revision(v.UUID, v.State, before["savedRevision"], before["definition"], link)}, nil
}
func savedHardwareApplied(d model.Definition, ch model.Change) bool {
	if ch.Kind == "numa.layout" {
		cells, e := requestedCells(ch.Value, d)
		return e == nil && slices.Equal(cells, d.NUMACells)
	}
	if ch.Kind == "platform.prepare" {
		if ch.Value == "uefi" {
			return d.Firmware == "efi"
		}
		for _, g := range d.HardwareEditors {
			if g.Key == "tpm-interface" {
				for _, f := range g.Fields {
					if f.Key == "model" && f.Value == ch.Value {
						return true
					}
				}
			}
		}
		return false
	}
	if ch.Kind == "pci.group" {
		want := 0
		if ch.Value == "attach" {
			want = 1
		}
		for _, id := range strings.Split(ch.Target, ",") {
			if gpuAssigned(d, id) != want {
				return false
			}
		}
		return true
	}
	if ch.Kind == "cpu.feature" {
		for _, g := range d.HardwareEditors {
			if g.Key == "feature:"+ch.Target {
				for _, f := range g.Fields {
					if f.Key == "policy" && f.Value == ch.Value {
						return true
					}
				}
			}
		}
		return false
	}
	if ch.Kind == "hardware.edit" {
		return hardwareApplied(d, ch)
	}
	if ch.Kind == "pcie.prepare" {
		n, e := integer(ch.Value, 1, 16)
		return e == nil && len(d.NICSlots) == int(n)
	}
	if ch.Kind == "boot.first" {
		return len(d.BootOrder) > 0 && d.BootOrder[0] == ch.Value
	}
	if ch.Kind == "cpu.assign" {
		return fmt.Sprint(d.VCPUs) == ch.Value && d.VCPUs == d.MaxVCPUs
	}
	if ch.Kind == "memory.assign" {
		initial, err := integer(ch.Value, 1, 1<<30)
		maximum, maxErr := integer(ch.Extra, initial, 1<<30)
		return err == nil && maxErr == nil && d.MemoryKiB == initial*1024 && d.MaxMemoryKiB == maximum*1024
	}
	n, e := findNIC(d, ch.Target)
	return e == nil && n.Type == ch.Extra && (n.Type == "bridge" && n.Bridge == ch.Value || n.Type == "direct" && n.HostDevice == ch.Value)
}
func (c *Client) runSavedHardware(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	v, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return "", "", e
	}
	raw, link, e := c.savedHardwareXML(ctx, v, p.Change)
	if e != nil || model.Revision(raw) != p.Before["definition"] || link != p.Before["hostInterface"] {
		return "", "", errors.New("Saved configuration or host interface changed since review.")
	}
	if e = cp("save_hardware_definition"); e != nil {
		return "", "", e
	}
	// Reapply the same narrow edit to the current secure definition. The public
	// inventory deliberately omits VNC passwords and other libvirt secrets.
	secure, e := c.Call(ctx, "dumpxml", v.UUID, "--inactive", "--security-info")
	if e != nil {
		return "", "", e
	}
	x, d, e := Parse(string(secure))
	if e != nil || x.UUID != v.UUID {
		return "", "", errors.New("The saved VM identity changed.")
	}
	if string(secure) != v.SavedXML {
		protected := v
		protected.SavedXML = string(secure)
		protected.Saved = d
		edited, host, e := c.savedHardwareXML(ctx, protected, p.Change)
		if e != nil || host != link {
			return "", "", errors.New("The secure VM configuration could not be edited safely.")
		}
		raw = edited
	}
	again, e := c.Call(ctx, "dumpxml", v.UUID, "--inactive", "--security-info")
	if e != nil || string(again) != string(secure) {
		return "", "", errors.New("The saved VM definition changed before applying the edit.")
	}
	if e = c.defineReviewed(ctx, v.UUID, p.Before["savedRevision"], raw, p.Change.Kind == "numa.layout" || p.Change.Kind == "platform.prepare" || p.Change.Kind == "pci.group" || p.Change.Kind == "pcie.prepare" || p.Change.Kind == "hardware.edit" && offlineEditor(v.Saved, p.Change.Target)); e != nil {
		return "", "", e
	}
	after, e := c.VM(ctx, v.UUID)
	if e != nil || !savedHardwareApplied(after.Saved, p.Change) {
		return "", "", errors.New("Saved hardware readback differs from the reviewed change.")
	}
	return "HARDWARE_SAVED", "Saved configuration verified for the next full VM start.", nil
}
