// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/jobs"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/virt"
)

type moveTestRunner struct {
	*embeddedSession
	loseDefineReply atomic.Bool
}

func (s *moveTestRunner) RunInput(ctx context.Context, cmd string, data []byte, args ...string) ([]byte, error) {
	out, e := s.embeddedSession.RunInput(ctx, cmd, data, args...)
	if e == nil && len(args) > 3 && args[3] == "define" && s.loseDefineReply.Swap(false) {
		return nil, errors.New("injected loss of libvirt define response")
	}
	return out, e
}

// Exercise the production pinned client and framed receiver on a separate endpoint.
func moveSSH(t *testing.T, ctx context.Context, src string, target *Coordinator) (fleet.Peer, ssh.Signer) {
	t.Helper()
	signer := func() ssh.Signer {
		_, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		s, e := ssh.NewSignerFromKey(priv)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	key, client := signer(), signer()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if m.User() != "root" || !bytes.Equal(k.Marshal(), client.PublicKey().Marshal()) {
			return nil, errors.New("foreign identity")
		}
		return nil, nil
	}}
	cfg.AddHostKey(key)
	l, e := net.Listen("tcp", "127.0.0.1:0")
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
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(time.Minute))
				server, chans, reqs, e := ssh.NewServerConn(conn, cfg)
				if e != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					if ch.ChannelType() != "session" {
						ch.Reject(ssh.UnknownChannelType, "")
						continue
					}
					session, requests, e := ch.Accept()
					if e != nil {
						return
					}
					defer session.Close()
					for r := range requests {
						var cmd struct{ Command string }
						if r.Type != "exec" || ssh.Unmarshal(r.Payload, &cmd) != nil || cmd.Command != fleet.MoveCommand {
							r.Reply(false, nil)
							continue
						}
						r.Reply(true, nil)
						exit := uint32(0)
						if target.ServeMove(ctx, src, session, session) != nil {
							exit = 1
						}
						session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{exit}))
						return
					}
				}
			}()
		}
	}()
	return fleet.Peer{Label: "Second host", Address: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))}, client
}
func TestNativeOfflineHostMove(t *testing.T) {
	pool := os.Getenv("AVM_HOST_MOVE_FIXTURE")
	if pool == "" {
		t.Skip("requires disposable Unraid pool and two embedded libvirt instances")
	}
	if filepath.Dir(pool) != "/mnt/ssd-pool/advanced-vm-test" || !strings.HasPrefix(filepath.Base(pool), "host-move-") {
		t.Fatal("unexpected fixture")
	}
	files, e := os.ReadDir(pool)
	if e != nil || len(files) != 0 {
		t.Fatal("empty fixture required")
	}
	ns, _ := os.Readlink("/proc/self/ns/net")
	hostns, _ := os.Readlink("/proc/1/ns/net")
	if ns == hostns || ns == "" {
		t.Fatal("private network namespace required")
	}
	if out, e := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
	defer cancel()
	dir := func(s string) string {
		p := filepath.Join(pool, s)
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	a, b := newEmbedded(t), newEmbedded(t)
	transfer, instances := dir("exports"), dir("instances")
	source := &Coordinator{registrationDir: filepath.Join(a.dir, "etc/qemu"), Virt: &virt.Client{Runner: a, CatalogueRoot: dir("source-catalogue")}, MoveHost: strings.Repeat("a", 64), TransferDirectory: func() string { return transfer }, flatten: (virt.ExecRunner{}).Flatten}
	targetRunner := &moveTestRunner{embeddedSession: b}
	var permissions atomic.Int32
	dst := &Coordinator{MoveWritable: func(string) error {
		if permissions.Load() > 0 && permissions.Add(-1) == 0 {
			return errors.New("injected interruption before destination define")
		}
		return nil
	}, registrationDir: filepath.Join(b.dir, "etc/qemu"), Virt: &virt.Client{Runner: targetRunner, CatalogueRoot: dir("dest-catalogue")}, MoveHost: strings.Repeat("b", 64), InstanceDirectory: func() string { return instances }}
	peer, key := moveSSH(t, ctx, source.MoveHost, dst)
	source.MovePeers = func() []fleet.Peer { return []fleet.Peer{peer} }
	for _, cut := range []string{"transfer", "before_fence", "before_unregister", "after_unregister", "intent_only", "define_reply", "lost_reply", "complete"} {
		t.Run(cut, func(t *testing.T) {
			id := restoreUUID(model.ID())
			name := "avm-move-" + id[:8]
			disk := filepath.Join(pool, name+".raw")
			// BIOS boot sector writes itself to sector two. This proves which copy booted.
			image := make([]byte, 1<<20)
			copy(image, []byte{0xfa, 0xb8, 0xc0, 0x07, 0x8e, 0xd8, 0x8e, 0xc0, 0x31, 0xdb, 0xb8, 0x01, 0x03, 0xb9, 0x02, 0x00, 0x30, 0xf6, 0xcd, 0x13, 0xf4, 0xeb, 0xfd})
			copy(image[64:], id)
			image[510], image[511] = 0x55, 0xaa
			if e := os.WriteFile(disk, image, 0600); e != nil {
				t.Fatal(e)
			}
			raw := fmt.Sprintf("<domain type='kvm'><name>%s</name><uuid>%s</uuid><metadata><fixture xmlns='urn:avm:move'>preserve</fixture></metadata><memory unit='MiB'>64</memory><vcpu>1</vcpu><os><type arch='x86_64' machine='pc'>hvm</type><boot dev='hd'/></os><devices><disk type='file' device='disk'><driver name='qemu' type='raw'/><source file='%s'/><target dev='vda' bus='virtio'/></disk><video><model type='none'/></video></devices></domain>", name, id, disk)
			if cut == "complete" {
				qcow := disk + ".qcow2"
				if out, e := exec.Command("qemu-img", "convert", "-f", "raw", "-O", "qcow2", disk, qcow).CombinedOutput(); e != nil {
					t.Fatal(e, string(out))
				}
				raw = strings.Replace(raw, "type='raw'", "type='qcow2'", 1)
				raw = strings.Replace(raw, disk, qcow, 1)
			}
			if _, e := a.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate"); e != nil {
				t.Fatal(e)
			}
			if _, e := a.command("autostart", id); e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() {
				for _, v := range []*embeddedSession{a, b} {
					_, _ = v.command("destroy", id)
					_, _ = v.command("undefine", id)
				}
			})
			fault := true
			source.moveTransport = func(ctx context.Context, p fleet.Peer, r io.Reader) ([]byte, error) {
				// Preserve the actual wire framing. Truncate only the body or lose only the receipt.
				var n [4]byte
				if _, e := io.ReadFull(r, n[:]); e != nil {
					return nil, e
				}
				h := make([]byte, binary.BigEndian.Uint32(n[:]))
				if _, e := io.ReadFull(r, h); e != nil {
					return nil, e
				}
				var q moveRequest
				if e := json.Unmarshal(h, &q); e != nil {
					return nil, e
				}
				if cut == "transfer" && q.Op == "stage" && fault {
					r = io.LimitReader(r, int64(len(q.XML)+100))
				}
				if q.Op == "activate" && fault {
					if cut == "intent_only" {
						permissions.Store(2)
					}
					if cut == "define_reply" {
						targetRunner.loseDefineReply.Store(true)
					}
				}
				out, e := fleet.ExchangeMove(ctx, p, key, io.MultiReader(bytes.NewReader(n[:]), bytes.NewReader(h), r))
				if cut == "lost_reply" && q.Op == "activate" && fault && e == nil {
					return nil, errors.New("injected loss of activation receipt")
				}
				return out, e
			}
			p, e := source.Preview(ctx, model.Change{Kind: "vm.relocate", Mode: "offline", VMID: id, Target: peer.Label})
			if e != nil {
				t.Fatal("review", e)
			}
			journalPath := filepath.Join(pool, "operations-"+cut+".sqlite")
			openJournal := func() *journal.Store {
				s, e := journal.Open(journalPath, func() error { return nil })
				if e != nil {
					t.Fatal(e)
				}
				return s
			}
			store := openJournal()
			job := model.Job{ID: model.ID(), Key: p.ID, Plan: p, State: "running", Stage: "preflight", Updated: time.Now().UTC()}
			if _, e := store.Create(job); e != nil {
				t.Fatal(e)
			}
			code, _, e := source.RunWorkflow(ctx, job, func(stage string) error {
				if (cut == "before_fence" && stage == "host_move_disable_autostart") || (cut == "before_unregister" && stage == "host_move_unregister") || (cut == "after_unregister" && stage == "host_move_activate") {
					return errors.New("injected stop before checkpoint")
				}
				job.Stage = stage
				return store.Update(job)
			})
			if (cut == "complete") != (e == nil) {
				t.Fatal("unexpected workflow outcome", code, job.Stage, e)
			}
			fault = false
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			store = openJournal()
			engine := jobs.New(store, source)
			if e = engine.Start(ctx); e != nil {
				t.Fatal(e)
			}
			defer func() { engine.Stop(); store.Close() }()
			job, e = store.Get(job.ID)
			if e != nil || job.State != "recovery_required" {
				t.Fatal("journal did not retain interruption", e)
			}
			srcReg, e := source.registered(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			dstReg, e := dst.registered(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			srcAuto, e := source.auto(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			dstAuto, e := dst.auto(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			if srcReg != (cut == "transfer" || cut == "before_fence" || cut == "before_unregister") || dstReg != (cut == "complete" || cut == "lost_reply" || cut == "define_reply") || dstAuto || srcAuto != (cut == "transfer" || cut == "before_fence") {
				t.Fatalf("auto/registration mismatch src=%t/%t dst=%t/%t", srcReg, srcAuto, dstReg, dstAuto)
			}
			obs, e := engine.Inspect(ctx, job.ID)
			if e != nil {
				t.Fatal(e)
			}
			t.Logf("source registered=%t auto=%t destination registered=%t auto=%t observation=%v", srcReg, srcAuto, dstReg, dstAuto, obs["outcomes"].(map[string]string)["destination"])
			if !srcReg && cut != "complete" {
				if obs["canFinishHandover"] != true {
					t.Fatal(obs)
				}
				if e = engine.ReconcileMove(ctx, job.ID, "stale", "finish_handover"); e == nil {
					t.Fatal("accepted stale recovery review")
				}
				if e = engine.ReconcileMove(ctx, job.ID, obs["revision"].(string), "finish_handover"); e != nil {
					t.Fatal(e)
				}
				finished := waitForVerification(t, store, job.ID, time.Minute)
				if finished.State != "succeeded" || finished.Code != "VM_RELOCATED" {
					t.Fatal(finished.Stage, finished.Code)
				}
				if e = source.finishHostMove(ctx, p, true); e != nil {
					t.Fatal("idempotent finish", e)
				}
			}
			if cut == "complete" {
				vm, e := dst.Virt.VM(ctx, id)
				if e != nil || !strings.Contains(vm.SavedXML, "urn:avm:move") || len(vm.Saved.Disks) != 1 {
					t.Fatal("identity or metadata missing", e)
				}
				if _, e = b.command("start", id); e != nil {
					t.Fatal(e)
				}
				imagePath := vm.Saved.Disks[0].Source
				booted := false
				for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
					f, e := os.Open(imagePath)
					if e != nil {
						t.Fatal(e)
					}
					sector := make([]byte, 512)
					_, e = f.ReadAt(sector, 512)
					f.Close()
					if e == nil && bytes.Equal(sector, image[:512]) {
						booted = true
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
				if !booted {
					t.Fatal("destination BIOS boot marker missing")
				}
				if _, e = b.command("destroy", id); e != nil {
					t.Fatal(e)
				}
			}
			if cut == "complete" {
				if out, e := exec.Command("qemu-img", "compare", "-f", "raw", "-F", "qcow2", disk, disk+".qcow2").CombinedOutput(); e != nil {
					t.Fatal("original QCOW2 data changed", e, string(out))
				}
			}
			kept, e := os.ReadFile(disk)
			if e != nil || !bytes.Equal(kept, image) {
				t.Fatal("original source data changed")
			}
		})
	}
}
