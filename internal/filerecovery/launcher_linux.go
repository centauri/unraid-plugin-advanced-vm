// SPDX-License-Identifier: GPL-2.0-only
package filerecovery

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unraid-advanced-vm/internal/storage"
)

type cappedBuffer struct {
	b  []byte
	mu sync.Mutex
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(b.b) < 8192 {
		b.b = append(b.b, p[:min(len(p), 8192-len(b.b))]...)
	}
	return n, nil
}
func (b *cappedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.b) }

// Run owns one short-lived, networkless VM. The caller pins and verifies a
// backup artifact and owns output publication. Context cancellation kills QEMU.
func Run(parent context.Context, source *os.File, format string, q Request, out io.Writer) (Reply, error) {
	var reply Reply
	if e := q.Validate(); e != nil {
		return reply, e
	}
	if e := ValidateImage(source, format); e != nil {
		return reply, e
	}
	if e := Preflight(); e != nil {
		return reply, e
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	defer cancel()
	runtime := "/run/unraid-advanced-vm"
	if e := storage.Runtime(runtime); e != nil {
		return reply, e
	}
	if e := os.MkdirAll(runtime, 0700); e != nil {
		return reply, e
	}
	lock, e := os.OpenFile(filepath.Join(runtime, "file-helper.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if e != nil {
		return reply, e
	}
	defer lock.Close()
	if e = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
		return reply, errors.New("Another file recovery helper is still active.")
	}
	if e = cleanStaleHelpers(runtime); e != nil {
		return reply, e
	}
	dir, e := os.MkdirTemp(runtime, "file-helper-")
	if e != nil {
		return reply, e
	}
	defer os.RemoveAll(dir)
	kernel, initrd, e := initBundle(ctx)
	if e != nil {
		return reply, e
	}
	pinned := []*os.File{source}
	defer func() {
		for _, f := range pinned[1:] {
			f.Close()
		}
	}()
	for i, b := range [][]byte{kernel, initrd} {
		p := filepath.Join(dir, fmt.Sprintf("boot-%d", i))
		if e = os.WriteFile(p, b, 0600); e != nil {
			return reply, e
		}
		f, e := os.Open(p)
		if e != nil {
			return reply, e
		}
		pinned = append(pinned, f)
	}
	kernel = nil
	initrd = nil
	sockets, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return reply, e
	}
	local := os.NewFile(uintptr(sockets[0]), "file-recovery-parent")
	peer := os.NewFile(uintptr(sockets[1]), "file-recovery-guest")
	pinned = append(pinned, peer, lock)
	conn, e := net.FileConn(local)
	local.Close()
	if e != nil {
		return reply, e
	}
	defer conn.Close()
	jail := filepath.Join(dir, "jail")
	if e = os.Mkdir(jail, 0755); e != nil {
		return reply, e
	}
	fileNode, _ := json.Marshal(map[string]any{"driver": "file", "filename": "/dev/fdset/1", "node-name": "source", "read-only": true})
	imageNode := map[string]any{"driver": format, "file": "source", "node-name": "image", "read-only": true}
	if format == "qcow2" {
		imageNode["backing"] = nil
	}
	imageJSON, _ := json.Marshal(imageNode)
	// QEMU installs seccomp before its own setuid/setgid. Permit these calls
	// so -run-with can permanently drop privilege before any guest code runs.
	args := []string{"-name", "avm-file-recovery", "-no-user-config", "-nodefaults", "-machine", "q35,accel=kvm", "-cpu", "host", "-smp", "1", "-m", "512", "-display", "none", "-monitor", "none", "-serial", "none", "-nic", "none", "-no-reboot", "-kernel", "/proc/self/fd/4", "-initrd", "/proc/self/fd/5", "-append", "rdinit=/init quiet panic=1 oops=panic", "-add-fd", "fd=3,set=1,opaque=backup", "-add-fd", "fd=7,set=2,opaque=recovery-lock", "-blockdev", string(fileNode), "-blockdev", string(imageJSON), "-device", "virtio-blk-pci,drive=image", "-device", "virtio-serial-pci", "-chardev", "socket,id=files,fd=6", "-device", "virtserialport,chardev=files,name=avm.files", "-sandbox", "on,obsolete=deny,elevateprivileges=allow,spawn=deny,resourcecontrol=deny", "-run-with", "chroot=" + jail + ",user=65534:65534,exit-with-parent=on"}
	cmd := exec.CommandContext(ctx, "/usr/bin/qemu-system-x86_64", args...)
	cmd.ExtraFiles = pinned
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	var diagnostics cappedBuffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &diagnostics
	if e = cmd.Start(); e != nil {
		return reply, e
	}
	peer.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); _ = conn.SetDeadline(time.Now().Add(100 * time.Millisecond)) }()
	defer func() {
		cancel()
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	go func() { <-ctx.Done(); _ = conn.Close() }()
	if e = WriteFrame(conn, q); e != nil {
		return reply, e
	}
	reader := bufio.NewReaderSize(conn, 64<<10)
	if e = ReadFrame(reader, &reply); e != nil {
		// Do not expose image paths or arbitrary helper output to the browser.
		return Reply{}, fmt.Errorf("Recovery helper did not respond safely (%s).", safeLaunchReason(diagnostics.String()))
	}
	if reply.Version != Version {
		return Reply{}, errors.New("Unsupported recovery helper protocol.")
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	if q.Operation != "export" && q.Operation != "archive" {
		if reply.File != nil || len(reply.Entries) > MaxEntries || len(reply.Volumes) > 1000 {
			return Reply{}, errors.New("Invalid recovery helper listing.")
		}
		if e = WriteFrame(conn, Reply{Version: Version}); e != nil {
			return Reply{}, e
		}
		return reply, nil
	}
	if reply.File == nil || reply.File.Kind != "file" || reply.File.Blocked != "" || reply.File.Bytes < 0 || reply.File.Bytes > MaxFile || out == nil {
		return Reply{}, errors.New("Invalid recovered file metadata.")
	}
	if reserve, ok := out.(interface{ ReserveBytes(int64) error }); ok {
		if e = reserve.ReserveBytes(reply.File.Bytes); e != nil {
			return Reply{}, e
		}
	}
	h := sha256.New()
	if _, e = io.CopyN(io.MultiWriter(out, h), reader, reply.File.Bytes); e != nil {
		return Reply{}, errors.New("File export was interrupted before completion.")
	}
	var trailer Reply
	if e = ReadFrame(reader, &trailer); e != nil || trailer.Version != Version || trailer.Error != "" || trailer.SHA256 != hex.EncodeToString(h.Sum(nil)) {
		return Reply{}, errors.New("Recovered file checksum was not verified.")
	}
	reply.SHA256 = trailer.SHA256
	if e = WriteFrame(conn, Reply{Version: Version}); e != nil {
		return Reply{}, e
	}
	return reply, nil
}
func safeLaunchReason(s string) string {
	for _, v := range []string{"Permission denied", "KVM", "seccomp", "No such file", "Invalid argument", "unsupported"} {
		if strings.Contains(s, v) {
			return v
		}
	}
	return "timeout or unavailable dependency"
}

// A QEMU-held flock survives a coordinator crash. Acquiring it proves no older
// helper still owns its inherited lock before stale RAM boot files are removed.
func cleanStaleHelpers(runtime string) error {
	entries, e := os.ReadDir(runtime)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "file-helper-") {
			continue
		}
		path := filepath.Join(runtime, entry.Name())
		st, e := os.Lstat(path)
		if e != nil {
			return e
		}
		var ss unix.Stat_t
		if !st.IsDir() || st.Mode().Perm() != 0700 || unix.Lstat(path, &ss) != nil || ss.Uid != 0 {
			return errors.New("A stale helper directory is unsafe.")
		}
		contents, e := os.ReadDir(path)
		if e != nil {
			return e
		}
		for _, f := range contents {
			p := filepath.Join(path, f.Name())
			st, e := os.Lstat(p)
			if e != nil {
				return e
			}
			if f.Name() == "jail" {
				children, e := os.ReadDir(p)
				if !st.IsDir() || e != nil || len(children) != 0 {
					return errors.New("A stale helper jail is not empty.")
				}
			} else if (f.Name() != "boot-0" && f.Name() != "boot-1") || !st.Mode().IsRegular() {
				return errors.New("A stale helper directory contains unexpected files.")
			}
		}
		if e = os.RemoveAll(path); e != nil {
			return e
		}
	}
	return nil
}
