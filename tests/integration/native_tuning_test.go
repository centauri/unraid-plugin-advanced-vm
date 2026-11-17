// SPDX-License-Identifier: GPL-2.0-only
package integration

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

// A second boundary prevents this contract test from executing a mutation even
// if future preview code accidentally introduces one. All connections are read-only.
type nativeReadRunner struct{}

func (nativeReadRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" || len(args) < 4 {
		return nil, errors.New("native contract permits only virsh reads")
	}
	prefix := []string{"--connect", "qemu:///system", "--quiet"}
	for i, value := range prefix {
		if args[i] != value {
			return nil, errors.New("unexpected connection")
		}
	}
	args = args[3:]
	if args[0] == "--readonly" {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil, errors.New("missing read command")
	}
	cmd := args[0]
	allowed := map[string]bool{"dumpxml": true, "domstate": true, "domblkinfo": true, "nodecpumap": true, "vcpupin": true, "emulatorpin": true, "iothreadinfo": true, "schedinfo": true, "domif-getlink": true, "domiftune": true, "blkdeviotune": true, "dommemstat": true, "domid": true, "domif-setlink": true}
	if !allowed[cmd] {
		return nil, errors.New("native contract rejected non-read command")
	}
	operands := []string{}
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "--") {
			if a != "--inactive" && a != "--config" && a != "--live" && !(cmd == "domif-setlink" && a == "--print-xml") {
				return nil, errors.New("native contract rejected write flag")
			}
		} else {
			operands = append(operands, a)
		}
	}
	count := 1
	if cmd == "nodecpumap" {
		count = 0
	}
	if cmd == "vcpupin" || cmd == "domblkinfo" || cmd == "domif-getlink" || cmd == "domiftune" || cmd == "blkdeviotune" {
		count = 2
	}
	if cmd == "domif-setlink" {
		count = 3
		printed := false
		for _, a := range args {
			printed = printed || a == "--print-xml"
		}
		if !printed {
			return nil, errors.New("interface generation requires --print-xml")
		}
	}
	if len(operands) != count {
		return nil, errors.New("native contract rejected extra operands")
	}
	return (virt.ExecRunner{}).Run(ctx, name, append(append(prefix, "--readonly"), args...)...)
}
func TestNativeTuningReviews(t *testing.T) {
	if os.Getenv("AVM_TEST_NATIVE_READONLY") != "1" {
		t.Skip("explicit native read-only test not requested")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("native test requires Linux")
	}
	id := os.Getenv("AVM_TEST_VM_UUID")
	if !virt.ValidUUID(id) {
		t.Fatal("designated VM UUID is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := &virt.Client{Runner: nativeReadRunner{}}
	before, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	changes := []model.Change{
		{VMID: id, Kind: "cpu.pin", Target: "0", Mode: "config"},
		{VMID: id, Kind: "cpu.emulatorpin", Mode: "config"},
		{VMID: id, Kind: "cpu.quota", Value: "100000", Extra: "100000", Mode: "config"},
	}
	if len(before.Saved.NICs) > 0 {
		nic := before.Saved.NICs[0]
		changes = append(changes, model.Change{VMID: id, Kind: "nic.link", Target: nic.MAC, Value: "up", Mode: "config"})
		changes = append(changes, model.Change{VMID: id, Kind: "nic.bandwidth", Target: nic.MAC, Value: "0", Extra: "inbound", Mode: "config"})
	}
	if len(before.Saved.Disks) > 0 {
		changes = append(changes, model.Change{VMID: id, Kind: "disk.throttle", Target: before.Saved.Disks[0].Target, Value: "0", Extra: "total_bytes_sec", Mode: "config"})
	}
	for _, ch := range changes {
		t.Run(ch.Kind, func(t *testing.T) {
			if ch.Kind == "nic.bandwidth" && before.Saved.NICs[0].Type != "bridge" {
				_, err := c.Preview(ctx, ch)
				if err == nil || !strings.Contains(err.Error(), "require a bridge interface") {
					t.Fatalf("unsupported bandwidth interface was not explicitly rejected: %v", err)
				}
				t.Log("Unsupported interface rejected before applying any change")
				return
			}
			observed, err := c.ReadScope(ctx, ch, "config")
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(ch.Kind, "pin") {
				ch.Value = observed.Value
			}
			plan, err := c.Preview(ctx, ch)
			if err != nil {
				t.Fatal(err)
			}
			got, exists := plan.BeforeScopes["config"]
			if !exists || len(plan.BeforeScopes) != 1 || got != observed || plan.Change != ch || plan.Revision != before.Revision {
				t.Fatal("review did not preserve current configuration or requested change")
			}
		})
	}
	if len(before.Saved.NICs) > 0 {
		t.Run("link_xml_generation", func(t *testing.T) {
			mac := before.Saved.NICs[0].MAC
			raw, err := c.Call(ctx, "--readonly", "domif-setlink", id, mac, "up", "--config", "--print-xml")
			if err != nil {
				t.Fatal(err)
			}
			_, d, err := virt.Parse("<domain><uuid>" + id + "</uuid><devices>" + string(raw) + "</devices></domain>")
			if err != nil || len(d.NICs) != 1 || d.NICs[0].MAC != mac || d.NICs[0].Link != "up" {
				t.Fatal("generated interface did not match selected identity and requested state", err)
			}
		})
	}
	after, err := c.VM(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.State != after.State || before.SavedXML != after.SavedXML || before.ActiveXML != after.ActiveXML {
		t.Fatal("VM changed during native read-only test")
	}
}
