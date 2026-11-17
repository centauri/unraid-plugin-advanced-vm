// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func sameInstance(c *Client, id, instance string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	actual, e := c.liveID(ctx, id)
	if e != nil || actual != instance {
		return errors.New("guest instance changed")
	}
	return nil
}

// FreezeGuard runs in a separate process. Losing the coordinator closes stdin.
// The helper owns both freeze and thaw; it never freezes an already frozen guest.
func FreezeGuard(c *Client, id, instance string, in io.Reader, out io.Writer) (result error) {
	if !ValidUUID(id) || instance == "" {
		return errors.New("invalid freeze identity")
	}
	if err := sameInstance(c, id, instance); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	status, err := c.FreezeStatus(ctx, id)
	cancel()
	if err != nil || status != "thawed" {
		return errors.New("a responsive thawed guest agent is required")
	}
	defer func() {
		if e := sameInstance(c, id, instance); e != nil {
			result = e
			return
		}
		// Submit thaw even on an uncertain freeze. Libvirt serializes guest-agent commands.
		thaw, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if _, e := c.Call(thaw, "qemu-agent-command", id, `{"execute":"guest-fsfreeze-thaw"}`, "--timeout", "6"); e != nil {
			result = errors.New("guest thaw could not be confirmed")
			return
		}
		if state, e := c.FreezeStatus(thaw, id); e != nil || state != "thawed" {
			result = errors.New("guest thaw needs inspection")
		}
	}()
	freeze, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	raw, err := c.Call(freeze, "qemu-agent-command", id, `{"execute":"guest-fsfreeze-freeze"}`, "--timeout", "5")
	cancel()
	var count struct {
		Return int `json:"return"`
	}
	e := json.Unmarshal(raw, &count)
	if err != nil || e != nil || count.Return < 1 {
		return errors.New("filesystem freeze did not establish a boundary")
	}
	release := make(chan bool, 1)
	go func() {
		line, e := bufio.NewReader(io.LimitReader(in, 16)).ReadString('\n')
		release <- e == nil && line == "release\n"
	}()
	timer := time.NewTimer(7 * time.Second)
	defer timer.Stop()
	if _, err = fmt.Fprintln(out, "frozen"); err != nil {
		return err
	}
	select {
	case ok := <-release:
		if !ok {
			return errors.New("backup coordinator disconnected")
		}
	case <-timer.C:
		return errors.New("freeze window expired")
	}
	check, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if s, e := c.FreezeStatus(check, id); e != nil || s != "frozen" {
		return errors.New("guest did not stay frozen through the backup boundary")
	}
	return nil
}
func WithFreeze(ctx context.Context, id, instance string, begin func(context.Context) error) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	cmd := exec.Command(exe, "-freeze-guard", id, "-instance", instance)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	in, e := cmd.StdinPipe()
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	ready := make(chan bool, 1)
	go func() { line, e := bufio.NewReader(out).ReadString('\n'); ready <- e == nil && line == "frozen\n" }()
	var result error
	select {
	case ok := <-ready:
		if !ok {
			result = errors.New("guest agent could not freeze filesystems")
		} else {
			boundary, cancel := context.WithTimeout(ctx, 5*time.Second)
			result = begin(boundary)
			cancel()
			if result == nil {
				_, result = io.WriteString(in, "release\n")
			}
		}
	case <-ctx.Done():
		result = ctx.Err()
	case <-time.After(16 * time.Second):
		result = errors.New("freeze watchdog did not become ready")
	}
	in.Close()
	if e = cmd.Wait(); e != nil {
		return errors.New("filesystem boundary or thaw was not confirmed; inspect the guest and backup job")
	}
	return result
}
