// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/incremental"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type interruptedIncrementalWriter struct {
	out  *os.File
	left int
}

func (w *interruptedIncrementalWriter) Write(b []byte) (int, error) {
	if len(b) > w.left {
		n, e := w.out.Write(b[:w.left])
		if e != nil {
			return n, e
		}
		w.left = 0
		return n, io.ErrShortWrite
	}
	n, e := w.out.Write(b)
	w.left -= n
	return n, e
}

// This test is allowed only INSIDE the disposable, networkless kernel lab.
// The system libvirt driver and the owner's VM inventory are never opened.
func TestNativeIncrementalDataPlane(t *testing.T) {
	if os.Getenv("AVM_INCREMENTAL_KERNEL_TEST") != "1" {
		t.Skip("isolated kernel fixture required")
	}
	cmdline, e := os.ReadFile("/proc/cmdline")
	if e != nil || !strings.Contains(string(cmdline), "avm_offline=1") {
		t.Fatal("isolated kernel guard")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir, e := os.MkdirTemp("/mnt/ssd-pool", "incremental-")
	if e != nil {
		t.Fatal(e)
	}
	b := newEmbedded(t)
	id := restoreUUID(model.ID())
	disks := ""
	for i := 0; i < 2; i++ {
		path := filepath.Join(dir, fmt.Sprintf("source-%d.qcow2", i))
		for _, args := range [][]string{{"qemu-img", "create", "-f", "qcow2", path, "16M"}, {"qemu-io", "-f", "qcow2", "-c", "write -P 61 0 262144", path}} {
			out, e := exec.Command(args[0], args[1:]...).CombinedOutput()
			if e != nil {
				t.Fatal(string(out), e)
			}
		}
		disks += fmt.Sprintf(`<disk type="file" device="disk"><driver name="qemu" type="qcow2"/><source file="%s"/><target dev="vd%c" bus="virtio"/></disk>`, path, 'a'+i)
	}
	domain := fmt.Sprintf(`<domain type="qemu"><name>avm-incremental-%s</name><uuid>%s</uuid><memory unit="MiB">64</memory><vcpu>1</vcpu><os><type arch="x86_64" machine="q35">hvm</type></os><devices>%s<video><model type="none"/></video></devices></domain>`, model.ID()[:8], id, disks)
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if e := os.WriteFile(p, []byte(content), 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	if _, e = b.command("define", write("domain.xml", domain)); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { b.command("destroy", id); b.command("undefine", id, "--checkpoints-metadata") })
	if _, e = b.command("start", id); e != nil {
		t.Fatal(e)
	}
	client := &virt.Client{Runner: b}
	parentID := model.ID()
	parents := make([]*os.File, 2)
	parentHashes := make([]string, 2)
	file := func(name string) *os.File {
		f, e := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	hashFile := func(f *os.File) string {
		raw, e := os.ReadFile(f.Name())
		if e != nil {
			t.Fatal(e)
		}
		return fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	for round := 0; round < 3; round++ {
		point := parentID
		if round > 0 {
			point = model.ID()
		}
		if round > 0 {
			var blocks struct {
				Return []struct {
					QDev     string `json:"qdev"`
					Inserted struct {
						Node string `json:"node-name"`
					} `json:"inserted"`
				} `json:"return"`
			}
			raw, e := b.command("qemu-monitor-command", id, `{"execute":"query-block"}`)
			if start := bytes.Index(raw, []byte(`{"return":`)); start >= 0 {
				raw = raw[start:]
			}
			if e != nil || json.Unmarshal(raw, &blocks) != nil || len(blocks.Return) != 2 {
				t.Fatal("block inventory", string(raw), e)
			}
			for _, block := range blocks.Return {
				for _, action := range []string{fmt.Sprintf("write -P %d 0 65536", 37+round), "write -z 65536 65536"} {
					out, e := b.command("qemu-monitor-command", id, "--hmp", fmt.Sprintf("qemu-io -d %s \"%s\"", block.QDev, action))
					if e != nil || len(bytes.TrimSpace(out)) != 0 {
						t.Fatal("guest IO simulation", string(out), e)
					}
				}
			}
		}
		capture, e := client.CaptureLive(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		socket := filepath.Join(b.dir, "backup.sock")
		boundary, e := virt.NewBoundary(capture, dir, socket, point)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := xml.Marshal(boundary)
		if e != nil {
			t.Fatal(e)
		}
		backup := string(raw)
		if round > 0 {
			backup = strings.Replace(backup, "<server", "<incremental>avm-"+parentID+"</incremental><server", 1)
			backup = strings.ReplaceAll(backup, `backup="yes"`, `backup="yes" exportbitmap="avm-`+point+`"`)
		}
		checkpoint := `<domaincheckpoint><name>avm-` + point + `</name><disks><disk name="vda" checkpoint="bitmap"/><disk name="vdb" checkpoint="bitmap"/></disks></domaincheckpoint>`
		if _, e = b.command("backup-begin", id, write(fmt.Sprintf("backup-%d.xml", round), backup), write(fmt.Sprintf("checkpoint-%d.xml", round), checkpoint)); e != nil {
			t.Fatal("begin", e)
		}
		for i, disk := range capture.Disks {
			export := "avm-" + point + "-" + disk.Target
			if round == 0 {
				parents[i] = file(fmt.Sprintf("base-%d.raw", i))
				parents[i].Truncate(disk.Bytes)
				if e = virt.CopyExport(ctx, socket, export, parents[i]); e != nil {
					t.Fatal(e)
				}
				parentHashes[i] = hashFile(parents[i])
				continue
			}
			nbd, e := incremental.Open(ctx, socket, export, "avm-"+point, disk.Bytes)
			if e != nil {
				t.Fatal("NBD", e)
			}
			header := incremental.Header{Version: 2, Boundary: point, ParentSet: parentID, ParentManifest: fmt.Sprintf("%x", sha256.Sum256([]byte(parentID))), ParentDiskSHA256: parentHashes[i], Checkpoint: "avm-" + parentID, Target: disk.Target, VirtualSize: disk.Bytes}
			// Fail after the header and part of a changed block. No usable seal
			// may be returned; reading the same owned boundary again must work.
			partial := file(fmt.Sprintf("interrupted-%d-%d.avm", round, i))
			failed, err := incremental.Capture(ctx, nbd, &interruptedIncrementalWriter{partial, 1024}, header)
			if err == nil || failed.SHA256 != "" {
				t.Fatal("interrupted artifact was sealed")
			}
			delta := file(fmt.Sprintf("delta-%d-%d.avm", round, i))
			seal, e := incremental.Capture(ctx, nbd, delta, header)
			nbd.Close()
			if e != nil {
				t.Fatal("capture", e)
			}
			if seal.ChangedBytes != 131072 || seal.ZeroBytes != 65536 || seal.Bytes >= 131072 {
				t.Fatalf("unexpected incremental ranges %+v", seal)
			}
			if e = delta.Sync(); e != nil {
				t.Fatal(e)
			}
			// Simulate a fresh process: reopen the persisted delta and parent.
			stored, e := os.Open(delta.Name())
			if e != nil {
				t.Fatal(e)
			}
			parent, e := os.Open(parents[i].Name())
			if e != nil {
				t.Fatal(e)
			}
			result := file(fmt.Sprintf("restored-%d-%d.raw", round, i))
			got, e := incremental.Apply(ctx, parent, stored, result, header, seal)
			parent.Close()
			stored.Close()
			if e != nil {
				t.Fatal("restore", e)
			}
			full := file(fmt.Sprintf("oracle-%d-%d.raw", round, i))
			full.Truncate(disk.Bytes)
			if e = virt.CopyExport(ctx, socket, export, full); e != nil {
				t.Fatal("full oracle", e)
			}
			if got != hashFile(full) || got != hashFile(result) {
				t.Fatal("reconstructed disk differs from independent full boundary")
			}
			t.Logf("round=%d disk=%s changed=%d zero=%d stored=%d capacity=%d SHA256=%s", round, disk.Target, seal.ChangedBytes, seal.ZeroBytes, seal.Bytes, disk.Bytes, got)
			missing, e := incremental.Open(ctx, socket, export, "avm-"+model.ID(), disk.Bytes)
			if missing != nil {
				missing.Close()
			}
			if e == nil {
				t.Fatal("accepted missing bitmap")
			}
			parents[i] = result
			parentHashes[i] = got
		}
		if _, e = b.command("domjobabort", id); e != nil {
			t.Fatal(e)
		}
		for attempt := 0; attempt < 40; attempt++ {
			if client.IdleDomainJob(ctx, id) == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if e = client.IdleDomainJob(ctx, id); e != nil {
			t.Fatal(e)
		}
		parentID = point
		if round == 1 {
			// QEMU process termination and a new instance, without touching the
			// enclosing kernel or system driver. Persistent checkpoints survive.
			if _, e = b.command("destroy", id); e != nil {
				t.Fatal(e)
			}
			if _, e = b.command("start", id); e != nil {
				t.Fatal(e)
			}
		}
	}

	repository := filepath.Join(dir, "repository")
	if e = os.Mkdir(repository, 0700); e != nil {
		t.Fatal(e)
	}
	coordinator := &Coordinator{Virt: client, BackupDirectory: func() string { return repository }}
	// A stopped second definition must not share a disk whose bitmap metadata
	// this workflow would modify. No second guest is started.
	otherID := restoreUUID(model.ID())
	otherXML := strings.Replace(domain, id, otherID, 1)
	startName := strings.Index(otherXML, "<name>")
	endName := strings.Index(otherXML, "</name>")
	otherXML = otherXML[:startName] + "<name>avm-shared-" + model.ID()[:8] + otherXML[endName:]
	if _, e = b.command("define", write("shared-domain.xml", otherXML)); e != nil {
		t.Fatal(e)
	}
	if _, e = coordinator.Preview(ctx, model.Change{VMID: id, Kind: "backup.incremental", Mode: "base", Value: "crash"}); e == nil {
		t.Fatal("shared source admitted")
	}
	if _, e = b.command("undefine", otherID); e != nil {
		t.Fatal(e)
	}
	firstAuto, e := coordinator.Preview(ctx, model.Change{VMID: id, Kind: "backup.incremental", Mode: "auto", Value: "crash"})
	if e != nil || firstAuto.Before["parent"] != "" {
		t.Fatal("initial automatic base", e)
	}
	engine, store := verificationEngine(t, coordinator)
	run := func(ch model.Change) model.Plan {
		p, e := engine.Preview(ctx, ch)
		if e != nil {
			t.Fatal("workflow preview", e)
		}
		j, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal(e)
		}
		j = waitForVerification(t, store, j.ID, 30*time.Second)
		if j.State != "succeeded" {
			t.Fatal("workflow", j.State, j.Code, j.Message)
		}
		t.Log("durable task", ch.Kind, j.Code)
		return p
	}
	base := run(model.Change{VMID: id, Kind: "backup.incremental", Mode: "base", Value: "crash"})
	raw, e := b.command("qemu-monitor-command", id, `{"execute":"query-block"}`)
	if e != nil {
		t.Fatal(e)
	}
	var guestBlocks struct {
		Return []struct {
			QDev string `json:"qdev"`
		} `json:"return"`
	}
	if json.Unmarshal(raw, &guestBlocks) != nil {
		t.Fatal("block identities", string(raw))
	}
	for _, disk := range guestBlocks.Return {
		if out, e := b.command("qemu-monitor-command", id, "--hmp", fmt.Sprintf("qemu-io -d %s \"write -P 44 131072 65536\"", disk.QDev)); e != nil || len(out) != 0 {
			t.Fatal(string(out), e)
		}
	}
	next := run(model.Change{VMID: id, Kind: "backup.incremental", Mode: "next", Target: base.ID, Value: "crash"})
	independent := run(model.Change{VMID: id, Kind: "backup.materialize", Mode: "standalone", Target: next.ID})
	r, e := OpenRepository(repository)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	restored, e := r.Verify(ctx, independent.ID)
	if e != nil || restored.Status != "integrity_checked" {
		t.Fatal(restored, e)
	}
	last, e := r.readIncremental(next.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, disk := range last.Point.Disks {
		for _, a := range restored.Manifest.Artifacts {
			if a.Target == disk.Target && restored.Manifest.Checksums[a.Name] != disk.ImageSHA256 {
				t.Fatal("materialized digest mismatch")
			}
		}
	}
	list, e := r.List(ctx)
	if e != nil || len(list) != 3 {
		t.Fatal("shared catalogue", list, e)
	}
	if _, e := coordinator.Preview(ctx, model.Change{VMID: id, Kind: "snapshot.create", Mode: "external", Target: "blocked"}); e == nil || !strings.Contains(e.Error(), "checkpoint tracking") {
		t.Fatal("snapshot chain guard", e)
	}
	auto, e := coordinator.Preview(ctx, model.Change{VMID: id, Kind: "backup.incremental", Mode: "auto", Value: "crash"})
	if e != nil || auto.Before["parent"] != next.ID {
		t.Fatal("scheduled continuation", auto, e)
	}
	if _, e = r.Read(next.ID); !os.IsNotExist(e) {
		t.Fatal("dependent point masquerades as independent v1 set", e)
	}
	// Fail after libvirt accepted the boundary, before any completion marker.
	// Reopening the repository simulates coordinator loss; inspect must observe
	// the retained checkpoint and incomplete artifacts without replaying them.
	interrupted := model.Job{ID: model.ID(), Plan: auto}
	_, _, e = coordinator.RunWorkflow(ctx, interrupted, func(stage string) error {
		if stage == "incremental_capture_vda" {
			return errors.New("injected coordinator interruption")
		}
		return nil
	})
	if e == nil {
		t.Fatal("interruption ignored")
	}
	if _, e = r.readIncremental(auto.ID); e == nil {
		t.Fatal("interrupted capture published")
	}
	observed, e := coordinator.InspectWorkflow(ctx, interrupted)
	if e != nil || observed["canResolve"] != true || observed["outcomes"].(map[string]string)["point"] != "incomplete" {
		t.Fatal(observed, e)
	}
	if _, e = coordinator.Preview(ctx, auto.Change); e == nil || !strings.Contains(e.Error(), "incomplete") {
		t.Fatal("schedule resumed incomplete capture", e)
	}
	// A reviewed manual continuation still uses the last complete parent.
	continued := run(model.Change{VMID: id, Kind: "backup.incremental", Mode: "next", Target: next.ID, Value: "crash"})
	if m, e := r.readIncremental(continued.ID); e != nil || m.Point.Parent != next.ID {
		t.Fatal(m, e)
	}
	if _, e = b.command("checkpoint-delete", id, "avm-"+continued.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = coordinator.Preview(ctx, model.Change{VMID: id, Kind: "backup.incremental", Mode: "next", Target: continued.ID, Value: "crash"}); e == nil {
		t.Fatal("missing checkpoint accepted")
	}
	// Deleting tracking metadata cannot invalidate already captured restore data.
	run(model.Change{VMID: id, Kind: "backup.materialize", Mode: "standalone", Target: continued.ID})
	t.Log("INCREMENTAL_INTERRUPTION_PASS: incomplete boundary retained, owned export ended, automatic continuation blocked, manual continuation and checkpoint-independent reconstruction verified")
	t.Log("INCREMENTAL_WORKFLOW_PASS: guarded base, delta, independent materialization, shared catalogue and snapshot conflict guard")
	nativeIncrementalCleanup(t, ctx, b, client, id, dir)
	t.Log("INCREMENTAL_DATA_PLANE_PASS: two QCOW2 disks, full plus two dirty-bitmap deltas, explicit zeros, interrupted capture, QEMU restart and independent full-image equality")
}

func nativeIncrementalCleanup(t *testing.T, ctx context.Context, b *embeddedSession, client *virt.Client, id, dir string) {
	t.Helper()
	// Discard tracking from the completed, separate data-plane fixtures on this
	// disposable VM. Production qemu:///system is never used by this runner.
	names, e := client.BackupCheckpoints(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range names {
		if _, e = b.command("checkpoint-delete", id, name); e != nil {
			t.Fatal(e)
		}
	}
	path := filepath.Join(dir, "chain-retention")
	if e = os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	c := &Coordinator{Virt: client, BackupDirectory: func() string { return path }}
	engine, store := verificationEngine(t, c)
	c.CheckIdle = store.RetentionIdle
	c.Unused = client.UnreferencedBackupFiles
	run := func(ch model.Change) model.Plan {
		t.Helper()
		p, e := engine.Preview(ctx, ch)
		if e != nil {
			t.Fatal("cleanup preview", e)
		}
		j, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal(e)
		}
		j = waitForVerification(t, store, j.ID, 40*time.Second)
		if j.State != "succeeded" {
			t.Fatal("cleanup workflow", j.Stage, j.State, j.Message)
		}
		return p
	}
	capture := func(mode, parent string) model.Plan {
		return run(model.Change{Kind: "backup.incremental", VMID: id, Mode: mode, Target: parent, Value: "crash"})
	}
	old := capture("base", "")
	oldNext := capture("next", old.ID)
	kept := capture("base", "")
	keptNext := capture("next", kept.ID)

	// Change guest blocks after the retained checkpoint, before pruning its older
	// metadata ancestors. The next delta must still include those dirty ranges.
	beforeCopy := run(model.Change{Kind: "backup.materialize", VMID: id, Mode: "standalone", Target: keptNext.ID})
	beforeRepo, e := OpenRepository(path)
	if e != nil {
		t.Fatal(e)
	}
	beforeSet, e := beforeRepo.Verify(ctx, beforeCopy.ID)
	beforeRepo.Close()
	if e != nil {
		t.Fatal(e)
	}
	expectedImages := map[string]string{}
	for _, a := range beforeSet.Manifest.Artifacts {
		if a.Role != "disk" {
			continue
		}
		data, e := os.ReadFile(filepath.Join(path, "set-"+beforeCopy.ID, a.Name))
		if e != nil {
			t.Fatal(e)
		}
		copy(data[524288:589824], bytes.Repeat([]byte{97}, 65536))
		expectedImages[a.Target] = incSHA(data)
	}
	raw, e := b.command("qemu-monitor-command", id, `{"execute":"query-block"}`)
	if e != nil {
		t.Fatal(e)
	}
	var blocks struct {
		Return []struct {
			QDev string `json:"qdev"`
		} `json:"return"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		t.Fatal("block inventory")
	}
	for _, disk := range blocks.Return {
		out, e := b.command("qemu-monitor-command", id, "--hmp", fmt.Sprintf("qemu-io -d %s \"write -P 97 524288 65536\"", disk.QDev))
		if e != nil || len(out) != 0 {
			t.Fatal(string(out), e)
		}
	}
	cleanup := model.Change{Kind: "backup.prune-chains", Mode: "whole-chains", VMID: id, Value: "1"}
	preview, e := c.Preview(ctx, cleanup)
	if e != nil {
		t.Fatal(e)
	}
	// Fail after one checkpoint was actually deleted, before the next command.
	j := model.Job{ID: model.ID(), Plan: preview}
	calls := 0
	if _, _, e = c.RunWorkflow(ctx, j, func(stage string) error {
		j.Stage = stage
		if strings.HasPrefix(stage, "chain_checkpoint_") {
			calls++
			if calls == 2 {
				return errors.New("interrupted checkpoint retirement")
			}
		}
		return nil
	}); e == nil {
		t.Fatal("checkpoint interruption ignored")
	}
	observed, e := c.InspectWorkflow(ctx, j)
	if e != nil || observed["canResolve"] != true {
		t.Fatal(observed, e)
	}
	r, e := OpenRepository(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	for _, point := range []string{old.ID, oldNext.ID, kept.ID, keptNext.ID} {
		if _, e = r.readIncremental(point); e != nil {
			t.Fatal("data deleted before tracking confirmed", e)
		}
	}
	run(cleanup)
	for _, point := range []string{old.ID, oldNext.ID} {
		if _, e = r.incRoot(point); !os.IsNotExist(e) {
			t.Fatal("old chain retained", e)
		}
	}
	names, e = client.BackupCheckpoints(ctx, id)
	if e != nil || len(names) != 2 {
		t.Fatal(names, e)
	}
	after := capture("next", keptNext.ID)
	materialized := run(model.Change{Kind: "backup.materialize", VMID: id, Mode: "standalone", Target: after.ID})
	set, e := r.Verify(ctx, materialized.ID)
	if e != nil || set.Status != "integrity_checked" {
		t.Fatal(set, e)
	}
	m, e := r.readIncremental(after.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, disk := range m.Point.Disks {
		if expectedImages[disk.Target] != disk.ImageSHA256 {
			t.Fatal("dirty blocks lost during checkpoint retirement", disk.Target)
		}
		for _, a := range set.Manifest.Artifacts {
			if a.Target == disk.Target && set.Manifest.Checksums[a.Name] != disk.ImageSHA256 {
				t.Fatal("retained chain reconstruction differs")
			}
		}
	}
	replacement := capture("base", "")
	preview, e = c.Preview(ctx, cleanup)
	if e != nil {
		t.Fatal(e)
	}
	j = model.Job{ID: model.ID(), Plan: preview}
	if _, _, e = c.RunWorkflow(ctx, j, func(stage string) error {
		j.Stage = stage
		if strings.HasPrefix(stage, "chain_unlink_") {
			return errors.New("interrupted quarantined unlink")
		}
		return nil
	}); e == nil {
		t.Fatal("quarantine interruption ignored")
	}
	observed, e = c.InspectWorkflow(ctx, j)
	if e != nil || observed["canResolve"] != true {
		t.Fatal(observed, e)
	}
	if _, e = c.Preview(ctx, model.Change{Kind: "backup.incremental", VMID: id, Mode: "auto", Value: "crash"}); e == nil {
		t.Fatal("capture bypassed pending retirement")
	}
	inventory, e := r.List(ctx)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, s := range inventory {
		if s.Mode == "incremental-retirement" && s.ID == preview.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("interrupted cleanup hidden from both backup views")
	}
	run(model.Change{Kind: "backup.prune-chains", Mode: "resume", VMID: id, Target: preview.ID})
	capture("next", replacement.ID)
	// Opt-in scheduled rotation: two points per chain, retain one complete chain.
	c.ChainPolicy = func(string) incremental.Retention { return incremental.Retention{Keep: 1, BaseEvery: 2} }
	rotated := capture("auto", "")
	if rotated.Before["parent"] != "" {
		t.Fatal("automatic base rotation did not occur")
	}
	names, e = client.BackupCheckpoints(ctx, id)
	if e != nil || len(names) != 1 || names[0] != "avm-"+rotated.ID {
		t.Fatal("automatic retention", names, e)
	}
	continued := capture("auto", "")
	if continued.Before["parent"] != rotated.ID {
		t.Fatal("automatic continuation after cleanup")
	}
	run(model.Change{Kind: "backup.materialize", VMID: id, Mode: "standalone", Target: continued.ID})
	t.Log("INCREMENTAL_CHAIN_CLEANUP_PASS: complete old chains removed, retained checkpoint continued, reconstructed SHA-256 verified, checkpoint and quarantine interruptions inspected, explicit resume and automatic base rotation/retention passed")
}
