// SPDX-License-Identifier: GPL-2.0-only
package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"time"
	"unraid-advanced-vm/internal/virt"
)

type Report struct {
	Fedora     *FedoraRuntime    `json:"fedora,omitempty"`
	Platform   Platform          `json:"platform"`
	At         time.Time         `json:"at"`
	OS         string            `json:"unraid"`
	PHP        string            `json:"php"`
	Libvirt    map[string]string `json:"libvirt"`
	QEMU       string            `json:"qemu"`
	Advertised map[string]bool   `json:"advertised"`
	Errors     []string          `json:"errors"`
}

// Expose availability, never socket contents, host IDs or policy data.
type FedoraRuntime struct {
	BootedOSTree      bool   `json:"bootedOSTree"`
	SELinux           string `json:"selinux"`
	ModularLibvirt    bool   `json:"modularLibvirt"`
	MonolithicLibvirt bool   `json:"monolithicLibvirt"`
}

func fedoraRuntime() *FedoraRuntime {
	_, err := os.Stat("/run/ostree-booted")
	r := &FedoraRuntime{BootedOSTree: err == nil, SELinux: "unknown"}
	if data, e := os.ReadFile("/sys/fs/selinux/enforce"); e == nil {
		switch strings.TrimSpace(string(data)) {
		case "0":
			r.SELinux = "permissive"
		case "1":
			r.SELinux = "enforcing"
		}
	}
	socket := func(p string) bool { st, e := os.Stat(p); return e == nil && st.Mode()&os.ModeSocket != 0 }
	r.ModularLibvirt = socket("/run/libvirt/virtqemud-sock-ro")
	r.MonolithicLibvirt = socket("/run/libvirt/libvirt-sock-ro")
	return r
}

var version = regexp.MustCompile(`\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-a-zA-Z0-9.]*)?\b`)

// ID uses the boot-device GUID already maintained by Unraid. It writes nothing
// and never exposes the GUID itself. Empty means identity is not established.
func ID() string {
	b, err := os.ReadFile("/var/local/emhttp/var.ini")
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`(?mi)^flashGUID="?([a-zA-Z0-9-]+)`)
	m := re.FindSubmatch(b)
	if len(m) != 2 {
		return ""
	}
	sum := sha256.Sum256(append([]byte("unraid-advanced-vm/host/v1:"), m[1]...))
	return hex.EncodeToString(sum[:])
}

// Inspect is read-only and deliberately excludes identities, paths, XML and secrets.
func Inspect(ctx context.Context, runner virt.Runner) Report {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	platform := DetectPlatform()
	out := Report{Platform: platform, OS: platform.Unraid, At: time.Now().UTC(), Advertised: map[string]bool{}, Libvirt: map[string]string{}, Errors: []string{}}
	if platform.Base == "fedora" {
		out.Fedora = fedoraRuntime()
	}
	var b []byte
	var err error
	for _, item := range []struct {
		name   string
		args   []string
		target *string
	}{{"php", []string{"--version"}, &out.PHP}, {"qemu-system-x86_64", []string{"--version"}, &out.QEMU}} {
		b, err = runner.Run(ctx, item.name, item.args...)
		if err != nil {
			out.Errors = append(out.Errors, item.name+" version unavailable")
			continue
		}
		*item.target = version.FindString(string(b))
	}
	client := virt.Client{Runner: runner}
	b, err = client.Call(ctx, "--readonly", "version", "--daemon")
	if err != nil {
		out.Errors = append(out.Errors, "libvirt version unavailable")
	} else {
		for _, line := range strings.Split(string(b), "\n") {
			for prefix, key := range map[string]string{"Compiled against library:": "compiledLibrary", "Using library:": "clientLibrary", "Using API:": "api", "Running hypervisor:": "runningHypervisor", "Running against daemon:": "daemon"} {
				if strings.HasPrefix(line, prefix) {
					out.Libvirt[key] = version.FindString(strings.TrimPrefix(line, prefix))
				}
			}
		}
	}
	for _, item := range []struct{ command, flag string }{{"blockresize", "--extend"}, {"backup-begin", "--backupxml"}, {"snapshot-create", "--disk-only"}, {"attach-device", "--live"}, {"domstats", "--raw"}} {
		b, err = client.Call(ctx, "help", item.command)
		out.Advertised[item.command+":"+item.flag] = err == nil && strings.Contains(string(b), item.flag)
	}
	return out
}
