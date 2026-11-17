// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"strings"
	"testing"
)

func TestOfflineMoveXMLMapping(t *testing.T) {
	const id = "12345678-1111-2222-3333-444444444444"
	const meta = "<metadata><p:note xmlns:p='urn:retain'>A &amp; B</p:note></metadata>"
	const nic = "<interface type='bridge'><mac address='52:54:00:12:34:56'/><source bridge='lan0'/><model type='virtio'/></interface>"
	const disk = "<disk type='file' device='disk'><driver name='qemu' type='qcow2' cache='none'/><source file='/mnt/source/original.qcow2'/><target dev='vda' bus='virtio'/></disk>"
	raw := "<domain type='kvm'><name>Guest</name><uuid>" + id + "</uuid>" + meta + "<memory unit='MiB'>512</memory><vcpu>2</vcpu><os><type arch='x86_64' machine='pc'>hvm</type></os><devices>" + disk + nic + "</devices></domain>"
	paths := map[string]string{"vda": "/mnt/other/owned/disk-00.raw"}
	for _, bridge := range []string{"", "lan1"} {
		out, e := MovedXML(raw, id, "Guest", paths, "/mnt/other/owned", bridge)
		if e != nil {
			t.Fatal(e)
		}
		_, d, e := Parse(out)
		if e != nil || !strings.Contains(out, meta) || !strings.Contains(out, "cache='none'") || d.Disks[0].Source != paths["vda"] || d.Disks[0].Format != "raw" || d.NICs[0].MAC != "52:54:00:12:34:56" {
			t.Fatal(out, e)
		}
		if bridge == "" {
			bridge = "lan0"
		}
		if d.NICs[0].Bridge != bridge {
			t.Fatal(d.NICs)
		}
	}
	for _, unsafe := range []string{"<hostdev/>", "<qemu:commandline xmlns:qemu='http://libvirt.org/schemas/domain/qemu/1.0'/>", "<emulator>/tmp/untrusted</emulator>", "<interface type='bridge'><script path='/tmp/unsafe'/></interface>", "<filesystem type='mount'><source dir='/boot'/></filesystem>", "<channel type='unix'><source path='/run/foreign.sock'/></channel>"} {
		if _, e := MovedXML(strings.Replace(raw, "</devices>", unsafe+"</devices>", 1), id, "Guest", paths, "/mnt/other/owned", ""); e == nil {
			t.Fatalf("accepted %s", unsafe)
		}
	}
}
