// SPDX-License-Identifier: GPL-2.0-only
package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unraid-advanced-vm/internal/jobs"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

// This opt-in test permits only adding/removing its new, link-down bridge NIC
// in the saved definition of one explicitly designated, stopped VM. It cannot
// start guests, alter existing adapters, execute live operations or define XML.
type nativeNetworkRunner struct {
	id, mac, bridge, slot string
	store                 *journal.Store
	mu                    sync.Mutex
	writes                int
}

func (r *nativeNetworkRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" || len(args) < 5 || args[0] != "--connect" || args[1] != "qemu:///system" || args[2] != "--quiet" {
		return nil, errors.New("unexpected native read connection")
	}
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	valid := false
	switch a[0] {
	case "list":
		valid = len(a) == 3 && a[1] == "--all" && a[2] == "--uuid"
	case "dumpxml":
		valid = (len(a) == 2 || len(a) == 3 && a[2] == "--inactive") && virt.ValidUUID(a[1])
	case "domstate", "domid", "dominfo":
		valid = len(a) == 2 && virt.ValidUUID(a[1])
	}
	if !valid {
		return nil, errors.New("native network read guard rejected command")
	}
	return (virt.ExecRunner{}).Run(ctx, name, append([]string{"--connect", "qemu:///system", "--quiet", "--readonly"}, a...)...)
}
func (r *nativeNetworkRunner) RunInput(ctx context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name != "virsh" || len(args) != 7 || args[0] != "--connect" || args[1] != "qemu:///system" || args[2] != "--quiet" || args[4] != r.id || args[5] != "/dev/stdin" || args[6] != "--config" {
		return nil, errors.New("native network write guard rejected scope")
	}
	kind := ""
	if args[3] == "attach-device" && r.writes == 0 {
		kind = "nic.attach"
	} else if args[3] == "detach-device" && r.writes == 1 {
		kind = "nic.detach"
	} else {
		return nil, errors.New("native network test allows exactly one attach and one detach")
	}
	_, d, err := virt.Parse("<domain><uuid>" + r.id + "</uuid><devices>" + string(raw) + "</devices></domain>")
	if err != nil || len(d.NICs) != 1 {
		return nil, errors.New("invalid device fragment")
	}
	n := d.NICs[0]
	if n.MAC != r.mac || n.Type != "bridge" || n.Bridge != r.bridge || (n.Model != "virtio" && n.Model != "virtio-net") || n.Link != "down" || n.Address != r.slot {
		return nil, errors.New("device fragment differs from designated test adapter")
	}
	state, err := r.Run(ctx, "virsh", "--connect", "qemu:///system", "--quiet", "domstate", r.id)
	if err != nil || strings.TrimSpace(string(state)) != "shut off" {
		return nil, errors.New("designated VM is no longer stopped")
	}
	recorded, err := r.store.List()
	if err != nil {
		return nil, err
	}
	intent := false
	for _, j := range recorded {
		if j.State == "running" && j.Stage == "submit_config" && j.Plan.Change.VMID == r.id && j.Plan.Change.Target == r.mac && j.Plan.Change.Kind == kind {
			intent = true
		}
	}
	if !intent {
		return nil, errors.New("durable operation intent is missing")
	}
	r.writes++
	return (virt.ExecRunner{}).RunInput(ctx, name, raw, args...)
}
func TestNativeNetworkConfigCycle(t *testing.T) {
	if os.Getenv("AVM_TEST_NIC_CONFIG") != "1" {
		t.Skip("explicit disposable-VM network test not requested")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("native test requires Linux")
	}
	id := os.Getenv("AVM_TEST_VM_UUID")
	mac := os.Getenv("AVM_TEST_NIC_MAC")
	pool := os.Getenv("AVM_TEST_STATE_DIRECTORY")
	bridge := os.Getenv("AVM_TEST_BRIDGE")
	if !virt.ValidUUID(id) || mac == "" || bridge == "" || pool == "" {
		t.Fatal("explicit VM, new MAC, bridge and private state directory required")
	}
	guard, err := storage.Open(pool)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(pool)
	if err != nil || len(entries) != 0 {
		t.Fatal("test requires a fresh empty pool directory")
	}
	dir, err := guard.Pin()
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	store, err := journal.Open(filepath.Join(fmt.Sprintf("/proc/self/fd/%d", dir.Fd()), "operations.sqlite"), guard.Check)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r := &nativeNetworkRunner{id: id, mac: mac, bridge: bridge, store: store}
	c := &virt.Client{Runner: r}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	before, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.State != "shut off" || before.Active != nil || len(before.Saved.NICSlots) == 0 {
		t.Fatal("designated VM must be stopped with a free supported PCI slot")
	}
	r.slot = before.Saved.NICSlots[0]
	engine := jobs.New(store, c)
	if err = engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer engine.Stop()
	ch := model.Change{VMID: id, Kind: "nic.attach", Mode: "config", Target: mac, Value: bridge, Extra: r.slot}
	for _, kind := range []string{"nic.attach", "nic.detach"} {
		ch.Kind = kind
		p, err := engine.Preview(ctx, ch)
		if err != nil {
			t.Fatal(kind, err)
		}
		j, err := engine.Submit(ctx, p.ID, p.ID)
		if err != nil {
			t.Fatal(kind, err)
		}
		duplicate, err := engine.Submit(ctx, p.ID, p.ID)
		if err != nil || duplicate.ID != j.ID {
			t.Fatal("idempotent submission failed", err)
		}
		for {
			j, err = store.Get(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if j.State != "queued" && j.State != "running" && j.State != "verifying" {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("native job deadline reached. Inspect retained operation journal.")
			case <-time.After(100 * time.Millisecond):
			}
		}
		if j.State != "succeeded" || !j.SavedVerified || j.LiveVerified {
			t.Fatalf("%s: %s %s. Retain journal and inspect observed state.", kind, j.State, j.Code)
		}
		t.Log(kind + ": durable intent, deduplicated submission and saved outcome verified")
	}
	after, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != before.State || after.SavedXML != before.SavedXML || after.Active != nil {
		t.Fatal("VM state or unrelated XML changed. Do not restore a stale full definition.")
	}
	recorded, err := store.List()
	if err != nil || len(recorded) != 2 {
		t.Fatal("expected two durable task records", err)
	}
	r.mu.Lock()
	writes := r.writes
	r.mu.Unlock()
	if writes != 2 {
		t.Fatal("unexpected command count")
	}
	t.Log("Two config-only device commands. Original saved XML restored by exact-device removal. VM remained stopped.")
}
