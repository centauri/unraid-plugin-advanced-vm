// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/scheduler"
	"unraid-advanced-vm/internal/virt"
)

//go:embed testdata/linux-guest.sh
var guestBuilder string

// The native watchdog is a separate process. Only the four fixed guest-agent
// operations may cross this private test bridge into the isolated libvirt driver.
type guardBridge string
type guardReply struct {
	Data    []byte
	Failure string
}

func (r guardBridge) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" {
		return nil, errors.New("unexpected executable")
	}
	conn, e := net.DialTimeout("unix", string(r), time.Second)
	if e != nil {
		return nil, e
	}
	defer conn.Close()
	until, ok := ctx.Deadline()
	if ok {
		conn.SetDeadline(until)
	}
	if e = json.NewEncoder(conn).Encode(args); e != nil {
		return nil, e
	}
	var out guardReply
	if e = json.NewDecoder(conn).Decode(&out); e != nil {
		return nil, e
	}
	if out.Failure != "" {
		return nil, errors.New(out.Failure)
	}
	return out.Data, nil
}

func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == "-freeze-guard" && os.Args[3] == "-instance" {
		socket := os.Getenv("AVM_PRIVATE_GUARD_BRIDGE")
		if socket == "" {
			os.Exit(2)
		}
		signal.Ignore(syscall.SIGPIPE)
		if err := virt.FreezeGuard(&virt.Client{Runner: guardBridge(socket)}, os.Args[2], os.Args[4], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startGuardBridge(t *testing.T, b *embeddedSession, id string) string {
	t.Helper()
	path := filepath.Join(b.dir, "guard.sock")
	l, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, e := l.Accept()
			if e != nil {
				return
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(15 * time.Second))
				var args []string
				if json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&args) != nil {
					return
				}
				var out guardReply
				valid := false
				for _, suffix := range [][]string{{"--readonly", "domid", id}, {"qemu-agent-command", id, `{"execute":"guest-fsfreeze-freeze"}`, "--timeout", "5"}, {"qemu-agent-command", id, `{"execute":"guest-fsfreeze-thaw"}`, "--timeout", "6"}, {"qemu-agent-command", id, `{"execute":"guest-fsfreeze-status"}`, "--timeout", "3"}} {
					if len(args) > 3 && strings.Join(args[3:], "\x00") == strings.Join(suffix, "\x00") {
						valid = true
						break
					}
				}
				if valid {
					out.Data, e = b.Run(context.Background(), "virsh", args...)
					if e != nil {
						out.Failure = e.Error()
					}
				} else {
					out.Failure = "invalid test guard arguments"
				}

				_ = json.NewEncoder(conn).Encode(out)
			}()
		}
	}()
	return path
}

// Pace each interior commit in this private guest so status verification also
// sees a running block job on fast SSD storage.
type pacedSnapshotRunner struct {
	*embeddedSession
	sawCommit atomic.Bool
	t         *testing.T
}

func (r *pacedSnapshotRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "virsh" && slices.Contains(args, "blockcommit") && !slices.Contains(args, "--active") {
		args = append(slices.Clone(args), "--bandwidth", "1")
	}
	out, e := r.embeddedSession.Run(ctx, name, args...)
	if name == "virsh" && (slices.Contains(args, "blockjob") || slices.Contains(args, "blockcommit")) && (len(out) > 0 || e != nil) {
		r.t.Logf("Private block operation: %q, error %v", string(out), e)
	}
	if name == "virsh" && slices.Contains(args, "blockjob") && strings.Contains(string(out), "type=Block Commit") {
		r.sawCommit.Store(true)
	}
	return out, e
}

func TestNativeLinuxAgent(t *testing.T) {
	pool := os.Getenv("AVM_AGENT_FIXTURE")
	if pool == "" {
		t.Skip("explicit empty SSD pool fixture required")
	}
	files, e := os.ReadDir(pool)
	if e != nil || len(files) != 0 || !strings.HasPrefix(pool, "/mnt/ssd-pool/advanced-vm-test/agent-") {
		t.Fatal("invalid agent fixture", e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	b := newEmbedded(t)
	build := exec.CommandContext(ctx, "bash", "-c", guestBuilder)
	build.Dir = b.dir
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatal("guest image assembly", string(out), e)
	}
	id := restoreUUID(model.ID())
	disk := filepath.Join(pool, "guest.raw")
	repo := filepath.Join(pool, "backup")
	if e = os.Mkdir(repo, 0700); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command("mke2fs", "-q", "-t", "ext4", "-F", disk, "32M").CombinedOutput(); e != nil {
		t.Fatal(string(out), e)
	}
	domain := fmt.Sprintf(`<domain type="kvm"><name>avm-agent-%s</name><uuid>%s</uuid><memory unit="MiB">384</memory><vcpu>1</vcpu><os><type arch="x86_64" machine="pc">hvm</type><kernel>%s/kernel</kernel><initrd>%s/initrd.gz</initrd><cmdline>console=ttyS0 quiet panic=-1</cmdline></os><features><acpi/><apic/></features><devices><disk type="file" device="disk"><driver name="qemu" type="raw"/><source file="%s"/><target dev="vda" bus="virtio"/></disk><channel type="unix"><target type="virtio" name="org.qemu.guest_agent.0"/></channel><serial type="file"><source path="%s/console"/><target port="0"/></serial><video><model type="none"/></video></devices></domain>`, id[:8], id, b.dir, b.dir, disk, b.dir)
	xmlPath := filepath.Join(b.dir, "guest.xml")
	if e = os.WriteFile(xmlPath, []byte(domain), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("define", xmlPath); e != nil {
		t.Fatal(e)
	}
	defer func() {
		state, _ := b.command("domstate", id)
		if string(state) == "running" {
			if _, e := b.command("destroy", id); e != nil {
				t.Error(e)
			}
		}
		if _, e := b.command("undefine", id); e != nil {
			t.Error(e)
		}
	}()
	if _, e = b.command("start", id); e != nil {
		t.Fatal(e)
	}
	client := &virt.Client{Runner: b}
	ready := false
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if st, e := client.FreezeStatus(ctx, id); e == nil && st == "thawed" {
			ready = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !ready {
		out, _ := os.ReadFile(filepath.Join(b.dir, "console"))
		if len(out) > 2500 {
			out = out[len(out)-2500:]
		}
		t.Fatal("guest agent did not start", string(out))
	}
	t.Setenv("AVM_PRIVATE_GUARD_BRIDGE", startGuardBridge(t, b, id))
	c := &Coordinator{Virt: client, BackupDirectory: func() string { return repo }}
	change := model.Change{VMID: id, Kind: "backup.live", Mode: "live-disks", Value: "filesystem"}
	plan, e := c.Preview(ctx, change)
	if e != nil {
		t.Fatal("agent preview", e)
	}
	mutate := func(marker string) error {
		request := `{"execute":"guest-exec","arguments":{"path":"/bin/sh","arg":["-c","echo AFTER_BOUNDARY > /data/marker && /bin/sync"]}}`
		if marker == "GENERATION_2" {
			request = strings.Replace(request, "echo AFTER_BOUNDARY", "printf %2097152s pad > /data/pad && echo AFTER_BOUNDARY", 1)
		}
		request = strings.Replace(request, "AFTER_BOUNDARY", marker, 1)
		raw, e := b.command("qemu-agent-command", id, request)
		if e != nil {
			return e
		}
		var result struct {
			Return struct {
				PID int `json:"pid"`
			}
		}
		if json.Unmarshal(raw, &result) != nil || result.Return.PID <= 0 {
			return errors.New("guest write did not start")
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			raw, e = b.command("qemu-agent-command", id, fmt.Sprintf(`{"execute":"guest-exec-status","arguments":{"pid":%d}}`, result.Return.PID))
			var r struct {
				Return struct {
					Exited   bool
					Exitcode int
				}
			}
			if e != nil || json.Unmarshal(raw, &r) != nil {
				return errors.New("guest write status unavailable")
			}
			if r.Return.Exited {
				if r.Return.Exitcode != 0 {
					return errors.New("guest write failed")
				}
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.New("guest write timed out")
	}
	code, _, e := c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: plan}, func(stage string) error {
		if stage == "live_copy_disk_00" {
			state, e := client.FreezeStatus(ctx, id)
			if e != nil || state != "thawed" {
				return errors.New("guest still frozen during copy")
			}
			return mutate("AFTER_BOUNDARY")
		}
		return nil
	})
	if e != nil || code != "BACKUP_COMPLETED" {
		t.Fatal("filesystem backup", code, e)
	}
	captured := filepath.Join(repo, "set-"+plan.ID, "disk-00.raw")
	checkMarker := func(path, want string) {
		t.Helper()
		out, e := exec.Command("debugfs", "-R", "cat /marker", path).CombinedOutput()
		if e != nil || !strings.Contains(string(out), want) {
			t.Fatal("filesystem marker", out, e)
		}
	}
	checkMarker(captured, "BEFORE_BOUNDARY")
	// Close the coordinator pipe while the disposable Linux guest is frozen.
	instance := plan.Before["instance"]
	exe, _ := os.Executable()
	child := exec.Command(exe, "-freeze-guard", id, "-instance", instance)
	in, _ := child.StdinPipe()
	out, _ := child.StdoutPipe()
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	readyLine := make([]byte, len("frozen\n"))
	if _, e = io.ReadFull(out, readyLine); e != nil {
		in.Close()
		child.Wait()
		t.Fatal("guard start", e)
	}
	if string(readyLine) != "frozen\n" {
		t.Fatal("unexpected guard response")
	}
	in.Close()
	if e = child.Wait(); e == nil {
		t.Fatal("disconnect reported success")
	}
	if state, e := client.FreezeStatus(ctx, id); e != nil || state != "thawed" {
		t.Fatal("watchdog failed to thaw", state, e)
	}
	state := filepath.Join(pool, "state")
	catalog := filepath.Join(pool, "catalogue")
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	client.CatalogueRoot = catalog
	c.StateDirectory = func() string { return state }
	c.SnapshotWritable = true
	eng, store := verificationEngine(t, c)
	c.CheckIdle = store.RetentionIdle
	shot := model.Change{VMID: id, Kind: "snapshot.create", Mode: "external", Target: "WriteProof"}
	for _, kind := range []string{"snapshot.create", "snapshot.prune"} {
		if kind == "snapshot.prune" {
			if e = mutate("AFTER_SNAPSHOT"); e != nil {
				t.Fatal(e)
			}
			shot.Kind = kind
			shot.Mode = "commit"
		}
		q, e := eng.Preview(ctx, shot)
		if e != nil {
			t.Fatal(kind, "review", e)
		}
		j, e := eng.Submit(ctx, q.ID, q.ID)
		if e != nil {
			t.Fatal(kind, "submit", e)
		}
		done := waitVerification(t, store, j.ID)
		if done.State != "succeeded" {
			t.Fatal(kind, done.Code, done.Stage, done.Message)
		}
	}
	// Four distinct point-in-time filesystem states, with automatic keep-two.
	paced := &pacedSnapshotRunner{embeddedSession: b, t: t}
	client.Runner = paced
	c.SnapshotKeep = func(string) int { return 2 }
	var chain virt.CheckpointChain
	var overlays []string
	r, e := OpenRepository(state)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	schedule := scheduler.Spec{VMID: id, Capture: "snapshot", Keep: 2, Enabled: true, Timezone: "UTC", Time: "04:00", Weekdays: []int{0, 1, 2, 3, 4, 5, 6}}
	schedules, e := scheduler.Open(state)
	if e != nil {
		t.Fatal(e)
	}
	defer schedules.Close()
	runner := scheduler.Runner{Store: schedules, Lookup: func(key string) (string, error) { j, e := store.ByKey(key); return j.ID, e }, Dispatch: func(ctx context.Context, s scheduler.Spec, run scheduler.Run) (string, error) {
		change, e := s.Occurrence(run.Due)
		if e != nil {
			return "", e
		}
		plan, e := eng.Preview(ctx, change)
		if e != nil {
			return "", e
		}
		j, e := eng.Submit(ctx, plan.ID, run.Key)
		return j.ID, e
	}}
	due := time.Date(2026, 11, 15, 4, 0, 0, 0, time.UTC)
	if e = runner.Tick(ctx, []scheduler.Spec{schedule}, due.Add(-time.Minute), ""); e != nil {
		t.Fatal(e)
	}
	for n := 1; n <= 4; n++ {
		marker := fmt.Sprintf("GENERATION_%d", n)
		if e = mutate(marker); e != nil {
			t.Fatal(e)
		}
		now := due.AddDate(0, 0, n-1)
		if e = runner.Tick(ctx, []scheduler.Spec{schedule}, now, ""); e != nil {
			t.Fatal(e)
		}
		runs, e := schedules.Runs(false)
		if e != nil || len(runs) != n || runs[0].State != "submitted" {
			t.Fatal("due occurrence", n, runs, e)
		}
		done := waitForVerification(t, store, runs[0].JobID, 30*time.Second)
		if done.State != "succeeded" || done.Code != "SNAPSHOT_CREATED" {
			t.Fatal(n, done.Stage, done.Message)
		}
		if e = runner.Tick(ctx, []scheduler.Spec{schedule}, now.Add(time.Second), ""); e != nil {
			t.Fatal(e)
		}
		chain, _, e = loadChain(r, id)
		if e != nil || len(chain) != min(n, 2) {
			t.Fatal("retained count", n, e)
		}
		overlays = append(overlays, chain[len(chain)-1].Disks[0].Overlay)
	}
	if !paced.sawCommit.Load() {
		t.Fatal("did not observe a running native interior commit")
	}
	timeline, err := client.Snapshots(ctx, id)
	if err != nil || !timeline.Complete || len(timeline.Entries) != 2 {
		t.Fatal("rotated native timeline", err, timeline.Warnings, len(timeline.Entries))
	}
	parents := map[string]string{chain[0].Name: "Base", chain[1].Name: chain[0].Name}
	for _, entry := range timeline.Entries {
		if parent, ok := parents[entry.Name]; !ok || entry.Parent != parent || !entry.Recognized || entry.Source != "native" {
			t.Fatal("incorrect retained native point", entry.Name, entry.Parent)
		}
	}
	rollback := model.Change{Kind: "snapshot.restore", VMID: id, Mode: "stopped-disks", Target: chain[0].Name}
	if _, e = eng.Preview(ctx, rollback); e == nil {
		t.Fatal("snapshot restore accepted running guest")
	}
	if e = mutate("CURRENT_GUEST"); e != nil {
		t.Fatal(e)
	}
	if _, e = b.command("destroy", id); e != nil {
		t.Fatal(e)
	}
	for _, path := range overlays[:2] {
		if _, e = os.Lstat(path); !os.IsNotExist(e) {
			t.Fatal("old layer remains")
		}
	}
	for i, path := range []string{disk, chain[1].Disks[0].Base, chain[1].Disks[0].Overlay} {
		format := "qcow2"
		if i == 0 {
			format = "raw"
		}
		flat := filepath.Join(pool, fmt.Sprintf("inspect-%d.raw", i))
		if out, e := exec.Command("qemu-img", "convert", "-f", format, "-O", "raw", path, flat).CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
		checkMarker(flat, []string{"GENERATION_3", "GENERATION_4", "CURRENT_GUEST"}[i])
	}
	safety := ""
	for i, want := range []string{"GENERATION_3", "CURRENT_GUEST"} {
		if i == 1 {
			rollback.Target = safety
		}
		p, e := eng.Preview(ctx, rollback)
		if e != nil {
			raw, _ := client.StoppedXML(ctx, id)
			start := strings.Index(raw, "<disk ")
			end := strings.Index(raw, "</disk>")
			if start >= 0 && end > start {
				t.Log("Private guest saved disk XML", raw[start:end+7])
			}
			t.Fatal("rollback review", e)
		}
		j, e := eng.Submit(ctx, p.ID, p.ID)
		if e != nil {
			t.Fatal("rollback submit", e)
		}
		done := waitForVerification(t, store, j.ID, 60*time.Second)
		if done.Code != "SNAPSHOT_RESTORED" || done.State != "succeeded" {
			t.Fatal(done.Stage, done.Message)
		}
		again, e := eng.Submit(ctx, p.ID, p.ID)
		if e != nil || again.ID != j.ID {
			t.Fatal("rollback replay", e)
		}
		safety = p.Before["safetyPoint"]
		v, e := client.VM(ctx, id)
		if e != nil || v.UUID != id || v.State != "shut off" {
			t.Fatal("rollback VM", v.State, e)
		}
		flat := filepath.Join(pool, fmt.Sprintf("restored-%d.raw", i))
		if out, e := exec.Command("qemu-img", "convert", "-f", "qcow2", "-O", "raw", v.Saved.Disks[0].Source, flat).CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
		checkMarker(flat, want)
		names, e := ManagedCheckpoints(state, id, client)
		if e != nil || len(names) != 3+i || names[len(names)-1].Name != safety {
			t.Fatal("restore point missing", names, e)
		}
		if _, e = b.command("start", id); e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(30 * time.Second)
		for {
			st, e := client.FreezeStatus(ctx, id)
			if e == nil && st == "thawed" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("restored guest did not boot", e)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if e = mutate("WRITE_AFTER_RESTORE"); e != nil {
			t.Fatal(e)
		}
		if _, e = b.command("destroy", id); e != nil {
			t.Fatal(e)
		}
		t.Log("Restored selected disk checkpoint and booted original Linux VM:", want)
	}
	t.Log("Four scheduled occurrences with keep-two retained distinct filesystem contents at points 3 and 4 and current guest data after two interior commits.")
	t.Log("A file written by the Linux guest into its external snapshot survived commit, pivot and overlay deletion.")
	t.Log("Linux ext4 froze at the boundary and thawed before disk copy. The backup and live source contained the expected different markers. Coordinator disconnect thawed the guest.")
}
