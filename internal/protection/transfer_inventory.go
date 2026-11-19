// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

type TransferEntry struct {
	Name      string     `json:"name"`
	Format    string     `json:"format"`
	Label     string     `json:"label"`
	FileBytes *int64     `json:"fileBytes,omitempty"`
	Modified  *time.Time `json:"modified,omitempty"`
	Set       *Summary   `json:"set,omitempty"`
	Blocked   string     `json:"blocked,omitempty"`
}
type Transfers struct {
	Configured  bool            `json:"configured"`
	Directory   string          `json:"directory"`
	Entries     []TransferEntry `json:"entries"`
	Unavailable []TransferEntry `json:"unavailable,omitempty"`
}

var inputName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._ -]{0,159}$")

func inputFormat(name string) string {
	if !inputName.MatchString(name) {
		return ""
	}
	if id, ok := strings.CutPrefix(name, "set-"); ok && setID.MatchString(id) {
		return "avm"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".raw", ".img":
		return "raw"
	case ".qcow2":
		return "qcow2"
	case ".vmdk":
		return "vmdk"
	case ".vhdx":
		return "vhdx"
	case ".ovf":
		return "ovf"
	}
	return ""
}
func TransferInventory(ctx context.Context, path string) (Transfers, error) {
	out := Transfers{Directory: path, Configured: path != "", Entries: []TransferEntry{}}
	if path == "" {
		return out, nil
	}
	r, e := OpenRepository(path)
	if e != nil {
		return out, e
	}
	defer r.Close()
	return r.listTransfers(ctx, out)
}

func (r *Repository) listTransfers(ctx context.Context, out Transfers) (Transfers, error) {
	dir, e := r.root.Open(".")
	if e != nil {
		return out, e
	}
	defer dir.Close()
	parent, e := dir.Stat()
	if e != nil {
		return out, e
	}
	entries, e := dir.ReadDir(1001)
	if e != nil && e != io.EOF {
		return out, e
	}
	if len(entries) > 1000 {
		return out, errors.New("transfer directory has more than 1000 entries")
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		name := entry.Name()
		format := inputFormat(name)
		if !inputName.MatchString(name) || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if format == "" && strings.EqualFold(filepath.Ext(name), ".ova") {
			format = "ova"
		}
		if format == "" {
			continue
		}
		item := TransferEntry{Name: name, Label: name, Format: format}
		if format == "avm" {
			if !entry.IsDir() {
				continue
			}
			set, err := r.Read(name[4:])
			if err != nil {
				item.Blocked = "Portable set metadata could not be read."
			} else {
				summary := summarize(set)
				item.Set = &summary
				if summary.VMName != "" {
					item.Label = summary.VMName + " · " + name
				}
				if summary.Status != "completed" || summary.Mode != "stopped-full" {
					item.Blocked = "Import requires a completed stopped-VM set."
				}
			}
		} else {
			if !entry.Type().IsRegular() {
				continue
			}
			info, err := r.root.Lstat(name)
			if err != nil || !info.Mode().IsRegular() {
				item.Blocked = "File information is unavailable. Refresh the inventory."
			} else {
				size, when := info.Size(), info.ModTime().UTC()
				item.FileBytes = &size
				item.Modified = &when
				limit := int64(1 << 50)
				if format == "ovf" {
					limit = 512 << 10
				}
				if err := transferFileCheck(info, parent, limit); err != nil {
					item.Blocked = err.Error()
				}
				if format == "ova" {
					item.Blocked = "Unpack the OVA into the transfer directory and select its OVF descriptor."
				}
			}
		}
		if item.Blocked != "" {
			out.Unavailable = append(out.Unavailable, item)
		} else {
			out.Entries = append(out.Entries, item)
		}
	}
	byName := func(a, b TransferEntry) int { return strings.Compare(a.Name, b.Name) }
	slices.SortFunc(out.Entries, byName)
	slices.SortFunc(out.Unavailable, byName)
	return out, r.check()
}

// Accept a regular input inside the private transfer directory. Pin the inode
// before examining its contents and reject links, writable shared files and mounts.
func openTransfer(root *os.Root, name string, max int64) (*os.File, error) {
	if !inputName.MatchString(name) {
		return nil, errors.New("transfer input must be a local filename")
	}
	st, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	p, e := root.Stat(".")
	if e != nil {
		return nil, e
	}
	if e := transferFileCheck(st, p, max); e != nil {
		return nil, e
	}
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	now, e := f.Stat()
	if e != nil || !os.SameFile(st, now) {
		f.Close()
		return nil, errors.New("input changed while opening")
	}
	return f, nil
}

func transferFileCheck(st, parent os.FileInfo, max int64) error {
	s, ok := st.Sys().(*syscall.Stat_t)
	p, pok := parent.Sys().(*syscall.Stat_t)
	switch {
	case !ok || !pok || !st.Mode().IsRegular() || s.Dev != p.Dev:
		return errors.New("Select a regular file on the transfer directory filesystem.")
	case s.Nlink != 1:
		return errors.New("Import requires a file with a single hard link.")
	case st.Mode().Perm()&0022 != 0:
		return errors.New("Remove group and other write permissions from the source file.")
	case st.Size() <= 0 || st.Size() > max:
		return errors.New("The source file is empty or exceeds the size limit for this format.")
	}
	return nil
}
