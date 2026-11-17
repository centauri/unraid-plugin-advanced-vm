// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

// PoolInventory describes mounted data pools for reads. Write destinations
// still use their own mount, permissions and durability checks.
type PoolInventory struct {
	Roots    map[string]Mount
	mounts   []Mount
	datasets map[string]string
}

var arrayDisk = regexp.MustCompile("^disk[0-9]+$")

func ReadPoolInventory() (*PoolInventory, error) {
	mounts, err := SystemMounts()
	if err != nil {
		return nil, err
	}
	return poolInventory(mounts), nil
}

func poolInventory(mounts []Mount) *PoolInventory {
	p := &PoolInventory{Roots: map[string]Mount{}, mounts: mounts, datasets: map[string]string{}}
	boot, _ := Match("/boot", mounts)
	for _, m := range mounts {
		name := filepath.Base(m.Path)
		if filepath.Dir(m.Path) != "/mnt" || name == "user" || name == "user0" || name == "disks" || name == "remotes" || arrayDisk.MatchString(name) || (boot.Path == "/boot" && boot.Device == m.Device) {
			continue
		}
		if m.FS != "xfs" && m.FS != "zfs" && m.FS != "btrfs" || m.Root != "/" {
			continue
		}
		if actual, err := Match(m.Path, mounts); err == nil && actual == m {
			p.Roots[m.Path] = m
		}
	}
	return p
}

func (p *PoolInventory) dataset(m Mount) string {
	if s, ok := p.datasets[m.ID]; ok {
		return s
	}
	s, _ := MountSource(m)
	p.datasets[m.ID] = s
	return s
}

func (p *PoolInventory) direct(path string) string {
	parts := strings.SplitN(strings.TrimPrefix(path, "/mnt/"), "/", 2)
	if !strings.HasPrefix(path, "/mnt/") || len(parts) != 2 {
		return ""
	}
	root, ok := p.Roots["/mnt/"+parts[0]]
	if !ok {
		return ""
	}
	m, err := Match(path, p.mounts)
	if err != nil {
		return ""
	}
	if m == root {
		return root.Path
	}
	if m.FS == "zfs" && root.FS == "zfs" && m.Root == "/" {
		dataset := p.dataset(root)
		if dataset != "" && strings.HasPrefix(p.dataset(m), dataset+"/") {
			return root.Path
		}
	}
	return ""
}

// Locate follows existing share aliases. For SHFS use the location of the file
// itself, never share placement preferences or a same-named candidate on disk.
func (p *PoolInventory) Locate(path string) string {
	if !strings.HasPrefix(path, "/mnt/") || filepath.Clean(path) != path {
		return ""
	}
	// A path on an array disk or a remote mount can be classified from the
	// mount table. Avoid touching its files while browsing the overview.
	if !Within(path, "/mnt/user") && !Within(path, "/mnt/user0") && p.direct(path) == "" {
		return ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	if root := p.direct(real); root != "" {
		if st, err := os.Stat(real); err == nil && st.Mode().IsRegular() {
			return root
		}
		return ""
	}
	m, err := Match(real, p.mounts)
	if err != nil || m.FS != "fuse.shfs" || m.Path != "/mnt/user" && m.Path != "/mnt/user0" {
		return ""
	}
	if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	var b [256]byte
	n, err := unix.Getxattr(real, "system.LOCATION", b[:])
	if err != nil {
		return ""
	}
	name := strings.TrimRight(string(b[:n]), "\x00")
	root := "/mnt/" + name
	if _, ok := p.Roots[root]; !ok {
		return ""
	}
	relative, err := filepath.Rel(m.Path, real)
	if err != nil {
		return ""
	}
	return p.direct(filepath.Join(root, relative))
}
