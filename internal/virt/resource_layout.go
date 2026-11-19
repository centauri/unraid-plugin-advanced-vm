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

type hotMemory struct {
	Unit  string `xml:"unit,attr"`
	Value int64  `xml:",chardata"`
	Slots int    `xml:"slots,attr"`
}
type resourceDomain struct {
	Type struct {
		Arch    string `xml:"arch,attr"`
		Machine string `xml:"machine,attr"`
	} `xml:"os>type"`
	ACPI *struct{} `xml:"features>acpi"`
	Max  hotMemory `xml:"maxMemory"`
	CPU  *struct {
		Cells []struct {
			ID    int    `xml:"id,attr"`
			CPUs  string `xml:"cpus,attr"`
			Inner string `xml:",innerxml"`
		} `xml:"numa>cell"`
	} `xml:"cpu"`
	Channels []struct {
		Target struct {
			Name string `xml:"name,attr"`
		} `xml:"target"`
	} `xml:"devices>channel"`
	DIMMs []struct {
		Model string    `xml:"model,attr"`
		Size  hotMemory `xml:"target>size"`
		Alias struct {
			Name string `xml:"name,attr"`
		} `xml:"alias"`
	} `xml:"devices>memory"`
	VCPUs []struct {
		ID      int    `xml:"id,attr"`
		Enabled string `xml:"enabled,attr"`
		Hot     string `xml:"hotpluggable,attr"`
	} `xml:"vcpus>vcpu"`
	Backing *struct {
		Huge   *struct{} `xml:"hugepages"`
		Locked *struct{} `xml:"locked"`
		Source struct {
			Type string `xml:"type,attr"`
		} `xml:"source"`
	} `xml:"memoryBacking"`
	NumTune *struct{} `xml:"numatune"`
}

func resourceLayout(raw string, d model.Definition) (resourceDomain, model.Hotplug) {
	var x resourceDomain
	var h model.Hotplug
	err := xml.Unmarshal([]byte(raw), &x)
	h.Platform = err == nil && x.Type.Arch == "x86_64" && (strings.HasPrefix(x.Type.Machine, "pc-") || x.Type.Machine == "q35" || x.Type.Machine == "pc") && x.ACPI != nil
	for _, ch := range x.Channels {
		if ch.Target.Name == "org.qemu.guest_agent.0" {
			h.Agent = true
		}
	}
	h.LimitKiB, _ = kib(x.Max.Value, x.Max.Unit)
	h.Slots = x.Max.Slots
	h.Used = len(x.DIMMs)
	h.SingleNode = x.CPU != nil && len(x.CPU.Cells) == 1 && x.CPU.Cells[0].ID == 0
	h.CPUReason = ""
	h.MemoryReason = ""
	if !h.Platform {
		h.CPUReason = "An x86-64 PC with ACPI is required."
		h.MemoryReason = h.CPUReason
		return x, h
	}
	if d.VCPUs >= d.MaxVCPUs {
		h.CPUReason = "Reserve more maximum vCPUs while the VM is stopped."
	}
	for _, v := range x.VCPUs {
		if v.ID >= d.VCPUs && (v.Enabled != "no" || v.Hot != "yes") || v.ID < d.VCPUs && v.Enabled != "yes" {
			h.CPUReason = "The per-vCPU layout has unsupported hotplug groups."
		}
	}
	if h.LimitKiB <= d.MaxMemoryKiB || h.Slots <= h.Used || !h.SingleNode {
		h.MemoryReason = "Reserve a memory ceiling, DIMM slots and one NUMA node while the VM is stopped."
	}
	for _, m := range x.DIMMs {
		if m.Model != "dimm" {
			h.MemoryReason = "This VM uses a different memory device model."
		}
	}
	if x.Backing != nil && (x.Backing.Huge != nil || x.Backing.Locked != nil || x.Backing.Source.Type != "" && x.Backing.Source.Type != "anonymous") {
		h.MemoryReason = "This memory backing requires separate host reservation."
	}
	return x, h
}

type elementChange = func(string, xml.StartElement) (string, error)

func prepareResourceXML(raw string, d model.Definition, cpus int, limitMiB int64) (string, error) {
	x, h := resourceLayout(raw, d)
	if !h.Platform {
		return "", errors.New(h.CPUReason)
	}
	if cpus < d.MaxVCPUs || cpus > 256 || limitMiB < 0 || limitMiB > 1048576 || limitMiB != 0 && (limitMiB*1024 < d.MaxMemoryKiB || limitMiB*1024 < h.LimitKiB || limitMiB%128 != 0) {
		return "", errors.New("reservations must grow within supported limits")
	}
	cpuChange := cpus != d.MaxVCPUs
	memChange := limitMiB > 0 && (limitMiB*1024 > h.LimitKiB || h.Slots <= h.Used || !h.SingleNode)
	if !cpuChange && !memChange {
		return "", errors.New("no additional capacity requested")
	}
	if x.CPU != nil && len(x.CPU.Cells) > 0 && !h.SingleNode || x.NumTune != nil || cpuChange && len(x.VCPUs) > 0 {
		return "", errors.New("prepare custom NUMA or per-vCPU mappings in VM Manager")
	}
	if memChange && (len(x.DIMMs) > 0 || x.Backing != nil && (x.Backing.Huge != nil || x.Backing.Locked != nil || x.Backing.Source.Type != "" && x.Backing.Source.Type != "anonymous")) {
		return "", errors.New("existing memory device or backing requires manual preparation")
	}
	if memChange && limitMiB*1024 <= d.MaxMemoryKiB {
		return "", errors.New("reserve a ceiling above installed memory")
	}
	edits := map[string]elementChange{}
	if cpuChange {
		edits["domain/vcpu"] = func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, strconv.Itoa(cpus), map[string]string{"current": strconv.Itoa(d.VCPUs)}, nil)
		}
		if top := d.Topology; top != nil {
			unit := max(1, top.Dies) * max(1, top.Clusters) * max(1, top.Cores) * max(1, top.Threads)
			if unit < 1 || cpus%unit != 0 {
				return "", errors.New("maximum vCPUs must form complete sockets for this topology")
			}
			edits["domain/cpu/topology"] = func(_ string, n xml.StartElement) (string, error) {
				return leafXML(n, "", map[string]string{"sockets": strconv.Itoa(cpus / unit)}, nil)
			}
		}
		if h.SingleNode {
			old := x.CPU.Cells[0].CPUs
			if old != fmt.Sprintf("0-%d", d.MaxVCPUs-1) && !(d.MaxVCPUs == 1 && old == "0") {
				return "", errors.New("custom NUMA CPU mapping requires manual preparation")
			}
			edits["domain/cpu/numa/cell"] = func(s string, n xml.StartElement) (string, error) {
				if strings.TrimSpace(x.CPU.Cells[0].Inner) != "" {
					return "", errors.New("custom NUMA cell requires manual preparation")
				}
				return leafXML(n, "", map[string]string{"cpus": fmt.Sprintf("0-%d", cpus-1)}, nil)
			}
		}
	}
	updated, err := editElements(raw, edits)
	if err != nil || !memChange {
		return updated, err
	}
	ceiling := fmt.Sprintf("<maxMemory slots='%d' unit='MiB'>%d</maxMemory>", max(4, h.Slots), limitMiB)
	edits = map[string]elementChange{}
	if x.Max.Value != 0 {
		edits["domain/maxMemory"] = func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, fmt.Sprint(limitMiB), map[string]string{"unit": "MiB", "slots": fmt.Sprint(max(4, h.Slots))}, nil)
		}
	} else {
		edits["domain/memory"] = func(s string, _ xml.StartElement) (string, error) { return ceiling + s, nil }
	}
	if !h.SingleNode {
		numa := fmt.Sprintf("<numa><cell id='0' cpus='0-%d' memory='%d' unit='KiB'/></numa>", cpus-1, d.MaxMemoryKiB)
		if x.CPU == nil {
			edits["domain/vcpu"] = func(s string, _ xml.StartElement) (string, error) { return "<cpu>" + numa + "</cpu>" + s, nil }
		} else {
			edits["domain/cpu"] = func(s string, _ xml.StartElement) (string, error) {
				if strings.HasSuffix(s, "/>") {
					return strings.TrimSuffix(s, "/>") + ">" + numa + "</cpu>", nil
				}
				if !strings.HasSuffix(s, "</cpu>") {
					return "", errors.New("unsupported CPU XML")
				}
				return strings.TrimSuffix(s, "</cpu>") + numa + "</cpu>", nil
			}
		}
	}
	return editElements(updated, edits)
}
