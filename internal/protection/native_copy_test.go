// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/model"
)

func copySSH(t *testing.T, ctx context.Context, src string, target *Coordinator, client ssh.Signer) fleet.Peer {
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
	key := signer()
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
						if r.Type != "exec" || ssh.Unmarshal(r.Payload, &cmd) != nil || cmd.Command != fleet.CopyCommand {
							r.Reply(false, nil)
							continue
						}
						r.Reply(true, nil)
						exit := uint32(0)
						if target.ServeCopy(ctx, src, session, session) != nil {
							exit = 1
						}
						session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{exit}))
						return
					}
				}
			}()
		}
	}()
	return fleet.Peer{Label: "Second host", Address: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))}
}
func TestNativeExternalBackupCopy(t *testing.T) {
	path := os.Getenv("AVM_EXTERNAL_COPY_FIXTURE")
	if path == "" {
		t.Skip("requires isolated network namespace and a disposable pool fixture")
	}
	if filepath.Dir(path) != "/mnt/ssd-pool/advanced-vm-test" || !strings.HasPrefix(filepath.Base(path), "external-copy-") {
		t.Fatal("unexpected fixture")
	}
	ns, _ := os.Readlink("/proc/self/ns/net")
	parent, _ := os.Readlink("/proc/1/ns/net")
	if ns == "" || ns == parent {
		t.Fatal("private network namespace required")
	}
	entries, e := os.ReadDir(path)
	if e != nil || len(entries) != 1 || entries[0].Name() != "owner" {
		t.Fatal("owned empty fixture required", e)
	}
	for _, name := range []string{"source", "destination", "state"} {
		if e = os.Mkdir(filepath.Join(path, name), 0700); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	src := &Coordinator{MoveHost: strings.Repeat("1", 64), BackupDirectory: func() string { return filepath.Join(path, "source") }, StateDirectory: func() string { return filepath.Join(path, "state") }}
	dst := &Coordinator{MoveHost: strings.Repeat("2", 64), BackupDirectory: func() string { return filepath.Join(path, "destination") }, CopyWritable: func() error { return nil }}
	client, e := fleet.CopySigner(src.StateDirectory(), true)
	if e != nil {
		t.Fatal(e)
	}
	peer := copySSH(t, ctx, src.MoveHost, dst, client)
	src.MovePeers = func() []fleet.Peer { return []fleet.Peer{peer} }
	if err := src.TestCopyDestination(ctx, "copy-remote", peer.Label); err != nil {
		t.Fatal("paired storage test", err)
	}
	r, e := OpenRepository(src.BackupDirectory())
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	intent := testIntent()
	intent.Artifacts[1].Bytes = 8 << 20
	intent.Artifacts = append(intent.Artifacts, ArtifactSpec{Name: "nvram.bin", Role: "nvram", Bytes: 4096}, ArtifactSpec{Name: "tpm.tar", Role: "tpm", Bytes: 4096})
	stage, e := r.Begin(intent)
	if e != nil {
		t.Fatal(e)
	}
	for _, a := range intent.Artifacts {
		data := io.Reader(strings.NewReader("<domain/>"))
		if a.Name != "config.xml" {
			data = strings.NewReader(strings.Repeat("0123456789abcdef", int(a.Bytes)/16))
		}
		if e = stage.WriteArtifact(ctx, a.Name, data); e != nil {
			t.Fatal(e)
		}
	}
	m, e := stage.Publish(ctx)
	stage.Close()
	if e != nil {
		t.Fatal(e)
	}
	ch := copyChange()
	ch.Value = peer.Label
	p, e := src.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	// Stop after the config has been durably transferred. A fresh coordinator resumes.
	if _, _, e = src.runCopy(ctx, model.Job{Plan: p}, func(stage string) error {
		if stage == "copy_artifact_disk-0.raw" {
			return errors.New("simulated coordinator interruption")
		}
		return nil
	}); e == nil {
		t.Fatal("interruption missing")
	}
	restart := *src
	inspection, e := restart.inspectCopy(ctx, model.Job{Plan: p})
	if e != nil || inspection["copyState"] != "incomplete" {
		t.Fatal(inspection, e)
	}
	p, e = restart.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	if code, _, e := restart.runCopy(ctx, model.Job{Plan: p}, func(string) error { return nil }); e != nil || code != "BACKUP_COPIED" {
		t.Fatal(code, e)
	}
	target, e := OpenRepository(dst.BackupDirectory())
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	got, e := target.Verify(ctx, intent.ID)
	if e != nil || manifestIdentity(*got.Manifest) != manifestIdentity(m) {
		t.Fatal("remote verified identity", e)
	}
	if _, e = r.Verify(ctx, intent.ID); e != nil {
		t.Fatal("source changed", e)
	}
	key, e := fleet.CopyPairing(src.StateDirectory(), src.MoveHost)
	if e != nil || !strings.Contains(key["authorizedKey"], "--receive-copy "+src.MoveHost) {
		t.Fatal("restricted copy key", e)
	}
	peer.HostKey = strings.Replace(peer.HostKey, "ssh-ed25519", "ssh-rsa", 1)
	src.MovePeers = func() []fleet.Peer { return []fleet.Peer{peer} }
	if _, e = src.Preview(ctx, ch); e == nil {
		t.Fatal("untrusted host key accepted")
	}
	t.Log("EXTERNAL_COPY_PASS: actual SSH, pinned destination, 8 MiB synthetic disk plus firmware/TPM bytes, independent hashes, interrupted coordinator, resumed copy, unchanged source, no libvirt operations")
}
