// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type mediaRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type HistoryAdvice struct {
	Medium  string `json:"medium"`
	Minutes int    `json:"minutes"`
}

type vdev struct {
	Type     string          `json:"vdev_type"`
	State    string          `json:"state"`
	Path     string          `json:"path"`
	Children map[string]vdev `json:"vdevs"`
}

func zfsMembers(raw []byte, pool string) []string {
	var result struct {
		Pools map[string]struct {
			Vdevs map[string]vdev `json:"vdevs"`
			State string          `json:"state"`
		} `json:"pools"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Pools[pool].State != "ONLINE" {
		return nil
	}
	var paths []string
	var visit func(vdev) bool
	visit = func(d vdev) bool {
		if d.State != "ONLINE" {
			return false
		}
		if len(d.Children) == 0 {
			if d.Type != "disk" || !strings.HasPrefix(d.Path, "/dev/") {
				return false
			}
			paths = append(paths, d.Path)
			return true
		}
		for _, child := range d.Children {
			if !visit(child) {
				return false
			}
		}
		return true
	}
	for _, v := range result.Pools[pool].Vdevs {
		if !visit(v) {
			return nil
		}
	}
	return paths
}

func btrfsMembers(raw []byte) []string {
	var total int
	var paths []string
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == "Total" && f[1] == "devices" {
			total, _ = strconv.Atoi(f[2])
		}
		if len(f) >= 4 && f[0] == "devid" && f[len(f)-2] == "path" && strings.HasPrefix(f[len(f)-1], "/dev/") {
			paths = append(paths, f[len(f)-1])
		}
	}
	if total != len(paths) {
		return nil
	}
	return paths
}

type blockInfo struct {
	Name       string      `json:"name"`
	Type       string      `json:"type"`
	Transport  string      `json:"tran"`
	Rotational *bool       `json:"rota"`
	Removable  *bool       `json:"rm"`
	Parents    []blockInfo `json:"children"`
}

func classifyMembers(raw []byte, paths []string) HistoryAdvice {
	conservative := HistoryAdvice{"unknown", 720}
	var report struct {
		Devices []blockInfo `json:"blockdevices"`
	}
	if json.Unmarshal(raw, &report) != nil || len(paths) == 0 {
		return conservative
	}
	found := map[string]bool{}
	types := map[string]bool{}
	var visit func(blockInfo)
	visit = func(b blockInfo) {
		if len(b.Parents) > 0 {
			for _, p := range b.Parents {
				visit(p)
			}
			return
		}
		switch {
		case b.Transport == "usb" || b.Removable != nil && *b.Removable:
			types["removable"] = true
		case b.Type != "disk" || b.Rotational == nil || b.Removable == nil:
			types["unknown"] = true
		case b.Transport != "nvme" && b.Transport != "sata" && b.Transport != "sas" && b.Transport != "ata":
			types["unknown"] = true
		case *b.Rotational:
			types["hdd"] = true
		default:
			types["ssd"] = true
		}
	}
	for _, b := range report.Devices {
		found[b.Name] = true
		visit(b)
	}
	for _, p := range paths {
		if !found[p] {
			return conservative
		}
	}
	switch {
	case types["removable"]:
		return HistoryAdvice{"removable", 360}
	case types["unknown"]:
		return conservative
	case types["hdd"] && types["ssd"]:
		return HistoryAdvice{"mixed", 60}
	case types["hdd"]:
		return HistoryAdvice{"hdd", 60}
	case types["ssd"]:
		return HistoryAdvice{"ssd", 15}
	}
	return conservative
}

// Inspect only a validated, saved pool. Missing tools or uncertain physical
// topology offer a conservative interval without guessing from the pool name.
func RecommendHistory(ctx context.Context, g *Guard, r mediaRunner) HistoryAdvice {
	unknown := HistoryAdvice{"unknown", 720}
	source, err := MountSource(g.Mount)
	if err != nil {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var paths []string
	switch g.Mount.FS {
	case "zfs":
		pool, _, _ := strings.Cut(source, "/")
		if pool == "" || strings.HasPrefix(pool, "-") {
			return unknown
		}
		raw, e := r.Run(ctx, "zpool", "status", "-jLP", pool)
		if e != nil {
			return unknown
		}
		paths = zfsMembers(raw, pool)
	case "btrfs":
		raw, e := r.Run(ctx, "btrfs", "filesystem", "show", "--raw", g.Mount.Path)
		if e != nil {
			return unknown
		}
		paths = btrfsMembers(raw)
	case "xfs":
		paths = []string{source}
	}
	if len(paths) == 0 || len(paths) > 128 {
		return unknown
	}
	for i, p := range paths {
		dev, e := filepath.EvalSymlinks(p)
		if e != nil || !strings.HasPrefix(dev, "/dev/") {
			return unknown
		}
		paths[i] = dev
	}
	raw, e := r.Run(ctx, "lsblk", append([]string{"-J", "-s", "-p", "-o", "NAME,TYPE,ROTA,TRAN,RM", "--"}, paths...)...)
	if e != nil {
		return unknown
	}
	return classifyMembers(raw, paths)
}
