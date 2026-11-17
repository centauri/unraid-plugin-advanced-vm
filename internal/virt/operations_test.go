package virt

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type capture struct {
	args   []string
	output string
}

func (r *capture) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.args = append([]string{name}, args...)
	return []byte(r.output), nil
}
func TestNamedOperationsAndExplicitScopes(t *testing.T) {
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	tests := []struct {
		change model.Change
		scope  string
		want   []string
	}{
		{model.Change{VMID: id, Kind: "disk.grow", Target: "vda", Value: "8589934592"}, "live", []string{"blockresize", id, "vda", "8589934592B", "--extend"}},
		{model.Change{VMID: id, Kind: "cpu.pin", Target: "2", Value: "0-3"}, "config", []string{"vcpupin", id, "2", "0-3", "--config"}},
		{model.Change{VMID: id, Kind: "cpu.emulatorpin", Value: "4-7"}, "live", []string{"emulatorpin", id, "4-7", "--live"}},
		{model.Change{VMID: id, Kind: "cpu.iothreadpin", Target: "9", Value: "1"}, "config", []string{"iothreadpin", id, "9", "1", "--config"}},
		{model.Change{VMID: id, Kind: "nic.link", Target: "52:54:00:00:00:01", Value: "down"}, "config", []string{"domif-setlink", id, "52:54:00:00:00:01", "down", "--config"}},
	}
	for _, tt := range tests {
		r := &capture{}
		c := Client{Runner: r}
		if err := c.Apply(context.Background(), tt.change, tt.scope); err != nil {
			t.Fatal(err)
		}
		want := append([]string{"virsh", "--connect", "qemu:///system", "--quiet"}, tt.want...)
		if !reflect.DeepEqual(r.args, want) {
			t.Fatalf("unexpected command: %v", r.args)
		}
	}
	r := &capture{}
	c := Client{Runner: r}
	if c.Apply(context.Background(), model.Change{Kind: "shell"}, "live") == nil || r.args != nil {
		t.Fatal("unrecognized operation executed")
	}
}
func TestBackingChainCompleteness(t *testing.T) {
	root := `<domain><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><devices><disk type="file" device="disk"><driver type="qcow2"/><source file="/mnt/cache/top"/><target dev="vda"/>BACKING</disk></devices></domain>`
	for _, tt := range []struct {
		xml            string
		known, backing bool
		count          int
	}{{"", false, false, 0}, {`<backingStore/>`, true, false, 0}, {`<backingStore type="file"><source file="/mnt/cache/base"/><backingStore/></backingStore>`, true, true, 1}, {`<backingStore type="file"><source file="/mnt/cache/base"/></backingStore>`, false, true, 1}} {
		_, d, err := Parse(strings.Replace(root, "BACKING", tt.xml, 1))
		if err != nil {
			t.Fatal(err)
		}
		disk := d.Disks[0]
		if disk.ChainKnown != tt.known || disk.Backing != tt.backing || len(disk.BackingFiles) != tt.count {
			t.Fatalf("chain incorrectly classified: %+v", disk)
		}
	}
}
func TestBoundedOutputDoesNotGrowWithStorm(t *testing.T) {
	b := &bounded{limit: 1024}
	for i := 0; i < 10000; i++ {
		b.Write([]byte(strings.Repeat("x", 100)))
	}
	if b.Len() != 1024 || !b.overflow {
		t.Fatal("output budget failed")
	}
}

func TestUserShareAndDirectPoolAliases(t *testing.T) {
	mounts := []storage.Mount{{Path: "/"}, {Path: "/mnt/cache"}, {Path: "/mnt/disk1"}, {Path: "/mnt/user"}, {Path: "/mnt/user0"}}
	if !sameManagedPath("/mnt/cache/domains/a/disk", "/mnt/user/domains/a/disk", mounts) {
		t.Fatal("pool/share alias missed")
	}
	if !sameManagedPath("/mnt/user/domains/a/disk", "/mnt/disk1/domains/a/disk", mounts) {
		t.Fatal("share/array alias missed")
	}
	if sameManagedPath("/mnt/cache/domains/a/disk", "/mnt/user/domains/b/disk", mounts) {
		t.Fatal("different image treated as identical")
	}
}
