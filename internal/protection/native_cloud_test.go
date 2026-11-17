// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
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

// Run in a fresh network namespace with loopback only. The fixture has no
// uplink. Only the plugin-deployed domain's new public key grants SSH access.
func TestNativeCloudFirstBoot(t *testing.T) {
	root := os.Getenv("AVM_CLOUD_RUN")
	if root == "" {
		t.Skip("requires a private native cloud fixture")
	}
	if !strings.HasPrefix(root, "/mnt/ssd-pool/advanced-vm-test/transfer-") || filepath.Base(root) == "." {
		t.Fatal("invalid fixture root")
	}
	interfaces, e := exec.Command("ip", "-o", "link", "show").Output()
	thisNet, _ := os.Readlink("/proc/self/ns/net")
	initNet, _ := os.Readlink("/proc/1/ns/net")
	if e != nil || thisNet == "" || initNet == "" || thisNet == initNet || !strings.Contains(string(interfaces), "lo:") || strings.Contains(string(interfaces), "state UP") {
		t.Fatal("expected isolated network namespace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	call := func(tool string, args ...string) string {
		t.Helper()
		v, e := exec.CommandContext(ctx, tool, args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%s: %v: %.2000s", tool, e, v)
		}
		return strings.TrimSpace(string(v))
	}
	for _, args := range [][]string{{"link", "set", "lo", "up"}, {"link", "add", "avmboot0", "type", "bridge"}, {"addr", "add", "192.0.2.1/24", "dev", "avmboot0"}, {"link", "set", "avmboot0", "up"}} {
		call("ip", args...)
	}
	if routes := call("ip", "route", "show", "default"); routes != "" {
		t.Fatal("unexpected uplink")
	}
	b := newEmbedded(t)
	path := func(n string) string { return filepath.Join(root, n) }
	for _, n := range []string{"repo", "library", "instances", "catalogue"} {
		if e = os.Mkdir(path(n), 0700); e != nil {
			t.Fatal(e)
		}
	}
	id := restoreUUID(model.ID())
	img := path("base.qcow2")
	call("cp", "--reflink=auto", "--", filepath.Join(filepath.Dir(root), "debian.qcow2"), img)
	def := fmt.Sprintf("<domain type='kvm'><name>avm-cloud-%s</name><uuid>%s</uuid><memory unit='MiB'>768</memory><vcpu>2</vcpu><os><type arch='x86_64' machine='q35'>hvm</type></os><features><acpi/><apic/></features><devices><disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='%s'/><target dev='vda' bus='virtio'/></disk><interface type='bridge'><source bridge='avmboot0'/><model type='virtio'/></interface><serial type='pty'><target port='0'/></serial><video><model type='none'/></video></devices></domain>", id[:8], id, img)
	if _, e = b.RunInput(ctx, "virsh", []byte(def), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
		t.Fatal(e)
	}
	cleanup := func(id string) {
		t.Cleanup(func() {
			st, e := b.command("domstate", id)
			if e != nil {
				return
			}
			if string(st) != "shut off" {
				_, _ = b.command("destroy", id)
			}
			_, _ = b.command("undefine", id)
		})
	}
	cleanup(id)
	v := &virt.Client{Runner: b, CatalogueRoot: path("catalogue")}
	c := &Coordinator{Virt: v, BackupDirectory: func() string { return path("repo") }, TemplateDirectory: func() string { return path("library") }, InstanceDirectory: func() string { return path("instances") }, flatten: (virt.ExecRunner{}).Flatten}
	run := func(ch model.Change) model.Plan {
		t.Helper()
		p, e := c.Preview(ctx, ch)
		if e != nil {
			t.Fatal(ch.Kind, e)
		}
		code, _, e := c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(s string) error { return nil })
		if e != nil {
			t.Fatal(ch.Kind, e)
		}
		t.Log(code)
		return p
	}
	backup := run(model.Change{Kind: "backup.complete", Mode: "stopped-full", VMID: id})
	base := run(model.Change{Kind: "template.create", Mode: "generalized", VMID: id, Target: backup.ID, Value: "Debian base"})
	keyFile := filepath.Join(b.dir, "cloud-key")
	call("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", keyFile)
	pub, e := os.ReadFile(keyFile + ".pub")
	if e != nil {
		t.Fatal(e)
	}
	opts := cloudOptions{Hostname: "avm-firstboot", User: "avmfixture", PublicKey: strings.TrimSpace(string(pub)), Address: "192.0.2.20/24", Gateway: "192.0.2.1"}
	extra, _ := json.Marshal(opts)
	deployment := run(model.Change{Kind: "template.deploy", Mode: "offline-full", Target: base.ID, VMID: base.Before["newVM"], Value: "AVM cloud test", Extra: string(extra)})
	copyID := deployment.Before["newVM"]
	cleanup(copyID)
	copy, e := v.VM(ctx, copyID)
	if e != nil || len(copy.Saved.NICs) != 1 || copy.Saved.NICs[0].Link != "down" {
		t.Fatal("unexpected deployed network", e)
	}
	mac := copy.Saved.NICs[0].MAC
	if _, e = b.command("domif-setlink", copyID, mac, "up", "--config"); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("start", copyID); e != nil {
		t.Fatal(e)
	}
	tty, e := b.command("ttyconsole", copyID)
	if e != nil {
		t.Fatal(e)
	}
	console, err := os.Create(path("guest-console.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer console.Close()
	monitor := exec.CommandContext(ctx, "cat", string(tty))
	monitor.Stdout = console
	if e = monitor.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = monitor.Process.Kill(); _ = monitor.Wait() }()
	args := []string{"-F", "/dev/null", "-i", keyFile, "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=2", "-o", "UserKnownHostsFile=" + filepath.Join(b.dir, "known_hosts"), "-o", "GlobalKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=accept-new", "avmfixture@192.0.2.20"}
	ready := false
	for deadline := time.Now().Add(175 * time.Second); time.Now().Before(deadline); {
		if exec.CommandContext(ctx, "ssh", append(args, "true")...).Run() == nil {
			ready = true
			break
		}
		time.Sleep(time.Second)
	}
	if !ready {
		t.Fatal("public-key SSH login failed; inspect the private serial console")
	}
	script := "set -eu; cloud-init status --wait; cloud-init --version; cat /etc/debian_version; test \"$(hostname)\" = avm-firstboot; test \"$(id -un)\" = avmfixture; test \"$(cat /var/lib/cloud/data/instance-id)\" = " + copyID + "; test \"$(cloud-id)\" = nocloud; grep -Fq '" + strings.Fields(string(pub))[1] + "' ~/.ssh/authorized_keys; ip -o -4 addr | grep -Fq '192.0.2.20/24'; ip route show default | grep -Fq 'via 192.0.2.1'; ip -o link | grep -Fqi '" + mac + "'; echo CLOUD_FIRST_BOOT_VERIFIED"
	result := call("ssh", append(args, script)...)
	if !strings.Contains(result, "CLOUD_FIRST_BOOT_VERIFIED") {
		t.Fatal("guest evidence missing")
	}
	t.Log(result)
	if _, e = b.command("shutdown", copyID); e != nil {
		t.Fatal(e)
	}
	for deadline := time.Now().Add(time.Minute); ; {
		st, e := b.command("domstate", copyID)
		if e != nil {
			t.Fatal(e)
		}
		if string(st) == "shut off" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("guest shutdown timed out")
		}
		time.Sleep(time.Second)
	}
}
