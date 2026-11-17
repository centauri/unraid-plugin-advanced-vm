//go:build ignore

// SPDX-License-Identifier: GPL-2.0-only
// Disposable nested guest PID 1 for vm-controls-scenario; never run on a host.
package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func main() {
	if os.Getpid() != 1 {
		panic("PID 1 only")
	}
	for _, v := range [][2]string{{"devtmpfs", "/dev"}, {"sysfs", "/sys"}, {"proc", "/proc"}} {
		if err := syscall.Mount(v[0], v[1], v[0], 0, ""); err != nil {
			panic(err)
		}
	}
	log, err := os.OpenFile("/dev/ttyS0", os.O_WRONLY, 0)
	if err != nil {
		panic(err)
	}
	mods, _ := filepath.Glob("/modules/*.ko")
	for _, p := range mods {
		data, e := os.ReadFile(p)
		if e != nil {
			panic(e)
		}
		args, _ := syscall.BytePtrFromString("")
		_, _, errno := syscall.Syscall(syscall.SYS_INIT_MODULE, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(args)))
		if errno != 0 && errno != syscall.EEXIST {
			panic(errno)
		}
	}
	for n := 0; n < 150; n++ {
		names, _ := filepath.Glob("/sys/class/input/event*/device/name")
		for _, p := range names {
			b, _ := os.ReadFile(p)
			if n == 5 {
				fmt.Fprintln(log, "INPUT", p, string(b))
			}
			if strings.TrimSpace(string(b)) != "Power Button" {
				continue
			}
			f, e := os.Open("/dev/input/" + filepath.Base(filepath.Dir(filepath.Dir(p))))
			if e != nil {
				panic(e)
			}
			fmt.Fprintln(log, "AVM_GUEST_READY")
			ev := make([]byte, 24)
			for {
				if _, e := io.ReadFull(f, ev); e != nil {
					panic(e)
				}
				if binary.LittleEndian.Uint16(ev[16:18]) == 1 && binary.LittleEndian.Uint16(ev[18:20]) == 116 && binary.LittleEndian.Uint32(ev[20:24]) == 1 {
					cmdline, _ := os.ReadFile("/proc/cmdline")
					if strings.Contains(string(cmdline), "avm_ignore_power=1") {
						fmt.Fprintln(log, "AVM_GUEST_IGNORED_POWER")
						continue
					}
					fmt.Fprintln(log, "AVM_GUEST_ACPI_SHUTDOWN")
					log.Sync()
					syscall.Sync()
					syscall.Reboot(syscall.LINUX_REBOOT_CMD_POWER_OFF)
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	panic("no ACPI power button")
}
