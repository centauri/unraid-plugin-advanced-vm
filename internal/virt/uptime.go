// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// libvirt owns the PID file. Match the process UUID and read its start tick
// on both sides of that check, so a recycled PID cannot report another VM's age.
func qemuUptime(name, uuid string) *uint64 {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || name == "" || filepath.Base(name) != name || !ValidUUID(uuid) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join("/run/libvirt/qemu", name+".pid"))
	if err != nil {
		return nil
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid < 2 {
		return nil
	}
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	start := func() (uint64, bool) {
		raw, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			return 0, false
		}
		close := bytes.LastIndexByte(raw, ')')
		if close < 0 {
			return 0, false
		}
		fields := strings.Fields(string(raw[close+1:]))
		if len(fields) < 20 {
			return 0, false
		}
		ticks, err := strconv.ParseUint(fields[19], 10, 64)
		return ticks, err == nil
	}
	before, ok := start()
	if !ok {
		return nil
	}
	cmd, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil || !bytes.Contains(cmd, []byte("\x00-uuid\x00"+uuid+"\x00")) {
		return nil
	}
	raw, err = os.ReadFile("/proc/uptime")
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return nil
	}
	up, err := strconv.ParseFloat(fields[0], 64)
	// The Linux x86_64 /proc ABI exposes USER_HZ=100, independently of CONFIG_HZ.
	if err != nil || up < float64(before)/100 {
		return nil
	}
	after, ok := start()
	if !ok || before != after {
		return nil
	}
	seconds := uint64(up - float64(before)/100)
	return &seconds
}
