// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

//go:embed testdata/tpm-guest.sh
var tpmGuest string

func TestNativeUEFITPMRecovery(t *testing.T) { nativeTPMRecovery(t, false) }
func TestNativeOfflineUEFIMove(t *testing.T) {
	if os.Getenv("AVM_HOST_MOVE_TPM") != "1" {
		t.Skip("requires isolated offline move fixture")
	}
	nativeTPMRecovery(t, true)
}
func nativeTPMRecovery(t *testing.T, move bool) {
	pool := os.Getenv("AVM_TPM_FIXTURE")
	if pool == "" {
		t.Skip("private native TPM fixture required")
	}
	entries, e := os.ReadDir(pool)
	if e != nil || len(entries) != 0 || !strings.HasPrefix(pool, "/mnt/ssd-pool/advanced-vm-test/tpm-") {
		t.Fatal("expected exclusive empty SSD fixture")
	}
	b := newEmbedded(t)
	dir := func(n string) string { return filepath.Join(pool, n) }
	for _, n := range []string{"repo", "restore", "catalogue", "state", "swtpm"} {
		if e = os.Mkdir(dir(n), 0700); e != nil {
			t.Fatal(e)
		}
	}
	build := exec.Command("bash", "-s", "--", pool)
	build.Dir = b.dir
	build.Stdin = strings.NewReader(tpmGuest)
	if msg, e := build.CombinedOutput(); e != nil {
		t.Fatal("building guest", e, string(msg))
	}
	const fw = "/usr/share/qemu/ovmf-x64/OVMF_CODE-pure-efi-tpm.fd"
	nv, e := os.ReadFile("/usr/share/qemu/ovmf-x64/OVMF_VARS-pure-efi-tpm.fd")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(dir("vars.fd"), nv, 0600); e != nil {
		t.Fatal(e)
	}
	if msg, e := exec.Command("swtpm_setup", "--tpm2", "--tpmstate", dir("swtpm"), "--not-overwrite").CombinedOutput(); e != nil {
		t.Fatal(string(msg), e)
	}
	id := restoreUUID(model.ID())
	name := "avm-tpm-" + id[:8]
	raw := fmt.Sprintf("<domain type='kvm'><name>%s</name><uuid>%s</uuid><memory unit='MiB'>512</memory><vcpu>1</vcpu><os><type arch='x86_64' machine='q35'>hvm</type><loader readonly='yes' type='pflash'>%s</loader><nvram>%s</nvram></os><features><acpi/><apic/></features><devices><disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='%s'/><target dev='vda' bus='virtio'/></disk><tpm model='tpm-crb'><backend type='emulator' version='2.0'><source type='dir' path='%s'/></backend></tpm><serial type='pty'><target port='0'/></serial><graphics type='vnc' autoport='yes' listen='127.0.0.1'/><video><model type='vga'/></video></devices></domain>", name, id, fw, dir("vars.fd"), dir("efi.raw"), dir("swtpm"))
	if !move && os.Getenv("AVM_BACKUP_RECOVERY") == "1" {
		raw = strings.Replace(raw, "<graphics type='vnc'", "<graphics type='vnc' sharePolicy='ignore'", 1)
		raw = strings.Replace(raw, "</devices>", "<channel type='qemu-vdagent'><source><clipboard copypaste='yes'/><mouse mode='client'/></source><target type='virtio' name='com.redhat.spice.0'/></channel></devices>", 1)
		raw = strings.Replace(raw, "</uuid>", "</uuid><genid/>", 1)
		raw = strings.Replace(raw, "</devices>", "<channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0'/></channel></devices>", 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	if _, e = b.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
		t.Fatal(e)
	}
	stopFixture := func(id string) {
		t.Cleanup(func() {
			s, e := b.command("domstate", id)
			if e != nil {
				return
			}
			if string(s) != "shut off" {
				_, _ = b.command("destroy", id)
			}
			_, _ = b.command("undefine", id, "--keep-nvram", "--keep-tpm")
		})
	}
	stopFixture(id)
	boot := func(b *embeddedSession, vm, disk, marker string) {
		t.Helper()
		if _, e := b.command("start", vm); e != nil {
			t.Fatal(e)
		}
		if marker == "ENROLLED" {
			lock, err := virt.LockTPM(dir("swtpm/" + virt.TPMPermanent))
			if err == nil {
				lock.Close()
				t.Fatal("active swtpm writer accepted")
			}
			if !strings.Contains(err.Error(), "active writer") {
				t.Fatal(err)
			}
		}
		tty, e := b.command("ttyconsole", vm)
		if e != nil {
			t.Fatal(e)
		}
		log, e := os.CreateTemp(b.dir, "guest-console-*.log")
		if e != nil {
			t.Fatal(e)
		}
		monitor := exec.Command("cat", string(tty))
		monitor.Stdout = log
		monitor.Stderr = log
		if e = monitor.Start(); e != nil {
			t.Fatal(e)
		}
		defer func() {
			_ = monitor.Process.Kill()
			_ = monitor.Wait()
			log.Close()
			if t.Failed() {
				out, _ := os.ReadFile(log.Name())
				if len(out) > 3500 {
					out = out[len(out)-3500:]
				}
				t.Logf("guest console %q", out)
			}
		}()
		deadline := time.Now().Add(75 * time.Second)
		for {
			st, e := b.command("domstate", vm)
			if e != nil {
				t.Fatal(e)
			}
			if string(st) == "shut off" {
				break
			}
			if time.Now().After(deadline) {
				_, _ = b.command("screenshot", vm, dir("screen.ppm"))
				t.Fatal("guest did not shut down", marker)
			}
			time.Sleep(250 * time.Millisecond)
		}
		out, e := exec.Command("mtype", "-i", disk+"@@1048576", "::result.txt").CombinedOutput()
		if e != nil || !strings.Contains(string(out), "\n"+marker+"\n") || !strings.Contains(string(out), "exit=0") {
			t.Fatal("guest verification", e, string(out))
		}
	}
	boot(b, id, dir("efi.raw"), "ENROLLED")
	client := &virt.Client{Runner: b, CatalogueRoot: dir("catalogue")}
	c := &Coordinator{Virt: client, BackupDirectory: func() string { return dir("repo") }, RestoreDirectory: func() string { return dir("restore") }, flatten: (virt.ExecRunner{}).Flatten}
	do := func(ch model.Change) model.Plan {
		t.Helper()
		p, e := c.Preview(ctx, ch)
		if e != nil {
			t.Fatal(ch.Kind, "preview", e)
		}
		code, _, e := c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil })
		if e != nil {
			t.Fatal(ch.Kind, e)
		}
		t.Log(code)
		return p
	}
	if !move && os.Getenv("AVM_BACKUP_RECOVERY") == "1" {
		c.registrationDir = filepath.Join(b.dir, "etc/qemu")
		testOriginalBackup(t, c, b, id, dir, do, boot)
		return
	}
	if move {
		ns, _ := os.Readlink("/proc/self/ns/net")
		hostns, _ := os.Readlink("/proc/1/ns/net")
		if ns == "" || ns == hostns {
			t.Fatal("isolated network namespace required")
		}
		if out, e := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
		target := newEmbedded(t)
		for _, n := range []string{"transfer", "instances", "dest-catalogue"} {
			if e := os.Mkdir(dir(n), 0700); e != nil {
				t.Fatal(e)
			}
		}
		dest := &Coordinator{registrationDir: filepath.Join(target.dir, "etc/qemu"), MoveHost: strings.Repeat("b", 64), InstanceDirectory: func() string { return dir("instances") }, Virt: &virt.Client{Runner: target, CatalogueRoot: dir("dest-catalogue")}}
		c.registrationDir = filepath.Join(b.dir, "etc/qemu")
		c.MoveHost = strings.Repeat("a", 64)
		c.TransferDirectory = func() string { return dir("transfer") }
		peer, key := moveSSH(t, ctx, c.MoveHost, dest)
		c.MovePeers = func() []fleet.Peer { return []fleet.Peer{peer} }
		c.moveTransport = func(ctx context.Context, p fleet.Peer, r io.Reader) ([]byte, error) {
			return fleet.ExchangeMove(ctx, p, key, r)
		}
		if _, e = b.command("autostart", id); e != nil {
			t.Fatal(e)
		}
		engine, store := verificationEngine(t, c)
		plan, e := engine.Preview(ctx, model.Change{Kind: "vm.relocate", Mode: "offline", VMID: id, Target: peer.Label})
		if e != nil {
			t.Fatal(e)
		}
		job, e := engine.Submit(ctx, plan.ID, plan.ID)
		if e != nil {
			t.Fatal(e)
		}
		again, e := engine.Submit(ctx, plan.ID, plan.ID)
		if e != nil || again.ID != job.ID {
			t.Fatal("duplicate move submission", e)
		}
		done := waitForVerification(t, store, job.ID, 2*time.Minute)
		if done.Code != "VM_RELOCATED" || done.State != "succeeded" {
			t.Fatal(done.Stage, done.Message)
		}
		t.Log(done.Code)
		t.Cleanup(func() {
			_, _ = target.command("destroy", id)
			_, _ = target.command("undefine", id, "--keep-nvram", "--keep-tpm")
		})
		if e = client.RestoreIdentityAvailable(ctx, id, name); e != nil {
			t.Fatal(e)
		}
		for _, path := range []string{dir("efi.raw"), dir("vars.fd"), dir("swtpm/" + virt.TPMPermanent)} {
			if _, e := os.Stat(path); e != nil {
				t.Fatal("source recovery file missing", e)
			}
		}
		vm, e := dest.Virt.VM(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		boot(target, id, vm.Saved.Disks[0].Source, "RECOVERED")
		t.Log("Moved VM read its original EFI variable and unsealed its TPM-bound secret on the second embedded host")
		return
	}
	backup := do(model.Change{Kind: "backup.complete", Mode: "stopped-full", VMID: id})
	repo, e := OpenRepository(dir("repo"))
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	set, e := repo.Read(backup.ID)
	if e != nil || set.Manifest == nil || len(set.Manifest.Artifacts) != 5 {
		t.Fatal("incomplete set", e)
	}
	stage := do(model.Change{Kind: "restore.stage", Mode: "isolated-validation", VMID: id, Target: backup.ID})
	define := model.Change{Kind: "restore.define", Mode: "isolated-validation", VMID: id, Target: stage.ID}
	review, err := c.Preview(ctx, define)
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(stage.Before["directory"], "swtpm", virt.TPMPermanent)
	data, err := os.ReadFile(statePath)
	if err != nil || len(data) == 0 {
		t.Fatal("staged state missing", err)
	}
	data[0] ^= 0xff
	if err = os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: review}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "failed verification") {
		t.Fatal("damaged TPM state accepted or unrelated refusal", err)
	}
	if err = client.RestoreIdentityAvailable(ctx, stage.Before["newVM"], stage.Before["newName"]); err != nil {
		t.Fatal(err)
	}
	data[0] ^= 0xff
	if err = os.WriteFile(statePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	do(define)
	copyID := stage.Before["newVM"]
	stopFixture(copyID)
	observed, e := client.VM(ctx, copyID)
	if e != nil {
		t.Fatal(e)
	}
	if observed.State != "shut off" || observed.UUID == id || len(observed.Saved.NICs) != 0 {
		t.Fatal("recovery not isolated")
	}
	boot(b, copyID, observed.Saved.Disks[0].Source, "RECOVERED")
	boot(b, id, dir("efi.raw"), "RECOVERED")
	// Guarantee that the imported boot must produce fresh evidence.
	if out, err := exec.Command("mdel", "-i", dir("efi.raw")+"@@1048576", "::result.txt").CombinedOutput(); err != nil {
		t.Fatal("reset guest marker", err, string(out))
	}
	for _, name := range []string{"transfer", "instances"} {
		if e = os.Mkdir(dir(name), 0700); e != nil {
			t.Fatal(e)
		}
	}
	c.TransferDirectory = func() string { return dir("transfer") }
	c.InstanceDirectory = func() string { return dir("instances") }
	exported := do(model.Change{Kind: "vm.export", Mode: "stopped-full", VMID: id})
	imported := do(model.Change{Kind: "vm.import", Mode: "offline", Format: "avm", Target: "set-" + exported.ID, Value: "AVM imported TPM"})
	importedID := imported.Before["newVM"]
	stopFixture(importedID)
	importedVM, err := client.VM(ctx, importedID)
	if err != nil || importedVM.State != "shut off" || importedVM.UUID == id || len(importedVM.Saved.NICs) > 0 {
		t.Fatal("invalid imported VM", err)
	}
	boot(b, importedID, importedVM.Saved.Disks[0].Source, "RECOVERED")
	t.Log("Exported UEFI/TPM guest booted after import and unsealed the original secret")
	t.Log("Both restored and original guests independently read the UEFI variable and unsealed the original random TPM-bound secret")
}
