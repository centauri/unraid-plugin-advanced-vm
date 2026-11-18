// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

type reconnectRunner struct {
	*networkRunner
	fail string
}

func (r *reconnectRunner) RunInput(ctx context.Context, name string, b []byte, args ...string) ([]byte, error) {
	if len(args) != 7 || args[5] != "/dev/stdin" {
		return nil, errors.New("unexpected device call")
	}
	g := r.guests[tuningID]
	if args[6] == "--live" && args[4] != g.id {
		return nil, errors.New("wrong live instance")
	}
	if args[3] == "detach-device" {
		return r.networkRunner.RunInput(ctx, name, b, args...)
	}
	r.inputs = append(r.inputs, string(b))
	r.commands = append(r.commands, args)
	d := &g.active
	if args[6] == "--config" {
		d = &g.saved
	}
	fragment := string(b)
	if args[3] == "attach-device" {
		target := "vnet9"
		if strings.Contains(fragment, `type="direct"`) {
			target = "macvtap9"
		}
		fragment = strings.Replace(fragment, "</interface>", `<target dev="`+target+`"/></interface>`, 1)
		*d = strings.Replace(*d, "</devices>", fragment+"</devices>", 1)
	} else if args[3] == "update-device" && args[6] == "--config" {
		old, e := reconnectDevice(*d, netMAC)
		if e != nil {
			return nil, e
		}
		*d = strings.Replace(*d, old.data, fragment, 1)
	} else {
		return nil, errors.New("unexpected mutation")
	}
	if r.fail == args[3] {
		return nil, errors.New("timeout after dispatch")
	}
	return nil, nil
}
func reconnectFixture(t *testing.T) (*Client, *reconnectRunner, model.Change) {
	t.Helper()
	c, n := newNetworkClient()
	r := &reconnectRunner{networkRunner: n}
	c.Runner = r
	nic := strings.ReplaceAll(nicXML(netMAC, ""), `type="bridge"`, `type="direct"`)
	nic = strings.Replace(nic, `<source bridge="br0"/>`, `<source dev="bond0" mode="bridge"/>`, 1)
	nic = strings.Replace(nic, `state="down"`, `state="up"`, 1)
	nic = strings.Replace(nic, `slot="0x03"`, `slot="0x02"`, 1)
	g := r.guests[tuningID]
	g.saved = netDomain(tuningID, "pc", pciRoot+nic)
	g.active = strings.Replace(strings.Replace(g.saved, `<domain type="kvm">`, `<domain type="kvm" id="7">`, 1), "</interface>", `<target dev="macvtap3"/></interface>`, 1)
	c.NetworkReader = func(context.Context) (model.Networks, error) {
		host := []model.NetworkInterface{{Name: "br0", Index: 2, Bridge: true}, {Name: "bond0", Index: 5, Direct: true}, {Name: "bond0.23", Index: 6, Direct: true, Parent: "bond0", LinkIndex: 5, VLAN: 23}, {Name: "bond0.77", Index: 7, Direct: true, Parent: "bond0", LinkIndex: 5, VLAN: 77}}
		_, d, _ := Parse(g.active)
		for _, n := range d.NICs {
			if n.HostTarget == "" {
				continue
			}
			tap := model.NetworkInterface{Name: n.HostTarget, Index: 13, MAC: n.MAC}
			if n.Type == "direct" {
				for _, h := range host {
					if h.Name == n.HostDevice {
						tap.LinkIndex = h.Index
					}
				}
			} else {
				tap.Master = n.Bridge
			}
			host = append(host, tap)
		}
		return model.Networks{Interfaces: host}, nil
	}
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	if e := os.WriteFile(c.bootIDPath, []byte(otherVM), 0600); e != nil {
		t.Fatal(e)
	}
	return c, r, model.Change{VMID: tuningID, Kind: "nic.reconnect", Mode: "both", Target: netMAC, Value: "bond0.23", NetworkType: "direct"}
}
func TestReconnectPreservesGuestIdentityAndSupportsDifferentBackends(t *testing.T) {
	for _, scope := range []string{"live", "both"} {
		t.Run(scope, func(t *testing.T) {
			c, r, ch := reconnectFixture(t)
			ch.Mode = scope
			g := r.guests[tuningID]
			original := g.saved
			for _, dest := range []struct{ kind, name string }{{"direct", "bond0.23"}, {"direct", "bond0.77"}, {"bridge", "br0"}, {"direct", "bond0"}} {
				ch.NetworkType = dest.kind
				ch.Value = dest.name
				p, e := c.ReviewResource(context.Background(), ch, "plan")
				if e != nil {
					t.Fatal(e)
				}
				code, _, e := c.RunResource(context.Background(), p, func(string) error { return nil })
				if e != nil || code != "NETWORK_RECONNECTED" {
					t.Fatal(code, e)
				}
				_, active, e := parseDefinition(g.active, true)
				if e != nil {
					t.Fatal(e)
				}
				nic := active.NICs[0]
				if nic.MAC != netMAC || nic.Address != "0000:00:02.0" || nic.Link != "up" || g.id != "7" || removalSource(nic) != ch.Value {
					t.Fatal(nic, g.id)
				}
				if scope == "live" && g.saved != original {
					t.Fatal("live scope changed saved XML")
				}
				if !strings.Contains(g.saved, `<keep:custom xmlns:keep="urn:keep">unchanged</keep:custom>`) {
					t.Fatal("lost unknown metadata")
				}
				inspected, e := c.InspectResource(context.Background(), p)
				if e != nil || inspected["outcomes"].(map[string]string)["live"] != "verified" {
					t.Fatal(inspected, e)
				}
			}
		})
	}
}
func TestReconnectFailureStagesDoNotReplayOrRestoreStaleXML(t *testing.T) {
	for _, failure := range []string{"journal-before-detach", "journal-after-detach", "restarted-after-detach", "destination-after-detach", "unplug-refused", "attach-timeout", "saved-drift", "mac-reappeared"} {
		t.Run(failure, func(t *testing.T) {
			c, r, ch := reconnectFixture(t)
			p, e := c.ReviewResource(context.Background(), ch, "plan")
			if e != nil {
				t.Fatal(e)
			}
			g := r.guests[tuningID]
			original := g.saved
			if failure == "unplug-refused" {
				r.refuse = true
			}
			if failure == "attach-timeout" {
				r.fail = "attach-device"
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			code, _, err := c.RunResource(ctx, p, func(stage string) error {
				if failure == "journal-before-detach" && stage == "network_reconnect_detach" {
					return errors.New("journal failed")
				}
				if stage == "network_reconnect_attach" {
					switch failure {
					case "journal-after-detach":
						return errors.New("journal failed")
					case "mac-reappeared":
						g.active = strings.Replace(g.active, "</devices>", nicXML(netMAC, "")+"</devices>", 1)
					case "restarted-after-detach":
						g.id = "8"
					case "destination-after-detach":
						prior := c.NetworkReader
						c.NetworkReader = func(ctx context.Context) (model.Networks, error) {
							n, e := prior(ctx)
							n.Interfaces[2].Index++
							return n, e
						}
					}
				}
				if failure == "saved-drift" && stage == "network_reconnect_save" {
					g.saved = strings.Replace(g.saved, "unchanged", "external edit", 1)
				}
				return nil
			})
			if err == nil {
				t.Fatal("failure not detected")
			}
			if failure == "saved-drift" {
				if code != "NETWORK_PARTIAL" || !strings.Contains(g.saved, "external edit") {
					t.Fatal(code)
				}
			} else if g.saved != original {
				t.Fatal("saved XML changed after failure")
			}
			writes := len(r.inputs)
			if failure == "journal-before-detach" && writes != 0 {
				t.Fatal("wrote without intent")
			}
			if failure == "journal-after-detach" || failure == "restarted-after-detach" || failure == "destination-after-detach" || failure == "unplug-refused" || failure == "mac-reappeared" {
				if writes != 1 {
					t.Fatal("continued after uncertain detach", writes)
				}
			}
			if _, e = c.InspectResource(context.Background(), p); e != nil {
				t.Fatal(e)
			}
			if len(r.inputs) != writes {
				t.Fatal("inspection replayed a command")
			}
		})
	}
}
func TestReconnectRejectsStalePlanAndDuplicateMAC(t *testing.T) {
	c, r, ch := reconnectFixture(t)
	p, e := c.ReviewResource(context.Background(), ch, "plan")
	if e != nil {
		t.Fatal(e)
	}
	r.guests[tuningID].saved = strings.Replace(r.guests[tuningID].saved, "unchanged", "changed", 1)
	if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e == nil || len(r.inputs) != 0 {
		t.Fatal("stale plan applied")
	}
	r.guests[otherVM] = &netGuest{saved: netDomain(otherVM, "pc", pciRoot+nicXML(netMAC, "")), state: "shut off"}
	if _, e = c.ReviewResource(context.Background(), ch, "duplicate"); e == nil {
		t.Fatal("duplicate MAC accepted")
	}
}
func TestConventionalPCIBridgeSlotsAndDisabledPorts(t *testing.T) {
	controllers := pciRoot + `<controller type="pci" index="1" model="pci-bridge"><address type="pci" bus="0" slot="2"/></controller>`
	n := strings.Replace(nicXML(netMAC, ""), `bus="0x00" slot="0x03"`, `bus="0x01" slot="0x08"`, 1)
	_, d, e := parseDefinition(netDomain(tuningID, "pc", controllers+n), true)
	if e != nil || !d.NICs[0].Detachable || !d.NICs[0].Reconnectable {
		t.Fatal(d.NICs, e)
	}
	found := false
	for _, a := range d.NICSlots {
		if a == "0000:01:09.0" {
			found = true
		}
		if a == "0000:01:08.0" || a == "0000:00:02.0" {
			t.Fatal("occupied slot exposed")
		}
	}
	if !found {
		t.Fatal("existing downstream PCI bridge ignored")
	}
	disabled := strings.Replace(controllers, `model="pci-bridge">`, `model="pci-bridge"><target hotplug="off"/>`, 1)
	_, d, _ = parseDefinition(netDomain(tuningID, "pc", disabled+n), true)
	if d.NICs[0].Reconnectable {
		t.Fatal("disabled hotplug port allowed")
	}
}
func TestConnectedAttachmentPreservesLegacyDefault(t *testing.T) {
	for _, link := range []string{"", "down", "up"} {
		c, r := newNetworkClient()
		ch := networkRequest()
		ch.LinkState = link
		if _, e := c.Preview(context.Background(), ch); e != nil {
			t.Fatal(e)
		}
		for _, scope := range []string{"live", "config"} {
			if e := c.Apply(context.Background(), ch, scope); e != nil {
				t.Fatal(e)
			}
			if ok, e := c.Verify(context.Background(), ch, scope); e != nil || !ok {
				t.Fatal(ok, e)
			}
		}
		_, d, e := Parse(r.guests[tuningID].saved)
		want := link
		if want == "" {
			want = "down"
		}
		if e != nil || d.NICs[0].Link != want {
			t.Fatal(d, e)
		}
	}
}
func TestReconnectBindsSourceTapScopeAndVM(t *testing.T) {
	for _, which := range []string{"source", "tap", "scope", "vm"} {
		c, r, ch := reconnectFixture(t)
		p, e := c.ReviewResource(context.Background(), ch, "plan")
		if e != nil {
			t.Fatal(e)
		}
		switch which {
		case "source", "tap":
			prior := c.NetworkReader
			c.NetworkReader = func(ctx context.Context) (model.Networks, error) {
				n, e := prior(ctx)
				for i := range n.Interfaces {
					if (which == "source" && n.Interfaces[i].Name == "bond0") || (which == "tap" && n.Interfaces[i].Name == "macvtap3") {
						n.Interfaces[i].Index++
					}
				}
				return n, e
			}
		case "scope":
			p.Change.Mode = "live"
		case "vm":
			p.Change.VMID = otherVM
		}
		if _, _, e = c.RunResource(context.Background(), p, func(string) error { return nil }); e == nil || len(r.inputs) != 0 {
			t.Fatal(which, "stale observation mutated")
		}
	}
}
