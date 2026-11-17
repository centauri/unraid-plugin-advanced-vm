// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

// The only allowed write redefines the stopped configuration on the simulated connection.
type savedFixture struct {
	*networkRunner
	writes int
}

func (r *savedFixture) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if len(args) > 4 && args[3] == "--readonly" && args[4] == "dominfo" {
		return []byte("Managed save: no\n"), nil
	}
	return r.networkRunner.Run(ctx, name, args...)
}
func (r *savedFixture) RunInput(ctx context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	if name != "virsh" || strings.Join(args, " ") != "--connect qemu:///system --quiet define /dev/stdin --validate" {
		return nil, errors.New("unexpected write")
	}
	x, _, err := Parse(string(raw))
	if err != nil {
		return nil, err
	}
	g := r.guests[x.UUID]
	if g == nil {
		return nil, errors.New("unexpected domain")
	}
	g.saved = string(raw)
	r.writes++
	return nil, nil
}
func TestSavedHardwareReviewApplyAndReadback(t *testing.T) {
	ctx := context.Background()
	c, r := newNetworkClient()
	runner := &savedFixture{networkRunner: r}
	c.Runner = runner
	interfaces := []model.NetworkInterface{{Name: "br0", Index: 2, Bridge: true}, {Name: "bond0.23", Index: 3, Direct: true, Parent: "bond0", VLAN: 23}}
	c.NetworkReader = func(context.Context) (model.Networks, error) { return model.Networks{Interfaces: interfaces}, nil }
	g := r.guests[tuningID]
	g.saved = netDomain(tuningID, "pc", pciRoot+nicXML(netMAC, `<boot order="1"/>`))
	g.active = g.saved
	active := g.active
	for _, op := range []model.Change{{Kind: "memory.assign", Value: "512", Extra: "2048"}, {Kind: "cpu.assign", Value: "3"}, {Kind: "nic.source", Target: netMAC, Value: "bond0.23", Extra: "direct"}, {Kind: "nic.source", Target: netMAC, Value: "br0", Extra: "bridge"}} {
		op.VMID = tuningID
		op.Mode = "config"
		writes := runner.writes
		p, err := c.ReviewResource(ctx, op, "review")
		if err != nil || runner.writes != writes {
			t.Fatal(op, err)
		}
		if op.Kind == "nic.source" {
			interfaces[1].Index++
			if op.Extra == "direct" {
				if _, _, err = c.RunResource(ctx, p, func(string) error { return nil }); err == nil || runner.writes != writes {
					t.Fatal("replaced host interface was accepted")
				}
			}
			interfaces[1].Index--
		}
		original := g.saved
		g.saved = strings.Replace(g.saved, "unchanged", "native edit", 1)
		if _, _, err = c.RunResource(ctx, p, func(string) error { return nil }); err == nil || runner.writes != writes {
			t.Fatal("stale definition was applied")
		}
		g.saved = original
		_, _, err = c.RunResource(ctx, p, func(string) error { return errors.New("journal unavailable") })
		if err == nil || runner.writes != writes {
			t.Fatal("write after failed journal checkpoint")
		}
		code, _, err := c.RunResource(ctx, p, func(string) error { return nil })
		if err != nil || code != "HARDWARE_SAVED" || runner.writes != writes+1 || g.active != active || !strings.Contains(g.saved, `<keep:custom xmlns:keep="urn:keep">unchanged</keep:custom>`) || !strings.Contains(g.saved, `<boot order="1"/>`) {
			t.Fatalf("%+v %v %s", op, err, code)
		}
		observed, e := c.InspectResource(ctx, p)
		if e != nil || observed["outcomes"].(map[string]string)["saved"] != "true" {
			t.Fatal(observed, e)
		}
		if _, e = c.ReviewResource(ctx, op, "again"); e == nil {
			t.Fatal("no-op allowed")
		}
	}
}

func TestSavedHardwareLimits(t *testing.T) {
	raw := netDomain(tuningID, "pc", nicXML(netMAC, ""))
	for _, extra := range []string{`<virtualport/>`, `<vlan><tag id='1'/></vlan>`, `<target dev='fixed'/>`} {
		xml := strings.Replace(raw, "</interface>", extra+"</interface>", 1)
		_, d, e := Parse(xml)
		if e != nil || d.NICs[0].SourceEditReason == "" {
			t.Fatal(extra, e)
		}
		_, e = networkSourceXML(xml, model.Change{Target: netMAC, Value: "br1", Extra: "bridge"})
		if e == nil {
			t.Fatal(extra)
		}
	}
	for _, extra := range []string{`<cpu><numa><cell id='0'/></numa></cpu>`, `<devices><memory model='dimm'/></devices>`} {
		xml := strings.Replace(raw, "</domain>", extra+"</domain>", 1)
		_, d, _ := Parse(xml)
		if _, err := assignedMemoryXML(xml, d, model.Change{Value: "1024", Extra: "2048"}); err == nil {
			t.Fatal(extra)
		}
	}
	xml := strings.Replace(raw, "<vcpu>2</vcpu>", `<vcpu cpuset='1-4'>2</vcpu><cpu><topology sockets='1' cores='1' threads='2'/></cpu>`, 1)
	_, d, _ := Parse(xml)
	if _, err := assignedCPUXML(xml, d, model.Change{Value: "3"}); err == nil {
		t.Fatal("invalid topology")
	}
	out, e := assignedCPUXML(xml, d, model.Change{Value: "4"})
	_, parsed, _ := Parse(out)
	if e != nil || parsed.CPUSet != "1-4" || parsed.Topology.Cores != 2 || parsed.Topology.Threads != 2 {
		t.Fatal(e, out)
	}
	networks := model.Networks{Interfaces: []model.NetworkInterface{{Name: "bond0"}, {Name: "bond0.23"}, {Name: "bond0.77", HasMaster: true}}}
	addVLANs(&networks, "bond0.23 | 23 | bond0\nbond0.77 | 77 | bond0")
	if !networks.Interfaces[1].Direct || networks.Interfaces[1].VLAN != 23 || networks.Interfaces[2].Direct {
		t.Fatal(networks)
	}
}
