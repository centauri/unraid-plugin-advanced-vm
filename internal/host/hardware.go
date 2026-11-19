// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CPU struct {
	ID       int    `json:"id"`
	Online   *bool  `json:"online"`
	Socket   *int   `json:"socket"`
	Core     *int   `json:"core"`
	Siblings string `json:"siblings"`
}
type PCIDevice struct {
	Address string `json:"address"`
	Vendor  string `json:"vendor"`
	Device  string `json:"device"`
	Class   string `json:"class"`
	Driver  string `json:"driver"`
	Group   *int   `json:"group"`
}
type Hardware struct {
	At       time.Time   `json:"at"`
	CPUs     []CPU       `json:"cpus"`
	PCI      []PCIDevice `json:"pci"`
	Warnings []string    `json:"warnings"`
}

var pciName = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-1][0-9a-f]\.[0-7]$`)
var driverName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

// InspectHardware reads a fixed sysfs allowlist only on an explicit request.
// It never accesses PCI configuration space, ROMs or bind/unbind controls.
func InspectHardware(ctx context.Context) (Hardware, error) { return hardwareAt(ctx, "/sys") }
func readAttribute(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return "", err
	}
	if len(b) > 4096 {
		return "", errors.New("sysfs attribute exceeds limit")
	}
	return strings.TrimSpace(string(b)), nil
}
func cpuList(raw string) ([]int, error) {
	if raw == "" {
		return []int{}, nil
	}
	ids := []int{}
	seen := map[int]bool{}
	for _, item := range strings.Split(raw, ",") {
		pair := strings.Split(item, "-")
		if len(pair) > 2 {
			return nil, errors.New("invalid CPU list")
		}
		first, err := strconv.Atoi(pair[0])
		if err != nil || first < 0 || first > 65535 {
			return nil, errors.New("invalid CPU list")
		}
		last := first
		if len(pair) == 2 {
			last, err = strconv.Atoi(pair[1])
			if err != nil || last < first || last > 65535 {
				return nil, errors.New("invalid CPU list")
			}
		}
		if len(ids)+last-first+1 > 4096 {
			return nil, errors.New("CPU inventory exceeds limit")
		}
		for id := first; id <= last; id++ {
			if seen[id] {
				return nil, errors.New("duplicate CPU identity")
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids, nil
}
func numberAttribute(path string) *int {
	raw, err := readAttribute(path)
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}
func hexAttribute(path string, digits int) string {
	raw, err := readAttribute(path)
	if err != nil || len(raw) != digits+2 || !strings.HasPrefix(raw, "0x") {
		return ""
	}
	if _, err = strconv.ParseUint(raw[2:], 16, 32); err != nil {
		return ""
	}
	return raw
}
func hardwareAt(parent context.Context, root string) (Hardware, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	out := Hardware{At: time.Now().UTC(), CPUs: []CPU{}, PCI: []PCIDevice{}, Warnings: []string{}}
	cpuRoot := filepath.Join(root, "devices/system/cpu")
	raw, err := readAttribute(filepath.Join(cpuRoot, "present"))
	ids, listErr := cpuList(raw)
	if err != nil || listErr != nil {
		out.Warnings = append(out.Warnings, "CPU inventory is unavailable.")
	} else {
		onlineRaw, onlineErr := readAttribute(filepath.Join(cpuRoot, "online"))
		onlineIDs, parseErr := cpuList(onlineRaw)
		online := map[int]bool{}
		for _, id := range onlineIDs {
			online[id] = true
		}
		incomplete := onlineErr != nil || parseErr != nil
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			path := filepath.Join(cpuRoot, "cpu"+strconv.Itoa(id), "topology")
			cpu := CPU{ID: id, Socket: numberAttribute(filepath.Join(path, "physical_package_id")), Core: numberAttribute(filepath.Join(path, "core_id"))}
			if onlineErr == nil && parseErr == nil {
				value := online[id]
				cpu.Online = &value
			}
			if siblings, e := readAttribute(filepath.Join(path, "thread_siblings_list")); e == nil {
				if _, e = cpuList(siblings); e == nil {
					cpu.Siblings = siblings
				}
			}
			if cpu.Socket == nil || cpu.Core == nil || cpu.Siblings == "" {
				incomplete = true
			}
			out.CPUs = append(out.CPUs, cpu)
		}
		if incomplete {
			out.Warnings = append(out.Warnings, "Some CPU topology details are unavailable.")
		}
	}
	pciRoot := filepath.Join(root, "bus/pci/devices")
	directory, err := os.Open(pciRoot)
	if err != nil {
		out.Warnings = append(out.Warnings, "PCI inventory is unavailable.")
		return out, ctx.Err()
	}
	names, readErr := directory.Readdirnames(4097)
	directory.Close()
	if len(names) > 4096 || readErr != nil && readErr != io.EOF {
		return out, errors.New("PCI inventory exceeds limit or cannot be read")
	}
	sort.Strings(names)
	incomplete := false
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if !pciName.MatchString(name) {
			continue
		}
		path := filepath.Join(pciRoot, name)
		device := PCIDevice{Address: name, Vendor: hexAttribute(filepath.Join(path, "vendor"), 4), Device: hexAttribute(filepath.Join(path, "device"), 4), Class: hexAttribute(filepath.Join(path, "class"), 6)}
		if target, e := os.Readlink(filepath.Join(path, "driver")); e == nil && driverName.MatchString(filepath.Base(target)) {
			device.Driver = filepath.Base(target)
		}
		if target, e := os.Readlink(filepath.Join(path, "iommu_group")); e == nil {
			group, e := strconv.Atoi(filepath.Base(target))
			if e == nil && group >= 0 && group <= 1048575 {
				device.Group = &group
			}
		}
		if device.Vendor == "" || device.Device == "" || device.Class == "" {
			incomplete = true
		}
		out.PCI = append(out.PCI, device)
	}
	if incomplete {
		out.Warnings = append(out.Warnings, "Some PCI device details are unavailable.")
	}
	return out, ctx.Err()
}
