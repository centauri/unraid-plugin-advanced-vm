// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"unraid-advanced-vm/internal/model"
)

func InstallISOIdentity(path string) (string, error) {
	st, e := mediaIdentity(path)
	return model.Revision(st.Identity, st.CTime), e
}
func CreateSystemDisk(ctx context.Context, path, format string, size int64) (os.FileInfo, error) {
	if (format != "raw" && format != "qcow2") || size < 32 || size > 16*1024*1024 {
		return nil, errors.New("Unsupported new disk format or capacity.")
	}
	dir, identity, e := imageParent(path)
	if e != nil {
		return nil, e
	}
	dir.Close()
	return createImage(ctx, model.Plan{Change: model.Change{Value: path, CapacityMiB: size, Format: format}, Before: map[string]string{"identity": identity}})
}
func (c *Client) DefineNewGuest(ctx context.Context, raw, id, name string) error {
	if e := c.RestoreIdentityAvailable(ctx, id, name); e != nil {
		return e
	}
	return c.typedInput(ctx, raw, "define", "/dev/stdin", "--validate")
}
func (c *Client) VerifyNewGuest(ctx context.Context, raw string) (bool, error) {
	x, want, e := Parse(raw)
	if e != nil {
		return false, e
	}
	vm, e := c.VM(ctx, x.UUID)
	if e != nil {
		return false, e
	}
	got := vm.Saved
	if got.Machine != want.Machine || vm.Name != x.Name || vm.State != "shut off" || vm.Active != nil || got.VCPUs != want.VCPUs || got.MemoryKiB != want.MemoryKiB || got.TPM != want.TPM || got.NVRAM != want.NVRAM || len(got.Disks) != 1 || len(got.Optical) != 1 || len(got.NICs) != len(want.NICs) || fmt.Sprint(got.BootOrder) != fmt.Sprint(want.BootOrder) {
		return false, nil
	}
	if got.Disks[0].Source != want.Disks[0].Source || got.Disks[0].Format != want.Disks[0].Format || got.Optical[0].Source != want.Optical[0].Source {
		return false, nil
	}
	if len(want.NICs) == 1 && got.NICs[0].Bridge != want.NICs[0].Bridge {
		return false, nil
	}
	yes, e := c.nativeAutostart(ctx, x.UUID)
	return yes == "false", e
}

func HostMemoryMiB() int64 { total, _ := memoryLimitsMiB(); return total }
