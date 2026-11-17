// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

const ovfFixture = `<Envelope xmlns="http://schemas.dmtf.org/ovf/envelope/1" xmlns:ovf="http://schemas.dmtf.org/ovf/envelope/1" xmlns:rasd="http://schemas.dmtf.org/wbem/wscim/1/cim-schema/2/CIM_ResourceAllocationSettingData"><References><File ovf:id="f" ovf:href="image.vmdk"/></References><DiskSection><Info>Disks</Info><Disk ovf:diskId="d" ovf:fileRef="f"/></DiskSection><NetworkSection><Network ovf:name="LAN"/></NetworkSection><VirtualSystem ovf:id="guest"><VirtualHardwareSection><Item><rasd:ResourceType>3</rasd:ResourceType><rasd:VirtualQuantity>2</rasd:VirtualQuantity></Item><Item><rasd:ResourceType>4</rasd:ResourceType><rasd:VirtualQuantity>256</rasd:VirtualQuantity><rasd:AllocationUnits>byte * 2^20</rasd:AllocationUnits></Item><Item><rasd:ResourceType>17</rasd:ResourceType><rasd:HostResource>ovf:/disk/d</rasd:HostResource></Item><Item><rasd:ResourceType>10</rasd:ResourceType><rasd:Connection>LAN</rasd:Connection></Item><Item ovf:required="false"><rasd:ResourceType>35</rasd:ResourceType></Item></VirtualHardwareSection></VirtualSystem></Envelope>`

func TestNativePortableTransfers(t *testing.T) {
	root := os.Getenv("AVM_PORTABLE_RUN")
	if root == "" {
		t.Skip("requires a private transfer fixture")
	}
	if !strings.HasPrefix(root, "/mnt/ssd-pool/advanced-vm-test/transfer-") {
		t.Fatal("unexpected location")
	}
	path := func(n string) string { return filepath.Join(root, n) }
	for _, dir := range []string{"transfer", "instances", "catalogue"} {
		if e := os.Mkdir(path(dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	b := newEmbedded(t)
	v := &virt.Client{Runner: b, CatalogueRoot: path("catalogue")}
	c := &Coordinator{Virt: v, TransferDirectory: func() string { return path("transfer") }, InstanceDirectory: func() string { return path("instances") }, flatten: (virt.ExecRunner{}).Flatten}
	eng, store := verificationEngine(t, c)
	run := func(ch model.Change) model.Plan {
		t.Helper()
		p, e := eng.Preview(ctx, ch)
		if e != nil {
			t.Fatal("review", ch.Format, e)
		}
		j, e := eng.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal("submit", ch.Kind, e)
		}
		done := waitForVerification(t, store, j.ID, 65*time.Second)
		if done.State != "succeeded" {
			t.Fatal("job", ch.Format, done.State, done.Stage, done.Code)
		}
		t.Log(ch.Kind, ch.Format, done.Code)
		return p
	}
	image := path("transfer/image.raw")
	f, e := os.Create(image)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(8 << 20); e != nil {
		t.Fatal(e)
	}
	for _, offset := range []int64{0, 101222, 5000000} {
		if _, e = f.WriteAt([]byte("Unraid logical content marker"), offset); e != nil {
			t.Fatal(e)
		}
	}
	f.Close()
	cmd := func(args ...string) {
		t.Helper()
		if out, e := exec.CommandContext(ctx, "qemu-img", args...).CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	for _, format := range []string{"qcow2", "vmdk", "vhdx"} {
		cmd("convert", "-f", "raw", "-O", format, image, path("transfer/image."+format))
	}
	if e = os.WriteFile(path("transfer/machine.ovf"), []byte(ovfFixture), 0600); e != nil {
		t.Fatal(e)
	}
	vmdk, e := os.ReadFile(path("transfer/image.vmdk"))
	if e != nil {
		t.Fatal(e)
	}
	mf := fmt.Sprintf("SHA256(machine.ovf)= %x\nSHA512(image.vmdk)= %x\n", sha256.Sum256([]byte(ovfFixture)), sha512.Sum512(vmdk))
	if e = os.WriteFile(path("transfer/machine.mf"), []byte(mf), 0600); e != nil {
		t.Fatal(e)
	}
	var source string
	for _, format := range []string{"raw", "qcow2", "vmdk", "vhdx", "ovf"} {
		name := "image." + format
		if format == "ovf" {
			name = "machine.ovf"
		}
		p := run(model.Change{Kind: "vm.import", Mode: "offline", Format: format, Value: "Imported " + format, Target: name})
		id := p.Before["newVM"]
		t.Cleanup(func() { _, _ = b.command("undefine", id) })
		vm, e := v.VM(ctx, id)
		if e != nil || vm.State != "shut off" || len(vm.Saved.Disks) != 1 || len(vm.Saved.NICs) != 0 {
			t.Fatal("VM mismatch", e)
		}
		cmd("compare", "-f", "raw", "-F", "raw", image, vm.Saved.Disks[0].Source)
		if format == "ovf" && (vm.Saved.VCPUs != 2 || vm.Saved.MemoryKiB != 256*1024 || !strings.Contains(p.Before["notes"], "35")) {
			t.Fatal("OVF mapping or review mismatch")
		}
		source = id
	}
	export := run(model.Change{Kind: "vm.export", Mode: "stopped-full", VMID: source})
	ch := model.Change{Kind: "vm.import", Mode: "offline", Format: "avm", Value: "Portable round trip", Target: "set-" + export.ID}
	p := run(ch)
	id := p.Before["newVM"]
	t.Cleanup(func() { _, _ = b.command("undefine", id) })
	vm, e := v.VM(ctx, id)
	if e != nil || vm.UUID == source || vm.State != "shut off" {
		t.Fatal("round trip identity", e)
	}
	cmd("compare", "-f", "raw", "-F", "raw", image, vm.Saved.Disks[0].Source)
	ch.Value = "Damaged export"
	p, e = c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	disk := path("transfer/set-" + export.ID + "/disk-00.raw")
	w, e := os.OpenFile(disk, os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, e = w.WriteAt([]byte("x"), 17)
	w.Close()
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil }); e == nil {
		t.Fatal("corrupt export accepted")
	}
	if e = c.available(ctx, p.Before["newVM"], ch.Value); e != nil {
		t.Fatal("corruption defined a VM", e)
	}
	cmd("create", "-f", "qcow2", "-F", "raw", "-b", image, path("transfer/external.qcow2"))
	for _, name := range []string{"external.qcow2", "../image.raw", "archive.ova"} {
		_, e = c.Preview(ctx, model.Change{Kind: "vm.import", Mode: "offline", Format: inputFormat(name), Target: name, Value: "Invalid source"})
		if e == nil {
			t.Fatal("invalid import allowed", name)
		}
	}
	ch = model.Change{Kind: "vm.import", Mode: "offline", Format: "ovf", Target: "machine.ovf", Value: "Damaged manifest"}
	bad := strings.Replace(mf, fmt.Sprintf("%x", sha512.Sum512(vmdk)), strings.Repeat("0", 128), 1)
	if e = os.WriteFile(path("transfer/machine.mf"), []byte(bad), 0600); e != nil {
		t.Fatal(e)
	}
	p, e = c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil }); e == nil || !strings.Contains(e.Error(), "checksum mismatch") {
		t.Fatal("invalid manifest accepted", e)
	}
	if e = c.available(ctx, p.Before["newVM"], ch.Value); e != nil {
		t.Fatal(e)
	}
	t.Log("Four image formats, checksummed OVF, portable round trip and refusal tests passed")
}

// The only system-driver calls in this case come from the read-only preview.
// Data and destinations are restricted to the exclusive SSD test fixture.
func TestNativeSystemImportPreview(t *testing.T) {
	root := os.Getenv("AVM_PORTABLE_RUN")
	if root == "" {
		t.Skip("native transfer fixture required")
	}
	if !strings.HasPrefix(root, "/mnt/ssd-pool/advanced-vm-test/transfer-") {
		t.Fatal("unexpected fixture location")
	}
	src, dst := filepath.Join(root, "transfer"), filepath.Join(root, "instances")
	for _, d := range []string{src, dst} {
		if e := os.Mkdir(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(src, "fixture.raw"), make([]byte, 4096), 0600); e != nil {
		t.Fatal(e)
	}
	c := Coordinator{TransferDirectory: func() string { return src }, InstanceDirectory: func() string { return dst }, Virt: &virt.Client{Runner: virt.ExecRunner{}}}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	p, e := c.Preview(ctx, model.Change{Kind: "vm.import", Mode: "offline", Format: "raw", Target: "fixture.raw", Value: "AVM preview " + model.ID()[:8]})
	if e != nil {
		t.Fatal(e)
	}
	if p.Before["newVM"] == "" {
		t.Fatal("missing preview identity")
	}
	t.Log("System-driver review resolved a new isolated VM without submission")
}
