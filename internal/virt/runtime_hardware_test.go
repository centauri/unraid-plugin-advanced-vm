// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

type runtimeFixture struct {
	*networkRunner
	writes             int
	failSaved, timeout bool
}

func (r *runtimeFixture) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	a := args[3:]
	if a[0] != "set-lifecycle-action" && a[0] != "iothreadadd" && a[0] != "iothreaddel" && a[0] != "iothreadset" {
		return r.networkRunner.Run(ctx, name, args...)
	}
	g := r.guests[tuningID]
	live := a[len(a)-1] == "--live"
	want := tuningID
	raw := g.saved
	if live {
		want = g.id
		raw = g.active
	}
	if a[1] != want {
		return nil, errors.New("wrong domain scope")
	}
	r.writes++
	if !live && r.failSaved {
		return nil, errors.New("saved failed")
	}
	if a[0] == "set-lifecycle-action" {
		out, e := setHardwareField(raw, hwField{path: "domain/on_" + a[2]}, a[3])
		if e != nil {
			return nil, e
		}
		raw = out
	} else if a[0] == "iothreadset" {
		_, d, _ := Parse(raw)
		ch := model.Change{Kind: "hardware.edit", Mode: "config", Target: "iothread:" + a[2], Value: `{"` + strings.TrimPrefix(a[3], "--") + `":"` + a[4] + `"}`}
		var e error
		raw, e = patchHardware(raw, d, ch)
		if e != nil {
			return nil, e
		}
	} else {
		// Libvirt normalizes explicit IDs and the count after adding/deleting a thread.
		ids := []string{}
		_, d, _ := Parse(raw)
		for _, id := range d.IOThreads {
			if fmt.Sprint(id) != a[2] {
				ids = append(ids, fmt.Sprint(id))
			}
		}
		if a[0] == "iothreadadd" {
			ids = append(ids, a[2])
		}
		raw, _ = editElements(raw, map[string]elementChange{"domain/iothreads": func(string, xml.StartElement) (string, error) { return "", nil }, "domain/iothreadids": func(string, xml.StartElement) (string, error) { return "", nil }})
		if len(ids) > 0 {
			child := fmt.Sprintf("<iothreads>%d</iothreads><iothreadids>", len(ids))
			for _, id := range ids {
				child += "<iothread id='" + id + "'/>"
			}
			child += "</iothreadids>"
			raw, _ = insertHardwareChild(raw, "domain", child)
		}
	}
	if live {
		g.active = raw
	} else {
		g.saved = raw
	}
	if r.timeout {
		return nil, errors.New("timeout after dispatch")
	}
	return nil, nil
}
func TestRuntimeHardwareScopeAndRecovery(t *testing.T) {
	for _, kind := range []string{"lifecycle.set", "iothread.add"} {
		for _, mode := range []string{"live", "config", "both"} {
			t.Run(kind+mode, func(t *testing.T) {
				c, r := newNetworkClient()
				f := &runtimeFixture{networkRunner: r}
				c.Runner = f
				g := r.guests[tuningID]
				g.saved = hardwareFixture()
				g.active = strings.Replace(g.saved, "<domain ", "<domain id='7' ", 1)
				saved, live := g.saved, g.active
				c.bootIDPath = filepath.Join(t.TempDir(), "boot")
				os.WriteFile(c.bootIDPath, []byte(otherVM), 0600)
				ch := model.Change{Kind: kind, VMID: tuningID, Mode: mode, Target: "9"}
				if kind == "lifecycle.set" {
					ch.Target = "crash"
					ch.Value = "preserve"
				}
				ctx := context.Background()
				p, e := c.ReviewResource(ctx, ch, "test")
				if e != nil {
					t.Fatal(e)
				}
				if _, _, e = c.RunResource(ctx, p, func(string) error { return errors.New("journal full") }); e == nil || f.writes != 0 {
					t.Fatal("write without journal")
				}
				f.timeout = true
				code, _, e := c.RunResource(ctx, p, func(string) error { return nil })
				if e != nil || code != "RUNTIME_VERIFIED" {
					t.Fatal(code, e)
				}
				if mode == "live" && saved != g.saved || mode == "config" && live != g.active {
					t.Fatal("wrong scope mutated")
				}
				observed, e := c.InspectResource(ctx, p)
				if e != nil {
					t.Fatal(e)
				}
				for _, scope := range runtimeScopes(mode) {
					if observed["outcomes"].(map[string]string)[scope] != "true" {
						t.Fatal(observed)
					}
				}
				if kind == "iothread.add" {
					tune := ch
					tune.Kind = "iothread.tune"
					tune.Value = "1000"
					tune.Extra = "poll-max-ns"
					tp, e := c.ReviewResource(ctx, tune, "tune")
					if e != nil {
						t.Fatal(e)
					}
					if _, _, e = c.RunResource(ctx, tp, func(string) error { return nil }); e != nil {
						t.Fatal(e)
					}
					ch.Kind = "iothread.remove"
					p, e = c.ReviewResource(ctx, ch, "remove")
					if e != nil {
						t.Fatal(e)
					}
					if _, _, e = c.RunResource(ctx, p, func(string) error { return nil }); e != nil {
						t.Fatal(e)
					}
				}
			})
		}
	}
}
func TestRuntimeHardwareBlocksReferencesAndPartial(t *testing.T) {
	c, r := newNetworkClient()
	f := &runtimeFixture{networkRunner: r}
	c.Runner = f
	g := r.guests[tuningID]
	g.saved = hardwareFixture()
	g.active = strings.Replace(g.saved, "<domain ", "<domain id='7' ", 1)
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	os.WriteFile(c.bootIDPath, []byte(otherVM), 0600)
	ch := model.Change{Kind: "lifecycle.set", VMID: tuningID, Mode: "both", Target: "reboot", Value: "destroy"}
	p, e := c.ReviewResource(context.Background(), ch, "test")
	if e != nil {
		t.Fatal(e)
	}
	f.failSaved = true
	code, _, e := c.RunResource(context.Background(), p, func(string) error { return nil })
	if e == nil || code != "RUNTIME_PARTIAL" {
		t.Fatal(code, e)
	}
	raw := strings.Replace(g.saved, "</devices>", `<controller type='scsi'><driver iothread='9'/></controller></devices>`, 1)
	_, d, _ := Parse(raw)
	d.IOThreads = []int{9}
	if e = runtimeValid(raw, d, model.Change{Kind: "iothread.remove", Target: "9"}); e == nil {
		t.Fatal("referenced thread removed")
	}
}
