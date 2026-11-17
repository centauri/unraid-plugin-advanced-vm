// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"unraid-advanced-vm/internal/model"
)

func testOriginalBackup(t *testing.T, c *Coordinator, b *embeddedSession, id string, dir func(string) string, do func(model.Change) model.Plan, boot func(*embeddedSession, string, string, string)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	startWaitingGuest := func(markers ...string) {
		t.Helper()
		for _, marker := range markers {
			if x, err := exec.Command("mcopy", "-i", dir("efi.raw")+"@@1048576", "/dev/null", "::"+marker).CombinedOutput(); err != nil {
				t.Fatal(err, string(x))
			}
		}
		if _, err := b.command("start", id); err != nil {
			t.Fatal(err)
		}
		var err error
		for deadline := time.Now().Add(55 * time.Second); ; {
			if _, err = b.command("qemu-agent-command", id, `{"execute":"guest-ping"}`, "--timeout", "2"); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("guest agent did not become ready", err)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	startWaitingGuest("wait-agent", "refuse-once")
	var err error
	change := model.Change{Kind: "backup.complete", VMID: id, Mode: "graceful-full"}
	if _, err = c.Preview(ctx, change); err == nil {
		t.Fatal("missing downtime policy accepted")
	}
	timeout := 120
	c.BackupShutdownSeconds = func(vm string) int {
		if vm == id {
			return timeout
		}
		return 0
	}
	reviewed, err := c.Preview(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	timeout = 0
	if err = c.CheckWorkflow(ctx, reviewed); err == nil {
		t.Fatal("revoked downtime policy accepted")
	}
	timeout = 120
	before, err := b.command("domid", id)
	if err != nil {
		t.Fatal(err)
	}
	timeout = 2
	declined, err := c.Preview(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	stages := []string{}
	_, _, err = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: declined}, func(stage string) error { stages = append(stages, stage); return nil })
	still, instanceErr := b.command("domid", id)
	if err == nil || instanceErr != nil || string(before) != string(still) || strings.Join(stages, ",") != "backup_request_shutdown" {
		t.Fatal("shutdown refusal changed running instance or advanced backup", err, stages)
	}
	if _, err = os.Stat(filepath.Join(dir("repo"), "set-"+declined.ID)); !os.IsNotExist(err) {
		t.Fatal("refused shutdown produced backup files", err)
	}
	t.Log("Guest ignored first shutdown; timeout kept original running instance and created no backup")
	timeout = 120
	attempt, err := c.Preview(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	powerJob := model.Job{ID: model.ID(), Plan: attempt}
	loss := errors.New("simulated journal failure with guest stopped")
	_, _, err = c.RunWorkflow(ctx, powerJob, func(stage string) error {
		if stage == "backup_guest_stopped" {
			return loss
		}
		return nil
	})
	if !errors.Is(err, loss) {
		t.Fatal("unexpected interrupted shutdown result", err)
	}
	inspect, err := c.InspectWorkflow(ctx, powerJob)
	if err != nil {
		t.Fatal("inspect interrupted guest", err)
	}
	outcomes := inspect["outcomes"].(map[string]string)
	if outcomes["vm"] != "shut off" || outcomes["backup"] != "absent" {
		t.Fatal("unexpected stopped job observation", outcomes)
	}
	startWaitingGuest("wait-agent")
	if err = c.CheckWorkflow(ctx, attempt); err == nil {
		t.Fatal("old approval followed a manually started VM")
	}
	before, err = b.command("domid", id)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("Journal interruption left the guest stopped. Inspection found no backup; manual restart invalidated the old instance review")
	backup := do(change)
	after, err := b.command("domid", id)
	if err != nil || string(before) == string(after) || string(after) == "-" {
		t.Fatal("new running instance missing", err)
	}
	t.Log("Downtime denied by default, revoked preview rejected, graceful shutdown, full capture and new running instance verified")
	for deadline := time.Now().Add(75 * time.Second); ; {
		state, err := b.command("domstate", id)
		if err != nil {
			t.Fatal(err)
		}
		if string(state) == "shut off" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("guest did not finish boot")
		}
		time.Sleep(200 * time.Millisecond)
	}
	stageChange := model.Change{Kind: "restore.stage", Mode: originalIdentity, VMID: id, Target: backup.ID}
	stage := do(stageChange)
	if _, err = b.command("autostart", id); err != nil {
		t.Fatal(err)
	}
	define := model.Change{Kind: "restore.define", Mode: originalIdentity, VMID: id, Target: stage.ID}
	reviewed, err = c.Preview(ctx, define)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.command("autostart", id, "--disable"); err != nil {
		t.Fatal(err)
	}
	if err = c.CheckWorkflow(ctx, reviewed); err == nil {
		t.Fatal("stale replacement accepted")
	}
	if _, err = b.command("autostart", id); err != nil {
		t.Fatal(err)
	}
	preserved := func() [3]string {
		t.Helper()
		var sums [3]string
		for i, name := range []string{"efi.raw", "vars.fd", "swtpm/tpm2-00.permall"} {
			f, err := os.Open(dir(name))
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			sums[i] = string(h.Sum(nil))
		}
		return sums
	}
	originals := preserved()
	cut := errors.New("simulated interruption before define")
	reviewed, err = c.Preview(ctx, define)
	if err != nil {
		t.Fatal(err)
	}
	interrupted := model.Job{ID: model.ID(), Plan: reviewed}
	_, _, err = c.RunWorkflow(ctx, interrupted, func(stage string) error {
		if stage == "restore_replace_registration" {
			return cut
		}
		return nil
	})
	if !errors.Is(err, cut) {
		t.Fatal("unexpected registration result", err)
	}
	observation, err := c.InspectWorkflow(ctx, interrupted)
	if err != nil || observation["outcomes"].(map[string]string)["registration"] != "previous_stopped" {
		t.Fatal("interrupted recovery inspection", err, observation)
	}
	if _, err = c.Preview(ctx, define); err == nil {
		t.Fatal("interrupted stage was reusable")
	}
	t.Log("Interruption before define retained previous registration; inspection identified it and refused stage replay")
	stage = do(stageChange)
	define.Target = stage.ID
	do(define)
	vm, err := c.Virt.VM(ctx, id)
	if err != nil || vm.State != "shut off" || vm.UUID != id || vm.Saved.Disks[0].Source != filepath.Join(stage.Before["directory"], "disk-00.raw") {
		t.Fatal("replacement mapping", err)
	}
	if on, err := c.auto(ctx, id); err != nil || on {
		t.Fatal("unexpected autostart", err)
	}
	prior, err := os.ReadFile(filepath.Join(stage.Before["directory"], "previous-registration.json"))
	if err != nil || !strings.Contains(string(prior), dir("efi.raw")) {
		t.Fatal("prior registration missing", err)
	}
	for _, f := range []string{"efi.raw", "vars.fd", "swtpm/tpm2-00.permall"} {
		if _, err = os.Stat(dir(f)); err != nil {
			t.Fatal(err)
		}
	}
	boot(b, id, vm.Saved.Disks[0].Source, "RECOVERED")
	if _, err := c.Preview(ctx, define); err == nil {
		t.Fatal("used staging accepted")
	}
	if _, err = b.command("undefine", id, "--keep-nvram", "--keep-tpm"); err != nil {
		t.Fatal(err)
	}
	stage = do(stageChange)
	define.Target = stage.ID
	do(define)
	vm, err = c.Virt.VM(ctx, id)
	if err != nil || vm.UUID != id {
		t.Fatal("missing original recovery", err)
	}
	boot(b, id, vm.Saved.Disks[0].Source, "RECOVERED")
	if preserved() != originals {
		t.Fatal("original storage changed across restored boots")
	}
	t.Log("Original disk, NVRAM and TPM state passed SHA-256 comparison after both restored guests booted")
	t.Log("Existing and missing original registration recovered, both boots verified UEFI variable and TPM-sealed secret")
}

// Optional read-only check against an existing full set. No task is submitted.
func TestNativeOriginalSetPreview(t *testing.T) {
	source, restore := os.Getenv("AVM_PREVIEW_BACKUPS"), os.Getenv("AVM_PREVIEW_RESTORE")
	if source == "" || restore == "" {
		t.Skip("existing pool paths are required")
	}
	c := Coordinator{BackupDirectory: func() string { return source }, RestoreDirectory: func() string { return restore }}
	repo, err := c.repository(source)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	id := os.Getenv("AVM_PREVIEW_SET")
	if !setID.MatchString(id) {
		t.Fatal("expected a completed full set ID")
	}
	set, err := repo.Read(id)
	if err != nil || set.Manifest == nil {
		t.Fatal("cannot read selected set", err)
	}
	p, err := c.Preview(context.Background(), model.Change{Kind: "restore.stage", Mode: originalIdentity, VMID: set.Manifest.VMID, Target: id})
	if err != nil {
		t.Fatal(err)
	}
	if p.Before["newVM"] != set.Manifest.VMID || p.Before["newName"] != set.Manifest.VMName || p.Before["destination"] != restore {
		t.Fatal("reviewed recovery identity mismatch")
	}
	if _, err = os.Stat(p.Before["directory"]); !os.IsNotExist(err) {
		t.Fatal("review allocated staging files", err)
	}
	root, err := repo.openSet(id)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	raw, err := readConfig(root, *set.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := restoreMapping(*set.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	def, err := recoveryDefinition(originalIdentity, p.ID, raw, p.Before["newVM"], p.Before["newName"], p.Before["directory"], mapping)
	if err != nil {
		t.Fatal(err)
	}
	validate := exec.Command("xmllint", "--nonet", "--noout", "--relaxng", "/usr/share/libvirt/schemas/domain.rng", "-")
	validate.Stdin = strings.NewReader(def)
	if err = validate.Run(); err != nil {
		t.Fatal("recovery definition failed native libvirt schema validation", err)
	}
	t.Log("Existing full set passed original-UUID staging review and native libvirt XML schema validation")
}
