// SPDX-License-Identifier: GPL-2.0-only
package integration

import (
	"context"
	"encoding/json"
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

// Opt-in acceptance: exactly one attach/detach for each fresh RAW/QCOW2
// file, saved configuration only, on the designated stopped disposable VM.
// The runner rejects starts, live writes, full XML replacement and image writes.
type nativeDiskCycleRunner struct {
	id, directory, slot, target string
	images                      map[string]bool
	store                       *journal.Store
	mu                          sync.Mutex
	writes                      int
}

func (r *nativeDiskCycleRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "qemu-img" {
		if len(args) != 3 || args[0] != "info" || args[1] != "--output=json" || !r.images[args[2]] {
			return nil, errors.New("native image read rejected")
		}
		return (virt.ExecRunner{}).Run(ctx, name, args...)
	}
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
	case "snapshot-list":
		valid = len(a) == 3 && virt.ValidUUID(a[1]) && a[2] == "--name"
	case "snapshot-dumpxml":
		valid = len(a) == 3 && virt.ValidUUID(a[1]) && a[2] != "" && !strings.HasPrefix(a[2], "-")
	case "dumpxml":
		valid = (len(a) == 2 || len(a) == 3 && a[2] == "--inactive") && virt.ValidUUID(a[1])
	case "domstate", "domid", "dominfo":
		valid = len(a) == 2 && virt.ValidUUID(a[1])
	}
	if !valid {
		return nil, errors.New("native disk read guard rejected command")
	}
	return (virt.ExecRunner{}).Run(ctx, name, append([]string{"--connect", "qemu:///system", "--quiet", "--readonly"}, a...)...)
}
func (r *nativeDiskCycleRunner) RunInput(ctx context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name != "virsh" || len(args) != 7 || args[0] != "--connect" || args[1] != "qemu:///system" || args[2] != "--quiet" || args[4] != r.id || args[5] != "/dev/stdin" || args[6] != "--config" {
		return nil, errors.New("native disk write guard rejected scope")
	}
	kind := ""
	if args[3] == "attach-device" && r.writes < 4 && r.writes%2 == 0 {
		kind = "disk.attach"
	} else if args[3] == "detach-device" && r.writes < 4 && r.writes%2 == 1 {
		kind = "disk.detach"
	} else {
		return nil, errors.New("native disk test allows exactly two attach/detach pairs")
	}
	_, d, err := virt.Parse("<domain><uuid>" + r.id + "</uuid><devices>" + string(raw) + "</devices></domain>")
	if err != nil || len(d.Disks) != 1 {
		return nil, errors.New("invalid device fragment")
	}
	n := d.Disks[0]
	format := "raw"
	if r.writes >= 2 {
		format = "qcow2"
	}
	source := filepath.Join(r.directory, "test."+format)
	if n.Target != r.target || n.Source != source || n.Format != format || n.Bus != "virtio" || n.ReadOnly || n.Backing || n.Address != r.slot {
		return nil, errors.New("device fragment differs from designated test disk")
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
		if j.State == "running" && j.Stage == "submit_config" && j.Plan.Change.VMID == r.id && j.Plan.Change.Target == r.target && j.Plan.Change.Value == source && j.Plan.Change.Format == format && j.Plan.Change.Kind == kind {
			intent = true
		}
	}
	if !intent {
		return nil, errors.New("durable operation intent is missing")
	}
	r.writes++
	return (virt.ExecRunner{}).RunInput(ctx, name, raw, args...)
}
func TestNativeDiskConfigCycle(t *testing.T) {
	if os.Getenv("AVM_TEST_DISK_CONFIG") != "1" {
		t.Skip("explicit disposable-VM disk test not requested")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("native test requires Linux")
	}
	id := os.Getenv("AVM_TEST_VM_UUID")
	directory := os.Getenv("AVM_TEST_IMAGE_DIRECTORY")
	pool := os.Getenv("AVM_TEST_STATE_DIRECTORY")
	var offline []string
	if json.Unmarshal([]byte(os.Getenv("AVM_TEST_OFFLINE_IMAGES")), &offline) != nil {
		t.Fatal("offline read allowlist required")
	}
	if !virt.ValidUUID(id) || directory == "" || pool == "" {
		t.Fatal("explicit VM, fresh image directory and private state directory required")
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
	r := &nativeDiskCycleRunner{id: id, directory: directory, store: store, images: map[string]bool{}}
	for _, path := range offline {
		r.images[path] = true
	}
	for _, format := range []string{"raw", "qcow2"} {
		r.images[filepath.Join(directory, "test."+format)] = true
	}
	c := &virt.Client{Runner: r}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	before, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.State != "shut off" || before.Active != nil || len(before.Saved.DiskSlots) == 0 || len(before.Saved.DiskTargets) == 0 {
		t.Fatal("designated VM must be stopped with a free supported PCI slot")
	}
	r.slot = before.Saved.DiskSlots[0]
	r.target = before.Saved.DiskTargets[0]
	engine := jobs.New(store, c)
	if err = engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer engine.Stop()
	for _, format := range []string{"raw", "qcow2"} {
		ch := model.Change{VMID: id, Kind: "disk.attach", Mode: "config", Target: r.target, Value: filepath.Join(directory, "test."+format), Format: format, Extra: r.slot}
		for _, kind := range []string{"disk.attach", "disk.detach"} {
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
			t.Log(format + " " + kind + ": durable intent, deduplicated submission and saved outcome verified")
		}
	}
	after, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != before.State || after.SavedXML != before.SavedXML || after.Active != nil {
		t.Fatal("VM state or unrelated XML changed. Do not restore a stale full definition.")
	}
	recorded, err := store.List()
	if err != nil || len(recorded) != 4 {
		t.Fatal("expected four durable task records", err)
	}
	r.mu.Lock()
	writes := r.writes
	r.mu.Unlock()
	if writes != 4 {
		t.Fatal("unexpected command count")
	}
	t.Log("Four config-only device commands. Original saved XML restored by exact-device removal. VM remained stopped.")
}

// Recovery of the first config-only native acceptance attempt, whose attach
// succeeded before the older positional boot-disk rule refused detach preview.
// This is a new reviewed detach, never replay of the earlier attach.
func TestNativeDiskConfigRecovery(t *testing.T) {
	if os.Getenv("AVM_TEST_DISK_RECOVER") != "1" {
		t.Skip("explicit native test cleanup not requested")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("Linux required")
	}
	id := os.Getenv("AVM_TEST_VM_UUID")
	pool := os.Getenv("AVM_TEST_STATE_DIRECTORY")
	directory := os.Getenv("AVM_TEST_IMAGE_DIRECTORY")
	var offline []string
	if !virt.ValidUUID(id) || directory == "" || json.Unmarshal([]byte(os.Getenv("AVM_TEST_OFFLINE_IMAGES")), &offline) != nil {
		t.Fatal("explicit recovery inputs required")
	}
	guard, err := storage.Open(pool)
	if err != nil {
		t.Fatal(err)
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
	records, err := store.List()
	if err != nil || len(records) != 1 {
		t.Fatal("expected one original successful attach", err)
	}
	prior := records[0]
	ch := prior.Plan.Change
	if prior.State != "succeeded" || !prior.SavedVerified || prior.LiveVerified || ch.VMID != id || ch.Kind != "disk.attach" || ch.Mode != "config" || ch.Format != "raw" || ch.Value != filepath.Join(directory, "test.raw") {
		t.Fatal("original task does not match explicit cleanup")
	}
	r := &nativeDiskCycleRunner{id: id, directory: directory, slot: ch.Extra, target: ch.Target, store: store, writes: 1, images: map[string]bool{}}
	for _, p := range offline {
		r.images[p] = true
	}
	r.images[ch.Value] = true
	c := &virt.Client{Runner: r}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	vm, err := c.VM(ctx, id)
	if err != nil || vm.State != "shut off" || vm.Active != nil {
		t.Fatal("designated VM must remain stopped", err)
	}
	engine := jobs.New(store, c)
	if err = engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer engine.Stop()
	ch.Kind = "disk.detach"
	p, err := engine.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	j, err := engine.Submit(ctx, p.ID, p.ID)
	if err != nil {
		t.Fatal(err)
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
			t.Fatal("cleanup deadline; retain image and journal")
		case <-time.After(100 * time.Millisecond):
		}
	}
	if j.State != "succeeded" || !j.SavedVerified || j.LiveVerified {
		t.Fatal("cleanup requires inspection", j.State, j.Code)
	}
	r.mu.Lock()
	writes := r.writes
	r.mu.Unlock()
	if writes != 2 {
		t.Fatal("unexpected cleanup command count")
	}
	after, err := c.VM(ctx, id)
	if err != nil || after.State != "shut off" {
		t.Fatal("state changed", err)
	}
	for _, disk := range after.Saved.Disks {
		if disk.Source == ch.Value || disk.Target == ch.Target {
			t.Fatal("test disk still referenced")
		}
	}
	t.Log("One independently reviewed config-only detach succeeded; original attachment task and cleanup task retained.")
}
