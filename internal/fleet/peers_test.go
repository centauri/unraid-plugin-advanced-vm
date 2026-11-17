// SPDX-License-Identifier: GPL-2.0-only
package fleet

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"golang.org/x/crypto/ssh"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testSigner(t *testing.T) ssh.Signer {
	_, k, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	v, e := ssh.NewSignerFromKey(k)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func TestPinnedInventory(t *testing.T) {
	signer, key := testSigner(t), testSigner(t)
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if m.User() == "root" && ssh.FingerprintSHA256(k) == ssh.FingerprintSHA256(signer.PublicKey()) {
			return nil, nil
		}
		return nil, errPin
	}}
	cfg.AddHostKey(key)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				ss, chans, req, e := ssh.NewServerConn(c, cfg)
				if e != nil {
					return
				}
				defer ss.Close()
				go ssh.DiscardRequests(req)
				for ch := range chans {
					if ch.ChannelType() != "session" {
						ch.Reject(ssh.UnknownChannelType, "")
						continue
					}
					session, reqs, e := ch.Accept()
					if e != nil {
						return
					}
					for r := range reqs {
						var v struct{ Command string }
						if r.Type != "exec" || ssh.Unmarshal(r.Payload, &v) != nil || v.Command != Command {
							r.Reply(false, nil)
							continue
						}
						r.Reply(true, nil)
						json.NewEncoder(session).Encode(Snapshot{1, strings.Repeat("a", 64), "other", "7.3.4", "test", time.Now(), []VM{{"12345678-1111-2222-3333-444444444444", "VM", "running", 2, 2048}}})
						session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						session.Close()
						break
					}
				}
			}()
		}
	}()
	addr, port, _ := net.SplitHostPort(l.Addr().String())
	n, _ := strconv.Atoi(port)
	p := Peer{"test", addr, n, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))}
	data, status := Fetch(context.Background(), p, signer)
	if status != "online" || data.Name != "other" || len(data.VMs) != 1 {
		t.Fatal(status)
	}
	if _, status = Fetch(context.Background(), p, testSigner(t)); status != "ssh_failed" {
		t.Fatal(status)
	}
	p.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testSigner(t).PublicKey())))
	if _, status = Fetch(context.Background(), p, signer); status != "key_mismatch" {
		t.Fatal(status)
	}
	l.Close()
	if _, status = Fetch(context.Background(), p, signer); status != "unreachable" {
		t.Fatal(status)
	}
}
func TestProtocolRejectsExtraCommandsAndAmbiguousInventory(t *testing.T) {
	for _, cmd := range []string{"", "sh", "avm-inventory-v1 list", "avm-inventory-v1\nwhoami"} {
		if Export(context.Background(), cmd, nil, nil) == nil {
			t.Fatal(cmd)
		}
	}
	s := Snapshot{1, strings.Repeat("a", 64), "host", "7.3.4", "test", time.Now(), []VM{{"12345678-1111-2222-3333-444444444444", "VM", "running", 2, 2048}}}
	s.VMs = append(s.VMs, s.VMs[0])
	if s.validate() == nil {
		t.Fatal("duplicate VM identity accepted")
	}
	var invalid strings.Builder
	invalid.WriteString(strings.Repeat(" ", maxWire+1))
	if _, e := decode(strings.NewReader(invalid.String())); e == nil {
		t.Fatal("unbounded response")
	}
}
