// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestRecoveryBoundary(t *testing.T) {
	for _, p := range []string{"../etc/passwd", "/etc/passwd", "a/../b", "a//b", "a/./b", "a\\b", "bad\x00name", "bad\nname", strings.Repeat("x", 4097), string([]byte{255})} {
		if ValidPath(p) {
			t.Errorf("allowed %q", p)
		}
	}
	for _, p := range []string{".", "Users/A/Documents/bewijs.txt", "map met spaties/測試.txt"} {
		if !ValidPath(p) {
			t.Errorf("rejected %q", p)
		}
	}
	for _, q := range []Request{{1, "export", "vdb1", "file"}, {1, "list", "vda;whoami", "."}, {1, "volumes", "vda", ""}, {2, "volumes", "", ""}, {1, "export", "vda", "."}} {
		if q.Validate() == nil {
			t.Errorf("allowed %+v", q)
		}
	}
	for _, raw := range []string{"{\"version\":1,\"command\":\"host shell\"}\n", "{} {}\n", strings.Repeat("x", MaxFrame+1) + "\n"} {
		var r Reply
		if ReadFrame(bufio.NewReader(strings.NewReader(raw)), &r) == nil {
			t.Fatal("invalid protocol accepted")
		}
	}
}
func TestImageCannotFollowExternalData(t *testing.T) {
	base := make([]byte, 112)
	copy(base, "QFI\xfb")
	binary.BigEndian.PutUint32(base[4:], 3)
	binary.BigEndian.PutUint32(base[100:], 112)
	if e := ValidateImage(bytes.NewReader(base), "qcow2"); e != nil {
		t.Fatal(e)
	}
	for _, offset := range []int{8, 16, 32, 60, 64, 72, 104} {
		bad := bytes.Clone(base)
		bad[offset] = 1
		if ValidateImage(bytes.NewReader(bad), "qcow2") == nil {
			t.Errorf("unsafe QCOW2 field %d", offset)
		}
	}
	if ValidateImage(bytes.NewReader(base), "vmdk") == nil {
		t.Fatal("unsupported format")
	}
}
func TestEncryptedAndDirtyFilesystemsAreBlocked(t *testing.T) {
	for _, magic := range []string{"-FVE-FS-", "LUKS\xba\xbe"} {
		b := make([]byte, 2048)
		off := 3
		if strings.HasPrefix(magic, "LUKS") {
			off = 0
		}
		copy(b[off:], magic)
		fs, blocked := Detect(b)
		if fs != "encrypted" || blocked == "" {
			t.Fatal(fs, blocked)
		}
	}
	for _, flag := range []uint32{4, 0x10000} {
		b := make([]byte, 2048)
		binary.LittleEndian.PutUint16(b[1080:], 0xef53)
		binary.LittleEndian.PutUint32(b[1120:], flag)
		if _, why := Detect(b); why == "" {
			t.Fatal("unsafe ext4 allowed")
		}
	}
}
