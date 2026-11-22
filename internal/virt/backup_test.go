// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"os"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/storage"
)

const backupXML = `<domain type="kvm"><name>Fixture</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><memory unit="KiB">1024</memory><vcpu>1</vcpu><os><type machine="pc-i440fx-9.2">hvm</type></os><devices><disk type="file" device="disk"><driver name="qemu" type="qcow2"/><source file="/mnt/pool/disk"/><target dev="hdc" bus="virtio"/></disk></devices></domain>`

func TestStoppedBackupDependencyPolicy(t *testing.T) {
	if _, _, _, e := BackupDefinition(strings.Replace(backupXML, "<devices>", "<memoryBacking><nosharepages/></memoryBacking><devices><emulator>/usr/bin/qemu-system-x86_64</emulator>", 1)); e != nil {
		t.Fatal(e)
	}
	for _, injected := range []string{`<tpm/>`, `<filesystem/>`, `<hostdev/>`, `<shmem/>`, `<memory/>`, `<future-device/>`, `<qemu:commandline xmlns:qemu="http://libvirt.org/schemas/domain/qemu/1.0"/>`} {
		if _, _, _, e := BackupDefinition(strings.Replace(backupXML, "</devices>", injected+"</devices>", 1)); e == nil {
			t.Fatal("accepted unsupported dependency", injected)
		}
	}
	for _, x := range []string{strings.Replace(backupXML, `<source file=`, `<encryption/><source file=`, 1), strings.Replace(backupXML, `<source file=`, `<shareable/><source file=`, 1), strings.Replace(backupXML, `device="disk"`, `device="cdrom"`, 1)} {
		if _, _, _, e := BackupDefinition(x); e == nil {
			t.Fatal("accepted incomplete backup")
		}
	}
	firmware := `<loader readonly="yes" type="pflash" format="raw">/usr/share/qemu/OVMF_CODE.fd</loader><nvram format="raw">/etc/libvirt/qemu/nvram/vars.fd</nvram>`
	raw := strings.Replace(backupXML, "</os>", firmware+"</os>", 1)
	if _, l, n, e := BackupDefinition(raw); e != nil || l == "" || n == "" {
		t.Fatal(l, n, e)
	}
	for _, x := range []string{strings.Replace(raw, `readonly="yes"`, `readonly="no"`, 1), strings.Replace(raw, `<nvram format="raw">`, `<nvram format="qcow2">`, 1), strings.Replace(raw, `/etc/libvirt/qemu/nvram/vars.fd`, `/boot/vars.fd`, 1)} {
		if _, _, _, e := BackupDefinition(x); e == nil {
			t.Fatal("unsupported firmware accepted")
		}
	}
}
func TestNativeStoppedBackupInspection(t *testing.T) {
	if os.Getenv("AVM_TEST_BACKUP_INSPECT") != "1" {
		t.Skip("explicit native read-only test not requested")
	}
	c := &Client{Runner: ExecRunner{}}
	vm := os.Getenv("AVM_TEST_BACKUP_VM")
	if !ValidUUID(vm) {
		t.Fatal("Set AVM_TEST_BACKUP_VM to the designated stopped fixture UUID")
	}
	source, e := c.CaptureStopped(context.Background(), vm)
	if e != nil {
		t.Fatal(e)
	}
	if len(source.Disks) != 1 || source.Disks[0].Target != "hdc" || len(source.Files) != 4 {
		t.Fatal("unexpected source dependencies")
	}
	t.Logf("stopped source validated: %d disk, %d source/state files, %d bytes", len(source.Disks), len(source.Files), source.Disks[0].Bytes)
}

func TestBackupSourceMountAndAliasPolicy(t *testing.T) {
	mounts := []storage.Mount{{ID: "1", Device: "0:1", Path: "/", Root: "/", FS: "rootfs"}, {ID: "2", Device: "0:2", Path: "/mnt/pool", Root: "/", FS: "zfs"}, {ID: "3", Device: "0:3", Path: "/mnt/pool/domains", Root: "/", FS: "zfs"}, {ID: "4", Device: "0:4", Path: "/mnt/user", Root: "/", FS: "fuse.shfs"}}
	if !backupDataMount("/mnt/pool/domains/vm/disk", mounts[2], mounts) || !backupSamePath("/mnt/user/domains/vm/disk", "/mnt/pool/domains/vm/disk", mounts) {
		t.Fatal("native dataset/share mapping rejected")
	}
	if backupSamePath("/mnt/user/domains/vm/disk", "/mnt/pool/other/vm/disk", mounts) {
		t.Fatal("different relative file admitted")
	}
	bad := mounts[2]
	bad.Root = "/aliased"
	if backupDataMount("/mnt/pool/domains/vm/disk", bad, mounts) {
		t.Fatal("bind source admitted")
	}
	bad = mounts[2]
	bad.FS = "nfs"
	if backupDataMount("/mnt/pool/domains/vm/disk", bad, mounts) {
		t.Fatal("remote source admitted")
	}
	if backupDataMount("/mnt/absent/disk", mounts[0], mounts) {
		t.Fatal("missing pool admitted")
	}
}
func TestBackupDiskSlicesAndUnknownExtensionsRejected(t *testing.T) {
	for _, extension := range []string{`<slices><slice type="storage" offset="1048576" size="100"/></slices>`, `<dataStore/>`, `<future-state/>`} {
		raw := strings.Replace(backupXML, `<source file="/mnt/pool/disk"/>`, `<source file="/mnt/pool/disk">`+extension+`</source>`, 1)
		if _, _, _, e := BackupDefinition(raw); e == nil {
			t.Fatal("source extension admitted", extension)
		}
	}
}

func TestRestoredPoolFirmwareCanBeBackedUpAgain(t *testing.T) {
	firmware := `<loader readonly="yes" type="pflash" format="raw">/mnt/pool/restore/job/firmware.bin</loader><nvram format="raw">/mnt/pool/restore/job/nvram.bin</nvram>`
	raw := strings.Replace(backupXML, "</os>", firmware+"</os>", 1)
	if _, loader, nvram, e := BackupDefinition(raw); e != nil || loader == "" || nvram == "" {
		t.Fatal(loader, nvram, e)
	}
}

func TestScheduleBackupProfile(t *testing.T) {
	withDevice := func(element string) string {
		return strings.Replace(backupXML, "</disk>", element+"</disk>", 1)
	}
	for _, tc := range []struct {
		name                            string
		xml                             string
		full, live, incremental, liveVM bool
	}{
		{"standalone QCOW2", backupXML, true, true, true, true},
		{"empty backing terminator", withDevice("<backingStore/>"), true, true, true, true},
		{"RAW", strings.Replace(backupXML, "qcow2", "raw", 1), true, true, false, true},
		{"layered QCOW2", withDevice(`<backingStore type="file"><format type="raw"/><source file="/mnt/pool/base.raw"/></backingStore>`), false, true, false, false},
		{"passthrough", strings.Replace(backupXML, "</devices>", "<hostdev/></devices>", 1), false, false, false, false},
		{"UEFI state", strings.Replace(backupXML, "</os>", `<loader readonly="yes" type="pflash">/usr/share/qemu/OVMF_CODE.fd</loader><nvram>/mnt/pool/vars.fd</nvram></os>`, 1), true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := scheduleBackupProfile(tc.xml)
			if p == nil || p.Full != tc.full || p.Live != tc.live || p.Incremental != tc.incremental || p.LiveVM != tc.liveVM {
				t.Fatalf("unexpected projection: %+v", p)
			}
		})
	}
	if scheduleBackupProfile("<domain") != nil {
		t.Fatal("malformed XML received a recovery projection")
	}
}
