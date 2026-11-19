// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"unraid-advanced-vm/internal/storage"
)

const TPMPermanent = "tpm2-00.permall"

type TPMEmulator struct{ Model, Directory, Persistent, Banks string }

// Recognize only the swtpm 2.0 directory backend. Secret-dependent state
// requires an independent key recovery protocol.
func SoftwareTPM(raw string) (*TPMEmulator, error) {
	devices, e := domainDevices(raw)
	if e != nil {
		return nil, e
	}
	var result *TPMEmulator
	invalid := errors.New("unsupported TPM layout: require one unencrypted TPM 2.0 CRB or TIS emulator with directory storage")
	for _, v := range devices {
		if v.node.XMLName.Local != "tpm" {
			continue
		}
		var n rollbackNode
		if result != nil || xml.Unmarshal([]byte(v.data), &n) != nil || len(n.Attr) != 1 || (!n.hasAttribute("model", "tpm-crb") && !n.hasAttribute("model", "tpm-tis")) {
			return nil, invalid
		}
		spec := &TPMEmulator{Model: n.Attr[0].Value}
		backend := false
		for _, ch := range n.Children {
			if ch.XMLName == (xml.Name{Local: "alias"}) && len(ch.Children) == 0 && len(ch.Attr) == 1 && ch.Attr[0].Name == (xml.Name{Local: "name"}) {
				continue
			}
			if ch.XMLName != (xml.Name{Local: "backend"}) || backend {
				return nil, invalid
			}
			backend = true
			attrs := map[string]string{}
			for _, a := range ch.Attr {
				if a.Name.Space != "" || attrs[a.Name.Local] != "" {
					return nil, invalid
				}
				attrs[a.Name.Local] = a.Value
			}
			spec.Persistent = attrs["persistent_state"]
			if attrs["type"] != "emulator" || attrs["version"] != "2.0" || len(attrs) > 2 && (len(attrs) != 3 || spec.Persistent != "yes" && spec.Persistent != "no") {
				return nil, invalid
			}
			for _, item := range ch.Children {
				switch item.XMLName {
				case xml.Name{Local: "source"}:
					if spec.Directory != "" || len(item.Attr) != 2 || len(item.Children) != 0 {
						return nil, invalid
					}
					var typ string
					for _, a := range item.Attr {
						switch a.Name {
						case xml.Name{Local: "type"}:
							typ = a.Value
						case xml.Name{Local: "path"}:
							spec.Directory = a.Value
						default:
							return nil, invalid
						}
					}
					if typ != "dir" || referencePath(spec.Directory) != nil {
						return nil, invalid
					}
				case xml.Name{Local: "active_pcr_banks"}:
					if len(item.Attr) != 0 || len(item.Children) == 0 || spec.Banks != "" {
						return nil, invalid
					}
					for _, bank := range item.Children {
						if bank.XMLName.Space != "" || len(bank.Attr) != 0 || len(bank.Children) != 0 || !strings.Contains(" sha1 sha256 sha384 sha512 ", " "+bank.XMLName.Local+" ") {
							return nil, invalid
						}
						spec.Banks += bank.XMLName.Local + " "
					}
				default:
					return nil, invalid
				}
			}
		}
		if !backend {
			return nil, invalid
		}
		result = spec
	}
	return result, nil
}

func (t TPMEmulator) directory(id string) (string, error) {
	if !ValidUUID(id) {
		return "", errors.New("invalid TPM owner")
	}
	if t.Directory != "" {
		return t.Directory, nil
	}
	const base = "/var/lib/libvirt/swtpm"
	root, e := filepath.EvalSymlinks(base)
	if e != nil {
		return "", e
	}
	if root != base && root != "/etc/libvirt/qemu/swtpm/tpm-states" {
		return "", errors.New("unrecognized libvirt TPM storage root")
	}
	return filepath.Join(root, id, "tpm2"), nil
}

func checkTPMDir(dir string) error {
	real, e := filepath.EvalSymlinks(dir)
	if e != nil || real != dir {
		return errors.New("TPM state directory is missing or symlinked")
	}
	mounts, e := storage.SystemMounts()
	if e != nil {
		return e
	}
	m, e := storage.Match(dir, mounts)
	if e != nil {
		return e
	}
	native := m.Path == "/etc/libvirt" && (m.FS == "btrfs" || m.FS == "xfs") && storage.Within(dir, "/etc/libvirt/qemu/swtpm/tpm-states")
	if !native {
		if _, e = storage.VerifyPool(dir, mounts); e != nil {
			return errors.New("TPM state must be on the mounted native libvirt volume or a direct data pool")
		}
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	if len(entries) != 2 {
		return errors.New("TPM state is missing or contains unsupported extra files")
	}
	for _, f := range entries {
		if f.Type()&os.ModeSymlink != 0 || (f.Name() != TPMPermanent && f.Name() != ".lock") {
			return errors.New("unrecognized TPM state file")
		}
	}
	return nil
}

// swtpm uses a POSIX exclusive byte-range lock on .lock. A shared OFD lock
// conflicts with its writer and survives unrelated opens/closes by our process.
func LockTPM(file string) (*os.File, error) {
	dir := filepath.Dir(file)
	if filepath.Base(file) != TPMPermanent {
		return nil, errors.New("invalid TPM state file")
	}
	if e := checkTPMDir(dir); e != nil {
		return nil, e
	}
	lock := filepath.Join(dir, ".lock")
	f, e := os.OpenFile(lock, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, errors.New("invalid swtpm lock")
	}
	if e = lockTPMReader(f); e != nil {
		f.Close()
		return nil, errors.New("TPM state has an active writer or lacks supported locking")
	}
	visible, e := os.Lstat(lock)
	if e != nil || !os.SameFile(st, visible) {
		f.Close()
		return nil, errors.New("TPM lock changed")
	}
	return f, nil
}

// Record explicit state paths for other domains as well, including file-mode
// TPMs this release cannot itself back up.
func firmwareStateReferences(raw, id string, live bool) ([]imageReference, error) {
	var state struct {
		NVRAM string `xml:"os>nvram"`
		TPM   []struct {
			Type   string `xml:"type,attr"`
			Source struct {
				Type string `xml:"type,attr"`
				Path string `xml:"path,attr"`
			} `xml:"source"`
		} `xml:"devices>tpm>backend"`
	}
	if e := xml.Unmarshal([]byte(raw), &state); e != nil {
		return nil, e
	}
	paths := []string{strings.TrimSpace(state.NVRAM)}
	for _, t := range state.TPM {
		path := t.Source.Path
		if path == "" && t.Type == "emulator" {
			path = filepath.Join("/var/lib/libvirt/swtpm", id, "tpm2")
		}
		if path != "" {
			paths = append(paths, path, filepath.Join(path, TPMPermanent))
		}
	}
	var refs []imageReference
	for _, p := range paths {
		if p == "" {
			continue
		}
		if real, e := filepath.EvalSymlinks(p); e == nil {
			p = real
		}
		refs = append(refs, imageReference{Path: p, Owner: id, Active: live, Format: "ancillary"})
	}
	return refs, nil
}
