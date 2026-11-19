// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestPCIeReservationPreservesAddresses(t *testing.T) {
	devices := `<controller type='pci' index='0' model='pcie-root'/><controller type='pci' index='1' model='pcie-root-port'><target chassis='1' port='0x10'/><address type='pci' bus='0' slot='2' function='0'/></controller><controller type='pci' index='2' model='pcie-root-port'><target chassis='3' port='0x12'/><address type='pci' bus='0' slot='2' function='1'/></controller><disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='/mnt/pool/a.img'/><target dev='hdc' bus='virtio'/><boot order='1'/><address type='pci' bus='1' slot='0'/></disk><hostdev><address type='pci' bus='0' slot='3' function='1'/></hostdev>`
	raw := netDomain(tuningID, "pc-q35-9.2", devices)
	_, d, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	ch := model.Change{Kind: "pcie.prepare", Mode: "config", Value: "4"}
	out, e := preparePCIeXML(raw, d, ch)
	if e != nil {
		t.Fatal(e)
	}
	_, after, e := Parse(out)
	if e != nil || len(after.NICSlots) != 4 {
		t.Fatal(e, after.NICSlots)
	}
	if !strings.Contains(out, devices) || !strings.Contains(out, `slot="0x04"`) || strings.Contains(out, `slot="0x03"`) {
		t.Fatal("occupied addresses changed", out)
	}
	if _, e = preparePCIeXML(out, after, ch); e == nil {
		t.Fatal("no-op accepted")
	}
	for _, mut := range []string{strings.Replace(raw, "port='0x12'", "port='0x10'", 1), strings.Replace(raw, "model='pcie-root-port'", "model='pci-bridge'", 1), strings.Replace(raw, "pc-q35-9.2", "pc-i440fx-9.2", 1)} {
		_, d, _ = Parse(mut)
		if _, e = preparePCIeXML(mut, d, ch); e == nil {
			t.Fatal("unsafe topology accepted")
		}
	}
}
func TestPCIePreparationMustRemainStopped(t *testing.T) {
	c, r := newNetworkClient()
	g := r.guests[tuningID]
	g.saved = netDomain(tuningID, "pc-q35-9.2", `<controller type='pci' index='0' model='pcie-root'/>`)
	runner := &savedFixture{networkRunner: r}
	c.Runner = runner
	ch := model.Change{Kind: "pcie.prepare", VMID: tuningID, Mode: "config", Value: "4"}
	if _, e := c.ReviewResource(context.Background(), ch, "test"); e == nil {
		t.Fatal("running reservation accepted")
	}
	g.state = "shut off"
	g.active = ""
	p, e := c.ReviewResource(context.Background(), ch, "test")
	if e != nil {
		t.Fatal(e)
	}
	g.state = "running"
	g.active = g.saved
	if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e == nil || runner.writes != 0 {
		t.Fatal("start after review accepted")
	}
	g.state = "shut off"
	g.active = ""
	if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
}
