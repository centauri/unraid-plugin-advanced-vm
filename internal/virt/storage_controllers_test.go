// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"slices"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestStoragePortsFollowAddressesAndReserveOtherDeviceKinds(t *testing.T) {
	raw := `<domain><devices>
 <controller type="sata" index="0"/><controller type="scsi" index="1" model="virtio-scsi"/>
 <controller type="pci" index="0" model="pci-root"/>
 <disk type="file" device="disk"><target dev="hdc" bus="virtio"/><address type="pci" bus="0" slot="4"/></disk>
 <disk type="file" device="cdrom"><target dev="sda" bus="sata"/><address type="drive" unit="2"/></disk>
 <hostdev type="scsi"><address type="drive" controller="1" bus="0" target="1" unit="0"/></hostdev>
 </devices></domain>`
	items, e := domainDevices(raw)
	if e != nil {
		t.Fatal(e)
	}
	d := model.Definition{Disks: []model.Disk{{Target: "hdc"}}, Optical: []model.OpticalDrive{{Target: "sda"}}}
	inspectStorageControllers(&d, items)
	if d.Disks[0].Controller != "pci:0" || d.Disks[0].Position != "0000:00:04.0" || d.Optical[0].Controller != "sata:0" || d.Optical[0].Position != "0:0:2" {
		t.Fatalf("wrong topology %#v %#v", d.Disks, d.Optical)
	}
	for _, c := range d.Controllers {
		if c.ID == "sata:0" && slices.Contains(c.Free, "0:0:2") || c.ID == "scsi:1" && slices.Contains(c.Free, "0:1:0") {
			t.Fatal("occupied address offered", c)
		}
	}
	ch := model.Change{Kind: "disk.create", Format: "qcow2", Target: "sdb", Value: "/mnt/ssd/a & b.qcow2", Extra: "scsi:1/0:2:0"}
	spec, e := additionXML(d, ch)
	if e != nil || !strings.Contains(spec, "a &amp; b.qcow2") || !strings.Contains(spec, `controller="1" bus="0" target="2" unit="0"`) {
		t.Fatal(spec, e)
	}
	for _, addr := range []string{"scsi:1/0:1:0", "sata:0/0:0:2", "scsi:1/0:2:0\"/>", "scsi:9/0:0:0"} {
		ch.Extra = addr
		if _, e := additionXML(d, ch); e == nil {
			t.Error("accepted invalid address", addr)
		}
	}
}
