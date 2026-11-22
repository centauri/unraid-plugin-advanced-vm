// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

// An isolated, persistent embedded driver keeps asynchronous QEMU jobs alive
// between virsh commands. No test command opens the system driver.
type embeddedSession struct {
	dir string
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	mu  sync.Mutex
}

func newEmbedded(t *testing.T) *embeddedSession {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "avm-protection-")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("virsh", "-q", "-c", "qemu:///embed?root="+dir)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TERM=dumb", "COLUMNS=10000", "VIRSH_HISTSIZE=0", "VIRSH_HISTFILE=/dev/null")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	e := &embeddedSession{dir: dir, cmd: cmd, in: in, out: bufio.NewReader(pipe)}
	t.Cleanup(func() {
		fmt.Fprintln(in, "quit")
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
			return
		}
		os.RemoveAll(dir)
	})
	return e
}
func (e *embeddedSession) command(args ...string) ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	parts := []string{}
	for _, a := range args {
		if strings.ContainsAny(a, "'\n\r") {
			return nil, errors.New("unsupported test argument")
		}
		parts = append(parts, "'"+a+"'")
	}
	token := "AVMEND" + model.ID()
	if _, err := fmt.Fprintf(e.in, "%s\necho %s\n", strings.Join(parts, " "), token); err != nil {
		return nil, err
	}
	var raw []byte
	for len(raw) < 2<<20 {
		b, err := e.out.ReadByte()
		if err != nil {
			return nil, err
		}
		raw = append(raw, b)
		if len(raw) > len(token) && string(raw[len(raw)-len(token)-1:]) == "\n"+token {
			break
		}
	}
	if len(raw) >= 2<<20 {
		return nil, errors.New("test output overflow")
	}
	lines := strings.Split(string(raw), "\n")
	var out []string
	for i, line := range lines {
		if i == 0 || line == token || strings.HasPrefix(line, "virsh # ") || strings.Contains(line, "echo "+token) {
			continue
		}
		out = append(out, line)
	}
	result := strings.TrimSpace(strings.Join(out, "\n"))
	if strings.Contains(result, "error:") {
		return nil, fmt.Errorf("%s: %s", args[0], result)
	}
	return []byte(result), nil
}
func (e *embeddedSession) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "qemu-img" {
		return (virt.ExecRunner{}).Run(ctx, name, args...)
	}
	if name != "virsh" || len(args) < 4 || args[0] != "--connect" || args[1] != "qemu:///system" {
		return nil, errors.New("invalid fixture command")
	}
	args = args[3:]
	if args[0] == "--readonly" {
		args = args[1:]
	}
	return e.command(args...)
}
func (e *embeddedSession) RunInput(ctx context.Context, name string, data []byte, args ...string) ([]byte, error) {
	f, err := os.CreateTemp(e.dir, "input-*.xml")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()
	replaced := false
	for i, a := range args {
		if a == "/dev/stdin" {
			args[i] = f.Name()
			replaced = true
		}
	}
	if !replaced {
		return nil, errors.New("missing XML input")
	}
	return e.Run(ctx, name, args...)
}
func TestNativeLiveProtection(t *testing.T) {
	pool := os.Getenv("AVM_LIVE_FIXTURE")
	if pool == "" {
		t.Skip("explicit empty test pool directory required")
	}
	files, e := os.ReadDir(pool)
	if e != nil || len(files) != 0 || !strings.HasPrefix(pool, "/mnt/ssd-pool/advanced-vm-test/live-") {
		t.Fatal("invalid fixture path", e)
	}
	b := newEmbedded(t)
	id := restoreUUID(model.ID())
	name := "avm-live-" + model.ID()[:8]
	if out, e := b.command("list", "--all", "--uuid"); e != nil || len(out) != 0 {
		t.Fatal("embedded inventory", string(out), e)
	}
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Minute)
	defer stop()
	dir := filepath.Join(pool, "repository")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	disks := ""
	for idx, format := range []string{"raw", "qcow2"} {
		path := filepath.Join(pool, fmt.Sprintf("source-%d.%s", idx, format))
		if out, e := exec.Command("qemu-img", "create", "-f", format, path, "16M").CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
		if out, e := exec.Command("qemu-io", "-f", format, "-c", fmt.Sprintf("write -P %d 4096 4096", idx+41), path).CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
		disks += fmt.Sprintf(`<disk type="file" device="disk"><driver name="qemu" type="%s"/><source file="%s"/><target dev="vd%c" bus="virtio"/></disk>`, format, path, 'a'+idx)
	}
	domain := fmt.Sprintf(`<domain type="qemu"><name>%s</name><uuid>%s</uuid><genid/><metadata><avm:test xmlns:avm="urn:avm:test">preserve</avm:test></metadata><memory unit="MiB">64</memory><vcpu>1</vcpu><os><type arch="x86_64" machine="q35">hvm</type></os><devices>%s<video><model type="none"/></video></devices></domain>`, name, id, disks)
	xmlfile := filepath.Join(b.dir, "fixture.xml")
	if e = os.WriteFile(xmlfile, []byte(domain), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("define", xmlfile); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		state, e := b.command("domstate", id)
		if e != nil {
			t.Error(e)
			return
		}
		if string(state) != "shut off" {
			if _, e = b.command("destroy", id); e != nil {
				t.Error(e)
				return
			}
		}
		if _, e = b.command("undefine", id); e != nil {
			t.Error(e)
		}
	})
	if _, e = b.command("start", id); e != nil {
		t.Fatal(e)
	}
	client := &virt.Client{Runner: b}
	c := &Coordinator{Virt: client, BackupDirectory: func() string { return dir }}
	ch := model.Change{VMID: id, Kind: "backup.live", Mode: "live-disks", Value: "crash"}
	p, e := c.Preview(ctx, ch)
	if e != nil {
		t.Fatal("review", e)
	}
	code, msg, e := c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(s string) error { t.Log(s); return nil })
	if e != nil || code != "BACKUP_COMPLETED" {
		t.Fatal(code, msg, e)
	}
	r, e := OpenRepository(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = r.Verify(ctx, p.ID); e != nil {
		t.Fatal(e)
	}
	for idx := range 2 {
		f, e := os.Open(filepath.Join(dir, "set-"+p.ID, fmt.Sprintf("disk-%02d.raw", idx)))
		if e != nil {
			t.Fatal(e)
		}
		buf := make([]byte, 4096)
		_, e = f.ReadAt(buf, 4096)
		f.Close()
		if e != nil || string(buf) != strings.Repeat(string(rune(idx+41)), 4096) {
			t.Fatal("disk sentinel mismatch", idx, e)
		}
	}
	if _, e = client.CaptureLive(ctx, id); e != nil {
		t.Fatal(e)
	}
	ch.Value = "filesystem"
	if _, e = c.Preview(ctx, ch); e == nil {
		t.Fatal("missing guest agent silently downgraded")
	}
	t.Log("Two live disks verified from one backup, guest remained running, missing agent refused")
	state := filepath.Join(pool, "state")
	catalogue := filepath.Join(pool, "catalogue")
	for _, path := range []string{state, catalogue} {
		if e = os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	client.CatalogueRoot = catalogue
	c.StateDirectory = func() string { return state }
	c.SnapshotWritable = true
	engine, store := verificationEngine(t, c)
	c.CheckIdle = store.RetentionIdle
	snap := model.Change{VMID: id, Kind: "snapshot.create", Mode: "external", Target: "TestPoint", Value: "Native two-disk fixture"}
	perform := func(ch model.Change) model.Plan {
		t.Helper()
		p, e := engine.Preview(ctx, ch)
		if e != nil {
			t.Fatal("preview", ch.Kind, e)
		}
		if _, e = engine.SubmitReadOnly(ctx, p.ID, p.ID); e == nil {
			t.Fatal("write bypassed safety switch")
		}
		j, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal("submit", e)
		}
		again, e := engine.Submit(ctx, p.ID, p.ID)
		if e != nil || again.ID != j.ID {
			t.Fatal("idempotency failure", e)
		}
		done := waitForVerification(t, store, j.ID, 30*time.Second)
		if done.State != "succeeded" {
			t.Fatal(ch.Kind, done.Stage, done.Code, done.Message)
		}
		t.Log(ch.Kind, done.Code)
		return p
	}
	restoreDir := filepath.Join(pool, "restore")
	if e = os.Mkdir(restoreDir, 0700); e != nil {
		t.Fatal(e)
	}
	c.RestoreDirectory = func() string { return restoreDir }
	stage := perform(model.Change{VMID: id, Kind: "restore.stage", Mode: "isolated-validation", Target: p.ID})
	vmCopy := stage.Before["newVM"]
	perform(model.Change{VMID: id, Kind: "restore.define", Mode: "isolated-validation", Target: stage.ID})
	if vmCopy == id {
		t.Fatal("live-set recovery reused original identity")
	}
	stored, e := os.ReadFile(filepath.Join(stage.Before["directory"], "domain.xml"))
	if e != nil {
		t.Fatal(e)
	}
	if ok, e := client.VerifyIsolatedRestore(ctx, string(stored)); e != nil || !ok {
		t.Fatal("isolated copy readback", ok, e)
	}
	for idx := range 2 {
		filename := fmt.Sprintf("disk-%02d.raw", idx)
		if out, e := exec.Command("qemu-img", "compare", "-f", "raw", "-F", "raw", filepath.Join(stage.Before["directory"], filename), filepath.Join(dir, "set-"+p.ID, filename)).CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
	}
	if _, e = b.command("start", vmCopy); e != nil {
		t.Fatal(e)
	}
	if st, e := b.command("domstate", id); e != nil || string(st) != "running" {
		t.Fatal("original changed", string(st), e)
	}
	if _, e = b.command("destroy", vmCopy); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("undefine", vmCopy); e != nil {
		t.Fatal(e)
	}
	t.Log("Restored live BIOS backup to an isolated separate UUID, independently compared both disks, and started the recovery VM while the original continued running")
	created := perform(snap)
	timeline, e := client.Snapshots(ctx, id)
	ownedNames, oe := ManagedCheckpoints(state, id, client)
	if e != nil || !timeline.Complete || len(timeline.Entries) != 1 || !timeline.Entries[0].Recognized || oe != nil || len(ownedNames) != 1 || ownedNames[0].Name != snap.Target {
		t.Fatal("managed checkpoint missing from normal VM timeline", timeline, e)
	}
	if _, e = c.Preview(ctx, snap); e == nil {
		t.Fatal("accepted duplicate checkpoint name")
	}
	var owned virt.Checkpoint
	raw, e := os.ReadFile(filepath.Join(state, checkpointFile(id)))
	if e != nil || json.Unmarshal(raw, &owned) != nil {
		t.Fatal("missing ownership record", e)
	}
	if owned.ID != created.ID || len(owned.Disks) != 2 {
		t.Fatal("unexpected checkpoint record")
	}
	for _, d := range owned.Disks {
		if e = client.CheckDiskMap(ctx, owned, d, true); e != nil {
			t.Fatal(e)
		}
	}
	prune := model.Change{VMID: id, Kind: "snapshot.prune", Mode: "commit", Target: snap.Target}
	// A stopped second VM referring to the base is sufficient to block retirement.
	otherID := restoreUUID(model.ID())
	otherXML := filepath.Join(b.dir, "other.xml")
	other := strings.Replace(strings.Replace(domain, id, otherID, 1), name, name+"-ref", 1)
	if e = os.WriteFile(otherXML, []byte(other), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("define", otherXML); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Preview(ctx, prune); e == nil {
		t.Fatal("shared base accepted")
	}
	if _, e = b.command("undefine", otherID); e != nil {
		t.Fatal(e)
	}
	t.Log("Stopped second VM reference prevented pruning")
	perform(prune)
	for _, d := range owned.Disks {
		if e = client.CheckDiskMap(ctx, owned, d, false); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Lstat(d.Overlay); !os.IsNotExist(e) {
			t.Fatal("retired overlay remains")
		}
	}
	if _, e = c.Preview(ctx, prune); e == nil {
		t.Fatal("accepted replayed cleanup")
	}
	t.Log("Two external disk layers switched, catalogued, committed, pivoted and safely removed")

	// Lowering the keep count takes effect on a later successful creation.
	beforeLower := []virt.Checkpoint{}
	for _, label := range []string{"KeepOlder", "KeepMiddle"} {
		shot := snap
		shot.Target = label
		planned, e := plannedCheckpoint(perform(shot))
		if e != nil {
			t.Fatal(e)
		}
		beforeLower = append(beforeLower, planned)
	}
	c.SnapshotKeep = func(string) int { return 1 }
	names, e := ManagedCheckpoints(state, id, client)
	if e != nil || len(names) != 2 {
		t.Fatal("setting count retired existing points", names, e)
	}
	catchup := snap
	catchup.Target = "KeepNewest"
	perform(catchup)
	names, e = ManagedCheckpoints(state, id, client)
	if e != nil || len(names) != 1 || names[0].Name != catchup.Target {
		t.Fatal("lowered policy", names, e)
	}
	for _, removed := range beforeLower {
		for _, d := range removed.Disks {
			if _, e = os.Lstat(d.Overlay); !os.IsNotExist(e) {
				t.Fatal("obsolete disk overlay retained", e)
			}
		}
	}
	last := prune
	last.Target = catchup.Target
	perform(last)
	c.SnapshotKeep = nil
	t.Log("Lowering retention to one preserved both existing points until a third capture, then retired two oldest points across both disks.")
	first := perform(snap)
	snap.Target = "Younger"
	perform(snap)
	// Exercise both sides of the one-definition switch and the metadata-only
	// repair after native catalogue publication on a two-disk domain.
	if _, e = b.command("destroy", id); e != nil {
		t.Fatal(e)
	}
	for _, stage := range []string{"rollback_stage_01", "rollback_verify_definition", "snapshot_register", "rollback_registration_verified"} {
		change := model.Change{Kind: "snapshot.restore", Mode: "stopped-disks", Target: "Younger", VMID: id}
		p, e := c.Preview(ctx, change)
		if e != nil {
			t.Fatal(stage, e)
		}
		j := model.Job{ID: model.ID(), Plan: p}
		old, e := client.StoppedXML(ctx, id)
		if e != nil {
			t.Fatal(e)
		}
		injected := false
		_, _, e = c.RunWorkflow(ctx, j, func(at string) error {
			if at == stage {
				injected = true
				return errors.New("injected rollback interruption")
			}
			return nil
		})
		if e == nil || !injected {
			t.Fatal(stage, "failed to reach interruption", e)
		}
		if _, e = c.Preview(ctx, change); stage != "rollback_registration_verified" && e == nil {
			t.Fatal(stage, "accepted blind replay")
		}
		obs, e := c.InspectWorkflow(ctx, j)
		if e != nil {
			t.Fatal(stage, e)
		}
		want := "finish"
		if stage == "rollback_stage_01" {
			want = "abandon"
			current, e := client.StoppedXML(ctx, id)
			if e != nil || current != old {
				t.Fatal("partially staged disks changed the VM")
			}
		}
		if obs["rollbackAction"] != want || obs["canResolve"] != false {
			t.Fatal(stage, obs)
		}
		if _, e = c.ReconcileRollback(ctx, j, "stale"); e == nil {
			t.Fatal("stale recovery accepted")
		}
		done, e := c.ReconcileRollback(ctx, j, obs["revision"].(string))
		if e != nil || done != (want == "finish") {
			t.Fatal(stage, done, e)
		}
		// Simulate loss of the terminal job write after the recovery action.
		again, e := c.InspectWorkflow(ctx, j)
		if e != nil || again["rollbackAction"] != want {
			t.Fatal("terminal journal gap", again, e)
		}
		done, e = c.ReconcileRollback(ctx, j, again["revision"].(string))
		if e != nil || done != (want == "finish") {
			t.Fatal("metadata-only completion retry", done, e)
		}
		j.State = "failed"
		j.Code = "RESTORE_NOT_APPLIED"
		if done {
			j.State = "succeeded"
			j.Code = "SNAPSHOT_RESTORED"
		}
		c.ReleaseRollbackProof(j)
		if _, e = os.Stat(filepath.Join(state, rollbackReady(p))); !os.IsNotExist(e) {
			t.Fatal("terminal receipt retained", e)
		}
		if _, e = c.Preview(ctx, change); e != nil {
			t.Fatal("chain stayed blocked", e)
		}
		t.Log("Verified two-disk rollback interruption and explicit metadata recovery", stage, want)
	}
	if _, e = b.command("start", id); e != nil {
		t.Fatal(e)
	}
	// The older name remains the only eligible retirement point. A foreign
	// reference to its base also blocks scheduled creation before any new layer.
	prune.Target = "Younger"
	if _, e = c.Preview(ctx, prune); e == nil {
		t.Fatal("accepted younger retirement")
	}
	if _, e = b.command("define", otherXML); e != nil {
		t.Fatal(e)
	}
	c.SnapshotKeep = func(string) int { return 2 }
	snap.Target = "Newest"
	if _, e = c.Preview(ctx, snap); e == nil {
		t.Fatal("foreign reference permitted rotation")
	}
	if _, e = b.command("undefine", otherID); e != nil {
		t.Fatal(e)
	}
	pp, e := c.Preview(ctx, snap)
	if e != nil {
		t.Fatal(e)
	}
	j := model.Job{ID: model.ID(), Plan: pp}
	_, _, e = c.RunWorkflow(ctx, j, func(stage string) error {
		if stage == "snapshot_commit_01" {
			return errors.New("injected after first interior commit")
		}
		return nil
	})
	if e == nil {
		t.Fatal("expected interruption")
	}
	obs, e := c.InspectWorkflow(ctx, j)
	if e != nil || obs["canResolve"] != false {
		t.Fatal("unsafe acknowledgement", obs, e)
	}
	spec, e := plannedCheckpoint(first)
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range spec.Disks {
		if _, e = os.Stat(d.Overlay); e != nil {
			t.Fatal("partial commit removed a layer", e)
		}
	}
	if _, e = c.Preview(ctx, snap); e == nil {
		t.Fatal("partial commit can be blindly replayed")
	}
	t.Log("Interrupted scheduled retention after first interior commit retained both overlays and blocked further creation and acknowledgement")

}

// Run separately to check the real libvirt image mount without opening any
// production VM or writing a snapshot catalogue.
func TestNativeCatalogueStorage(t *testing.T) {
	if os.Getenv("AVM_INSPECT_NATIVE_CATALOGUE") != "1" {
		t.Skip("explicit read-only Unraid catalogue inspection required")
	}
	if err := host.CheckNoticeStorage(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Log("Read native notification configuration and verified RAM/pool archive storage without sending a notification")
	if err := (&virt.Client{}).CheckCatalogueStorage(); err != nil {
		t.Fatal(err)
	}
}
