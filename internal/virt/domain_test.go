package virt

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestParsePreservesReadOnlyUnknownXML(t *testing.T) {
	raw := `<domain xmlns:custom="urn:example"><name>VM &amp; test</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><memory unit="GiB">4</memory><currentMemory unit="MiB">2048</currentMemory><vcpu current="2">4</vcpu><metadata><custom:state key="untouched"/></metadata><devices><disk type="file" device="disk"><driver type="qcow2"/><source file="/mnt/cache/vm/disk.qcow2"/><target dev="vda" bus="virtio"/><backingStore type="file"/></disk><memballoon model="virtio"/></devices></domain>`
	x, d, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	if x.Name != "VM & test" || d.MemoryKiB != 2097152 || d.MaxMemoryKiB != 4194304 || d.VCPUs != 2 || !d.Disks[0].Backing {
		t.Fatalf("wrong parsed state %+v", d)
	}
	if !sameCPUSet("0-3,7", "0,1,2,3,7") {
		t.Fatal("equivalent CPU sets rejected")
	}
	if sameCPUSet("0-3", "0-2") {
		t.Fatal("different CPU sets accepted")
	}
}
func TestAdapterSourcesStayWithTheirMAC(t *testing.T) {
	raw := `<domain><name>source-test</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><devices><interface type="direct"><mac address="52:54:00:00:00:01"/><source dev="eth3"/></interface><interface type="network"><mac address="52:54:00:00:00:02"/><source network="lab"/></interface></devices></domain>`
	_, d, err := Parse(raw)
	if err != nil || len(d.NICs) != 2 {
		t.Fatalf("unexpected adapter inventory: %v, %v", d.NICs, err)
	}
	if d.NICs[0].HostDevice != "eth3" || d.NICs[0].Network != "" || d.NICs[1].Network != "lab" || d.NICs[1].HostDevice != "" {
		t.Fatalf("incorrect network sources: %+v", d.NICs)
	}
}
func TestRejectEntities(t *testing.T) {
	if _, _, e := Parse(`<!DOCTYPE domain [<!ENTITY x SYSTEM "file:///etc/passwd">]><domain/>`); e == nil {
		t.Fatal("DOCTYPE accepted")
	}
}

type inventoryRunner struct {
	autostart  string
	state      string
	resizeHelp string
	helpCalls  int
}

func (r *inventoryRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	if name != "virsh" || len(args) < 4 {
		return nil, fmt.Errorf("unexpected command")
	}
	switch args[3] {
	case "--readonly":
		if strings.Join(args[4:], " ") == "list --all --autostart --uuid" {
			return []byte(r.autostart), nil
		}
	case "list":
		return []byte(id), nil
	case "help":
		r.helpCalls++
		return []byte(r.resizeHelp), nil
	case "dumpxml":
		return []byte(`<domain><name>Fixture VM</name><uuid>` + id + `</uuid><memory unit="KiB">1048576</memory><vcpu>1</vcpu><devices><disk type="file" device="disk"><driver type="raw"/><source file="/mnt/test/disk.raw"/><target dev="vda"/></disk></devices></domain>`), nil
	case "domstate":
		if r.state != "" {
			return []byte(r.state), nil
		}
		return []byte("running"), nil
	case "domblkinfo":
		return []byte("Capacity: 4096"), nil
	}
	return nil, fmt.Errorf("unexpected command")
}
func TestInventoryReflectsNativeResizeCompatibility(t *testing.T) {
	help, err := os.ReadFile("../../tests/fixtures/unraid-7.3.4/blockresize-help.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, supported := range []bool{false, true} {
		runner := &inventoryRunner{resizeHelp: string(help)}
		if supported {
			runner.resizeHelp += "\n    --extend disallow shrinking\n"
		}
		client := &Client{Runner: runner}
		inventory, err := client.List(context.Background())
		if err != nil || len(inventory) != 1 {
			t.Fatal("inventory failed", err)
		}
		capability := inventory[0].Capabilities["disk.grow"]
		if capability.Available != supported {
			t.Fatal("inventory offered an unsupported resize")
		}
		if !supported && (len(capability.Modes) != 0 || !strings.Contains(capability.Reason, "--extend")) {
			t.Fatal("missing actionable compatibility reason")
		}
		if runner.helpCalls != 1 {
			t.Fatal("host capability should be probed once per inventory")
		}
	}
}

func TestOfflineGrowthCapabilityOnLegacyLibvirt(t *testing.T) {
	for _, state := range []string{"shut off", "running", "paused", "in shutdown"} {
		client := &Client{Runner: &inventoryRunner{state: state}}
		vms, err := client.List(context.Background())
		if err != nil || len(vms) != 1 {
			t.Fatal(state, err)
		}
		cap := vms[0].Capabilities["disk.grow"]
		if cap.Available != (state == "shut off") || (cap.Available && strings.Join(cap.Modes, ",") != "offline") {
			t.Fatal(state, cap)
		}
	}
}

func TestHardwareSummaryUsesHostSourceAddresses(t *testing.T) {
	raw := `<domain xmlns:custom="urn:keep"><name>Hardware fixture</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid>
 <vcpu current="4" cpuset="0-7,^3">8</vcpu><memory unit="MiB">4096</memory>
 <cpu mode="custom"><model fallback="forbid">FixtureCPU</model><topology sockets="2" dies="1" clusters="1" cores="2" threads="2"/></cpu>
 <cputune><vcpupin vcpu="0" cpuset="0,4"/><vcpupin vcpu="1" cpuset="1,5"/><emulatorpin cpuset="2-3"/><iothreadpin iothread="7" cpuset="6-7"/></cputune>
 <metadata><custom:value keep="yes"/></metadata><devices>
 <hostdev mode="subsystem" type="pci" managed="yes"><source><address domain="0x0000" bus="0x03" slot="0x00" function="0x1"/></source><address type="pci" domain="0x0000" bus="0x09" slot="0x00" function="0x0"/></hostdev>
 <hostdev mode="subsystem" type="usb"><source><address bus="2" device="8"/></source></hostdev>
 <interface type="hostdev" managed="yes"><source><address type="pci" domain="0" bus="4" slot="1" function="0"/></source></interface>
 <hostdev type="pci"><source><address bus="0x03" slot="0x20"/></source></hostdev>
 </devices></domain>`
	_, d, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if d.CPUMode != "custom" || d.CPUModel != "FixtureCPU" || d.Topology == nil || d.Topology.Sockets != 2 || d.Topology.Cores != 2 || d.Topology.Threads != 2 || d.CPUSet != "0-7,^3" {
		t.Fatalf("CPU data lost: %+v", d)
	}
	if len(d.VCPUPins) != 2 || d.VCPUPins[1].CPUSet != "1,5" || d.EmulatorPin != "2-3" || len(d.IOThreadPins) != 1 || d.IOThreadPins[0].ID != 7 {
		t.Fatal("pinning lost", d)
	}
	if len(d.PCIDevices) != 3 {
		t.Fatal("USB treated as PCI or PCI lost", d.PCIDevices)
	}
	addresses := map[string]bool{}
	for _, device := range d.PCIDevices {
		addresses[device.Address] = true
	}
	if !addresses["0000:03:00.1"] || !addresses["0000:04:01.0"] || !addresses[""] || addresses["0000:09:00.0"] {
		t.Fatal("source, guest or invalid addresses confused", d.PCIDevices)
	}
	for _, device := range d.PCIDevices {
		if device.Address != "" && !device.Managed {
			t.Fatal("managed flag lost")
		}
	}
}
func TestPCISourceAddressValidation(t *testing.T) {
	for _, a := range []XMLPCIAddress{{Bus: "256", Slot: "0"}, {Bus: "0", Slot: "32"}, {Bus: "0", Slot: "0", Function: "8"}, {Domain: "65536", Bus: "0", Slot: "0"}, {Bus: "", Slot: "0"}} {
		if pciAddress(a) != "" {
			t.Fatal("invalid address accepted", a)
		}
	}
	if got := pciAddress(XMLPCIAddress{Bus: "16", Slot: "1"}); got != "0000:10:01.0" {
		t.Fatal(got)
	}
}

func TestNativeAutostartOwnershipInInventory(t *testing.T) {
	const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	for _, tt := range []struct {
		raw       string
		known, on bool
	}{{id, true, true}, {"", true, false}, {"unreadable output", false, false}} {
		v, err := (&Client{Runner: &inventoryRunner{autostart: tt.raw}}).List(context.Background())
		if err != nil || len(v) != 1 {
			t.Fatal(v, err)
		}
		state := v[0].NativeAutostart
		if (state != nil) != tt.known || state != nil && *state != tt.on {
			t.Fatalf("wrong autostart observation for %q", tt.raw)
		}
	}
}
