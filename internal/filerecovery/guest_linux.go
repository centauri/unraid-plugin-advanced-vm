// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// GuestMain is PID 1 in the expendable VM, never a host-side mount helper.
func GuestMain() {
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "The recovery helper must run as VM init.")
		os.Exit(2)
	}
	defer func() { unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF); select {} }()
	go func() { time.Sleep(16 * time.Minute); unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF) }()
	for _, p := range []string{"/dev", "/proc", "/sys", "/volume"} {
		_ = os.Mkdir(p, 0755)
	}
	for _, m := range [][3]string{{"devtmpfs", "/dev", "devtmpfs"}, {"proc", "/proc", "proc"}, {"sysfs", "/sys", "sysfs"}} {
		if unix.Mount(m[0], m[1], m[2], 0, "") != nil {
			return
		}
	}
	mods, _ := filepath.Glob("/modules/*.ko")
	sort.Strings(mods)
	for _, p := range mods {
		b, e := os.ReadFile(p)
		if e != nil {
			return
		}
		if e = unix.InitModule(b, ""); e != nil && e != unix.EEXIST {
			return
		}
	}
	var port *os.File
	for until := time.Now().Add(30 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		paths, _ := filepath.Glob("/sys/class/virtio-ports/*/name")
		for _, p := range paths {
			b, _ := os.ReadFile(p)
			if strings.TrimSpace(string(b)) == "avm.files" {
				port, _ = os.OpenFile("/dev/"+filepath.Base(filepath.Dir(p)), os.O_RDWR, 0)
			}
		}
		if port != nil {
			break
		}
	}
	if port == nil {
		return
	}
	defer port.Close()
	var q Request
	reader := bufio.NewReaderSize(port, 8192)
	if e := ReadFrame(reader, &q); e != nil {
		return
	}
	if e := q.Validate(); e != nil {
		_ = WriteFrame(port, Reply{Version: Version, Error: e.Error()})
		return
	}
	if e := guestRequest(port, q); e != nil {
		_ = WriteFrame(port, Reply{Version: Version, Error: e.Error()})
		return
	}
	// A successful write to virtio does not mean the host consumed the bytes.
	// Wait for the host's checksum-verified receipt before shutting down.
	var receipt Reply
	_ = ReadFrame(reader, &receipt)
}
func volumes() []Volume {
	names, _ := filepath.Glob("/sys/class/block/vda*")
	out := []Volume{}
	for _, p := range names {
		name := filepath.Base(p)
		if !volumeName.MatchString(name) {
			continue
		}
		b := make([]byte, 2048)
		f, e := os.Open("/dev/" + name)
		if e != nil {
			continue
		}
		n, _ := io.ReadFull(f, b)
		f.Close()
		fs, why := Detect(b[:n])
		out = append(out, Volume{name, fs, why})
	}
	return out
}
func guestRequest(w io.Writer, q Request) error {
	vs := volumes()
	if q.Operation == "volumes" {
		return WriteFrame(w, Reply{Version: Version, Volumes: vs})
	}
	var v Volume
	for _, x := range vs {
		if x.Name == q.Volume {
			v = x
		}
	}
	if v.Name == "" {
		return errors.New("Selected volume is unavailable.")
	}
	if v.Blocked != "" {
		return errors.New(v.Blocked)
	}
	options := ""
	if v.Filesystem == "ext4" {
		options = "noload"
	}
	if e := unix.Mount("/dev/"+v.Name, "/volume", v.Filesystem, unix.MS_RDONLY|unix.MS_NODEV|unix.MS_NOSUID|unix.MS_NOEXEC, options); e != nil {
		return errors.New("The volume cannot be mounted read-only. Dirty or damaged filesystems require a separate VM restore.")
	}
	defer unix.Unmount("/volume", 0)
	root, e := os.OpenRoot("/volume")
	if e != nil {
		return e
	}
	defer root.Close()
	f, e := openGuest(root, q.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if q.Operation == "archive" {
		return exportArchive(w, root, q.Path)
	}
	if q.Operation == "list" {
		if !st.IsDir() {
			return errors.New("Select a directory.")
		}
		entries, e := f.ReadDir(MaxEntries + 1)
		if e != nil && e != io.EOF {
			return errors.New("The directory cannot be read.")
		}
		if len(entries) > MaxEntries {
			return errors.New("This directory exceeds the 4096-entry recovery limit.")
		}
		out := []Entry{}
		for _, d := range entries {
			s, e := d.Info()
			if e != nil {
				return errors.New("A directory entry cannot be inspected.")
			}
			item := describeEntry(s)
			if item.Blocked == "" {
				child, e := openGuest(root, filepath.Join(q.Path, d.Name()))
				if e != nil {
					item.Blocked = "This entry cannot be opened safely."
				} else {
					if encryptedFile(child) {
						item.Blocked = "Encrypted files are not supported."
					}
					child.Close()
				}
			}
			out = append(out, item)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return WriteFrame(w, Reply{Version: Version, Entries: out})
	}
	entry := describeEntry(st)
	if !st.Mode().IsRegular() || entry.Blocked != "" || encryptedFile(f) {
		return errors.New("Only ordinary unencrypted files up to 8 GiB can be exported.")
	}
	if e = WriteFrame(w, Reply{Version: Version, File: &entry}); e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.CopyN(io.MultiWriter(w, h), f, st.Size())
	if e != nil || n != st.Size() {
		return errors.New("File export was interrupted.")
	}
	return WriteFrame(w, Reply{Version: Version, SHA256: hex.EncodeToString(h.Sum(nil))})
}
func openGuest(root *os.Root, p string) (*os.File, error) {
	if !ValidPath(p) {
		return nil, errors.New("Unsafe recovery path.")
	}
	current := ""
	for _, part := range strings.Split(p, "/") {
		current = filepath.Join(current, part)
		st, e := root.Lstat(current)
		if e != nil {
			return nil, errors.New("The selected path cannot be inspected.")
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("Symbolic links are not followed during recovery.")
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return nil, errors.New("Special files cannot be opened during recovery.")
		}
	}
	return root.Open(p)
}
func describeEntry(s os.FileInfo) Entry {
	e := Entry{Name: s.Name(), Kind: "file", Bytes: s.Size(), Mode: uint32(s.Mode().Perm()), Modified: s.ModTime().UTC().Format(time.RFC3339)}
	if s.IsDir() {
		e.Kind = "directory"
	} else if !s.Mode().IsRegular() {
		e.Kind = "special"
		e.Blocked = "Symbolic links and special files cannot be recovered."
	}
	if !utf8.ValidString(e.Name) || strings.ContainsAny(e.Name, "\\\x00\r\n") {
		e.Blocked = "This filename cannot be represented safely."
	}
	if s.Mode().IsRegular() && (s.Size() < 0 || s.Size() > MaxFile) {
		e.Blocked = "This file exceeds the 8 GiB recovery limit."
	}
	return e
}
func encryptedFile(f *os.File) bool {
	var b [4]byte
	n, e := unix.Fgetxattr(int(f.Fd()), "system.ntfs_attrib", b[:])
	if e == nil && n == 4 {
		return binary.LittleEndian.Uint32(b[:])&0x4000 != 0
	}
	return e != nil && e != unix.ENODATA && e != unix.ENOTSUP
}
