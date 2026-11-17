// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

type bridgeRunner struct {
	*savedFixture
	interfaces    []model.NetworkInterface
	profile       string
	writes        []string
	failAfterLive bool
}

func (r *bridgeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "bridge" {
		if strings.Join(args, " ") != "-j vlan show dev vnet4" {
			return nil, errors.New("unexpected port query")
		}
		return []byte(r.profile), nil
	}
	return r.savedFixture.Run(ctx, name, args...)
}
func (r *bridgeRunner) RunInput(ctx context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	if name != "virsh" || len(args) != 7 || args[3] != "update-device" || args[5] != "/dev/stdin" {
		return nil, errors.New("unexpected input")
	}
	g := r.guests[tuningID]
	if args[6] != "--live" || args[4] != g.id {
		return nil, errors.New("unexpected scope or instance")
	}
	devs, _ := domainDevices(g.active)
	for _, dev := range devs {
		if dev.node.XMLName.Local == "interface" {
			g.active = strings.Replace(g.active, dev.data, string(raw), 1)
		}
	}
	r.interfaces[2].Master = "br1"
	r.writes = append(r.writes, "live")
	if r.failAfterLive {
		return nil, errors.New("timeout after dispatch")
	}
	return nil, nil
}
func bridgeFixture(t *testing.T) (*Client, *bridgeRunner, model.Change) {
	t.Helper()
	c, r := newNetworkClient()
	g := r.guests[tuningID]
	g.saved = netDomain(tuningID, "pc", pciRoot+nicXML(netMAC, ""))
	g.active = strings.Replace(strings.Replace(g.saved, `<domain type="kvm">`, `<domain type="kvm" id="7">`, 1), "<model type=", `<target dev="vnet4"/><model type=`, 1)
	b := &bridgeRunner{savedFixture: &savedFixture{networkRunner: r}, interfaces: []model.NetworkInterface{{Name: "br0", Index: 3, Bridge: true}, {Name: "br1", Index: 4, Bridge: true}, {Name: "vnet4", Index: 5, Master: "br0"}}}
	c.Runner = b
	c.NetworkReader = func(context.Context) (model.Networks, error) { return model.Networks{Interfaces: b.interfaces}, nil }
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	if e := os.WriteFile(c.bootIDPath, []byte(otherVM), 0600); e != nil {
		t.Fatal(e)
	}
	return c, b, model.Change{VMID: tuningID, Kind: "nic.bridge", Mode: "both", Target: netMAC, Value: "br1"}
}

func TestBridgeDriftOrInterruptionNeverReplaysLive(t *testing.T) {
	ctx := context.Background()
	for _, failure := range []string{"restart", "bridge replaced", "tap replaced", "live timeout", "native saved edit", "journal"} {
		t.Run(failure, func(t *testing.T) {
			c, r, ch := bridgeFixture(t)
			p, e := c.ReviewResource(ctx, ch, "review")
			if e != nil {
				t.Fatal(e)
			}
			g := r.guests[tuningID]
			cp := func(stage string) error {
				if stage == "network_live" {
					switch failure {
					case "restart":
						g.id = "8"
					case "bridge replaced":
						r.interfaces[1].Index++
					case "tap replaced":
						r.interfaces[2].Index++
					case "live timeout":
						r.failAfterLive = true
					case "journal":
						return errors.New("journal lost")
					}
				}
				if stage == "network_config" && failure == "native saved edit" {
					g.saved = strings.Replace(g.saved, `state="down"`, `state="up"`, 1)
				}
				return nil
			}
			code, _, err := c.RunResource(ctx, p, cp)
			if err == nil {
				t.Fatal("expected failure")
			}
			if failure == "native saved edit" || failure == "live timeout" {
				if len(r.writes) != 1 || !strings.Contains(g.saved, `bridge="br0"`) {
					t.Fatal(code, r.writes)
				}
				if (code == "BRIDGE_PARTIAL") != (failure == "native saved edit") {
					t.Fatal(code)
				}
				observed, e := c.InspectResource(ctx, p)
				if e != nil || observed["canResolve"] != true {
					t.Fatal(observed, e)
				}
				scopes := observed["outcomes"].(map[string]string)
				if scopes["live"] != "br1" || scopes["config"] != "br0" || len(r.writes) != 1 {
					t.Fatal(scopes)
				}
			} else if len(r.writes) != 0 {
				t.Fatal(failure, r.writes)
			}
		})
	}
}
func TestBridgeRejectsTrunksAndExternalPortMembership(t *testing.T) {
	ctx := context.Background()
	c, r, ch := bridgeFixture(t)
	g := r.guests[tuningID]
	base := g.active
	for _, extra := range []string{`<vlan trunk="yes"><tag id="23"/></vlan>`, `<vlan><tag id="23"/><tag id="77"/></vlan>`, `<virtualport type="openvswitch"/>`, `<filterref filter="clean-traffic"/>`} {
		g.active = strings.Replace(base, "</interface>", extra+"</interface>", 1)
		if _, e := c.ReviewResource(ctx, ch, "x"); e == nil {
			t.Fatal(extra)
		}
	}
	g.active = base
	r.interfaces[0].Filtering = true
	r.interfaces[0].AccessVLAN = true
	r.interfaces[0].DefaultPVID = 1
	r.profile = `[{"ifname":"vnet4","vlans":[{"vlan":23,"flags":["PVID","Egress Untagged"]}]}]`
	if _, e := c.ReviewResource(ctx, ch, "x"); e == nil {
		t.Fatal("externally retagged tap accepted")
	}
	r.profile = strings.Replace(r.profile, "23", "1", 1)
	if _, e := c.ReviewResource(ctx, ch, "x"); e != nil {
		t.Fatal(e)
	}
	ch.Extra = "23"
	if _, e := c.ReviewResource(ctx, ch, "x"); e == nil {
		t.Fatal("unfiltered destination accepted access VLAN")
	}
	r.interfaces[1].Filtering = true
	r.interfaces[1].AccessVLAN = true
	if _, e := c.ReviewResource(ctx, ch, "x"); e != nil {
		t.Fatal(e)
	}
}
