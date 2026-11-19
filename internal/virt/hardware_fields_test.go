// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func hardwareFixture() string {
	raw := netDomain(tuningID, "pc-q35-9.2", `<controller type='pci' index='0' model='pcie-root'/><disk type='file' device='disk'><driver name='qemu' type='raw' cache='writeback' discard='unmap'/><source file='/mnt/pool/private.img'/><target dev='hdc' bus='virtio'/><serial>disk-one</serial><boot order='1'/><address type='pci' domain='0' bus='0' slot='5' function='0'/></disk>`+nicXML(netMAC, "")+`<graphics type='vnc' passwd='do-not-expose' listen='127.0.0.1'/><watchdog model='itco' action='reset'/><input type='tablet' bus='usb'><address type='usb' bus='0' port='1'/></input>`)
	return strings.Replace(raw, "</metadata>", `<vmtemplate xmlns="http://unraid" name="Linux" icon="linux.png" os="linux" webui="http://guest/" custom="retain"/></metadata><cpu mode='host-passthrough'><topology sockets='1' cores='2' threads='1'/><cache mode='passthrough'/></cpu><memoryBacking><nosharepages/></memoryBacking><clock offset='utc'><timer name='rtc' tickpolicy='catchup'/></clock><on_poweroff>destroy</on_poweroff><on_reboot>restart</on_reboot><on_crash>restart</on_crash>`, 1)
}
func TestHardwareFieldEditsPreserveUnknownXML(t *testing.T) {
	raw := hardwareFixture()
	cases := []struct{ group, value string }{
		{"cpu", `{"cores":"1","threads":"2"}`}, {"memory-backing", `{"sharing":"no","source":"memfd","access":"shared"}`}, {"clock", `{"offset":"localtime"}`}, {"timer:rtc", `{"tickpolicy":"delay"}`},
		{"disk:hdc", `{"cache":"none","io":"native","queues":"2","serial":"new-disk"}`}, {"nic:0000:00:03.0", `{"queues":"2","rxfilter":"yes"}`}, {"watchdog", `{"action":"pause"}`}, {"graphics", `{"keymap":"nl","sharing":"force-shared"}`}, {"metadata", `{"icon":"ubuntu.png","webui":"https://guest:8443/"}`}, {"input:tablet", `{"type":"mouse"}`},
	}
	for _, tc := range cases {
		t.Run(tc.group, func(t *testing.T) {
			_, d, e := Parse(raw)
			if e != nil {
				t.Fatal(e)
			}
			ch := model.Change{Kind: "hardware.edit", Target: tc.group, Mode: "config", Value: tc.value}
			out, e := patchHardware(raw, d, ch)
			if e != nil {
				t.Fatal(e)
			}
			_, after, e := Parse(out)
			if e != nil || !hardwareApplied(after, ch) {
				t.Fatal("readback", e, out)
			}
			for _, keep := range []string{`<keep:custom xmlns:keep="urn:keep">unchanged</keep:custom>`, `<cache mode='passthrough'/>`, `passwd="do-not-expose"`, `<source file='/mnt/pool/private.img'/>`, `custom="retain"`} {
				if strings.HasPrefix(keep, "passwd") {
					if !strings.Contains(out, `passwd='do-not-expose'`) && !strings.Contains(out, keep) {
						t.Fatal("secret lost")
					}
				} else if !strings.Contains(out, keep) {
					t.Fatal("unrelated XML lost", keep, out)
				}
			}
			if _, e = patchHardware(out, after, ch); e == nil {
				t.Fatal("no-op accepted")
			}
		})
	}
}
func TestHardwareRejectsInvalidAndCoupledChanges(t *testing.T) {
	raw := hardwareFixture()
	_, d, _ := Parse(raw)
	for _, tc := range []struct{ group, value string }{
		{"cpu", `{"cores":"3"}`}, {"cpu", `{"mode":"custom"}`}, {"disk:hdc", `{"io":"native"}`}, {"disk:hdc", `{"iothread":"7"}`}, {"disk:hdc", `{"cache":"unsafe"}`}, {"disk:hdc", `{"source":"/etc/passwd"}`}, {"clock", `{"offset":"utc","offset":"localtime"}`}, {"clock", `{"offset":"localtime"} {}`}, {"clock", `{"offset":false}`}, {"nic:0000:00:03.0", `{"mac":"ff:ff:ff:ff:ff:ff"}`}, {"metadata", `{"icon":"../../bad.png"}`}, {"graphics", `{"passwd":"secret"}`},
	} {
		if _, e := patchHardware(raw, d, model.Change{Kind: "hardware.edit", Mode: "config", Target: tc.group, Value: tc.value}); e == nil {
			t.Fatal("accepted", tc)
		}
	}
	for _, key := range []string{"disk:hdc", "watchdog", "graphics"} {
		dup := raw
		path := "domain/devices/" + strings.Split(key, ":")[0]
		_, _ = editElements(raw, map[string]elementChange{path: func(s string, _ xml.StartElement) (string, error) {
			dup = strings.Replace(raw, "</devices>", s+"</devices>", 1)
			return s, nil
		}})
		_, d, _ = Parse(dup)
		if _, e := patchHardware(dup, d, model.Change{Kind: "hardware.edit", Mode: "config", Target: key, Value: `{"cache":"none"}`}); e == nil {
			t.Fatal("duplicate accepted")
		}
	}
}
func TestHardwareWorkflowScopeAndDrift(t *testing.T) {
	c, r := newNetworkClient()
	c.DiskTuningProbe = func(string) (string, error) { return "fixture-storage", nil }
	f := &savedFixture{networkRunner: r}
	c.Runner = f
	g := r.guests[tuningID]
	g.saved = hardwareFixture()
	g.active = g.saved
	active := g.active
	ch := model.Change{Kind: "hardware.edit", VMID: tuningID, Mode: "config", Target: "disk:hdc", Value: `{"cache":"none","io":"native"}`}
	p, e := c.ReviewResource(context.Background(), ch, "test")
	if e != nil {
		t.Fatal(e)
	}
	g.saved = strings.Replace(g.saved, "unchanged", "drift", 1)
	if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e == nil || f.writes != 0 {
		t.Fatal("drift overwritten")
	}
	g.saved = hardwareFixture()
	if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
	if g.active != active || f.writes != 1 {
		t.Fatal("unexpected mutation")
	}
	observed, e := c.InspectResource(context.Background(), p)
	if e != nil || observed["outcomes"].(map[string]string)["saved"] != "true" {
		t.Fatal(e, observed)
	}
}

func TestHardwareRejectsCredentialsAndPreservesCompoundLayouts(t *testing.T) {
	raw := hardwareFixture()
	_, d, _ := Parse(raw)
	if _, e := patchHardware(raw, d, model.Change{Kind: "hardware.edit", Mode: "config", Target: "metadata", Value: `{"webui":"https://user:password@guest/"}`}); e == nil {
		t.Fatal("embedded credentials admitted to journal")
	}
	unsafe := strings.Replace(raw, "http://guest/", "https://user:password@guest/", 1)
	_, d, _ = Parse(unsafe)
	for _, g := range d.HardwareEditors {
		for _, f := range g.Fields {
			if strings.Contains(f.Value, "password") {
				t.Fatal("credential exposed")
			}
		}
	}
	raw = strings.Replace(raw, "</devices>", `<controller type="usb" index="0" model="ich9-ehci1"><address type="pci" bus="0" slot="7" function="7"/></controller></devices>`, 1)
	_, d, _ = Parse(raw)
	ch := model.Change{Kind: "hardware.edit", Mode: "config", Target: "usb-controller:0:0000:00:07.7", Value: `{"model":"qemu-xhci"}`}
	if _, e := patchHardware(raw, d, ch); e == nil {
		t.Fatal("companion controller conversion accepted")
	}
	simple := strings.Replace(raw, "ich9-ehci1", "qemu-xhci", 1)
	_, d, _ = Parse(simple)
	ch.Value = `{"model":"nec-xhci"}`
	out, e := patchHardware(simple, d, ch)
	if e != nil {
		t.Fatal(e)
	}
	_, d, _ = Parse(out)
	if !hardwareApplied(d, ch) {
		t.Fatal("USB controller readback failed")
	}
}

func TestDetailedHardwareInventoryIsBounded(t *testing.T) {
	raw := hardwareFixture()
	var fields strings.Builder
	for i := 0; i < 260; i++ {
		fmt.Fprintf(&fields, "<feature name='feature%d' policy='disable'/>", i)
	}
	raw = strings.Replace(raw, "</cpu>", fields.String()+"</cpu>", 1)
	_, d, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	if len(d.HardwareEditors) != 1 || d.HardwareEditors[0].Reason == "" {
		t.Fatal("unbounded editor inventory")
	}
	change := model.Change{Kind: "hardware.edit", Mode: "config", Target: "metadata", Value: `{"webui":"https://guest.example"}`}
	if _, err := patchHardware(raw, d, change); err == nil {
		t.Fatal("editing a section outside the bounded inventory succeeded")
	}
}

func TestSavedIOThreadWorkerBoundsUseResultingDefinition(t *testing.T) {
	raw := strings.Replace(hardwareFixture(), "<devices>", `<iothreads>1</iothreads><iothreadids><iothread id='1' thread_pool_min='1' thread_pool_max='2'/></iothreadids><devices>`, 1)
	_, d, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	ch := model.Change{Kind: "hardware.edit", Target: "iothread:1", Mode: "config", Value: `{"thread-pool-min":"3"}`}
	if _, e := patchHardware(raw, d, ch); e == nil || !strings.Contains(e.Error(), "must not exceed") {
		t.Fatal("accepted minimum above unchanged maximum", e)
	}
	ch.Value = `{"thread-pool-min":"3","thread-pool-max":"4"}`
	out, e := patchHardware(raw, d, ch)
	if e != nil {
		t.Fatal(e)
	}
	_, updated, e := Parse(out)
	if e != nil || !hardwareApplied(updated, ch) {
		t.Fatal("valid paired worker bounds were not preserved", e)
	}
}

// The generic QEMU virtio-net model silently drops driver queues in libvirt.
// Reject the combination before journaling; a deliberate paired model edit is valid.
func TestNICQueueModelMustSurviveLibvirtNormalization(t *testing.T) {
	for _, name := range []string{"virtio-net", "e1000e", "virtio"} {
		raw := strings.Replace(hardwareFixture(), `<model type="virtio"/>`, `<model type="`+name+`"/>`, 1)
		_, d, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		ch := model.Change{Kind: "hardware.edit", Mode: "config", Target: "nic:0000:00:03.0", Value: `{"queues":"2"}`}
		_, err = patchHardware(raw, d, ch)
		if name == "virtio" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "require the virtio adapter model") {
			t.Fatalf("%s: %v", name, err)
		}
		ch.Value = `{"model":"virtio","queues":"2"}`
		out, err := patchHardware(raw, d, ch)
		if err != nil {
			t.Fatal(err)
		}
		_, after, err := Parse(out)
		if err != nil || !hardwareApplied(after, ch) {
			t.Fatal("paired model/queue edit failed", err)
		}
		// A later model change must not silently discard an existing queue setting.
		ch.Value = `{"model":"virtio-net"}`
		if _, err = patchHardware(out, after, ch); err == nil {
			t.Fatal("queue loss accepted")
		}
		ch.Value = `{"model":"virtio-net","queues":""}`
		if _, err = patchHardware(out, after, ch); err != nil {
			t.Fatal("explicit queue removal rejected", err)
		}
	}
}

func TestStoppedPlatformPreparationsPreserveBootIdentity(t *testing.T) {
	raw := strings.Replace(hardwareFixture(), "<type machine=", "<type arch='x86_64' machine=", 1)
	_, d, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	caps := []byte("<domainCapabilities><machine>" + d.Machine + "</machine><os supported='yes'><enum name='firmware'><value>efi</value></enum></os><devices><tpm supported='yes'><enum name='backendVersion'><value>2.0</value></enum><enum name='backendModel'><value>emulator</value></enum><enum name='model'><value>tpm-crb</value></enum></tpm></devices></domainCapabilities>")
	for _, profile := range []string{"uefi", "tpm-crb"} {
		out, err := preparedPlatformXML(raw, profile, caps)
		if err != nil {
			t.Fatal(profile, err)
		}
		x, next, err := Parse(out)
		if err != nil || x.UUID != tuningID || !savedHardwareApplied(next, model.Change{Kind: "platform.prepare", Value: profile}) {
			t.Fatal(profile, err, out)
		}
		if _, err = preparedPlatformXML(out, profile, caps); err == nil {
			t.Fatal("would replace existing state")
		}
	}
	if _, err := preparedPlatformXML(raw, "uefi", nil); err == nil {
		t.Fatal("missing firmware support accepted")
	}
}
func TestNUMALayoutAndPCIGroups(t *testing.T) {
	raw := hardwareFixture()
	_, d, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v := model.VM{SavedXML: raw, Saved: d, State: "shut off"}
	mib := d.MaxMemoryKiB / 1024
	ch := model.Change{Kind: "numa.layout", Mode: "config", Value: fmt.Sprintf(`[{"cpus":"0","memoryMiB":%d},{"cpus":"1","memoryMiB":%d}]`, mib/2, mib/2)}
	out, err := numaXML(v, ch)
	if err != nil {
		t.Fatal(err)
	}
	_, next, err := Parse(out)
	if err != nil || !savedHardwareApplied(next, ch) {
		t.Fatal(err, next.NUMACells)
	}
	v.SavedXML = out
	v.Saved = next
	ch.Value = "[]"
	out, err = numaXML(v, ch)
	if err != nil || out != raw {
		t.Fatal("unrelated XML changed", err, out)
	}
	ch.Value = fmt.Sprintf(`[{"cpus":"0-1,1","memoryMiB":%d}]`, mib)
	if _, err = numaXML(v, ch); err == nil {
		t.Fatal("overlap accepted")
	}
	v.State = "running"
	if _, err = numaXML(v, ch); err == nil {
		t.Fatal("running accepted")
	}
	ids := []string{"0000:01:00.0", "0000:01:00.1"}
	gpu := model.Change{Kind: "pci.group", Value: "attach", Target: strings.Join(ids, ",")}
	out, err = patchGPU(raw, gpu, ids)
	if err != nil {
		t.Fatal(err)
	}
	_, next, err = Parse(out)
	if err != nil || !savedHardwareApplied(next, gpu) {
		t.Fatal(err)
	}
	gpu.Value = "detach"
	out, err = patchGPU(out, gpu, ids)
	if err != nil || out != raw {
		t.Fatal(err, out)
	}
}
