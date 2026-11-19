// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

// InputRunner passes internally generated device XML through a bounded pipe.
// Browser/API callers never supply this input.
type InputRunner interface {
	RunInput(context.Context, string, []byte, ...string) ([]byte, error)
}
type ExecRunner struct {
	Timeout time.Duration
	Limit   int
}
type bounded struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *bounded) Write(p []byte) (int, error) {
	n := len(p)
	left := b.limit - b.Len()
	if len(p) > left {
		p = p[:left]
		b.overflow = true
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}
func (r ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, name, nil, nil, args...)
}
func (r ExecRunner) RunInput(ctx context.Context, name string, input []byte, args ...string) ([]byte, error) {
	if len(input) == 0 || len(input) > 2<<20 {
		return nil, errors.New("device input outside allowed size")
	}
	return r.run(ctx, name, bytes.NewReader(input), nil, args...)
}
func (r ExecRunner) RunImageFile(ctx context.Context, f *os.File, args ...string) ([]byte, error) {
	return r.run(ctx, "qemu-img", nil, f, args...)
}
func (r ExecRunner) run(ctx context.Context, name string, input io.Reader, file *os.File, args ...string) ([]byte, error) {
	allowed := map[string]string{"zpool": "/usr/sbin/zpool", "btrfs": "/sbin/btrfs", "lsblk": "/bin/lsblk", "bridge": "/usr/sbin/bridge", "xmllint": "/usr/bin/xmllint", "virsh": "/usr/bin/virsh", "qemu-img": "/usr/bin/qemu-img", "php": "/usr/bin/php", "qemu-system-x86_64": "/usr/bin/qemu-system-x86_64"}
	path, ok := allowed[name]
	if !ok {
		return nil, errors.New("command is not allowed")
	}
	// Fedora ships the system emulator under libexec in several package profiles.
	if name == "qemu-system-x86_64" {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			path = "/usr/libexec/qemu-kvm"
		}
	}
	t := r.Timeout
	if t == 0 {
		t = 30 * time.Second
	}
	limit := r.Limit
	if limit == 0 {
		limit = 2 << 20
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	c := exec.CommandContext(ctx, path, args...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
	out := &bounded{limit: limit}
	errout := &bounded{limit: 16 << 10}
	if file != nil {
		c.ExtraFiles = []*os.File{file}
	}
	c.Stdin = input
	c.Stdout = out
	c.Stderr = errout
	e := c.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("command outcome uncertain: %w", ctx.Err())
	}
	if e != nil {
		return nil, fmt.Errorf("%s failed: %w", name, e)
	}
	if out.overflow || errout.overflow {
		return nil, errors.New("command output exceeded limit")
	}
	return out.Bytes(), nil
}
