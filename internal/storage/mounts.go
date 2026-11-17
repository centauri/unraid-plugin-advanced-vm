// SPDX-License-Identifier: GPL-2.0-only
package storage

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type Mount struct {
	ID, Device, Root, Path, FS string
	Options                    string
}

func unescape(s string) string {
	r := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	return r.Replace(s)
}
func ParseMounts(data string) ([]Mount, error) {
	var out []Mount
	s := bufio.NewScanner(strings.NewReader(data))
	s.Buffer(make([]byte, 4096), 1<<20)
	for s.Scan() {
		p := strings.SplitN(s.Text(), " - ", 2)
		if len(p) != 2 {
			return nil, errors.New("invalid mountinfo")
		}
		a, b := strings.Fields(p[0]), strings.Fields(p[1])
		if len(a) < 6 || len(b) < 3 {
			return nil, errors.New("invalid mountinfo")
		}
		out = append(out, Mount{a[0], a[2], unescape(a[3]), unescape(a[4]), b[0], a[5] + "," + b[2]})
	}
	return out, s.Err()
}
func Within(path, root string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
func Match(path string, m []Mount) (Mount, error) {
	var best Mount
	ambiguous := false
	for _, v := range m {
		if Within(path, v.Path) && len(v.Path) > len(best.Path) {
			best = v
			ambiguous = false
		} else if Within(path, v.Path) && v.Path == best.Path {
			ambiguous = true
		}
	}
	if ambiguous {
		return Mount{}, errors.New("ambiguous stacked mount; storage access refused")
	}
	if best.Path == "" {
		return best, errors.New("mount unavailable")
	}
	return best, nil
}
func VerifyPool(path string, m []Mount) (Mount, error) {
	p, e := filepath.EvalSymlinks(path)
	if e != nil {
		return Mount{}, e
	}
	if p != filepath.Clean(path) {
		return Mount{}, errors.New("pool paths must not contain symlinks")
	}
	mount, e := Match(p, m)
	if e != nil {
		return mount, e
	}
	if p == mount.Path {
		return mount, errors.New("select a directory within the pool")
	}
	return mount, validPool(mount, m)
}

func validPool(mount Mount, m []Mount) error {
	parts := strings.Split(strings.TrimPrefix(mount.Path, "/"), "/")
	if len(parts) != 2 || parts[0] != "mnt" || parts[1] == "user" || parts[1] == "user0" || parts[1] == "disks" || strings.HasPrefix(parts[1], "disk") {
		return errors.New("select a direct mounted local pool")
	}
	if mount.FS != "btrfs" && mount.FS != "zfs" && mount.FS != "xfs" {
		return errors.New("unsupported pool filesystem")
	}
	if strings.Contains(","+mount.Options+",", ",ro,") {
		return errors.New("pool is read-only")
	}
	for _, v := range m {
		if v.Path == "/boot" && v.Device == mount.Device {
			return errors.New("boot device storage is forbidden")
		}
	}
	// A subdirectory bind mount must not masquerade as the original pool mount.
	if mount.FS != "btrfs" && mount.FS != "zfs" && mount.Root != "/" {
		return errors.New("bind-mounted state directory is forbidden")
	}
	return nil
}

type Guard struct {
	Path       string
	Mount      Mount
	ReadMounts func() ([]Mount, error)
	Identity   os.FileInfo
}

func SystemMounts() ([]Mount, error) {
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return nil, e
	}
	return ParseMounts(string(b))
}

// Open requires an existing directory. Missing mounts are never recreated.
func Open(path string) (*Guard, error) {
	m, e := SystemMounts()
	if e != nil {
		return nil, e
	}
	v, e := VerifyPool(path, m)
	if e != nil {
		return nil, e
	}
	st, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !st.IsDir() {
		return nil, errors.New("state path is not a directory")
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state directory must be root-owned with permissions 0700")
	}
	return &Guard{Path: path, Mount: v, ReadMounts: SystemMounts, Identity: st}, nil
}
func (g *Guard) Check() error {
	st, err := os.Lstat(g.Path)
	if err != nil {
		return err
	}
	if g.Identity != nil && !os.SameFile(g.Identity, st) {
		return errors.New("state directory identity changed")
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || stat.Uid != 0 || st.Mode().Perm()&0077 != 0 {
		return errors.New("state directory ownership or permissions changed")
	}
	m, e := g.ReadMounts()
	if e != nil {
		return e
	}
	v, e := VerifyPool(g.Path, m)
	if e != nil {
		return e
	}
	if v != g.Mount {
		return errors.New("pool mount identity changed")
	}
	return nil
}
func Runtime(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("runtime path must be absolute and clean")
	}
	if st, err := os.Lstat(path); err == nil {
		stat, ok := st.Sys().(*syscall.Stat_t)
		if !st.IsDir() || !ok || stat.Uid != 0 || st.Mode().Perm()&0077 != 0 {
			return errors.New("existing runtime must be root-owned with permissions 0700")
		}
	}
	ancestor := path
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return errors.New("runtime parent unavailable")
		}
		ancestor = parent
	}
	real, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return err
	}
	if real != ancestor {
		return errors.New("runtime symlinks are forbidden")
	}
	m, e := SystemMounts()
	if e != nil {
		return e
	}
	v, e := Match(path, m)
	if e != nil {
		return e
	}
	if v.FS != "tmpfs" && v.FS != "ramfs" && v.FS != "rootfs" {
		return fmt.Errorf("runtime must be RAM-backed, found %s", v.FS)
	}
	return nil
}
func PositiveBytes(s string) (int64, error) {
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n <= 0 {
		return 0, errors.New("expected positive byte count")
	}
	return n, nil
}

// Pin connects path validation to the exact opened directory before SQLite opens.
func (g *Guard) Pin() (*os.File, error) {
	if err := g.Check(); err != nil {
		return nil, err
	}
	f, err := os.Open(g.Path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if g.Identity == nil || !os.SameFile(g.Identity, st) {
		f.Close()
		return nil, errors.New("state directory changed while opening")
	}
	if err = g.Check(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// MountSource returns the kernel's mount source for the exact observed mount.
// Btrfs st_dev is a filesystem identifier and can differ from its block device.
func MountSource(want Mount) (string, error) {
	data, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return "", e
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, want.ID+" ") {
			continue
		}
		m, e := ParseMounts(line)
		if e != nil || len(m) != 1 || m[0] != want {
			break
		}
		_, tail, _ := strings.Cut(line, " - ")
		return unescape(strings.Fields(tail)[1]), nil
	}
	return "", errors.New("mount source changed")
}
