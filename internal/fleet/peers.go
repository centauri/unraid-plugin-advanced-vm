// SPDX-License-Identifier: GPL-2.0-only
package fleet

import (
	"bytes"
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Peer struct {
	Label   string `json:"label"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	HostKey string `json:"hostKey"`
}

var dnsLabel = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (p Peer) Endpoint() string { return net.JoinHostPort(p.Address, strconv.Itoa(p.Port)) }
func public(raw string) (ssh.PublicKey, error) {
	if len(raw) > 1024 || strings.ContainsAny(raw, "\r\n") {
		return nil, errors.New("expected one public Ed25519 host key")
	}
	k, _, opts, rest, e := ssh.ParseAuthorizedKey([]byte(raw))
	if e != nil || len(opts) > 0 || len(rest) > 0 || k.Type() != ssh.KeyAlgoED25519 {
		return nil, errors.New("expected one public Ed25519 host key")
	}
	return k, nil
}
func Validate(peers []Peer) error {
	if len(peers) > 8 {
		return errors.New("at most eight remote hosts are supported")
	}
	names, addresses := map[string]bool{}, map[string]bool{}
	for _, p := range peers {
		if !clean(p.Label, 80) || p.Label != strings.TrimSpace(p.Label) || p.Port < 1 || p.Port > 65535 || len(p.Address) > 253 {
			return errors.New("invalid host label, address or SSH port")
		}
		if ip, e := netip.ParseAddr(p.Address); e != nil || ip.Zone() != "" {
			for _, s := range strings.Split(p.Address, ".") {
				if !dnsLabel.MatchString(s) {
					return errors.New("enter a DNS name or IP address without a URL or options")
				}
			}
		}
		if _, err := public(p.HostKey); err != nil {
			return err
		}
		n, a := strings.ToLower(p.Label), strings.ToLower(p.Endpoint())
		if names[n] || addresses[a] {
			return errors.New("host labels and endpoints must be unique")
		}
		names[n], addresses[a] = true, true
	}
	return nil
}

var errPin = errors.New("host key differs from the configured key")

func withSession(ctx context.Context, p Peer, signer ssh.Signer, run func(*ssh.Session) error) string {
	if Validate([]Peer{p}) != nil {
		return "invalid_configuration"
	}
	if signer == nil {
		return "identity_unavailable"
	}
	pin, _ := public(p.HostKey)
	cfg := &ssh.ClientConfig{User: "root", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyAlgorithms: []string{ssh.KeyAlgoED25519}, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if !bytes.Equal(key.Marshal(), pin.Marshal()) {
			return errPin
		}
		return nil
	}}
	var dial net.Dialer
	conn, e := dial.DialContext(ctx, "tcp", p.Endpoint())
	if e != nil {
		return "unreachable"
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, ok := ctx.Deadline()
	if !ok {
		return "deadline_required"
	}
	if conn.SetDeadline(deadline) != nil {
		return "unreachable"
	}
	client, chans, reqs, e := ssh.NewClientConn(conn, p.Endpoint(), cfg)
	if e != nil {
		if errors.Is(e, errPin) {
			return "key_mismatch"
		}
		return "ssh_failed"
	}
	sshClient := ssh.NewClient(client, chans, reqs)
	defer sshClient.Close()
	session, e := sshClient.NewSession()
	if e != nil {
		return "ssh_failed"
	}
	defer session.Close()
	if run(session) != nil {
		return "protocol_failed"
	}
	return "online"
}
func Fetch(ctx context.Context, p Peer, signer ssh.Signer) (Snapshot, string) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var snapshot Snapshot
	status := withSession(ctx, p, signer, func(session *ssh.Session) error {
		output, e := session.StdoutPipe()
		if e != nil {
			return e
		}
		if e = session.Start(Command); e != nil {
			return e
		}
		snapshot, e = decode(output)
		if e != nil {
			return e
		}
		return session.Wait()
	})
	if status != "online" {
		return Snapshot{}, status
	}
	return snapshot, status
}

const MoveCommand = "avm-offline-move-v1"

const CopyCommand = "avm-backup-copy-v1"

func ExchangeCopy(ctx context.Context, p Peer, signer ssh.Signer, input io.Reader) ([]byte, error) {
	return exchange(ctx, p, signer, input, CopyCommand)
}
func ExchangeMove(ctx context.Context, p Peer, signer ssh.Signer, input io.Reader) ([]byte, error) {
	return exchange(ctx, p, signer, input, MoveCommand)
}
func exchange(ctx context.Context, p Peer, signer ssh.Signer, input io.Reader, command string) ([]byte, error) {
	var raw []byte
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	status := withSession(ctx, p, signer, func(session *ssh.Session) error {
		session.Stdin = input
		out, e := session.StdoutPipe()
		if e != nil {
			return e
		}
		if e = session.Start(command); e != nil {
			return e
		}
		limit := 8192
		if command == CopyCommand {
			limit = 64 << 10
		}
		raw, e = io.ReadAll(io.LimitReader(out, int64(limit+1)))
		if e != nil || len(raw) > limit {
			return errors.New("invalid transfer response")
		}
		return session.Wait()
	})
	if status != "online" {
		return nil, errors.New("restricted transfer SSH: " + status)
	}
	return raw, nil
}
