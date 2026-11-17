// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
	"unraid-advanced-vm/internal/virt"
)

func TestNativeTemplateAndStartup(t *testing.T) {
	root := os.Getenv("AVM_PROVISION_FIXTURE")
	if root == "" {
		t.Skip("a private disposable pool directory is required")
	}
	es, e := os.ReadDir(root)
	if e != nil || len(es) != 0 || !strings.HasPrefix(root, "/mnt/ssd-pool/advanced-vm-test/provision-") {
		t.Fatal("invalid fixture")
	}
	b := newEmbedded(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	path := func(s string) string { return filepath.Join(root, s) }
	for _, n := range []string{"repo", "library", "instances", "catalogue"} {
		if e = os.Mkdir(path(n), 0700); e != nil {
			t.Fatal(e)
		}
	}
	var rules startup.Rules
	v := &virt.Client{Runner: b, CatalogueRoot: path("catalogue")}
	c := &Coordinator{Virt: v, BackupDirectory: func() string { return path("repo") }, TemplateDirectory: func() string { return path("library") }, InstanceDirectory: func() string { return path("instances") }, StartupRules: func() startup.Rules { return rules }, flatten: (virt.ExecRunner{}).Flatten}
	engine, store := verificationEngine(t, c)
	run := func(ch model.Change, code string) model.Plan {
		t.Helper()
		p, e := engine.Preview(ctx, ch)
		if e != nil {
			t.Fatal("review", ch.Kind, e)
		}
		j, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal("submit", e)
		}
		done := waitForVerification(t, store, j.ID, 25*time.Second)
		if done.Code != code {
			t.Fatal(ch.Kind, done.Code, done.Stage, done.Message)
		}
		t.Log(code)
		return p
	}
	clean := func(id string) {
		t.Cleanup(func() {
			s, e := b.command("domstate", id)
			if e != nil {
				return
			}
			if string(s) != "shut off" {
				_, _ = b.command("destroy", id)
			}
			_, _ = b.command("undefine", id)
		})
	}
	define := func(id, devices string) {
		raw := fmt.Sprintf("<domain type='qemu'><name>avm-%s</name><uuid>%s</uuid><memory unit='MiB'>64</memory><vcpu>1</vcpu><os><type arch='x86_64' machine='q35'>hvm</type></os><devices>%s<video><model type='none'/></video></devices></domain>", id[:8], id, devices)
		if _, e = b.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
			t.Fatal(e)
		}
		clean(id)
	}
	id := restoreUUID(model.ID())
	name := path("source.raw")
	if e = os.WriteFile(name, []byte(strings.Repeat("TemplateImageData", 65536)), 0600); e != nil {
		t.Fatal(e)
	}
	define(id, fmt.Sprintf("<disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='%s'/><target dev='vda' bus='virtio'/></disk><interface type='bridge'><source bridge='avm-no-uplink'/><model type='virtio'/></interface>", name))
	backup := run(model.Change{Kind: "backup.complete", Mode: "stopped-full", VMID: id}, "BACKUP_COMPLETED")
	template := run(model.Change{Kind: "template.create", Mode: "generalized", VMID: id, Target: backup.ID, Value: "Linux template"}, "TEMPLATE_CREATED")
	mac := map[string]bool{}
	old, e := v.VM(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	mac[old.Saved.NICs[0].MAC] = true
	for i := range 2 {
		extra := ""
		if i == 1 {
			key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"+strings.Repeat("x", 32)))
			opts, _ := json.Marshal(cloudOptions{Hostname: "seed-test", User: "fixture", PublicKey: key, Address: "192.0.2.20/24", Gateway: "192.0.2.1"})
			extra = string(opts)
		}
		p := run(model.Change{Kind: "template.deploy", Mode: "offline-full", VMID: template.Before["newVM"], Target: template.ID, Extra: extra, Value: fmt.Sprintf("Instance %d", i)}, "INSTANCE_DEFINED")
		copy := p.Before["newVM"]
		clean(copy)
		vm, e := v.VM(ctx, copy)
		if e != nil || vm.State != "shut off" || len(vm.Saved.NICs) != 1 || mac[vm.Saved.NICs[0].MAC] || vm.Saved.NICs[0].Link != "down" {
			t.Fatal("invalid instance identity or NIC", e)
		}
		mac[vm.Saved.NICs[0].MAC] = true
		if i == 1 {
			if len(vm.Saved.Disks) != 2 || !vm.Saved.Disks[1].ReadOnly {
				t.Fatal("NoCloud volume was not attached read-only")
			}
			seed := vm.Saved.Disks[1].Source
			for file, value := range map[string]string{"meta-data": copy, "user-data": "ssh-ed25519", "network-config": vm.Saved.NICs[0].MAC} {
				data, err := exec.Command("mtype", "-i", seed, "::"+file).Output()
				if err != nil || !strings.Contains(string(data), value) {
					t.Fatal("NoCloud volume readback failed", file, err)
				}
			}
		}
		disk := vm.Saved.Disks[0].Source
		data, e := os.ReadFile(disk)
		if e != nil || string(data) != strings.Repeat("TemplateImageData", 65536) {
			t.Fatal("instance disk content")
		}
		if e = os.WriteFile(disk, []byte("private instance write"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	t.Log("Created two stopped instances with distinct UUIDs, MACs and independent writable disks")
	parent := restoreUUID(model.ID())
	child := restoreUUID(model.ID())
	define(parent, "")
	define(child, "")
	rules = startup.Rules{parent: {Timeout: 3, Ready: "agent"}, child: {Timeout: 4, Ready: "running", After: []string{parent}, OnArrayStart: true}}
	if _, e = b.command("autostart", parent); e != nil {
		t.Fatal(e)
	}
	change := model.Change{Kind: "startup.start", VMID: child, Mode: "array-start"}
	if _, e = c.Preview(ctx, change); e == nil {
		t.Fatal("competing autostart ownership allowed")
	}
	if _, e = b.command("autostart", parent, "--disable"); e != nil {
		t.Fatal(e)
	}
	run(change, "STARTUP_BLOCKED")
	if st, e := b.command("domstate", child); e != nil || string(st) != "shut off" {
		t.Fatal("readiness failure started dependent")
	}
	rules[parent] = startup.Rule{Timeout: 5, Ready: "running"}
	run(change, "STARTUP_COMPLETED")
	for _, id := range []string{parent, child} {
		st, e := b.command("domstate", id)
		if e != nil || string(st) != "running" {
			t.Fatal(e, string(st))
		}
	}
	t.Log("Native autostart conflict refused, absent guest agent blocked dependent, reviewed running-state graph completed")
}
