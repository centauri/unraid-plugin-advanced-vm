// SPDX-License-Identifier: GPL-2.0-only
package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

// This test reads metadata and a bounded volume descriptor only. It never
// opens a libvirt connection and can check a user's ISO without attaching it.
func TestNativeReadOnlyISOIdentity(t *testing.T) {
	path := os.Getenv("AVM_READ_ONLY_ISO")
	if path == "" {
		t.Skip("requires an explicit read-only ISO inspection path")
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := virt.InstallISOIdentity(path)
	if err != nil || identity == "" {
		t.Fatal("ISO validation", err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() {
		t.Fatal("ISO changed", err)
	}
	mounts, err := storage.SystemMounts()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.VerifyPool(path, mounts); err == nil {
		t.Fatal("fixture must exercise the dataset/read-only exception without relaxing writer validation")
	}
	t.Log("ISO read-only identity accepted while writable pool guard still refuses the dataset")
}

// Every virsh command in this test goes to a newly allocated private embedded
// driver. It never opens the host VM Manager's system connection.
type embeddedMedia struct{ uri string }

func (e embeddedMedia) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name != "virsh" || len(args) < 4 || args[0] != "--connect" || args[1] != "qemu:///system" {
		return nil, fmt.Errorf("unexpected fixture command")
	}
	return e.virsh(ctx, args[3:]...)
}
func (e embeddedMedia) virsh(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "virsh", append([]string{"--connect", e.uri, "--quiet"}, args...)...)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("embedded virsh %s: %w: %.1500s", args[0], err, raw)
	}
	return raw, nil
}
func TestNativeEmbeddedMedia(t *testing.T) {
	iso := os.Getenv("AVM_TEST_MEDIA_ISO")
	if iso == "" {
		t.Skip("requires an explicit ISO fixture on a direct Unraid pool")
	}
	root, err := os.MkdirTemp("/tmp", "avm-media-embed-")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	e := embeddedMedia{uri: "qemu:///embed?root=" + root}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hex := model.ID()
	id := hex[:8] + "-" + hex[8:12] + "-" + hex[12:16] + "-" + hex[16:20] + "-" + hex[20:]
	domain := fmt.Sprintf(`<domain type="qemu"><name>avm-isolated-%s</name><uuid>%s</uuid><memory unit="MiB">64</memory><vcpu>1</vcpu><os><type arch="x86_64" machine="q35">hvm</type></os><devices><disk type="file" device="cdrom"><driver name="qemu" type="raw"/><target dev="sda" bus="sata"/><readonly/></disk><video><model type="none"/></video></devices></domain>`, hex[:8], id)
	file := filepath.Join(root, "fixture.xml")
	if err = os.WriteFile(file, []byte(domain), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		ids, err := e.virsh(cleanup, "list", "--all", "--uuid")
		if err == nil && slices.Contains(strings.Fields(string(ids)), id) {
			state, err := e.virsh(cleanup, "domstate", id)
			if err != nil {
				t.Error(err)
				return
			}
			if strings.TrimSpace(string(state)) != "shut off" {
				if _, err = e.virsh(cleanup, "destroy", id); err != nil {
					// The embedded driver can finish a shutdown between these connections.
					after, readErr := e.virsh(cleanup, "domstate", id)
					if readErr != nil || strings.TrimSpace(string(after)) != "shut off" {
						t.Error(err)
						return
					}
				}
			}
			if _, err = e.virsh(cleanup, "undefine", id); err != nil {
				t.Error(err)
				return
			}
		} else if err != nil {
			t.Error(err)
			return
		}
		if err = os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	ids, err := e.virsh(ctx, "list", "--all", "--uuid")
	if err != nil || strings.TrimSpace(string(ids)) != "" {
		t.Fatal("embedded inventory must be empty", err)
	}
	if _, err = e.virsh(ctx, "define", file); err != nil {
		t.Fatal(err)
	}
	client := &virt.Client{Runner: e}
	change := func(kind, mode, path string) {
		t.Helper()
		p, err := client.Preview(ctx, model.Change{VMID: id, Kind: kind, Target: "sda", Mode: mode, Value: path})
		if err != nil {
			t.Fatal("preview", kind, mode, err)
		}
		scopes := []string{mode}
		if mode == "both" {
			scopes = []string{"live", "config"}
		}
		for _, scope := range scopes {
			if err = client.ApplyPlan(ctx, p, scope); err != nil {
				t.Fatal("apply", kind, scope, err)
			}
			if ok, err := client.VerifyPlan(ctx, p, scope); err != nil || !ok {
				t.Fatal("verify", kind, scope, err)
			}
		}
	}
	change("media.mount", "config", iso)
	change("media.eject", "config", "")
	t.Log("Saved insert and eject passed independent XML verification")
	if _, err = e.virsh(ctx, "start", id); err != nil {
		t.Fatal(err)
	}
	change("media.mount", "live", iso)
	v, err := client.VM(ctx, id)
	if err != nil || v.Active == nil || len(v.Saved.Optical) != 1 || v.Saved.Optical[0].Source != "" {
		t.Fatal("live insert affected saved tray", err)
	}
	change("media.mount", "live", filepath.Join(filepath.Dir(iso), "replacement.iso"))
	change("media.eject", "live", "")
	change("media.mount", "both", iso)
	change("media.eject", "both", "")
	t.Log("Live-only and live-and-saved insert and eject passed independent XML verification")
}
