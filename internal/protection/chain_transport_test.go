// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"unraid-advanced-vm/internal/backupcopy"
	"unraid-advanced-vm/internal/model"
)

func TestExternalIncrementalRecoveryOnEmptyRepository(t *testing.T) {
	c, source, points, want := incrementalFixture(t)
	ctx := context.Background()
	connection, store, ch := externalFixture(t)
	c.MoveHost = connection.MoveHost
	c.CopyTargets = connection.CopyTargets
	c.externalOpen = connection.externalOpen
	ch.Kind = copyChain
	base, tip := points[0].Point.ID, points[1].Point.ID
	run := func() (model.Plan, error) {
		p, e := c.Preview(ctx, ch)
		if e != nil {
			return p, e
		}
		_, _, e = c.RunWorkflow(ctx, model.Job{ID: model.ID(), Plan: p}, func(string) error { return nil })
		return p, e
	}
	ch.Target = base
	if _, e := run(); e != nil {
		t.Fatal(e)
	}
	baseKey := chainChunk(base, 1, 0)
	original := store.objects[baseKey]
	if !bytes.Equal(original, bytes.Repeat([]byte{37}, 4096)) {
		t.Fatal("unexpected remote base")
	}
	ch.Target = tip
	store.fail = chainChunk(tip, 1, 0)
	if _, e := run(); e == nil {
		t.Fatal("interrupted upload succeeded")
	}
	if _, e := readRemoteChain(ctx, store, tip); e == nil {
		t.Fatal("incomplete point visible")
	}
	if _, e := readRemoteChain(ctx, store, base); e != nil {
		t.Fatal(e)
	}
	store.fail = ""
	if _, e := run(); e != nil {
		t.Fatal(e)
	}
	if len(original) == 0 || &store.objects[baseKey][0] != &original[0] || backupcopy.KnownSetKey(baseKey) {
		t.Fatal("base was replaced or exposed to independent-set retirement")
	}
	exact, err := c.ExternalSet(ctx, ch.Value, ch.VMID, tip, true)
	if err != nil || len(exact.Sets) != 1 || exact.Sets[0].ID != tip || exact.Sets[0].ParentSet != base {
		t.Fatal("exact external incremental point", exact, err)
	}
	other, err := c.ExternalSet(ctx, ch.Value, "11111111-2222-3333-4444-555555555555", tip, true)
	if err != nil || len(other.Sets) != 0 {
		t.Fatal("wrong VM returned an external point", other, err)
	}
	before := c.BackupDirectory()
	dest := t.TempDir()
	c.BackupDirectory = func() string { return dest }
	ch.Kind = retrieveChain
	p, e := run()
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(dest + "/set-" + p.ID + "/disk-00.raw")
	if e != nil || !bytes.Equal(got, want) {
		t.Fatal("incorrect image after local loss", e)
	}
	if _, e := os.Stat(dest + "/inc-" + base); !os.IsNotExist(e) {
		t.Fatal("imported an active tracking checkpoint")
	}
	source.Close()
	if before == dest {
		t.Fatal("test must use two independent repositories")
	}
	seal := chainKey(base, "complete.json")
	saved := store.objects[seal]
	delete(store.objects, seal)
	if _, e := run(); e == nil {
		t.Fatal("missing ancestor accepted")
	}
	store.objects[seal] = saved
	store.objects[chainChunk(tip, 1, 0)][0] ^= 1
	bad, e := run()
	if e == nil || bad.ID == "" {
		t.Fatal("corrupt remote delta passed", e)
	}
	if _, e = os.Stat(dest + "/set-" + bad.ID + "/complete.json"); !os.IsNotExist(e) {
		t.Fatal("published corrupt restore")
	}
	if _, e = os.Stat(dest + "/set-" + p.ID + "/complete.json"); e != nil {
		t.Fatal("previous restore lost", e)
	}
}
func TestOriginalUUIDHandoverRequiresSourceRetirement(t *testing.T) {
	for _, x := range []struct {
		present bool
		flag    string
		valid   bool
	}{{false, "", false}, {false, retiredSource, true}, {false, strings.Repeat("x", 4), false}, {true, retiredSource, false}, {true, "", true}} {
		if (checkRecoveryHandover(x.present, x.flag) == nil) != x.valid {
			t.Fatal(x)
		}
	}
}
