// SPDX-License-Identifier: GPL-2.0-only
package journal

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const reserveBytes int64 = 16 << 20

// Random bytes allocate real storage even on compressed/deduplicated pools.
// This file is written once, on the selected pool, and is never a boot fallback.
func (s *Store) reserve() error {
	if err := s.check(); err != nil {
		return err
	}
	path := s.path + ".reserve"
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() || st.Size() != reserveBytes {
			return errors.New("invalid operation reserve; inspect pool state")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		f.Close()
		if !complete {
			os.Remove(path)
		}
	}()
	if _, err = io.CopyN(f, rand.Reader, reserveBytes); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	complete = true
	return nil
}
func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func isFull(err error) bool {
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	var sqlCode interface{ Code() int }
	return errors.As(err, &sqlCode) && sqlCode.Code()&255 == 13 // SQLITE_FULL
}
func (s *Store) releaseReserve() error {
	if err := s.check(); err != nil {
		return err
	}
	if err := os.Remove(s.path + ".reserve"); err != nil {
		return err
	}
	return syncDir(filepath.Dir(s.path))
}
