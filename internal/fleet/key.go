// SPDX-License-Identifier: GPL-2.0-only
package fleet

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unraid-advanced-vm/internal/storage"
)

const keyName = "overview-ed25519.seed"

// Open through a pinned pool directory. A concurrent creator can publish once.
func Signer(path string, create bool) (ssh.Signer, error) {
	return signerFor(path, create, keyName)
}
func signerFor(path string, create bool, keyName string) (ssh.Signer, error) {
	g, e := storage.Open(path)
	if e != nil {
		return nil, e
	}
	dir, e := g.Pin()
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	if create {
		if e = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
			return nil, errors.New("pairing identity is being created; try again")
		}
	}
	root := fmt.Sprintf("/proc/self/fd/%d", dir.Fd())
	file := filepath.Join(root, keyName)
	f, e := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(e) && create {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(root, ".overview-key-")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		if _, err = tmp.Write(priv.Seed()); err != nil {
			return nil, err
		}
		if err = tmp.Sync(); err != nil {
			return nil, err
		}
		if err = g.Check(); err != nil {
			return nil, err
		}
		if err = os.Rename(tmp.Name(), file); err != nil {
			return nil, err
		}
		if err = dir.Sync(); err != nil {
			return nil, err
		}
		f, e = os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || owner.Uid != 0 || owner.Nlink != 1 || st.Size() != ed25519.SeedSize {
		return nil, errors.New("invalid private pairing identity")
	}
	b, e := io.ReadAll(io.LimitReader(f, ed25519.SeedSize+1))
	if e != nil || len(b) != ed25519.SeedSize {
		return nil, errors.New("incomplete pairing identity")
	}
	if e = g.Check(); e != nil {
		return nil, e
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(b))
}
func Pairing(path string, create bool) (map[string]string, error) {
	out := map[string]string{}
	raw, e := os.ReadFile("/etc/ssh/ssh_host_ed25519_key.pub")
	if e == nil {
		if k, err := public(strings.TrimSpace(string(raw))); err == nil {
			out["hostKey"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
			out["fingerprint"] = ssh.FingerprintSHA256(k)
		}
	}
	if path == "" && !create {
		return out, nil
	}
	signer, e := Signer(path, create)
	if e != nil {
		if !create && os.IsNotExist(e) {
			return out, nil
		}
		return nil, e
	}
	out["authorizedKey"] = `restrict,command="` + ForcedCommand + `" ` + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	return out, nil
}

func MoveSigner(path string, create bool) (ssh.Signer, error) {
	return signerFor(path, create, "offline-move-ed25519.seed")
}
func MovePairing(path, hostID string) (map[string]string, error) {
	if !identity.MatchString(hostID) {
		return nil, errors.New("local host identity is unavailable")
	}
	s, e := MoveSigner(path, true)
	if e != nil {
		return nil, e
	}
	return map[string]string{"authorizedKey": `restrict,command="/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd --receive-move ` + hostID + `" ` + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))}, nil
}

func CopySigner(path string, create bool) (ssh.Signer, error) {
	return signerFor(path, create, "backup-copy-ed25519.seed")
}
func CopyPairing(path, hostID string) (map[string]string, error) {
	if !identity.MatchString(hostID) {
		return nil, errors.New("local host identity is unavailable")
	}
	s, e := CopySigner(path, true)
	if e != nil {
		return nil, e
	}
	return map[string]string{"authorizedKey": `restrict,command="/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd --receive-copy ` + hostID + `" ` + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey())))}, nil
}
