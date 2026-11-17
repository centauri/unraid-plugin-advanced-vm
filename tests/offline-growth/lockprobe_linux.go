// SPDX-License-Identifier: GPL-2.0-only
//go:build linux && amd64

// Test-only tracer. Pause the genuine qemu-img after it locks the image against
// a second writer. The simulator can then attempt a normal libvirt start.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

func main() {
	runtime.LockOSThread()
	host, _ := os.Hostname()
	if host != "avm-disk-lab" || len(os.Args) != 5 || os.Args[1] != "resize" {
		os.Exit(64)
	}
	c := exec.Command("/usr/bin/qemu-img.original", os.Args[1:]...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	c.ExtraFiles = []*os.File{os.NewFile(3, "reviewed-image")}
	c.SysProcAttr = &syscall.SysProcAttr{Ptrace: true, Pdeathsig: syscall.SIGKILL}
	if err := c.Start(); err != nil {
		panic(err)
	}
	pid := c.Process.Pid
	var status syscall.WaitStatus
	wait := func() {
		if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
			panic(err)
		}
	}
	wait()
	if err := syscall.PtraceSetOptions(pid, syscall.PTRACE_O_TRACESYSGOOD|syscall.PTRACE_O_TRACECLONE); err != nil {
		panic(err)
	}
	held := false
	if err := syscall.PtraceSyscall(pid, 0); err != nil {
		panic(err)
	}
	tid := pid
	signal := 0
	for {
		var err error
		tid, err = syscall.Wait4(-1, &status, syscall.WALL, nil)
		if err != nil {
			panic(err)
		}
		if status.Exited() {
			if tid == pid {
				os.Exit(status.ExitStatus())
			}
			continue
		}
		if status.Signaled() {
			if tid == pid {
				os.Exit(128 + int(status.Signal()))
			}
			continue
		}
		signal = int(status.StopSignal())
		if signal != int(syscall.SIGTRAP)|0x80 {
			if signal == int(syscall.SIGTRAP) || signal == int(syscall.SIGSTOP) {
				signal = 0
			}
			if err = syscall.PtraceSyscall(tid, signal); err != nil {
				panic(err)
			}
			continue
		}
		if err = checkLock(tid, held); err != nil {
			panic(err)
		}
		if _, err = os.Stat("/run/offline-held"); err == nil {
			held = true
		}
		if err = syscall.PtraceSyscall(tid, 0); err != nil {
			panic(err)
		}
	}
}
func checkLock(pid int, held bool) error {
	if held {
		return nil
	}
	var regs syscall.PtraceRegs
	if err := syscall.PtraceGetRegs(pid, &regs); err != nil {
		panic(err)
	}
	if regs.Orig_rax != syscall.SYS_FCNTL || regs.Rax != 0 || (regs.Rsi != 37 && regs.Rsi != syscall.F_SETLK) {
		return nil
	}
	var lock [24]byte
	if _, err := syscall.PtracePeekData(pid, uintptr(regs.Rdx), lock[:]); err != nil {
		panic(err)
	}
	if binary.LittleEndian.Uint16(lock[:2]) != syscall.F_RDLCK || (binary.LittleEndian.Uint64(lock[8:16]) != 201 && binary.LittleEndian.Uint64(lock[8:16]) != 101) {
		return nil
	}

	if err := os.WriteFile("/run/offline-held", []byte(fmt.Sprint(pid)), 0600); err != nil {
		panic(err)
	}
	deadline := time.Now().Add(16 * time.Second)
	for {
		if _, err := os.Stat("/run/offline-release"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			os.Exit(91)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}
