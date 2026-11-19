// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unraid-advanced-vm/internal/storage"
)

// Inspect live disk sizes through libvirt. The offline capture repeats writer,
// backing-chain and TPM lock checks after the guest actually stops.
func (c *Client) BackupBeforeShutdown(ctx context.Context, id string) (BackupCapture, error) {
	s, err := c.CaptureLive(ctx, id)
	if err != nil {
		return s, err
	}
	_, loader, nvram, err := BackupDefinition(s.XML)
	if err != nil {
		return s, err
	}
	secure, err := c.Call(ctx, "dumpxml", id, "--inactive", "--security-info")
	if err != nil || strings.TrimSpace(string(secure)) != strings.TrimSpace(s.XML) {
		return s, errors.New("cannot capture redacted VM dependencies")
	}
	tpm, err := SoftwareTPM(s.XML)
	if err != nil {
		return s, err
	}
	paths := map[string]string{"firmware": loader, "nvram": nvram}
	if tpm != nil {
		dir, err := tpm.directory(id)
		if err != nil {
			return s, err
		}
		paths["tpm"] = filepath.Join(dir, TPMPermanent)
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		return s, err
	}
	for _, role := range []string{"firmware", "nvram", "tpm"} {
		if paths[role] == "" {
			continue
		}
		f, err := backupFile(paths[role], role, mounts)
		if err != nil {
			return s, err
		}
		s.Files = append(s.Files, f)
	}
	return s, c.RequireInstance(ctx, id, s.VMRevision)
}

func CheckShutdownDisks(expected map[string]string) error {
	if len(expected) == 0 {
		return errors.New("reviewed disk identities are missing")
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		return err
	}
	for path, want := range expected {
		got, err := liveDiskIdentity(path, mounts)
		if err != nil || got != want {
			return errors.New("reviewed disk or backing layer changed during shutdown")
		}
	}
	return nil
}
