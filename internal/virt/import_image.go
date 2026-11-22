// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

//go:embed import-jail.sh
var importJail string

func importImageCommand(ctx context.Context, mode, format string, src, out *os.File, size int64) ([]byte, error) {
	if src == nil || size < 0 || size > 1<<50 || (mode != "info" && mode != "convert" && mode != "compare" && mode != "vhdx-export" && mode != "vhdx-compare") || (mode != "info" && out == nil) {
		return nil, errors.New("invalid image operation")
	}
	switch format {
	case "raw", "qcow2", "vmdk", "vhdx":
	default:
		return nil, errors.New("unsupported image format")
	}
	deadline := 24 * time.Hour
	if mode == "info" {
		deadline = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/unshare", "--mount", "--propagation", "private", "--net", "--pid", "--mount-proc", "--fork", "--kill-child", "/bin/bash", "-c", importJail, "image-worker", mode, format, strconv.FormatInt(size, 10))
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/"}
	cmd.ExtraFiles = []*os.File{src}
	if out != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, out)
	}
	stdout, stderr := &bounded{limit: 1 << 20}, &bounded{limit: 4096}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("isolated image %s failed: %w", mode, err)
	}
	if stdout.overflow || stderr.overflow {
		return nil, errors.New("image tool output exceeded limit")
	}
	return stdout.Bytes(), nil
}

func ProbeImportImage(ctx context.Context, format string, src *os.File) (int64, error) {
	raw, e := importImageCommand(ctx, "info", format, src, nil, 0)
	if e != nil {
		return 0, e
	}
	var info struct {
		Format  string `json:"format"`
		Size    int64  `json:"virtual-size"`
		Details struct {
			Data struct {
				Extents []struct {
					Filename string `json:"filename"`
				} `json:"extents"`
				CreateType string `json:"create-type"`
			} `json:"data"`
		} `json:"format-specific"`
	}
	if json.Unmarshal(raw, &info) != nil || info.Format != format || info.Size <= 0 || info.Size > 1<<50 {
		return 0, errors.New("invalid virtual image size or format")
	}
	var tree map[string]any
	if json.Unmarshal(raw, &tree) != nil {
		return 0, errors.New("invalid image metadata")
	}
	var check func(map[string]any) bool
	check = func(obj map[string]any) bool {
		for k, v := range obj {
			switch k {
			case "backing-filename", "full-backing-filename", "data-file", "encrypt", "snapshots", "parent-filename", "parent-locator":
				return false
			case "dirty-flag", "encrypted", "corrupt":
				if v != false {
					return false
				}
			case "filename":
				if v != "/input" {
					return false
				}
			}
			switch n := v.(type) {
			case map[string]any:
				if !check(n) {
					return false
				}
			case []any:
				for _, x := range n {
					if m, ok := x.(map[string]any); ok && !check(m) {
						return false
					}
				}
			}
		}
		return true
	}
	if !check(tree) {
		return 0, errors.New("image has external references, encryption, snapshots or inconsistent state")
	}
	if format == "vmdk" {
		d := info.Details.Data
		if (d.CreateType != "monolithicSparse" && d.CreateType != "streamOptimized") || len(d.Extents) != 1 || d.Extents[0].Filename != "/input" {
			return 0, errors.New("only standalone monolithic VMDK images are supported")
		}
	}
	if format == "qcow2" {
		h := make([]byte, 104)
		if _, e := src.ReadAt(h, 0); e != nil || !bytes.Equal(h[:4], []byte{'Q', 'F', 'I', 0xfb}) || !allZero(h[8:20]) || !allZero(h[32:36]) || !allZero(h[60:72]) {
			return 0, errors.New("unsupported QCOW2 backing, encryption or snapshots")
		}
		if h[7] == 3 && (h[79]&4) != 0 {
			return 0, errors.New("external QCOW2 data file is unsupported")
		}
	}
	return info.Size, nil
}

// WindowsRecoverySize reserves the full virtual disk plus VHDX metadata and block padding.
func WindowsRecoverySize(ctx context.Context, format string, source *os.File) (int64, error) {
	if format != "raw" && format != "qcow2" {
		return 0, errors.New("Choose a standalone backup disk.")
	}
	size, err := ProbeImportImage(ctx, format, source)
	if err != nil {
		return 0, err
	}
	if size%512 != 0 || size > 64<<40 {
		return 0, errors.New("The disk size is incompatible with VHDX.")
	}
	return size + size/32 + (32 << 20), nil
}
func ExportWindowsRecoveryDisk(ctx context.Context, format string, source, out *os.File, reserve int64) error {
	if _, err := importImageCommand(ctx, "vhdx-export", format, source, out, reserve); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	_, err := importImageCommand(ctx, "vhdx-compare", format, source, out, reserve)
	return err
}

func allZero(v []byte) bool { return bytes.Count(v, []byte{0}) == len(v) }
func ConvertImportImage(ctx context.Context, format string, src, out *os.File, size int64) error {
	if err := out.Truncate(size); err != nil {
		return err
	}
	if _, err := importImageCommand(ctx, "convert", format, src, out, size); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	_, err := importImageCommand(ctx, "compare", format, src, out, size)
	return err
}
