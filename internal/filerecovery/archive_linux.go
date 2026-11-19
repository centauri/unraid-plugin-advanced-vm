// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
)

type archiveHeaderBytes int64

func (n *archiveHeaderBytes) Write(p []byte) (int, error) {
	*n += archiveHeaderBytes(len(p))
	return len(p), nil
}

// Keep archive members relative on Unix and Windows extractors.
func portableComponent(name string) bool {
	if name == "" || strings.ContainsAny(name, `<>:"|?*\`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return false
	}
	return !(len(base) == 4 && (strings.HasPrefix(base, "LPT") || strings.HasPrefix(base, "COM")) && base[3] >= '0' && base[3] <= '9')
}

type archiveItem struct {
	guestPath string
	header    tar.Header
}

// Inspect the complete selection before emitting a size or any payload. The
// caller mounts an immutable image in the isolated appliance.
func exportArchive(w io.Writer, root *os.Root, selected string) error {
	items := []archiveItem{}
	discovered := 1
	size := int64(1024) // Two terminal tar blocks.
	var walk func(string, string, int) error
	walk = func(p, name string, depth int) error {
		if len(items) >= MaxEntries || depth > 64 {
			return errors.New("The selected folder exceeds the recovery entry or depth limit.")
		}
		f, err := openGuest(root, p)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if depth == 0 && !st.IsDir() {
			return errors.New("Select a folder to export.")
		}
		if !portableComponent(path.Base(name)) || describeEntry(st).Blocked != "" || encryptedFile(f) {
			return errors.New("The folder contains a file that cannot be exported safely.")
		}
		h := tar.Header{Name: name, Mode: int64(st.Mode().Perm()), ModTime: st.ModTime().Truncate(time.Second), Format: tar.FormatPAX, Typeflag: tar.TypeReg, Size: st.Size()}
		if st.IsDir() {
			h.Name += "/"
			h.Typeflag = tar.TypeDir
			h.Size = 0
		}
		var headerBytes archiveHeaderBytes
		if err := tar.NewWriter(&headerBytes).WriteHeader(&h); err != nil {
			return errors.New("A folder entry cannot be represented in a portable TAR archive.")
		}
		size += int64(headerBytes) + ((h.Size+511)/512)*512
		if size > MaxFile {
			return errors.New("The folder archive exceeds the 8 GiB recovery limit.")
		}
		items = append(items, archiveItem{p, h})
		if !st.IsDir() {
			return nil
		}
		remaining := MaxEntries - discovered
		children, err := f.ReadDir(remaining + 1)
		if err != nil && err != io.EOF {
			return err
		}
		if len(children) > remaining {
			return errors.New("The selected folder exceeds the recovery entry or depth limit.")
		}
		discovered += len(children)
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			if err := walk(path.Join(p, child.Name()), path.Join(name, child.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(selected, path.Base(selected), 0); err != nil {
		return err
	}
	entry := Entry{Name: path.Base(selected) + ".tar", Kind: "file", Bytes: size}
	if err := WriteFrame(w, Reply{Version: Version, File: &entry}); err != nil {
		return err
	}
	digest := sha256.New()
	tarball := tar.NewWriter(io.MultiWriter(w, digest))
	for _, item := range items {
		if err := tarball.WriteHeader(&item.header); err != nil {
			return err
		}
		if item.header.Typeflag != tar.TypeReg {
			continue
		}
		f, err := openGuest(root, item.guestPath)
		if err != nil {
			return err
		}
		_, err = io.CopyN(tarball, f, item.header.Size)
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := tarball.Close(); err != nil {
		return err
	}
	return WriteFrame(w, Reply{Version: Version, SHA256: hex.EncodeToString(digest.Sum(nil))})
}
