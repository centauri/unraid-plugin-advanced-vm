// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"unraid-advanced-vm/internal/backupcopy"
)

func TestScheduledRestoreSelectsLatestEligibleRemoteCapture(t *testing.T) {
	c, store, ch := externalFixture(t)
	ctx := context.Background()
	now := testIntent().Created.Add(10 * 24 * time.Hour)
	add := func(char, vm, mode string, age time.Duration, complete bool) string {
		m := Manifest{Intent: testIntent(), Checksums: map[string]string{}}
		m.ID = strings.Repeat(char, 32)
		m.VMID = vm
		m.Mode = mode
		m.Created = now.Add(-age)
		if mode == "live-disks" {
			m.Consistency = "crash"
		}
		for _, a := range m.Artifacts {
			m.Checksums[a.Name] = strings.Repeat("f", 64)
		}
		d := ExternalTransport{Version: 1, ChunkBytes: backupcopy.ChunkBytes, Source: strings.Repeat("a", 64), Manifest: m}
		if err := d.validate(); err != nil {
			t.Fatal(err)
		}
		raw := transportBytes(d)
		store.objects[externalKey(m.ID, "transport.json")] = raw
		if complete {
			seal, _ := json.Marshal(externalCompletion{Version: 1, TransportSHA256: digestBytes(string(raw))})
			store.objects[externalKey(m.ID, "complete.json")] = seal
		}
		return m.ID
	}
	add("1", ch.VMID, "stopped-full", 9*24*time.Hour, true)
	if _, err := c.LatestRestoreSet(ctx, ch.Value, ch.VMID, now, 7); err == nil {
		t.Fatal("accepted stale set")
	}
	eligible := add("2", ch.VMID, "stopped-full", 7*24*time.Hour, true)
	add("3", ch.VMID, "stopped-full", time.Hour, false)
	add("4", ch.VMID, "live-disks", time.Hour, true)
	add("5", "12345678-aaaa-bbbb-cccc-0123456789ab", "stopped-full", time.Hour, true)
	add("6", ch.VMID, "stopped-full", -time.Hour, true)
	if id, err := c.LatestRestoreSet(ctx, ch.Value, ch.VMID, now, 7); err != nil || id != eligible {
		t.Fatal(id, err)
	}
	newer := add("7", ch.VMID, "stopped-full", 4*time.Hour, true)
	if id, err := c.LatestRestoreSet(ctx, ch.Value, ch.VMID, now, 7); err != nil || id != newer {
		t.Fatal(id, err)
	}
	store.objects[externalKey(newer, "complete.json")] = []byte("{}")
	if _, err := c.LatestRestoreSet(ctx, ch.Value, ch.VMID, now, 7); err == nil {
		t.Fatal("accepted invalid seal")
	}
}
