// SPDX-License-Identifier: GPL-2.0-only
// Package filerecovery exchanges bounded messages with an expendable VM. It
// never mounts a guest filesystem in the host kernel.
package filerecovery

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const Version = 1
const MaxFile = int64(8 << 30)
const MaxEntries = 4096
const MaxFrame = 2 << 20

var volumeName = regexp.MustCompile(`^vda([1-9][0-9]{0,2})?$`)

type Request struct {
	Version   int    `json:"version"`
	Operation string `json:"operation"`
	Volume    string `json:"volume"`
	Path      string `json:"path"`
}
type Volume struct {
	Name       string `json:"name"`
	Filesystem string `json:"filesystem"`
	Blocked    string `json:"blocked,omitempty"`
}
type Entry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Bytes    int64  `json:"bytes"`
	Modified string `json:"modified"`
	Mode     uint32 `json:"mode"`
	Blocked  string `json:"blocked,omitempty"`
}
type Reply struct {
	Version int      `json:"version"`
	Error   string   `json:"error,omitempty"`
	Volumes []Volume `json:"volumes,omitempty"`
	Entries []Entry  `json:"entries,omitempty"`
	File    *Entry   `json:"file,omitempty"`
	SHA256  string   `json:"sha256,omitempty"`
}

func ValidPath(p string) bool {
	if len(p) > 4096 || !utf8.ValidString(p) || p == "" || strings.ContainsAny(p, "\\\x00\r\n") || strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return false
	}
	return p == "." || !strings.HasPrefix(p, "../") && p != ".."
}
func (q Request) Validate() error {
	if q.Version != Version || (q.Operation != "volumes" && q.Operation != "list" && q.Operation != "export" && q.Operation != "archive") {
		return errors.New("Unsupported file recovery request.")
	}
	if q.Operation == "volumes" {
		if q.Volume != "" || q.Path != "" {
			return errors.New("Invalid volume discovery request.")
		}
		return nil
	}
	if !volumeName.MatchString(q.Volume) || !ValidPath(q.Path) || (q.Operation == "export" || q.Operation == "archive") && q.Path == "." {
		return errors.New("Invalid recovery volume or file path.")
	}
	return nil
}
func WriteFrame(w io.Writer, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if len(b) > MaxFrame {
		return errors.New("File recovery response exceeds limits.")
	}
	_, e = w.Write(append(b, '\n'))
	return e
}
func ReadFrame(r *bufio.Reader, v any) error {
	var b []byte
	for {
		part, more, e := r.ReadLine()
		if e != nil {
			return e
		}
		if len(b)+len(part) > MaxFrame {
			return errors.New("File recovery response exceeds limits.")
		}
		b = append(b, part...)
		if !more {
			break
		}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	var x any
	if d.Decode(&x) != io.EOF {
		return errors.New("Invalid recovery message.")
	}
	return nil
}

// ValidateImage refuses self-referential/external/encrypted QCOW2 features before
// QEMU sees the file. QEMU also receives an explicit null backing node.
func ValidateImage(r io.ReaderAt, format string) error {
	if format == "raw" {
		return nil
	}
	if format != "qcow2" {
		return errors.New("Only standalone RAW and QCOW2 backups support file recovery.")
	}
	var b [104]byte
	if _, e := r.ReadAt(b[:], 0); e != nil {
		return e
	}
	u32 := func(i int) uint32 { return binary.BigEndian.Uint32(b[i : i+4]) }
	u64 := func(i int) uint64 { return binary.BigEndian.Uint64(b[i : i+8]) }
	if string(b[:4]) != "QFI\xfb" || u32(4) < 2 || u32(4) > 3 || u64(8) != 0 || u32(16) != 0 || u32(32) != 0 || u32(60) != 0 || u64(64) != 0 || (u32(4) == 3 && (u64(72) != 0 || (u32(100) != 104 && u32(100) != 112))) {
		return errors.New("Encrypted, dependent or unfamiliar QCOW2 images cannot be browsed.")
	}
	if u32(4) == 3 && u32(100) == 112 {
		var extension [8]byte
		if _, e := r.ReadAt(extension[:], 104); e != nil {
			return e
		}
		if extension != [8]byte{} {
			return errors.New("Unsupported QCOW2 header extension.")
		}
	}
	return nil
}
func Detect(b []byte) (string, string) {
	if len(b) < 2048 {
		return "unknown", "Filesystem metadata is incomplete."
	}
	if string(b[3:11]) == "-FVE-FS-" || string(b[:6]) == "LUKS\xba\xbe" {
		return "encrypted", "Encrypted volumes require an unlock workflow that is not supported yet."
	}
	if string(b[3:11]) == "NTFS    " {
		return "ntfs3", ""
	}
	if binary.LittleEndian.Uint16(b[1080:1082]) == 0xef53 {
		// Refuse fscrypt volumes rather than export ciphertext names or content.
		if binary.LittleEndian.Uint32(b[1120:1124])&0x10000 != 0 {
			return "ext4", "Encrypted ext4 volumes are not supported."
		}
		if binary.LittleEndian.Uint32(b[1120:1124])&4 != 0 {
			return "ext4", "This filesystem requires journal recovery. Restore a separate VM to repair it first."
		}
		return "ext4", ""
	}
	return "unknown", "Only unencrypted ext4 and NTFS volumes are supported."
}
