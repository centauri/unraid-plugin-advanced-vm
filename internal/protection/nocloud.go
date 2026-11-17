// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/virt"
)

// User data is generated from typed public fields. Raw YAML and shell scripts
// never enter the provisioning interface. The independent FAT volume is local.
type cloudOptions struct {
	Hostname  string `json:"hostname"`
	User      string `json:"user"`
	PublicKey string `json:"publicKey"`
	Address   string `json:"address,omitempty"`
	Gateway   string `json:"gateway,omitempty"`
}

var hostLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var cloudUser = regexp.MustCompile("^[a-z_][a-z0-9_-]{0,30}$")

const seedSize = 4 << 20

func cloudSeed(input, id, definition string) (map[string][]byte, error) {
	if input == "" {
		return nil, nil
	}
	var opts cloudOptions
	d := json.NewDecoder(strings.NewReader(input))
	d.DisallowUnknownFields()
	if len(input) > 2048 || d.Decode(&opts) != nil || d.Decode(new(any)) != io.EOF || !hostLabel.MatchString(opts.Hostname) || !cloudUser.MatchString(opts.User) || opts.User == "root" {
		return nil, errors.New("invalid cloud-init hostname, user or options")
	}
	key := strings.Fields(opts.PublicKey)
	if len(key) < 2 || key[0] != "ssh-ed25519" || strings.ContainsAny(opts.PublicKey, "\r\n") {
		return nil, errors.New("enter an OpenSSH Ed25519 public key")
	}
	blob, e := base64.StdEncoding.DecodeString(key[1])
	const prefix = "\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"
	if e != nil || len(blob) != len(prefix)+32 || !bytes.HasPrefix(blob, []byte(prefix)) {
		return nil, errors.New("invalid Ed25519 public key")
	}
	_, v, e := virt.Parse(definition)
	if e != nil {
		return nil, e
	}
	// JSON objects are valid YAML documents. The cloud-config header identifies user-data.
	user, _ := json.Marshal(map[string]any{"users": []any{map[string]any{"name": opts.User, "lock_passwd": true, "ssh_authorized_keys": []string{key[0] + " " + key[1]}}}, "ssh_pwauth": false})
	meta, _ := json.Marshal(map[string]string{"instance-id": id, "local-hostname": opts.Hostname})
	files := map[string][]byte{"meta-data": meta, "user-data": append([]byte("#cloud-config\n"), user...)}
	ethernets := map[string]any{}
	if opts.Address != "" || opts.Gateway != "" {
		addr, e := netip.ParsePrefix(opts.Address)
		gw, ge := netip.ParseAddr(opts.Gateway)
		if len(v.NICs) != 1 || e != nil || !addr.Addr().Is4() || !addr.Addr().IsGlobalUnicast() || ge != nil || !gw.Is4() || !gw.IsGlobalUnicast() || !addr.Contains(gw) || gw == addr.Addr() {
			return nil, errors.New("static networking requires one adapter, an IPv4 prefix and a gateway on the same subnet")
		}
	}
	for i, n := range v.NICs {
		link := map[string]any{"match": map[string]string{"macaddress": n.MAC}, "dhcp4": opts.Address == ""}
		if opts.Address != "" {
			link["addresses"] = []string{opts.Address}
			link["routes"] = []any{map[string]string{"to": "0.0.0.0/0", "via": opts.Gateway}}
		}
		ethernets["nic"+strconv.Itoa(i)] = link
	}
	if len(ethernets) > 0 {
		files["network-config"], _ = json.Marshal(map[string]any{"version": 2, "ethernets": ethernets})
	}
	return files, nil
}
func requireSeedTools() error {
	for _, tool := range []string{"/sbin/mkfs.fat", "/usr/bin/mcopy", "/usr/bin/mtype"} {
		st, e := os.Stat(tool)
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
			return errors.New("the native FAT and mtools utilities are required for NoCloud")
		}
	}
	return nil
}
func writeSeed(ctx context.Context, root *os.Root, files map[string][]byte, check func() error) error {
	if err := check(); err != nil {
		return err
	}
	f, err := root.OpenFile("seed.img", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Truncate(seedSize); err != nil {
		return err
	}
	command := func(path string, in []byte, args ...string) ([]byte, error) {
		if err := check(); err != nil {
			return nil, err
		}
		deadline, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		cmd := exec.CommandContext(deadline, path, args...)
		cmd.Env = []string{"LC_ALL=C", "MTOOLSRC=/dev/null", "HOME=/", "PATH=/sbin:/usr/bin"}
		cmd.Stdin = bytes.NewReader(in)
		cmd.ExtraFiles = []*os.File{f}
		return cmd.Output()
	}
	const device = "/proc/self/fd/3"
	if _, err = command("/sbin/mkfs.fat", nil, "-n", "CIDATA", device); err != nil {
		return errors.New("could not create the NoCloud FAT volume")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		data := files[name]
		if _, err = command("/usr/bin/mcopy", data, "-i", device, "-", "::"+name); err != nil {
			return errors.New("could not write NoCloud data")
		}
		observed, err := command("/usr/bin/mtype", nil, "-i", device, "::"+name)
		if err != nil || !bytes.Equal(observed, data) {
			return errors.New("NoCloud seed readback failed")
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return check()
}
