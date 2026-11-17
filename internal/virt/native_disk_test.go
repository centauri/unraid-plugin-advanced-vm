// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

// Read-only native validation. Existing VM configuration is never submitted.
type nativeDiskReadRunner struct{ images map[string]bool }

func (r nativeDiskReadRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "qemu-img" {
		if len(args) != 3 || args[0] != "info" || args[1] != "--output=json" || !r.images[args[2]] {
			return nil, errors.New("native image read rejected")
		}
		return (ExecRunner{}).Run(ctx, name, args...)
	}
	if name != "virsh" || len(args) < 5 || args[0] != "--connect" || args[1] != "qemu:///system" || args[2] != "--quiet" {
		return nil, errors.New("native read rejected")
	}
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	valid := false
	switch a[0] {
	case "list":
		valid = len(a) == 3 && a[1] == "--all" && a[2] == "--uuid"
	case "snapshot-list":
		valid = len(a) == 3 && ValidUUID(a[1]) && a[2] == "--name"
	case "snapshot-dumpxml":
		valid = len(a) == 3 && ValidUUID(a[1]) && a[2] != "" && !strings.HasPrefix(a[2], "-")
	case "dumpxml":
		valid = (len(a) == 2 || len(a) == 3 && a[2] == "--inactive") && ValidUUID(a[1])
	case "domstate", "domid":
		valid = len(a) == 2 && ValidUUID(a[1])
	}
	if !valid {
		return nil, errors.New("native disk read rejected")
	}
	return (ExecRunner{}).Run(ctx, name, append([]string{"--connect", "qemu:///system", "--quiet", "--readonly"}, a...)...)
}
func (r nativeDiskReadRunner) RunInput(context.Context, string, []byte, ...string) ([]byte, error) {
	return nil, errors.New("all native mutations forbidden")
}
func TestNativeDiskSafetyReadOnly(t *testing.T) {
	if os.Getenv("AVM_TEST_DISK_GUARD") != "1" {
		t.Skip("explicit read-only native disk safety test not requested")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("Linux required")
	}
	id := os.Getenv("AVM_TEST_VM_UUID")
	dir := os.Getenv("AVM_TEST_IMAGE_DIRECTORY")
	if !ValidUUID(id) || dir == "" {
		t.Fatal("explicit designated VM and image directory required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	r := nativeDiskReadRunner{images: map[string]bool{}}
	for _, format := range []string{"raw", "qcow2"} {
		r.images[filepath.Join(dir, "test."+format)] = true
	}
	var allowlist []string
	if json.Unmarshal([]byte(os.Getenv("AVM_TEST_OFFLINE_IMAGES")), &allowlist) != nil || len(allowlist) > 256 {
		t.Fatal("explicit offline image read allowlist required")
	}
	for _, path := range allowlist {
		if referencePath(path) != nil {
			t.Fatal("invalid offline allowlist path")
		}
		r.images[path] = true
	}
	c := &Client{Runner: r}
	before, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.State != "shut off" || len(before.Saved.DiskSlots) == 0 || len(before.Saved.DiskTargets) == 0 {
		t.Fatal("designated stopped VM needs a free disk target and slot")
	}
	for _, format := range []string{"raw", "qcow2"} {
		path := filepath.Join(dir, "test."+format)
		identity, err := imageFileIdentity(path)
		if err != nil || identity == "" {
			t.Fatal(err)
		}
		raw, err := r.Run(ctx, "qemu-img", "info", "--output=json", path)
		if err != nil {
			t.Fatal(err)
		}
		if err = validateImageInfo(raw, format); err != nil {
			t.Fatal(format, err)
		}
		ch := model.Change{VMID: id, Kind: "disk.attach", Mode: "config", Target: before.Saved.DiskTargets[0], Value: path, Format: format, Extra: before.Saved.DiskSlots[0]}
		_, err = c.Preview(ctx, ch)
		if err != nil {
			t.Fatal("independent disk preview rejected", err)
		}
		after, err := imageFileIdentity(path)
		if err != nil || after != identity {
			t.Fatal("image identity changed", err)
		}
		t.Log(format + ": actual image metadata, pool identity and ownership passed despite an unrelated snapshot; no submission")
	}
	refs, _, err := readNativeCatalogues("/etc/libvirt/qemu/snapshotdb")
	if err != nil || len(refs) == 0 {
		t.Fatal("expected existing native recovery references", err)
	}
	rejected := 0
	for _, ref := range refs {
		if ref.Format == "direct" {
			continue
		}
		ch := model.Change{VMID: id, Kind: "disk.attach", Mode: "config", Target: before.Saved.DiskTargets[0], Value: ref.Path, Format: "qcow2", Extra: before.Saved.DiskSlots[0]}
		err = c.diskOwnership(ctx, ch)
		if err == nil || !strings.Contains(err.Error(), "referenced by another disk or recovery point") {
			t.Fatal("existing recovery file was not rejected as referenced", err)
		}
		rejected++
	}
	t.Logf("%d existing recovery references rejected without mutation", rejected)
	after, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.SavedXML != before.SavedXML || after.State != before.State || after.Active != nil {
		t.Fatal("VM changed during read-only test")
	}
	t.Log("No job, device command, guest start or boot configuration write was submitted")
}
