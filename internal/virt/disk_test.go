// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

const primaryDisk = `<disk type="file" device="disk"><driver type="raw"/><source file="/mnt/pool/main.img"/><target dev="vda" bus="virtio"/><address type="pci" bus="0" slot="4"/></disk>`

func diskRequest() model.Change {
	return model.Change{VMID: tuningID, Kind: "disk.attach", Mode: "both", Target: "vdb", Value: "/mnt/pool/data & test.img", Format: "raw", Extra: "0000:00:03.0"}
}

type diskRunner struct {
	*networkRunner
	delayed int
}

func (r *diskRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if r.delayed > 0 && strings.Contains(strings.Join(args, " "), "dumpxml") && !strings.Contains(strings.Join(args, " "), "--inactive") {
		r.delayed--
		if r.delayed == 0 {
			r.guests[tuningID].active = removeTestDisk(r.guests[tuningID].active)
		}
	}
	return r.networkRunner.Run(ctx, name, args...)
}
func removeTestDisk(raw string) string {
	devices, _ := domainDevices(raw)
	for _, x := range devices {
		if x.node.XMLName.Local == "disk" && x.node.Target.Dev == "vdb" {
			return strings.Replace(raw, x.data, "", 1)
		}
	}
	return raw
}
func (r *diskRunner) RunInput(ctx context.Context, name string, data []byte, args ...string) ([]byte, error) {
	if args[3] == "attach-device" {
		return r.networkRunner.RunInput(ctx, name, data, args...)
	}
	r.inputs = append(r.inputs, string(data))
	r.commands = append(r.commands, args)
	if !r.refuse && r.delayed == 0 {
		g := r.guests[args[4]]
		if args[6] == "--live" {
			for _, candidate := range r.guests {
				if candidate.id == args[4] {
					g = candidate
					break
				}
			}
			if g == nil {
				return nil, errors.New("unknown domain instance")
			}
			g.active = removeTestDisk(g.active)
		} else {
			g.saved = removeTestDisk(g.saved)
		}
	}
	if r.timeoutAfterSubmit {
		return nil, errors.New("timed out")
	}
	return nil, nil
}
func newDiskClient(t *testing.T) (*Client, *diskRunner) {
	c, n := newNetworkClient()
	r := &diskRunner{networkRunner: n}
	c.Runner = r
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	if err := os.WriteFile(c.bootIDPath, []byte(otherVM), 0600); err != nil {
		t.Fatal(err)
	}
	raw := netDomain(tuningID, "pc-i440fx-9.2", pciRoot+primaryDisk)
	r.guests[tuningID].saved = raw
	r.guests[tuningID].active = raw
	c.DiskProbe = func(context.Context, model.Change, bool) (string, error) { return "11:12/mount-one", nil }
	return c, r
}
func TestDiskDeviceCycleAndIdentity(t *testing.T) {
	c, r := newDiskClient(t)
	ctx := context.Background()
	before := r.guests[tuningID].saved
	ch := diskRequest()
	p, err := c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Resources) != 3 || p.Resources[2] != "file:11:12" {
		t.Fatal(p.Resources)
	}
	if c.Apply(ctx, ch, "live") == nil {
		t.Fatal("identity-free disk submission accepted")
	}
	for _, scope := range []string{"live", "config"} {
		if scope == "config" {
			saved := ch
			saved.Mode = "config"
			if _, err = c.Preview(ctx, saved); err != nil {
				t.Fatal(err)
			}
		}
		if err = c.ApplyPlan(ctx, p, scope); err != nil {
			t.Fatal(err)
		}
		if ok, e := c.VerifyPlan(ctx, p, scope); !ok || e != nil {
			t.Fatal(ok, e)
		}
	}
	if len(r.inputs) != 2 || !strings.Contains(r.inputs[0], "&amp;") {
		t.Fatal(r.inputs)
	}
	if _, e := c.Preview(ctx, ch); e == nil {
		t.Fatal("duplicate attachment accepted")
	}
	ch.Kind = "disk.detach"
	p, err = c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"live", "config"} {
		if e := c.ApplyPlan(ctx, p, scope); e != nil {
			t.Fatal(e)
		}
		if ok, e := c.VerifyPlan(ctx, p, scope); !ok || e != nil {
			t.Fatal(ok, e)
		}
	}
	if r.guests[tuningID].saved != before || r.guests[tuningID].active != before {
		t.Fatal("unrelated XML changed")
	}
	c, r = newDiskClient(t)
	ch = diskRequest()
	p, err = c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	c.DiskProbe = func(context.Context, model.Change, bool) (string, error) { return "11:13/mount-two", nil }
	if c.ApplyPlan(ctx, p, "live") == nil || len(r.inputs) != 0 {
		t.Fatal("replaced file was submitted")
	}
	if ok, _ := c.VerifyPlan(ctx, p, "live"); ok {
		t.Fatal("replaced file verified")
	}
}
func TestDiskDelayedUnplugAndRefusal(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		c, r := newDiskClient(t)
		ctx := context.Background()
		ch := diskRequest()
		ch.Mode = "live"
		p, e := c.Preview(ctx, ch)
		if e != nil {
			t.Fatal(e)
		}
		if e = c.ApplyPlan(ctx, p, "live"); e != nil {
			t.Fatal(e)
		}
		ch.Kind = "disk.detach"
		p, e = c.Preview(ctx, ch)
		if e != nil {
			t.Fatal(e)
		}
		r.refuse = refuse
		if e = c.ApplyPlan(ctx, p, "live"); e != nil {
			t.Fatal(e)
		}
		if !refuse { // Reinsert while the guest is still processing its removal request.
			r.guests[tuningID].active = strings.Replace(r.guests[tuningID].active, "</devices>", r.inputs[0]+"</devices>", 1)
			r.delayed = 2
		}
		bounded, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
		ok, e := c.VerifyPlan(bounded, p, "live")
		cancel()
		if refuse && (ok || e == nil) || !refuse && (!ok || e != nil) {
			t.Fatal(refuse, ok, e)
		}
		if len(r.commands) != 2 {
			t.Fatal("verification repeated a mutation")
		}
	}
}
func TestDiskTopologyAndUnsupportedImages(t *testing.T) {
	for _, change := range []func(string) string{
		func(s string) string { return strings.Replace(s, `bus="virtio"`, `bus="sata"`, 1) },
		func(s string) string { return strings.Replace(s, "</disk>", `<boot order="2"/></disk>`, 1) },
		func(s string) string { return strings.Replace(s, "</disk>", `<shareable/></disk>`, 1) },
		func(s string) string { return strings.Replace(s, "</disk>", `<encryption format="luks"/></disk>`, 1) },
		func(s string) string { return strings.Replace(s, "</disk>", `<dataStore type="file"/></disk>`, 1) },
		func(s string) string {
			return strings.Replace(s, "</disk>", `<backingStore type="file"><source file="/mnt/pool/base"/></backingStore></disk>`, 1)
		},
	} {
		secondary := strings.ReplaceAll(strings.ReplaceAll(primaryDisk, "vda", "vdb"), `slot="4"`, `slot="3"`)
		_, d, e := Parse(netDomain(tuningID, "pc", pciRoot+primaryDisk+change(secondary)))
		if e != nil {
			t.Fatal(e)
		}
		if d.Disks[0].Detachable || d.Disks[1].Detachable {
			t.Fatal("unsupported disk enabled")
		}
	}
	for _, raw := range []string{`{}`, `{"format":"vmdk","virtual-size":4096}`, `{"format":"raw","virtual-size":4096,"encrypted":true}`, `{"format":"raw","virtual-size":4096,"backing-filename":"base"}`, `{"format":"raw","virtual-size":4096,"snapshots":[{}]}`, `{"format":"raw","virtual-size":4096,"dirty-flag":true}`, `{"format":"qcow2","virtual-size":4096,"format-specific":{"type":"qcow2","data":{"data-file":"secret"}}}`} {
		if validateImageInfo([]byte(raw), "raw") == nil {
			t.Fatal(raw)
		}
	}
	for _, format := range []string{"raw", "qcow2"} {
		raw := `{"format":"` + format + `","virtual-size":4096,"format-specific":{"type":"` + format + `","data":{"corrupt":false}}}`
		if e := validateImageInfo([]byte(raw), format); e != nil {
			t.Fatal(e)
		}
	}
}
func TestNativeEmptyAndUnsupportedCatalogues(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "vm")
	os.Mkdir(dir, 0700)
	path := filepath.Join(dir, "snapshots.db")
	for _, raw := range []string{"{}", "[]", "null"} {
		os.WriteFile(path, []byte(raw), 0600)
		if _, _, e := readNativeCatalogues(root); e != nil {
			t.Fatal(e)
		}
	}
	for _, raw := range []string{"", `{"old":{"unknown":"fields"}}`, `[{}]`, `"unknown"`} {
		os.WriteFile(path, []byte(raw), 0600)
		if _, _, e := readNativeCatalogues(root); e == nil {
			t.Fatal("unsafe catalogue accepted", raw)
		}
	}
	os.Remove(path)
	os.Symlink(filepath.Join(root, "elsewhere"), path)
	if _, _, e := readNativeCatalogues(root); e == nil {
		t.Fatal("catalogue symlink accepted")
	}
}

func TestDiskLiveInstanceChangeNeverVerifiesNewGuest(t *testing.T) {
	for _, afterSubmit := range []bool{false, true} {
		c, r := newDiskClient(t)
		ctx := context.Background()
		p, err := c.Preview(ctx, diskRequest())
		if err != nil {
			t.Fatal(err)
		}
		if afterSubmit {
			if err = c.ApplyPlan(ctx, p, "live"); err != nil {
				t.Fatal(err)
			}
		}
		r.guests[tuningID].id = "99"
		if afterSubmit {
			if ok, e := c.VerifyPlan(ctx, p, "live"); ok || e == nil {
				t.Fatal("new QEMU instance accepted old live result")
			}
		} else {
			if c.ApplyPlan(ctx, p, "live") == nil || len(r.inputs) != 0 {
				t.Fatal("submitted against restarted guest")
			}
		}
	}
}
func TestQCOW2SpecialMetadataIsRejected(t *testing.T) {
	for _, data := range []string{`{"data-file":"/mnt/pool/external"}`, `{"encrypt":{}}`, `{"bitmaps":[]}`, `{"corrupt":true}`, `{"corrupt":null}`} {
		raw := `{"format":"qcow2","virtual-size":4096,"format-specific":{"type":"qcow2","data":` + data + `}}`
		if validateImageInfo([]byte(raw), "qcow2") == nil {
			t.Fatal("unsupported QCOW2 metadata accepted", data)
		}
	}
}

func TestDiskRemovalUsesExplicitBootOrderAfterLibvirtReordering(t *testing.T) {
	secondary := `<disk type="file" device="disk"><driver type="raw"/><source file="/mnt/pool/extra.raw"/><target dev="vdb" bus="virtio"/><address type="pci" bus="0" slot="6"/></disk>`
	for _, explicit := range []bool{false, true} {
		primary := strings.Replace(primaryDisk, `dev="vda"`, `dev="hdc"`, 1)
		if explicit {
			primary = strings.Replace(primary, `</disk>`, `<boot order="1"/></disk>`, 1)
		}
		_, d, err := Parse(netDomain(tuningID, "pc-i440fx-9.2", pciRoot+secondary+primary))
		if err != nil {
			t.Fatal(err)
		}
		if d.Disks[0].Detachable != explicit {
			t.Fatal("reordered secondary eligibility", explicit, d.Disks[0])
		}
		if d.Disks[1].Detachable {
			t.Fatal("boot disk admitted")
		}
	}
}

func TestDiskRemovalFingerprintsAndHostBoot(t *testing.T) {
	for _, drift := range []string{"xml", "host-boot"} {
		c, r := newDiskClient(t)
		ctx := context.Background()
		ch := diskRequest()
		p, err := c.Preview(ctx, ch)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.ApplyPlan(ctx, p, "live"); err != nil {
			t.Fatal(err)
		}
		ch.Kind, ch.Mode = "disk.detach", "live"
		p, err = c.Preview(ctx, ch)
		if err != nil {
			t.Fatal(err)
		}
		switch drift {
		case "xml":
			g := r.guests[ch.VMID]
			g.active = strings.Replace(g.active, `cache="none"`, `cache="writethrough"`, 1)
		case "host-boot":
			if err := os.WriteFile(c.bootIDPath, []byte(tuningID), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.ApplyPlan(ctx, p, "live"); err == nil || len(r.inputs) != 1 {
			t.Fatalf("submitted after %s drift: %v", drift, err)
		}
	}
}

func TestFixedQ35DiskSlotScopes(t *testing.T) {
	const slot = "0000:00:05.0"
	secondary := strings.NewReplacer("vda", "vdb", "main.img", "second.img", `slot="4"`, `slot="5"`).Replace(primaryDisk)
	for _, child := range []string{"", secondary} {
		raw := netDomain(tuningID, "q35", `<controller type="pci" index="0" model="pcie-root"/>`+primaryDisk+child)
		_, active, err := parseDefinition(raw, true)
		if err != nil {
			t.Fatal(err)
		}
		_, saved, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		cap := Capabilities(model.VM{State: "running", Active: &active, Saved: saved})
		if child == "" {
			if !slices.Contains(saved.DiskSlots, slot) || slices.Contains(active.DiskSlots, slot) || slices.Contains(saved.DiskHotplugSlots, slot) || !slices.Equal(cap["disk.attach"].Modes, []string{"config"}) {
				t.Fatal(cap["disk.attach"])
			}
		} else if !saved.Disks[1].Detachable || saved.Disks[1].HotplugSlot || active.Disks[1].Detachable || !slices.Equal(cap["disk.detach"].Modes, []string{"config"}) {
			t.Fatal(saved.Disks[1], active.Disks[1])
		}
	}
}

func TestDiskReviewDuringBalloonConvergence(t *testing.T) {
	c, r := newDiskClient(t)
	ch := diskRequest()
	vm := r.guests[tuningID]
	vm.saved = strings.Replace(vm.saved, "<vcpu>", "<currentMemory unit='KiB'>524288</currentMemory><vcpu>", 1)
	vm.saved = strings.Replace(vm.saved, "</devices>", "<memballoon model='virtio'/></devices>", 1)
	vm.active = vm.saved
	read := func() model.VM {
		t.Helper()
		v, err := c.VM(context.Background(), tuningID)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := read()
	vm.active = strings.Replace(vm.active, ">524288</currentMemory>", ">520192</currentMemory>", 1)
	next := read()
	if first.DiskDeviceRevision == "" || first.RevisionFor(ch) != next.RevisionFor(ch) || first.Revision == next.Revision {
		t.Fatal("only a disk-device review may survive convergence of the active balloon")
	}
	plan, err := c.Preview(context.Background(), ch)
	if err != nil || plan.Revision != first.RevisionFor(ch) {
		t.Fatalf("disk preview after balloon update: %v", err)
	}
	saved := vm.saved
	vm.saved = strings.Replace(saved, ">524288</currentMemory>", ">500000</currentMemory>", 1)
	if first.RevisionFor(ch) == read().RevisionFor(ch) {
		t.Fatal("saved memory change was ignored")
	}
	vm.saved = saved
	active := vm.active
	vm.active = strings.Replace(vm.active, "/mnt/pool/main.img", "/mnt/pool/other.img", 1)
	if first.RevisionFor(ch) == read().RevisionFor(ch) {
		t.Fatal("live disk change was ignored")
	}
	vm.active = active
	probe := c.DiskProbe
	c.DiskProbe = func(ctx context.Context, ch model.Change, inspect bool) (string, error) {
		if inspect {
			vm.active = strings.Replace(vm.active, ">520192</currentMemory>", ">516096</currentMemory>", 1)
		}
		return probe(ctx, ch, inspect)
	}
	if err := c.ApplyPlan(context.Background(), plan, "live"); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.VerifyPlan(context.Background(), plan, "live"); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestNativeVirtioTargetPreservesBootProtection(t *testing.T) {
	primary := strings.Replace(primaryDisk, `dev="vda"`, `dev="hdc"`, 1)
	primary = strings.Replace(primary, `</disk>`, `<boot order="1"/></disk>`, 1)
	secondary := `<disk type="file" device="disk"><driver type="raw"/><source file="/mnt/pool/data.img"/><target dev="hdd" bus="virtio"/><address type="pci" bus="0" slot="6"/></disk>`
	for _, bus := range []string{"virtio", "ide"} {
		_, d, err := Parse(netDomain(tuningID, "pc-i440fx-9.2", pciRoot+primary+strings.Replace(secondary, `bus="virtio"`, `bus="`+bus+`"`, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if d.Disks[0].Detachable || d.Disks[1].Detachable != (bus == "virtio") {
			t.Fatal(d.Disks)
		}
		ch := model.Change{Kind: "disk.detach", Target: "hdd", Value: "/mnt/pool/data.img", Format: "raw", Extra: "0000:00:06.0"}
		if (validateDiskDevice(d, ch) == nil) != (bus == "virtio") {
			t.Fatal("native target validation", bus)
		}
	}
}
