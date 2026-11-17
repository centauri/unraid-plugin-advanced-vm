// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
)

func validRegistrationName(name string) bool {
	return name != "" && len(name) <= 200 && name != "." && name != ".." && !strings.ContainsAny(name, `/\`) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Confirm libvirt's persistent files and flush the affected directory entries
// before passing startup ownership or acknowledging destination registration.
func (c *Coordinator) syncMoveRegistration(name, uuid string, defined bool) error {
	if !validRegistrationName(name) {
		return errors.New("invalid persistent domain name")
	}
	dir := c.registrationDir
	if dir == "" {
		dir = "/etc/libvirt/qemu"
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	file := name + ".xml"
	if _, e = root.Lstat(filepath.Join("autostart", file)); !os.IsNotExist(e) {
		return errors.New("persistent native autostart link is present or unreadable")
	}
	if defined {
		f, e := root.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if e != nil {
			return e
		}
		defer f.Close()
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
			return errors.New("cannot verify saved domain file")
		}
		var domain struct {
			UUID string `xml:"uuid"`
			Name string `xml:"name"`
		}
		if e = xml.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&domain); e != nil || domain.UUID != uuid || domain.Name != name {
			return errors.New("saved domain file identity differs")
		}
		if e = f.Sync(); e != nil {
			return e
		}
	} else if _, e = root.Lstat(file); !os.IsNotExist(e) {
		return errors.New("source definition file is present or unreadable")
	}
	auto, e := root.OpenRoot("autostart")
	if e == nil {
		e = syncDirectory(auto)
		auto.Close()
		if e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	return syncDirectory(root)
}
