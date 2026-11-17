// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const HelperPath = "/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avm-file-helper"

func trustedRead(p string, limit int64) ([]byte, error) {
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	var ss unix.Stat_t
	if unix.Fstat(int(f.Fd()), &ss) != nil || !st.Mode().IsRegular() || ss.Uid != 0 || st.Mode().Perm()&0022 != 0 || st.Size() > limit {
		return nil, errors.New("Recovery helper dependency is not a trusted bounded file.")
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("Recovery helper dependency exceeds limits.")
	}
	return b, e
}
func hostKernel() ([]byte, string, error) {
	k, e := trustedRead("/boot/bzimage", 32<<20)
	if e != nil {
		return nil, "", e
	}
	digest, e := trustedRead("/boot/bzimage.sha256", 256)
	if e != nil {
		return nil, "", e
	}
	sum := sha256.Sum256(k)
	if strings.TrimSpace(string(digest)) != hex.EncodeToString(sum[:]) {
		return nil, "", errors.New("The host boot kernel checksum does not match.")
	}
	var u unix.Utsname
	if e = unix.Uname(&u); e != nil {
		return nil, "", e
	}
	release := string(bytes.TrimRight(u.Release[:], "\x00"))
	if len(k) < 0x210 {
		return nil, "", errors.New("The host kernel header is unsupported.")
	}
	off := int(binary.LittleEndian.Uint16(k[0x20e:0x210])) + 0x200
	if off+len(release)+1 > len(k) || string(k[off:off+len(release)]) != release || k[off+len(release)] != ' ' {
		return nil, "", errors.New("The boot kernel and running modules differ. File recovery is unavailable until a matching kernel is running.")
	}
	return k, release, nil
}
func Preflight() error {
	mem, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return e
	}
	available := uint64(0)
	for _, line := range strings.Split(string(mem), "\n") {
		p := strings.Fields(line)
		if len(p) == 3 && p[0] == "MemAvailable:" {
			available, _ = strconv.ParseUint(p[1], 10, 64)
		}
	}
	if available < 1024*1024 {
		return errors.New("File recovery requires at least 1 GiB of available host memory.")
	}

	if _, e := os.Stat("/dev/kvm"); e != nil {
		return errors.New("File recovery requires KVM on this host.")
	}
	if _, _, e := hostKernel(); e != nil {
		return e
	}
	_, e = trustedRead(HelperPath, 24<<20)
	return e
}

// newc is produced directly to avoid host shells or a host initramfs toolchain.
func cpioEntry(w io.Writer, name string, mode uint32, data []byte) error {
	fields := []uint32{1, mode, 0, 0, 1, 0, uint32(len(data)), 0, 0, 0, 0, uint32(len(name) + 1), 0}
	header := "070701"
	for _, n := range fields {
		header += fmt.Sprintf("%08x", n)
	}
	for _, p := range [][]byte{[]byte(header), append([]byte(name), 0), make([]byte, (4-(110+len(name)+1)%4)%4), data, make([]byte, (4-len(data)%4)%4)} {
		if _, e := w.Write(p); e != nil {
			return e
		}
	}
	return nil
}
func initBundle(ctx context.Context) ([]byte, []byte, error) {
	kernel, release, e := hostKernel()
	if e != nil {
		return nil, nil, e
	}
	helper, e := trustedRead(HelperPath, 24<<20)
	if e != nil {
		return nil, nil, e
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	for _, dir := range []string{"dev", "proc", "sys", "volume", "modules"} {
		if e = cpioEntry(gz, dir, 0040755, nil); e != nil {
			return nil, nil, e
		}
	}
	if e = cpioEntry(gz, "init", 0100755, helper); e != nil {
		return nil, nil, e
	}
	seen := map[string]bool{}
	count := 0
	total := len(helper)
	for _, name := range []string{"virtio_console", "virtio_blk", "ext4", "ntfs3"} {
		cmd := exec.CommandContext(ctx, "/sbin/modprobe", "--show-depends", name)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
		var out cappedBuffer
		cmd.Stdout = &out
		cmd.Stderr = io.Discard
		if e = cmd.Run(); e != nil {
			return nil, nil, errors.New("Required recovery filesystem or virtio module is unavailable.")
		}
		for _, line := range strings.Split(out.String(), "\n") {
			parts := strings.Fields(line)
			if len(parts) == 0 || parts[0] == "builtin" {
				continue
			}
			if len(parts) != 2 || parts[0] != "insmod" || !strings.HasPrefix(parts[1], "/lib/modules/"+release+"/") || filepath.Clean(parts[1]) != parts[1] {
				return nil, nil, errors.New("Unsupported recovery module dependency.")
			}
			p := parts[1]
			if seen[p] {
				continue
			}
			seen[p] = true
			raw, e := trustedRead(p, 32<<20)
			if e != nil {
				return nil, nil, e
			}
			var b []byte
			switch {
			case strings.HasSuffix(p, ".ko"):
				b = raw
			case strings.HasSuffix(p, ".ko.xz"), strings.HasSuffix(p, ".ko.zst"):
				tool := "/usr/bin/xz"
				if strings.HasSuffix(p, ".zst") {
					tool = "/usr/bin/zstd"
				}
				cmd := exec.CommandContext(ctx, tool, "-dc")
				cmd.Stdin = bytes.NewReader(raw)
				var out limitedBuffer
				cmd.Stdout = &out
				cmd.Stderr = io.Discard
				if cmd.Run() != nil || out.overflow {
					return nil, nil, errors.New("Recovery module decompression failed.")
				}
				b = out.Bytes()
			default:
				return nil, nil, errors.New("Unsupported recovery module compression.")
			}
			total += len(b)
			if total > 64<<20 || len(b) < 4 || string(b[:4]) != "\x7fELF" {
				return nil, nil, errors.New("Recovery module bundle exceeds limits or is invalid.")
			}
			count++
			if e = cpioEntry(gz, fmt.Sprintf("modules/%03d.ko", count), 0100600, b); e != nil {
				return nil, nil, e
			}
		}
	}
	if e = cpioEntry(gz, "TRAILER!!!", 0, nil); e != nil {
		return nil, nil, e
	}
	if e = gz.Close(); e != nil {
		return nil, nil, e
	}
	return kernel, archive.Bytes(), nil
}

type limitedBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 32<<20 {
		b.overflow = true
		return 0, errors.New("dependency output limit")
	}
	return b.Buffer.Write(p)
}
