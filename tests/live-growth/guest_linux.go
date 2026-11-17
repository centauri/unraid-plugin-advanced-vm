// SPDX-License-Identifier: GPL-2.0-only
//go:build linux && amd64

// Linux amd64 PID 1 for a scratch disk. The verification boot never writes.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const mib = 1 << 20

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	if os.Getpid() != 1 {
		panic("fixture init only")
	}
	for _, m := range [][2]string{{"devtmpfs", "/dev"}, {"proc", "/proc"}, {"sysfs", "/sys"}} {
		must(syscall.Mount(m[0], m[1], m[0], 0, ""))
	}
	ser, e := os.OpenFile("/dev/ttyS0", os.O_WRONLY, 0)
	must(e)
	defer func() {
		if v := recover(); v != nil {
			fmt.Fprintln(ser, "GROW_GUEST_FAIL", v)
			syscall.Sync()
			syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
		}
	}()
	cmd, e := os.ReadFile("/proc/cmdline")
	must(e)
	verify := strings.Contains(string(cmd), "avm_verify=1")
	flags := os.O_RDONLY
	if !verify {
		flags = os.O_RDWR | syscall.O_SYNC
	}
	f, e := os.OpenFile("/dev/vda", flags, 0)
	must(e)
	read := func(at int64) []byte { b := make([]byte, 512); _, e := f.ReadAt(b, at); must(e); return b }
	pattern := func(off int64, v byte) {
		if !bytes.Equal(read(off), bytes.Repeat([]byte{v}, 512)) {
			panic(fmt.Sprintf("sentinel at %d", off))
		}
	}
	size := func() int64 {
		raw, e := os.ReadFile("/sys/class/block/vda/size")
		must(e)
		n, e := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
		must(e)
		return n * 512
	}
	write := func(off int64, b []byte) {
		n, e := f.WriteAt(b, off)
		must(e)
		if n != len(b) {
			panic(io.ErrShortWrite)
		}
		must(f.Sync())
	}
	expected := int64(32 * mib)
	var seq uint64
	var finish time.Time
	written := [2]bool{}
	for {
		cap := size()
		if cap < expected {
			panic(fmt.Sprintf("capacity regressed %d to %d", expected, cap))
		}
		expected = cap
		pattern(mib, 0x5a)
		pattern(30*mib, 0xa5)
		if verify || seq > 0 {
			r := read(2 * mib)
			h := sha256.Sum256(r[:480])
			if !bytes.Equal(h[:], r[480:]) || binary.LittleEndian.Uint64(r) == 0 {
				panic("write record corrupt")
			}
			if !verify && binary.LittleEndian.Uint64(r) != seq {
				panic("lost write")
			}
			if verify {
				seq = binary.LittleEndian.Uint64(r)
			}
		}
		for i, at := range []int64{60 * mib, 88 * mib} {
			if cap >= at+512 {
				v := byte(0xe1 + i)
				if !verify && !written[i] {
					write(at, bytes.Repeat([]byte{v}, 512))
					written[i] = true
				}
				pattern(at, v)
			}
		}
		if verify {
			if cap != 96*mib {
				panic("cold capacity")
			}
			fmt.Fprintf(ser, "GROW_COLD bytes=%d validSequence=%d sentinels=4\n", cap, seq)
			syscall.Sync()
			syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
		}
		if cap == 96*mib {
			if finish.IsZero() {
				finish = time.Now().Add(20 * time.Second)
			} else if time.Now().After(finish) {
				fmt.Fprintf(ser, "GROW_STOP seq=%d\n", seq)
				must(f.Sync())
				syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
			}
		}
		seq++
		r := make([]byte, 512)
		binary.LittleEndian.PutUint64(r, seq)
		h := sha256.Sum256(r[:480])
		copy(r[480:], h[:])
		write(2*mib, r)
		if seq%4 == 1 {
			fmt.Fprintf(ser, "GROW_IO bytes=%d seq=%d\n", cap, seq)
		}
		time.Sleep(150 * time.Millisecond)
	}
}
