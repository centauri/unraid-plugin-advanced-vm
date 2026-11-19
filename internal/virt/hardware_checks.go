// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"slices"
	"strings"
	"unraid-advanced-vm/internal/model"
)

func hostdevSource(raw string) string {
	var x struct {
		Type   string `xml:"type,attr"`
		Source struct {
			Address XMLPCIAddress `xml:"address"`
		} `xml:"source"`
	}
	if xml.Unmarshal([]byte(raw), &x) != nil || x.Type != "pci" {
		return ""
	}
	return pciAddress(x.Source.Address)
}
func offlineEditor(d model.Definition, key string) bool {
	for _, g := range d.HardwareEditors {
		if g.Key == key {
			return g.Offline
		}
	}
	return key == "platform"
}
func (c *Client) reviewHardwareFields(ctx context.Context, v model.VM, ch model.Change) (string, string, error) {
	if ch.Target == "platform" && v.State != "shut off" {
		return "", "", errors.New("Stop the VM before changing its machine type.")
	}
	if offlineEditor(v.Saved, ch.Target) && v.State != "shut off" {
		return "", "", errors.New("Stop the VM before changing this hardware section.")
	}
	raw, e := patchHardware(v.SavedXML, v.Saved, ch)
	if e != nil {
		return "", "", e
	}
	if ch.Target == "firmware-boot" {
		var fw struct {
			Menu struct {
				Enabled string `xml:"enable,attr"`
			} `xml:"os>bootmenu"`
		}
		if xml.Unmarshal([]byte(raw), &fw) != nil || fw.Menu.Enabled == "" {
			return "", "", errors.New("Select whether to show the firmware boot menu.")
		}
	}
	if ch.Target == "numa-placement" {
		if err := c.validateNodePlacement(ctx, raw); err != nil {
			return "", "", err
		}
	}
	if ch.Target == "tpm-interface" {
		caps, err := c.Call(ctx, "domcapabilities", "--virttype", "kvm", "--arch", "x86_64", "--machine", v.Saved.Machine)
		var dom struct {
			TPM struct {
				Supported string `xml:"supported,attr"`
				Enums     []struct {
					Name   string   `xml:"name,attr"`
					Values []string `xml:"value"`
				} `xml:"enum"`
			} `xml:"devices>tpm"`
		}
		values, _ := parseHardwareChange(ch)
		supported := false
		if err == nil && xml.Unmarshal(caps, &dom) == nil && dom.TPM.Supported == "yes" {
			for _, enum := range dom.TPM.Enums {
				if enum.Name == "model" && slices.Contains(enum.Values, values["model"]) {
					supported = true
				}
			}
		}
		if !supported {
			return "", "", errors.New("The host cannot validate this TPM interface for the selected machine.")
		}
	}
	fields, _ := parseHardwareChange(ch)
	if strings.HasPrefix(ch.Target, "disk:") {
		_, proposed, err := Parse(raw)
		if err != nil {
			return "", "", err
		}
		for _, g := range proposed.HardwareEditors {
			if g.Key != ch.Target {
				continue
			}
			for _, f := range g.Fields {
				if f.Key != "cache" || (f.Value != "none" && f.Value != "directsync") {
					continue
				}
				for _, disk := range proposed.Disks {
					if "disk:"+disk.Target != ch.Target {
						continue
					}
					probe := c.DiskTuningProbe
					if probe == nil {
						probe = directIODiskIdentity
					}
					identity, err := probe(disk.Source)
					return raw, identity, err
				}
				return "", "", errors.New("The disk backing file could not be verified.")
			}
		}
	}
	if strings.HasPrefix(ch.Target, "nic:") && fields["mac"] != "" {
		old := ""
		for _, g := range v.Saved.HardwareEditors {
			if g.Key == ch.Target {
				for _, f := range g.Fields {
					if f.Key == "mac" {
						old = f.Value
					}
				}
			}
		}
		if !strings.EqualFold(old, fields["mac"]) {
			if e = c.checkMACOwnership(ctx, model.Change{VMID: v.UUID, Mode: "both", Target: fields["mac"]}, false); e != nil {
				return "", "", e
			}
		}
	}
	if ch.Target == "cpu" || strings.HasPrefix(ch.Target, "feature:") || ch.Target == "platform" {
		_, d, e := Parse(raw)
		if e != nil {
			return "", "", e
		}
		if ch.Target == "platform" {
			// A Q35/i440fx conversion also changes implicit controllers and firmware assumptions.
			oldQ := strings.Contains(v.Saved.Machine, "q35")
			newQ := strings.Contains(d.Machine, "q35")
			if oldQ != newQ || v.Saved.TPM || v.Saved.NVRAM != "" {
				return "", "", errors.New("Machine changes with firmware state or a different chipset need a dedicated recovery workflow.")
			}
		}
		caps, e := c.Call(ctx, "domcapabilities", "--virttype", "kvm", "--arch", "x86_64", "--machine", d.Machine)
		if e != nil {
			return "", "", e
		}
		var supported struct {
			Machine string `xml:"machine"`
			CPU     struct {
				Modes []struct {
					Name      string `xml:"name,attr"`
					Supported string `xml:"supported,attr"`
					Models    []struct {
						Name   string `xml:",chardata"`
						Usable string `xml:"usable,attr"`
					} `xml:"model"`
				} `xml:"mode"`
			} `xml:"cpu"`
		}
		if xml.Unmarshal(caps, &supported) != nil || supported.Machine != d.Machine {
			return "", "", errors.New("The host cannot validate the selected machine type.")
		}
		if ch.Target != "platform" {
			mode := false
			for _, m := range supported.CPU.Modes {
				if m.Name == d.CPUMode && m.Supported == "yes" {
					mode = true
					if d.CPUMode == "custom" {
						mode = false
						for _, model := range m.Models {
							if model.Name == d.CPUModel && model.Usable == "yes" {
								mode = true
							}
						}
					}
				}
			}
			if !mode {
				return "", "", errors.New("The selected CPU mode or model is not usable on this host.")
			}
			if d.CPUMode == "custom" || strings.HasPrefix(ch.Target, "feature:") {
				r, ok := c.Runner.(InputRunner)
				if !ok {
					return "", "", errors.New("CPU comparison is unavailable.")
				}
				if _, e = r.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "hypervisor-cpu-compare", "/dev/stdin", "--virttype", "kvm", "--arch", "x86_64", "--machine", d.Machine, "--error"); e != nil {
					return "", "", errors.New("The host cannot supply the selected CPU features.")
				}
			}
		}
	}
	return raw, "", nil
}

func (c *Client) validateNodePlacement(ctx context.Context, raw string) error {
	var d struct {
		Tune struct {
			Nodes     string `xml:"nodeset,attr"`
			Mode      string `xml:"mode,attr"`
			Placement string `xml:"placement,attr"`
		} `xml:"numatune>memory"`
		Cells []struct{} `xml:"numatune>memnode"`
		CPU   struct {
			Placement string `xml:"placement,attr"`
		} `xml:"vcpu"`
	}
	if xml.Unmarshal([]byte(raw), &d) != nil || len(d.Cells) > 0 || d.Tune.Placement == "auto" || d.CPU.Placement == "auto" {
		return errors.New("Automatic or cell-specific host placement requires its existing topology policy.")
	}
	caps, err := c.Call(ctx, "--readonly", "capabilities")
	var host struct {
		Cells []struct {
			ID string `xml:"id,attr"`
		} `xml:"host>topology>cells>cell"`
	}
	if err != nil || xml.Unmarshal(caps, &host) != nil {
		return errors.New("Host NUMA topology is unavailable.")
	}
	valid := map[string]bool{}
	for _, cell := range host.Cells {
		valid[cell.ID] = true
	}
	nodes := strings.Split(d.Tune.Nodes, ",")
	if d.Tune.Mode == "" || d.Tune.Mode == "preferred" && len(nodes) != 1 {
		return errors.New("Select a placement policy. Preferred placement requires one host node.")
	}
	for _, node := range nodes {
		if !valid[node] {
			return errors.New("Choose distinct NUMA node IDs present on this host.")
		}
		delete(valid, node)
	}
	return nil
}
func hardwareReasons(raw string, d *model.Definition) {
	for i := range d.HardwareEditors {
		g := &d.HardwareEditors[i]
		if strings.HasPrefix(g.Key, "usb-controller:") {
			for _, f := range g.Fields {
				if f.Key == "model" && f.Value != "qemu-xhci" && f.Value != "nec-xhci" {
					g.Reason = "Changing USB companion-controller groups requires the native editor."
				}
			}
		}
		if g.Key == "cpu" {
			if e := fixedCPUConfig(raw, *d); e != nil {
				g.Reason = e.Error()
			}
		}
		if g.Key == "platform" && (d.NVRAM != "" || d.TPM) {
			g.Reason = "Machine changes with firmware state or a different chipset need a dedicated recovery workflow."
		}
		if g.Key == "memory-backing" {
			var x struct {
				Huge   *struct{}  `xml:"memoryBacking>hugepages"`
				NUMA   *struct{}  `xml:"cpu>numa"`
				Memory []struct{} `xml:"devices>memory"`
			}
			_ = xml.Unmarshal([]byte(raw), &x)
			if x.Huge != nil || x.NUMA != nil || len(x.Memory) > 0 {
				g.Reason = "Edit prepared NUMA, huge pages and memory devices with their dedicated workflow."
			}
		}
		if strings.HasPrefix(g.Key, "disk:") {
			for _, disk := range d.Disks {
				if "disk:"+disk.Target == g.Key && disk.ReadOnly {
					g.Reason = "Shared, read-only and physical disks require a dedicated tuning workflow."
				}
			}
		}
	}
}

func (c *Client) cpuFeatureXML(ctx context.Context, v model.VM, ch model.Change) (string, string, error) {
	if ch.Mode != "config" || ch.Extra != "" || !hwToken.MatchString(ch.Target) || !slices.Contains([]string{"require", "disable", "optional", "forbid"}, ch.Value) {
		return "", "", errors.New("Choose a CPU feature and a supported policy.")
	}
	found := 0
	out, e := editElements(v.SavedXML, map[string]elementChange{"domain/cpu/feature": func(s string, n xml.StartElement) (string, error) {
		if xmlAttr(n, "name") != ch.Target {
			return s, nil
		}
		found++
		if xmlAttr(n, "policy") == ch.Value {
			return "", errors.New("No change to save.")
		}
		return hardwareLeaf(s, n, hwField{attr: "policy"}, ch.Value)
	}})
	if e != nil {
		return "", "", e
	}
	if found > 1 {
		return "", "", errors.New("The CPU feature is duplicated.")
	}
	if found == 0 {
		out, e = insertHardwareChild(out, "domain/cpu", `<feature policy="`+ch.Value+`" name="`+ch.Target+`"/>`)
		if e != nil {
			return "", "", e
		}
	}
	// Reuse the host validation for a policy edit; comparison needs the complete proposed CPU.
	_, d, e := Parse(out)
	if e != nil {
		return "", "", e
	}
	if d.CPUMode == "" {
		return "", "", errors.New("Configure a CPU mode before adding feature policies.")
	}
	r, ok := c.Runner.(InputRunner)
	if !ok {
		return "", "", errors.New("CPU comparison is unavailable.")
	}
	_, e = r.RunInput(ctx, "virsh", []byte(out), "--connect", "qemu:///system", "--quiet", "hypervisor-cpu-compare", "/dev/stdin", "--virttype", "kvm", "--arch", "x86_64", "--machine", d.Machine, "--error")
	if e != nil {
		return "", "", errors.New("The host cannot supply the selected CPU features.")
	}
	return out, "", nil
}
