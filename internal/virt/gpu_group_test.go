// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGPUAdmissionUsesCompleteBoundGroup(t *testing.T) {
	sys := t.TempDir()
	group := filepath.Join(sys, "kernel/iommu_groups/8")
	devices := filepath.Join(sys, "bus/pci/devices")
	ids := []string{"0000:01:00.0", "0000:01:00.1"}
	selected := strings.Join(ids, ",")
	if err := os.MkdirAll(filepath.Join(group, "devices"), 0700); err != nil {
		t.Fatal(err)
	}
	for i, id := range ids {
		p := filepath.Join(devices, id)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		for name, dest := range map[string]string{filepath.Join(p, "iommu_group"): group, filepath.Join(group, "devices", id): p, filepath.Join(p, "driver"): "/drivers/vfio-pci"} {
			if err := os.Symlink(dest, name); err != nil {
				t.Fatal(err)
			}
		}
		for name, value := range map[string]string{"vendor": "0xabcd", "device": "0x1234", "subsystem_vendor": "0xabcd", "subsystem_device": "0x5678", "class": []string{"0x030000", "0x040300"}[i]} {
			if err := os.WriteFile(filepath.Join(p, name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, rev, err := gpuGroup(sys, selected)
	if err != nil || rev == "" {
		t.Fatal(err)
	}
	if _, _, err = gpuGroup(sys, ids[0]); err == nil {
		t.Fatal("partial group accepted")
	}
	if err = os.WriteFile(filepath.Join(devices, ids[1], "class"), []byte("0x010601"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = gpuGroup(sys, selected); err == nil {
		t.Fatal("storage controller accepted")
	}
	if !customPCIArguments(`<domain xmlns:q="http://libvirt.org/schemas/domain/qemu/1.0"><q:commandline/></domain>`) {
		t.Fatal("nonstandard ownership ignored")
	}
}
