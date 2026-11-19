// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func validateImageFile(path, real string, st os.FileInfo, mounts []storage.Mount) (string, error) {
	return validateWritableImage(path, real, st, mounts, storage.MountSource)
}

func validateWritableImage(path, real string, st os.FileInfo, mounts []storage.Mount, source func(storage.Mount) (string, error)) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || real != path {
		return "", errors.New("image paths must be absolute and contain no symlinks")
	}
	identity, err := validateMediaFile(real, real, st, mounts, func(m storage.Mount) (string, error) {
		if m.FS == "zfs" {
			return source(m)
		}
		return "", nil
	})
	if err != nil {
		return "", errors.New(strings.ReplaceAll(err.Error(), "ISO", "Disk"))
	}
	for _, m := range mounts {
		if storage.Within(real, m.Path) && strings.Contains(","+m.Options+",", ",ro,") {
			return "", errors.New("disk storage is read-only")
		}
	}
	return identity, nil
}
func imageFileIdentity(path string) (string, error) {
	if len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") {
		return "", errors.New("invalid image path")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if err = nativeExclusiveAlias(path, real); err != nil {
		return "", err
	}
	st, err := os.Lstat(real)
	if err != nil {
		return "", err
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		return "", err
	}
	return validateImageFile(real, real, st, mounts)
}

// Accept only independent, clean image files. Never force a QEMU image lock or
// interpret caller-selected RAW as proof that a file is actually RAW.
func validateImageInfo(raw []byte, want string) error {
	_, err := standaloneImageSize(raw, want)
	return err
}
func standaloneImageSize(raw []byte, want string) (int64, error) {
	var x struct {
		Format      string            `json:"format"`
		Size        int64             `json:"virtual-size"`
		Backing     string            `json:"backing-filename"`
		FullBacking string            `json:"full-backing-filename"`
		Encrypted   bool              `json:"encrypted"`
		Dirty       bool              `json:"dirty-flag"`
		Snapshots   []json.RawMessage `json:"snapshots"`
		Specific    struct {
			Type string                     `json:"type"`
			Data map[string]json.RawMessage `json:"data"`
		} `json:"format-specific"`
	}
	if len(raw) > 2<<20 || json.Unmarshal(raw, &x) != nil {
		return 0, errors.New("image metadata could not be read")
	}
	if (want != "raw" && want != "qcow2") || x.Format != want || x.Size <= 0 || x.Size > 1<<60 || x.Backing != "" || x.FullBacking != "" || x.Encrypted || x.Dirty || len(x.Snapshots) > 0 {
		return 0, errors.New("image format, backing chain, encryption or snapshot state is unsupported")
	}
	if want == "qcow2" && x.Specific.Type != "qcow2" {
		return 0, errors.New("QCOW2 metadata is incomplete")
	}
	for _, key := range []string{"data-file", "encrypt", "bitmaps"} {
		if _, ok := x.Specific.Data[key]; ok {
			return 0, errors.New("external data, encryption and bitmap-dependent images are unsupported")
		}
	}
	if b, ok := x.Specific.Data["corrupt"]; ok && string(b) != "false" {
		return 0, errors.New("image corruption flag is set or unknown")
	}
	return x.Size, nil
}
func (c *Client) diskFile(ctx context.Context, ch model.Change, inspect bool) (string, error) {
	identity, err := imageFileIdentity(ch.Value)
	if err != nil || !inspect {
		return identity, err
	}
	if err = c.diskOwnership(ctx, ch); err != nil {
		return "", err
	}
	vm, err := c.VM(ctx, ch.VMID)
	if err != nil {
		return "", err
	}
	// The other scope may already contain the same disk. Different identities at
	// this target or duplicate source mappings must not be silently combined.
	active := false
	for _, d := range []*model.Definition{&vm.Saved, vm.Active} {
		if d == nil {
			continue
		}
		for _, existing := range d.Disks {
			if existing.Target == ch.Target {
				if !matchesDisk(existing, ch) {
					return "", errors.New("active and saved disk identities disagree")
				}
				if d == vm.Active {
					if !existing.ChainKnown || existing.Backing {
						return "", errors.New("active backing chain is unresolved")
					}
					active = true
				}
			}
		}
	}
	if !active {
		raw, err := c.Runner.Run(ctx, "qemu-img", "info", "--output=json", ch.Value)
		if err != nil {
			return "", err
		}
		if err = validateImageInfo(raw, ch.Format); err != nil {
			return "", err
		}
	}
	after, err := imageFileIdentity(ch.Value)
	if err != nil {
		return "", err
	}
	if identity != after {
		return "", errors.New("image file or mount changed during inspection")
	}
	return identity, nil
}
