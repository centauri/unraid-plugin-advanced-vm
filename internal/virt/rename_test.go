// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

type renameFixture struct {
	*networkRunner
	writes    int
	snapshots bool
}

func (r *renameFixture) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	switch a[0] {
	case "snapshot-list":
		if r.snapshots {
			return []byte("existing snapshot"), nil
		}
		return nil, nil
	case "list":
		if a[len(a)-1] == "--name" {
			return []byte("Network test\nAlready taken"), nil
		}
	case "domrename":
		g := r.guests[a[1]]
		r.writes++
		g.saved, _ = editElements(g.saved, map[string]elementChange{"domain/name": func(_ string, n xml.StartElement) (string, error) { return leafXML(n, a[2], nil, nil) }})
		return nil, nil
	}
	return r.networkRunner.Run(ctx, name, args...)
}
func TestRenameKeepsUUIDAndRejectsSnapshots(t *testing.T) {
	c, r := newNetworkClient()
	f := &renameFixture{networkRunner: r}
	c.Runner = f
	g := r.guests[tuningID]
	g.state = "shut off"
	g.active = ""
	g.saved = hardwareFixture()
	ctx := context.Background()
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	os.WriteFile(c.bootIDPath, []byte(otherVM), 0600)
	env := c.referenceEnvironment()
	env.catalogue = t.TempDir()
	c.referenceEnv = &env
	ch := model.Change{Kind: "vm.rename", Mode: "config", VMID: tuningID, Value: "Renamed Linux guest"}
	for _, name := range []string{"../bad", "-option", "Already taken"} {
		bad := ch
		bad.Value = name
		if _, e := c.ReviewControl(ctx, bad, "test"); e == nil {
			t.Fatal("invalid name accepted")
		}
	}
	f.snapshots = true
	if _, e := c.ReviewControl(ctx, ch, "test"); e == nil {
		t.Fatal("snapshot rename allowed")
	}
	f.snapshots = false
	os.Mkdir(filepath.Join(env.catalogue, "Network test"), 0700)
	if _, e := c.ReviewControl(ctx, ch, "test"); e == nil {
		t.Fatal("native catalogue rename allowed")
	}
	os.Remove(filepath.Join(env.catalogue, "Network test"))
	p, e := c.ReviewControl(ctx, ch, "test")
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = c.RunControl(ctx, p, func(string) error { return errors.New("journal fault") }); e == nil || f.writes != 0 {
		t.Fatal("write without journal")
	}
	code, _, e := c.RunControl(ctx, p, func(string) error { return nil })
	if e != nil || code != "VM_INFO_SAVED" {
		t.Fatal(code, e)
	}
	v, e := c.VM(ctx, tuningID)
	if e != nil || v.UUID != tuningID || v.Name != ch.Value || !strings.Contains(v.SavedXML, "/mnt/pool/private.img") {
		t.Fatal(e, v.Name)
	}
}
