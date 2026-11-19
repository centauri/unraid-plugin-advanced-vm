// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestDirectIOStorageAdmissionAndDrift(t *testing.T) {
	for _, test := range []struct{ btrfs, nocow, blocked bool }{{true, false, true}, {true, true, false}, {false, false, false}} {
		if (validateDirectIOProfile(test.btrfs, test.nocow) != nil) != test.blocked {
			t.Fatal(test)
		}
	}
	c, r := newNetworkClient()
	f := &savedFixture{networkRunner: r}
	c.Runner = f
	g := r.guests[tuningID]
	g.saved = hardwareFixture()
	g.active = g.saved
	identity := "inode-flags-before"
	blocked := true
	c.DiskTuningProbe = func(path string) (string, error) {
		if path != "/mnt/pool/private.img" {
			t.Fatal("unexpected storage", path)
		}
		if blocked {
			return "", validateDirectIOProfile(true, false)
		}
		return identity, nil
	}
	ctx := context.Background()
	ch := model.Change{Kind: "hardware.edit", VMID: tuningID, Mode: "config", Target: "disk:hdc", Value: `{"cache":"none","io":"native"}`}
	if _, err := c.ReviewResource(ctx, ch, "blocked"); err == nil || !strings.Contains(err.Error(), "checksummed Btrfs") || f.writes != 0 {
		t.Fatal("unsafe storage admitted", err)
	}
	blocked = false
	plan, err := c.ReviewResource(ctx, ch, "allowed")
	if err != nil {
		t.Fatal(err)
	}
	identity = "inode-flags-replaced"
	if _, _, err = c.RunResource(ctx, plan, func(string) error { return nil }); err == nil || f.writes != 0 {
		t.Fatal("storage drift ignored", err)
	}
	identity = "inode-flags-before"
	if _, _, err = c.RunResource(ctx, plan, func(string) error { return nil }); err != nil || f.writes != 1 {
		t.Fatal("qualified storage rejected", err)
	}
	// Buffered I/O remains an explicit escape from the unsupported combination.
	c.DiskTuningProbe = func(string) (string, error) { return "", errors.New("unexpected direct probe") }
	ch.Value = `{"cache":"writeback","io":"threads"}`
	if _, err = c.ReviewResource(ctx, ch, "buffered"); err != nil {
		t.Fatal(err)
	}
}
