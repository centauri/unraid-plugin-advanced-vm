// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// FlattenRunner accepts a newly created, descriptor-pinned RAW destination only.
// No source locking override, shell, arbitrary output path or overwrite flag.
type FlattenRunner interface {
	Flatten(context.Context, string, string, *os.File) error
}

func (r ExecRunner) Flatten(ctx context.Context, source, format string, target *os.File) error {
	if referencePath(source) != nil || (format != "raw" && format != "qcow2") || target == nil {
		return errors.New("invalid offline conversion request")
	}
	return convertRaw(ctx, source, format, target)
}
func convertRaw(ctx context.Context, source, format string, target *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	c := exec.CommandContext(ctx, "/usr/bin/qemu-img", "convert", "-q", "-n", "--target-is-zero", "-f", format, "-O", "raw", source, "/proc/self/fd/3")
	c.ExtraFiles = []*os.File{target}
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
	out := &bounded{limit: 16 << 10}
	c.Stdout = out
	c.Stderr = out
	if e := c.Run(); e != nil {
		return errors.New("offline disk conversion failed or was interrupted; retain incomplete artifacts")
	}
	if out.overflow {
		return errors.New("offline conversion output exceeded limit")
	}
	return nil
}

// CopyExport reads only a task-owned local NBD point-in-time export.
func CopyExport(ctx context.Context, socket, export string, target *os.File) error {
	if !filepath.IsAbs(socket) || len(socket) > 100 || !regexp.MustCompile(`^avm-[a-f0-9]{32}-(hd|sd|vd)[a-z]{1,3}$`).MatchString(export) || target == nil {
		return errors.New("invalid backup export")
	}
	source := url.URL{Scheme: "nbd+unix", Path: "/" + export, RawQuery: url.Values{"socket": []string{socket}}.Encode()}
	return convertRaw(ctx, source.String(), "raw", target)
}
