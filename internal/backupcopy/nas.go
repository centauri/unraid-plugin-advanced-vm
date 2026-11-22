// SPDX-License-Identifier: GPL-2.0-only
package backupcopy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/storage"
)

type NAS struct {
	root     *os.Root
	check    func() error
	identity string
}

func VerifyNetworkPath(path string, mounts []storage.Mount) (storage.Mount, error) {
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != filepath.Clean(path) || !strings.HasPrefix(path, "/mnt/") {
		return storage.Mount{}, errors.New("The NAS directory must exist without symlinks.")
	}
	return verifyNetworkMount(path, mounts)
}
func verifyNetworkMount(path string, mounts []storage.Mount) (storage.Mount, error) {
	m, e := storage.Match(path, mounts)
	if e != nil {
		return m, e
	}
	if m.FS != "cifs" && m.FS != "smb3" && m.FS != "nfs" && m.FS != "nfs4" {
		return m, errors.New("The selected directory is not on a mounted SMB or NFS share.")
	}
	opts := "," + m.Options + ","
	if strings.Contains(opts, ",ro,") {
		return m, errors.New("The network share is read-only.")
	}
	if m.Root != "/" {
		return m, errors.New("Select the original network mount, not a bind-mounted alias.")
	}
	if !strings.Contains(opts, ",soft,") && !strings.Contains(opts, ",softerr,") {
		return m, errors.New("The network share requires bounded I/O timeouts (soft or softerr mount option).")
	}
	for _, v := range mounts {
		if v.Path == "/boot" && v.Device == m.Device {
			return m, errors.New("Boot-device storage is forbidden.")
		}
		if v.Path != m.Path && storage.Within(v.Path, path) {
			return m, errors.New("Nested mounts inside the NAS directory are unsupported.")
		}
	}
	return m, nil
}
func OpenNAS(t Target) (*NAS, error) {
	mounts, e := storage.SystemMounts()
	if e != nil {
		return nil, e
	}
	m, e := VerifyNetworkPath(t.Path, mounts)
	if e != nil {
		return nil, e
	}
	st, e := os.Lstat(t.Path)
	if e != nil || !st.IsDir() {
		return nil, errors.New("Select an existing NAS directory.")
	}
	source, e := storage.MountSource(m)
	if e != nil {
		return nil, e
	}
	root, e := os.OpenRoot(t.Path)
	if e != nil {
		return nil, e
	}
	info, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		root.Close()
		return nil, errors.New("NAS file identity is unavailable.")
	}
	identity := fmt.Sprintf("%v:%s:%d:%d", m, source, info.Dev, info.Ino)
	n := &NAS{root: root, identity: fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))}
	n.check = func() error {
		ms, e := storage.SystemMounts()
		if e != nil {
			return e
		}
		now, e := VerifyNetworkPath(t.Path, ms)
		if e != nil {
			return e
		}
		info, e := os.Lstat(t.Path)
		if e != nil || now != m || !os.SameFile(st, info) {
			return errors.New("The network mount or destination directory changed.")
		}
		opened, e := root.Stat(".")
		if e != nil || !os.SameFile(st, opened) {
			return errors.New("The network directory changed while opening.")
		}
		return nil
	}
	if e = n.Check(); e != nil {
		root.Close()
		return nil, e
	}
	return n, nil
}
func (n *NAS) Identity() string { return n.identity }
func (n *NAS) Check() error     { return n.check() }
func (n *NAS) Close() error     { return n.root.Close() }
func (n *NAS) directory(key string, create bool) (*os.Root, string, error) {
	if !keyPattern.MatchString(key) {
		return nil, "", errors.New("Invalid backup object name.")
	}
	if e := n.Check(); e != nil {
		return nil, "", e
	}
	parts := strings.Split(key, "/")
	parent := n.root
	var own *os.Root
	for _, name := range parts[:2] {
		st, e := parent.Lstat(name)
		if os.IsNotExist(e) && create {
			if e = n.Check(); e != nil {
				if own != nil {
					own.Close()
				}
				return nil, "", e
			}
			e = parent.Mkdir(name, 0700)
			if e != nil && !os.IsExist(e) {
				if own != nil {
					own.Close()
				}
				return nil, "", e
			}
			st, e = parent.Lstat(name)
		}
		if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			if own != nil {
				own.Close()
			}
			if e == nil {
				e = errors.New("Unsafe NAS backup directory.")
			}
			return nil, "", e
		}
		child, e := parent.OpenRoot(name)
		if e != nil {
			if own != nil {
				own.Close()
			}
			return nil, "", e
		}
		now, e := child.Stat(".")
		if own != nil {
			own.Close()
		}
		if e != nil || !os.SameFile(st, now) {
			child.Close()
			return nil, "", errors.New("NAS backup directory changed.")
		}
		parent = child
		own = child
	}
	return own, parts[2], nil
}
func (n *NAS) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	dir, name, e := n.directory(key, false)
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	st, e := dir.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() > ChunkBytes {
		return nil, errors.New("Unsafe NAS backup object.")
	}
	f, e := dir.Open(name)
	if e != nil {
		return nil, e
	}
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) {
		f.Close()
		return nil, errors.New("NAS backup object changed.")
	}
	return f, nil
}
func (n *NAS) Put(ctx context.Context, key string, data []byte) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if len(data) > ChunkBytes {
		return errors.New("Backup object exceeds chunk limit.")
	}
	dir, name, e := n.directory(key, true)
	if e != nil {
		return e
	}
	defer dir.Close()
	var id [16]byte
	if _, e = rand.Read(id[:]); e != nil {
		return e
	}
	tmp := fmt.Sprintf(".incoming-%x", id)
	f, e := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	defer dir.Remove(tmp)
	if _, e = f.Write(data); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = n.Check(); e != nil {
		return e
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Linking publishes a complete file atomically without ever replacing a name.
	if e = dir.Link(tmp, name); os.IsExist(e) {
		return ErrExists
	} else if e != nil {
		return errors.New("The NAS must support atomic hard-link publication; the object was not published.")
	}
	d, e := dir.Open(".")
	if e != nil {
		return e
	}
	defer d.Close()
	if e = d.Sync(); e != nil {
		return e
	}
	return n.Check()
}
func (n *NAS) ListSets(ctx context.Context) ([]string, error) { return n.listNamespace(ctx, "sets") }
func (n *NAS) ListChainPoints(ctx context.Context) ([]string, error) {
	return n.listNamespace(ctx, "chains")
}
func (n *NAS) listNamespace(ctx context.Context, namespace string) ([]string, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := n.Check(); e != nil {
		return nil, e
	}
	st, e := n.root.Lstat(namespace)
	if os.IsNotExist(e) {
		return []string{}, nil
	}
	if e != nil {
		return nil, e
	}
	if !st.IsDir() {
		return nil, errors.New("Unsafe NAS set index.")
	}
	d, e := n.root.Open(namespace)
	if e != nil {
		return nil, e
	}
	defer d.Close()
	entries, e := d.ReadDir(1001)
	if e != nil && e != io.EOF {
		return nil, e
	}
	if len(entries) > 1000 {
		return nil, errors.New("External repository exceeds the 1000-set listing limit.")
	}
	out := []string{}
	for _, v := range entries {
		if v.IsDir() && ID.MatchString(v.Name()) {
			out = append(out, v.Name())
		}
	}
	sort.Strings(out)
	return out, n.Check()
}
