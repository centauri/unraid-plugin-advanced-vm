// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestStorageEditPreservesDriveMetadataAndRefusesOccupiedDestinations(t *testing.T) {
	fragment := "<disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='/mnt/pool/disk.qcow2'/><target dev='sdb' bus='sata'/><serial>KEEP</serial><address type='drive' controller='0' bus='0' target='0' unit='2'/></disk>"
	d := model.Definition{Controllers: []model.StorageController{{ID: "scsi:2", Bus: "scsi", Free: []string{"0:3:0"}}}}
	moved, e := movedDiskXML(fragment, d, "scsi:2/0:3:0")
	if e != nil {
		t.Fatal(e)
	}
	for _, unchanged := range []string{"<driver name='qemu' type='qcow2'/>", "<source file='/mnt/pool/disk.qcow2'/>", "<serial>KEEP</serial>", "dev='sdb' bus='scsi'"} {
		if !strings.Contains(moved, unchanged) {
			t.Fatal(moved)
		}
	}
	if _, e = movedDiskXML(fragment, d, "scsi:2/0:2:0"); e == nil {
		t.Fatal("unlisted port accepted")
	}
	d.Controllers[0].PCI = "0000:00:05.0"
	raw := "<domain><devices><hostdev type='scsi'><address type='drive' controller='2' bus='0' target='1' unit='0'/></hostdev></devices></domain>"
	if removableController(raw, d, "scsi:2") == nil {
		t.Fatal("controller carrying passthrough device classified as empty")
	}
	if removableController("<domain><devices/></domain>", d, "scsi:2") != nil {
		t.Fatal("empty controller blocked")
	}
}
func TestBootOrderReordersOnlyReviewedDevices(t *testing.T) {
	raw := "<domain><os><type>hvm</type></os><metadata><custom:boot xmlns:custom='other'>keep</custom:boot></metadata><devices><disk device='disk'><target dev='vda'/><boot order='2' loadparm='SPECIAL'/></disk><interface><mac address='52:54:00:00:00:01'/><boot order='1'/></interface></devices></domain>"
	updated, e := bootFirstXML(raw, "vda")
	if e != nil {
		t.Fatal(e)
	}
	_, order, _, e := bootConfig(updated)
	if e != nil || strings.Join(order, ",") != "vda,52:54:00:00:00:01" || !strings.Contains(updated, "order='1' loadparm='SPECIAL'") || !strings.Contains(updated, "xmlns:custom='other'>keep") {
		t.Fatal(updated, e)
	}
	if _, e = bootFirstXML(raw, "other"); e == nil {
		t.Fatal("unknown boot device accepted")
	}
	legacy := "<domain><os><type>hvm</type><boot dev='hd'/></os><devices><disk device='disk'><target dev='sda'/></disk><disk device='cdrom'><target dev='sdb'/></disk></devices></domain>"
	updated, e = bootFirstXML(legacy, "cdrom")
	if e != nil {
		t.Fatal(e)
	}
	_, order, per, e := bootConfig(updated)
	if e != nil || per || strings.Join(order, ",") != "cdrom,hd" {
		t.Fatal(updated, e)
	}
}

func TestUSBDuplicateAndStorageDevicesCannotBeOffered(t *testing.T) {
	root := t.TempDir()
	for i, device := range []struct{ product, class string }{{"2000", "03"}, {"2000", "03"}, {"3000", "08"}, {"4000", "03"}, {"5000", "ff"}} {
		name := fmt.Sprintf("1-%d", i+1)
		dir := filepath.Join(root, name)
		iface := filepath.Join(dir, name+":1.0")
		if err := os.MkdirAll(iface, 0700); err != nil {
			t.Fatal(err)
		}
		for key, value := range map[string]string{"idVendor": "1000", "idProduct": device.product, "busnum": "1", "devnum": strconv.Itoa(8 + i), filepath.Join(name+":1.0", "bInterfaceClass"): device.class} {
			if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	items, err := usbDevices(root)
	if err != nil || len(items) != 5 {
		t.Fatal(items, err)
	}
	if items[0].Blocked == "" || items[1].Blocked == "" || items[2].Blocked == "" || items[3].Blocked != "" || items[4].Blocked == "" {
		t.Fatal(items)
	}
	xml := "<domain><devices><hostdev type='usb'><source><address bus='001' device='008'/></source></hostdev></devices></domain>"
	matches, err := usbMatches(xml, items[0])
	if err != nil || len(matches) != 1 {
		t.Fatal(matches, err)
	}
}
