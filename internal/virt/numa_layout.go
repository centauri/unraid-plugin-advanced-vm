// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

const complexNUMA = "This topology has hotplug, host binding, large pages or cell-specific policies. Preserve it with its dedicated editor."

func numaInventory(raw string, d model.Definition) ([]model.NUMACell, string) {
	layout, _ := resourceLayout(raw, d)
	if layout.Max.Value != 0 || len(layout.DIMMs) > 0 || len(layout.VCPUs) > 0 || d.MaxVCPUs != d.VCPUs || d.MaxVCPUs > 1024 || d.MaxMemoryKiB%1024 != 0 || layout.NumTune != nil || layout.Backing != nil && layout.Backing.Huge != nil {
		return nil, complexNUMA
	}
	var cells []model.NUMACell
	count := 0
	_, e := editElements(raw, map[string]elementChange{"domain/cpu/numa": func(s string, n xml.StartElement) (string, error) {
		count++
		dec := xml.NewDecoder(strings.NewReader(s))
		depth := 0
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			switch node := tok.(type) {
			case xml.StartElement:
				depth++
				if node.Name.Space != "" {
					return "", errors.New(complexNUMA)
				}
				if depth == 1 && node.Name.Local == "numa" && len(node.Attr) == 0 {
					continue
				}
				if depth != 2 || node.Name.Local != "cell" {
					return "", errors.New(complexNUMA)
				}
				for _, a := range node.Attr {
					if a.Name.Space != "" || !slices.Contains([]string{"id", "cpus", "memory", "unit"}, a.Name.Local) {
						return "", errors.New(complexNUMA)
					}
				}
				if xmlAttr(node, "id") != strconv.Itoa(len(cells)) || len(cells) >= 16 {
					return "", errors.New(complexNUMA)
				}
				mem, err := strconv.ParseInt(xmlAttr(node, "memory"), 10, 64)
				if err != nil || mem <= 0 || mem > 1<<50 {
					return "", errors.New(complexNUMA)
				}
				sz, err := kib(mem, xmlAttr(node, "unit"))
				if err != nil || sz <= 0 || sz%1024 != 0 {
					return "", errors.New(complexNUMA)
				}
				cpus, err := canonicalCPUSet(xmlAttr(node, "cpus"))
				if err != nil {
					return "", err
				}
				cells = append(cells, model.NUMACell{CPUs: cpus, MemoryMiB: sz / 1024})
			case xml.EndElement:
				depth--
			case xml.CharData:
				if strings.TrimSpace(string(node)) != "" {
					return "", errors.New(complexNUMA)
				}
			default:
				return "", errors.New(complexNUMA)
			}
		}
		return s, nil
	}})
	if e != nil || count > 1 || count == 1 && len(cells) == 0 {
		return nil, complexNUMA
	}
	return cells, ""
}
func requestedCells(value string, d model.Definition) ([]model.NUMACell, error) {
	var cells []model.NUMACell
	dec := json.NewDecoder(strings.NewReader(value))
	dec.DisallowUnknownFields()
	if len(value) > 4096 || dec.Decode(&cells) != nil || dec.Decode(new(any)) != io.EOF || cells == nil || len(cells) > 16 || d.MaxVCPUs < 1 || d.MaxVCPUs > 1024 {
		return nil, errors.New("Choose up to 16 cells for a fixed CPU topology.")
	}
	used := map[int]bool{}
	var total int64
	for i, cell := range cells {
		if cell.MemoryMiB <= 0 || cell.MemoryMiB > d.MaxMemoryKiB/1024 {
			return nil, errors.New("Cell memory must fit in the configured RAM.")
		}
		total += cell.MemoryMiB
		for _, part := range strings.Split(cell.CPUs, ",") {
			lo, hi, span := strings.Cut(part, "-")
			a, err := strconv.Atoi(lo)
			if err != nil || a < 0 || a >= d.MaxVCPUs {
				return nil, errors.New("Use virtual CPU numbers within the configured CPU count.")
			}
			b := a
			if span {
				b, err = strconv.Atoi(hi)
				if err != nil || b < a || b >= d.MaxVCPUs {
					return nil, errors.New("Invalid virtual CPU range.")
				}
			}
			for id := a; id <= b; id++ {
				if used[id] {
					return nil, errors.New("A virtual CPU can belong to only one NUMA cell.")
				}
				used[id] = true
			}
		}
		normalized, err := canonicalCPUSet(cell.CPUs)
		if err != nil {
			return nil, err
		}
		cells[i].CPUs = normalized
	}
	if len(cells) > 0 && (len(used) != d.MaxVCPUs || total*1024 != d.MaxMemoryKiB) {
		return nil, errors.New("The NUMA cells must cover every virtual CPU and all configured RAM.")
	}
	return cells, nil
}
func numaXML(v model.VM, ch model.Change) (string, error) {
	if v.State != "shut off" || ch.Target != "" || ch.Extra != "" || ch.Mode != "config" {
		return "", errors.New("Stop the VM before changing this hardware section.")
	}
	current, reason := numaInventory(v.SavedXML, v.Saved)
	if reason != "" {
		return "", errors.New(reason)
	}
	cells, e := requestedCells(ch.Value, v.Saved)
	if e != nil {
		return "", e
	}
	if slices.Equal(current, cells) {
		return "", errors.New("No change to save.")
	}
	var replacement strings.Builder
	if len(cells) > 0 {
		replacement.WriteString("<numa>")
		for id, cell := range cells {
			fmt.Fprintf(&replacement, `<cell id="%d" cpus="%s" memory="%d" unit="KiB"/>`, id, cell.CPUs, cell.MemoryMiB*1024)
		}
		replacement.WriteString("</numa>")
	}
	if len(current) == 0 {
		return insertHardwareChild(v.SavedXML, "domain/cpu", replacement.String())
	}
	return editElements(v.SavedXML, map[string]elementChange{"domain/cpu/numa": func(string, xml.StartElement) (string, error) { return replacement.String(), nil }})
}
