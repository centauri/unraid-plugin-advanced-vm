// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

//go:embed testdata/hotplug-guest.sh
var hotGuest string

func TestNativeAdvancedResources(t *testing.T) {
	pool := os.Getenv("AVM_HOTPLUG_FIXTURE")
	if pool == "" {
		t.Skip("requires private Unraid pool fixture")
	}
	if !strings.HasPrefix(pool, "/mnt/ssd-pool/advanced-vm-test/hotplug-") {
		t.Fatal("unexpected fixture")
	}
	entries, e := os.ReadDir(pool)
	if e != nil || len(entries) != 0 {
		t.Fatal("fresh fixture required")
	}
	b := newEmbedded(t)
	build := exec.Command("bash", "-s")
	build.Dir = b.dir
	build.Stdin = strings.NewReader(hotGuest)
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatal("guest build", e, string(out))
	}
	disk := filepath.Join(pool, "original.raw")
	f, e := os.OpenFile(disk, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(32 << 20); e != nil {
		t.Fatal(e)
	}
	f.Close()
	catalog := filepath.Join(pool, "catalogue")
	if e = os.Mkdir(catalog, 0700); e != nil {
		t.Fatal(e)
	}
	v := &virt.Client{Runner: b, CatalogueRoot: catalog}
	coord := &Coordinator{Virt: v}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	uuid := restoreUUID(model.ID())
	qcow := filepath.Join(pool, "second.qcow2")
	if result, e := exec.Command("qemu-img", "create", "-f", "qcow2", qcow, "16M").CombinedOutput(); e != nil {
		t.Fatal(e, string(result))
	}
	raw := fmt.Sprintf("<domain type='kvm'><name>avm-hot-%s</name><uuid>%s</uuid><metadata><fixture xmlns='urn:avm:test'>retain</fixture></metadata><vcpu>1</vcpu><memory unit='MiB'>512</memory><os><type arch='x86_64' machine='q35'>hvm</type><kernel>/boot/bzimage</kernel><initrd>%s/initrd.gz</initrd><cmdline>console=ttyS0 memhp_default_state=online</cmdline></os><features><acpi/><apic/></features><devices><disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='%s'/><target dev='vda' bus='virtio'/></disk><disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='%s'/><target dev='vdb' bus='virtio'/></disk><channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0'/></channel><serial type='pty'/><video><model type='none'/></video></devices></domain>", uuid[:8], uuid, b.dir, disk, qcow)
	if _, e = b.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _, _ = b.command("destroy", uuid); _, _ = b.command("undefine", uuid) })
	engine, journal := verificationEngine(t, coord)
	run := func(ch model.Change) model.Plan {
		t.Helper()
		ch.VMID = uuid
		p, e := engine.Preview(ctx, ch)
		if e != nil {
			t.Fatal(ch.Kind, "review", e)
		}
		job, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal(ch.Kind, e)
		}
		finished := waitForVerification(t, journal, job.ID, 90*time.Second)
		if finished.State != "succeeded" {
			t.Fatal("journal outcome", finished.State, finished.Stage, finished.Message)
		}
		t.Log(finished.Code, finished.Message)
		return p
	}
	if _, e = coord.Preview(ctx, model.Change{VMID: uuid, Kind: "cpu.hotplug", Value: "2", Mode: "live"}); e == nil {
		t.Fatal("unprepared VM accepted")
	}
	run(model.Change{Kind: "resource.prepare", Mode: "config", Value: "3", Extra: "1024"})
	if _, e = b.command("start", uuid); e != nil {
		t.Fatal(e)
	}
	agent := false
	for until := time.Now().Add(70 * time.Second); time.Now().Before(until); {
		if _, e = b.command("qemu-agent-command", uuid, `{"execute":"guest-ping"}`, "--timeout", "2"); e == nil {
			agent = true
			break
		}
		time.Sleep(time.Second)
	}
	if !agent {
		t.Fatal("test guest agent did not respond", e)
	}
	run(model.Change{Kind: "cpu.hotplug", Mode: "both", Value: "2"})
	run(model.Change{Kind: "memory.hotplug", Mode: "both", Value: "256"})
	vm, e := v.VM(ctx, uuid)
	if e != nil || vm.Active == nil || vm.Active.VCPUs != 2 || vm.Saved.VCPUs != 2 || vm.Saved.MaxMemoryKiB != 768*1024 || !strings.Contains(vm.SavedXML, "urn:avm:test") {
		t.Fatal("saved or live resources mismatch", e)
	}
	store := filepath.Join(pool, "storage")
	if e = os.Mkdir(store, 0700); e != nil {
		t.Fatal(e)
	}
	destination := store
	cross := os.Getenv("AVM_CROSS_POOL_FIXTURE")
	if cross != "" {
		if filepath.Dir(cross) != "/mnt/data-pool/advanced-vm-test" || filepath.Base(cross) != filepath.Base(pool) {
			t.Fatal("unexpected second pool fixture")
		}
		a, e := os.Stat(store)
		if e != nil {
			t.Fatal(e)
		}
		b, e := os.Lstat(cross)
		if e != nil || !b.IsDir() || b.Mode().Perm() != 0700 || a.Sys().(*syscall.Stat_t).Dev == b.Sys().(*syscall.Stat_t).Dev {
			t.Fatal("fixture must use a different mounted filesystem", e)
		}
		entries, e := os.ReadDir(cross)
		if e != nil || len(entries) != 0 {
			t.Fatal("empty destination required")
		}
		destination = cross
	}
	want := func(target string) model.Change {
		return model.Change{VMID: uuid, Kind: "disk.relocate", Mode: "both", Target: target, Value: destination}
	}
	crash := func(target, at string) model.Plan {
		t.Helper()
		p, e := coord.Preview(ctx, want(target))
		if e != nil {
			t.Fatal("failure test preflight", target, e)
		}
		inject := errors.New("simulated lost coordinator")
		_, _, e = coord.RunWorkflow(ctx, model.Job{Plan: p}, func(stage string) error {
			if stage == at {
				return inject
			}
			return nil
		})
		if !errors.Is(e, inject) {
			t.Fatal("did not reach requested interruption", at, e)
		}
		report, e := coord.InspectWorkflow(ctx, model.Job{Plan: p, Stage: at})
		if e != nil {
			t.Fatal("interruption inspection", e)
		}
		t.Log("inspected", at, report["canResolve"])
		if at == "move_pivot" && report["canResolve"] != false {
			t.Fatal("unresolved mirror was cleared")
		}
		return p
	}
	interrupted := crash("vda", "move_pivot")
	job := model.Job{Plan: interrupted}
	obs, e := coord.InspectWorkflow(ctx, job)
	if e != nil || obs["moveAction"] != "cancel_mirror" {
		t.Fatal("missing cancel recovery", e)
	}
	if e = coord.ReconcileMove(ctx, job, "stale", "cancel_mirror"); e == nil {
		t.Fatal("accepted stale recovery")
	}
	if e = coord.ReconcileMove(ctx, job, obs["revision"].(string), "cancel_mirror"); e != nil {
		t.Fatal(e)
	}
	moved := run(want("vda"))
	counter := func(path string) int {
		t.Helper()
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		data := make([]byte, 33)
		_, e = f.ReadAt(data, 128*512)
		if e != nil {
			t.Fatal(e)
		}
		trace := strings.Split(string(data), "\n")[0]
		n, e := strconv.Atoi(strings.TrimPrefix(trace, "avm-guest-write-"))
		if e != nil {
			t.Fatal("missing guest write", e)
		}
		return n
	}
	origin := counter(disk)
	dest := moved.Before["destination"]
	first := counter(dest)
	time.Sleep(time.Second)
	if counter(dest) <= first || counter(disk) != origin {
		t.Fatal("writes did not follow the pivot")
	}

	if cross != "" {
		destination = store
		back := run(want("vda"))
		if back.Before["source"] != dest || !strings.HasPrefix(back.Before["destination"], store+"/") {
			t.Fatal("return trip mapping mismatch")
		}
		parked := counter(dest)
		dest = back.Before["destination"]
		current := counter(dest)
		time.Sleep(time.Second)
		if counter(dest) <= current || counter(back.Before["source"]) != parked || counter(disk) != origin {
			t.Fatal("guest writes did not follow the return pivot")
		}
		t.Log("CROSS_POOL_VERIFIED SSD to data and back to SSD; writes followed both pivots")
	}
	prior, e := v.VM(ctx, uuid)
	if e != nil {
		t.Fatal(e)
	}
	p := crash("vdb", "move_persist")
	state, e := v.MoveState(ctx, uuid, "vdb")
	if e != nil || state.Live != p.Before["destination"] {
		t.Fatal("post-pivot live mapping", e)
	}
	// Exercise the libvirt variant that pivots live storage before updating inactive XML.
	if state.Saved == state.Live {
		if _, e = b.RunInput(ctx, "virsh", []byte(prior.SavedXML), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
			t.Fatal(e)
		}
	}
	repair := model.Job{Plan: p, Stage: "move_persist"}
	report, e := coord.InspectWorkflow(ctx, repair)
	if e != nil || report["moveAction"] != "save_pivot" || report["canResolve"] != false {
		t.Fatal("divergent paths require reviewed recovery", e)
	}
	if e = coord.ReconcileMove(ctx, repair, report["revision"].(string), "save_pivot"); e != nil {
		t.Fatal(e)
	}
	inspect, e := coord.InspectWorkflow(ctx, model.Job{Plan: p, Stage: "move_persist"})
	if e != nil || inspect["canResolve"] != true {
		t.Fatal("reconciliation", e)
	}
	if _, e = b.command("destroy", uuid); e != nil {
		t.Fatal(e)
	} // private disposable guest
	if _, e = b.command("start", uuid); e != nil {
		t.Fatal(e)
	}
	for until := time.Now().Add(60 * time.Second); ; {
		if _, e = b.command("qemu-agent-command", uuid, `{"execute":"guest-ping"}`, "--timeout", "2"); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal(e)
		}
		time.Sleep(time.Second)
	}
	restarted, e := v.VM(ctx, uuid)
	if e != nil || restarted.Active == nil || restarted.Active.VCPUs != 2 || restarted.Active.MaxMemoryKiB != 768*1024 || restarted.Active.Disks[0].Source != dest || restarted.Active.Disks[1].Source != p.Before["destination"] {
		t.Fatal("restart did not use verified resources and disks", e)
	}
	run(model.Change{Kind: "cpu.hotplug", Mode: "live", Value: "3"})
	run(model.Change{Kind: "memory.hotplug", Mode: "live", Value: "128"})
	only, e := v.VM(ctx, uuid)
	if e != nil || only.Active == nil || only.Active.VCPUs != 3 || only.Active.MaxMemoryKiB != 896*1024 || only.Saved.VCPUs != 2 || only.Saved.MaxMemoryKiB != 768*1024 {
		t.Fatal("live-only scope changed saved resources", e)
	}
	t.Log("Guest writes followed the RAW pivot. QCOW2 pivot interruption reconciled. Both restart paths and retained source files verified.")

}
