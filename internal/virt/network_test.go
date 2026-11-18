// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

const netMAC = "02:11:22:33:44:55"
const otherVM = "11111111-2222-3333-4444-555555555555"

func nicXML(mac, extra string) string {
	return `<interface type="bridge"><mac address="` + mac + `"/><source bridge="br0"/><model type="virtio"/><link state="down"/><address type="pci" domain="0x0000" bus="0x00" slot="0x03" function="0x0"/>` + extra + `</interface>`
}
func netDomain(id, machine, devices string) string {
	return `<domain type="kvm"><name>Network test</name><uuid>` + id + `</uuid><memory unit="KiB">1048576</memory><vcpu>2</vcpu><os><type machine="` + machine + `">hvm</type></os><metadata><keep:custom xmlns:keep="urn:keep">unchanged</keep:custom></metadata><devices>` + devices + `</devices></domain>`
}

const pciRoot = `<controller type="pci" index="0" model="pci-root"/>`

func TestNetworkPreparedTopology(t *testing.T) {
	q35 := `<controller type="pci" index="0" model="pcie-root"/><controller type="pci" index="1" model="pcie-root-port"><address type="pci" bus="0" slot="2"/></controller><controller type="pci" index="2" model="pcie-root-port"><target hotplug="off"/></controller>`
	for _, tc := range []struct {
		name, machine, devices, slot string
		want                         int
	}{
		{"legacy", "pc-i440fx-9.2", pciRoot, "0000:00:03.0", 30},
		{"legacy occupied function", "pc-i440fx-9.2", pciRoot + `<hostdev><address type="pci" bus="0" slot="3" function="1"/></hostdev>`, "0000:00:04.0", 29},
		{"prepared q35", "pc-q35-9.2", q35, "0000:01:00.0", 1},
		{"occupied q35", "q35", q35 + `<disk><address type="pci" bus="1" slot="0"/></disk>`, "", 0},
		{"unprepared q35", "q35", `<controller type="pci" index="0" model="pcie-root"/>`, "", 0},
		{"disabled legacy", "pc", `<controller type="pci" index="0" model="pci-root"><target hotplug="off"/></controller>`, "", 0},
		{"unknown machine", "virt", pciRoot, "", 0},
		{"duplicate root", "pc", pciRoot + pciRoot, "", 0},
		{"malformed address", "pc", pciRoot + `<disk><address type="pci" bus="oops" slot="3"/></disk>`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, d, e := Parse(netDomain(tuningID, tc.machine, tc.devices))
			if e != nil {
				t.Fatal(e)
			}
			if len(d.NICSlots) != tc.want || tc.want > 0 && d.NICSlots[0] != tc.slot {
				t.Fatal(d.NICSlots)
			}
			if tc.want == 0 && d.NICTopologyReason == "" {
				t.Fatal("missing unsupported reason")
			}
		})
	}
	for _, extra := range []string{"", `<boot order="1"/>`} {
		raw := netDomain(tuningID, "pc", pciRoot+nicXML(netMAC, extra))
		_, d, e := Parse(raw)
		if e != nil || d.NICs[0].Detachable != (extra == "") || d.NICs[0].Fingerprint == "" {
			t.Fatal(d, e)
		}
	}
	for _, device := range []string{strings.Replace(nicXML(netMAC, ""), `type="bridge"`, `type="direct"`, 1), nicXML(netMAC, "") + nicXML(netMAC, "")} {
		_, d, e := Parse(netDomain(tuningID, "pc", pciRoot+device))
		if e != nil {
			t.Fatal(e)
		}
		for _, n := range d.NICs {
			if n.Detachable {
				t.Fatal("unsupported NIC was detachable")
			}
		}
	}
}

type netGuest struct{ saved, active, state, id string }
type networkRunner struct {
	guests                map[string]*netGuest
	inputs                []string
	commands              [][]string
	pending               int
	refuse                bool
	timeoutAfterSubmit    bool
	domIDReads, restartAt int
}

func newNetworkClient() (*Client, *networkRunner) {
	raw := netDomain(tuningID, "pc-i440fx-9.2", pciRoot)
	r := &networkRunner{guests: map[string]*netGuest{tuningID: {saved: raw, active: raw, state: "running", id: "7"}}}
	return &Client{Runner: r, NetworkReader: func(context.Context) (model.Networks, error) {
		return model.Networks{Interfaces: []model.NetworkInterface{{Name: "br0", MAC: "02:00:00:00:00:01", Index: 5, Bridge: true}, {Name: "vnet3", Index: 13, Master: "br0"}}}, nil
	}}, r
}
func (r *networkRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	switch a[0] {
	case "list":
		ids := []string{}
		for id := range r.guests {
			ids = append(ids, id)
		}
		return []byte(strings.Join(ids, "\n")), nil
	case "help":
		return nil, nil
	}
	g := r.guests[a[1]]
	if g == nil {
		return nil, errors.New("missing domain")
	}
	switch a[0] {
	case "dominfo":
		return []byte("Managed save: no"), nil
	case "domstate":
		return []byte(g.state), nil
	case "domid":
		r.domIDReads++
		if r.restartAt > 0 && r.domIDReads == r.restartAt {
			g.id = "8"
		}
		return []byte(g.id), nil
	case "dumpxml":
		if len(a) > 2 && a[2] == "--inactive" {
			return []byte(g.saved), nil
		}
		if r.pending > 0 {
			r.pending--
			if r.pending == 0 {
				g.active = removeTestNIC(g.active)
			}
		}
		if g.state == "shut off" {
			return []byte(g.saved), nil
		}
		return []byte(g.active), nil
	}
	return nil, fmt.Errorf("unexpected command %v", a)
}
func removeTestNIC(raw string) string {
	devices, _ := domainDevices(raw)
	for _, x := range devices {
		if x.node.XMLName.Local == "interface" && x.node.MAC.Address == netMAC {
			return strings.Replace(raw, x.data, "", 1)
		}
	}
	return raw
}
func (r *networkRunner) RunInput(_ context.Context, name string, raw []byte, args ...string) ([]byte, error) {
	r.inputs = append(r.inputs, string(raw))
	r.commands = append(r.commands, args)
	if name != "virsh" || len(args) != 7 || args[5] != "/dev/stdin" || (args[6] != "--live" && args[6] != "--config") {
		return nil, errors.New("bad device command")
	}
	g := r.guests[args[4]]
	if args[6] == "--live" && g == nil {
		for _, guest := range r.guests {
			if guest.id == args[4] {
				g = guest
				break
			}
		}
	}
	if g == nil {
		return nil, errors.New("unknown domain or instance")
	}
	dest := &g.saved
	if args[6] == "--live" {
		dest = &g.active
	}
	switch args[3] {
	case "attach-device":
		fragment := string(raw)
		if args[6] == "--live" {
			fragment = strings.Replace(fragment, "</interface>", `<target dev="vnet3"/></interface>`, 1)
		}
		*dest = strings.Replace(*dest, "</devices>", fragment+"</devices>", 1)
	case "detach-device":
		if args[6] == "--config" || (!r.refuse && r.pending == 0) {
			*dest = removeTestNIC(*dest)
		}
	default:
		return nil, errors.New("unexpected mutation")
	}
	if r.timeoutAfterSubmit {
		return nil, errors.New("command timed out")
	}
	return nil, nil
}
func networkRequest() model.Change {
	return model.Change{VMID: tuningID, Kind: "nic.attach", Mode: "both", Target: netMAC, Value: "br0", Extra: "0000:00:03.0"}
}
func TestNetworkAttachScopesAndImmutablePreconditions(t *testing.T) {
	c, r := newNetworkClient()
	ctx := context.Background()
	ch := networkRequest()
	p, err := c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Resources) != 2 || p.Resources[1] != "mac:"+netMAC || !strings.HasSuffix(p.BeforeScopes["config"].Extra, "/0000:00:03.0") {
		t.Fatal(p)
	}
	for _, scope := range []string{"live", "config"} {
		if scope == "config" {
			saved := ch
			saved.Mode = "config"
			if _, err := c.Preview(ctx, saved); err != nil {
				t.Fatal("live half prevented saving", err)
			}
		}
		if err := c.Apply(ctx, ch, scope); err != nil {
			t.Fatal(err)
		}
		if ok, err := c.Verify(ctx, ch, scope); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	if len(r.inputs) != 2 || r.inputs[0] != r.inputs[1] || !strings.Contains(r.inputs[0], `<link state="down"/>`) {
		t.Fatal(r.inputs)
	}
	for _, raw := range []string{r.guests[tuningID].active, r.guests[tuningID].saved} {
		if !strings.Contains(raw, `<keep:custom xmlns:keep="urn:keep">unchanged</keep:custom>`) {
			t.Fatal("unrelated XML lost")
		}
	}
	if _, err = c.Preview(ctx, ch); err == nil {
		t.Fatal("repeated attach accepted")
	}
	c, r = newNetworkClient()
	ch.Mode = "config"
	p, err = c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	c.NetworkReader = func(context.Context) (model.Networks, error) {
		return model.Networks{Interfaces: []model.NetworkInterface{{Name: "br0", Index: 6, Bridge: true}}}, nil
	}
	after, err := c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	if p.BeforeScopes["config"].Extra == after.BeforeScopes["config"].Extra {
		t.Fatal("replaced bridge identity was not observed")
	}
}
func TestNetworkMACAndTopologyRefusals(t *testing.T) {
	for _, tc := range []string{"multicast", "zero", "uppercase", "duplicate guest", "duplicate host", "opposite mismatch", "unprepared", "no bridge", "invalid bridge", "wrong scope", "not detachable"} {
		t.Run(tc, func(t *testing.T) {
			c, r := newNetworkClient()
			ch := networkRequest()
			ch.Mode = "config"
			switch tc {
			case "multicast":
				ch.Target = "03:11:22:33:44:55"
			case "zero":
				ch.Target = "00:00:00:00:00:00"
			case "uppercase":
				ch.Target = "02:AA:22:33:44:55"
			case "duplicate guest":
				raw := netDomain(otherVM, "pc", pciRoot+nicXML(netMAC, ""))
				r.guests[otherVM] = &netGuest{saved: raw, state: "shut off", id: "-"}
			case "duplicate host":
				c.NetworkReader = func(context.Context) (model.Networks, error) {
					return model.Networks{Interfaces: []model.NetworkInterface{{Name: "br0", Index: 5, MAC: netMAC, Bridge: true}}}, nil
				}
			case "opposite mismatch":
				r.guests[tuningID].active = strings.Replace(r.guests[tuningID].active, "</devices>", strings.Replace(nicXML(netMAC, ""), `state="down"`, `state="up"`, 1)+"</devices>", 1)
			case "unprepared":
				ch.Extra = "0000:01:00.0"
			case "no bridge":
				ch.Value = "missing"
			case "invalid bridge":
				ch.Value = `br0"/><script/>`
			case "wrong scope":
				ch.Mode = "current"
			case "not detachable":
				ch.Kind = "nic.detach"
				r.guests[tuningID].saved = netDomain(tuningID, "pc", pciRoot+nicXML(netMAC, `<boot order="1"/>`))
			}
			if _, err := c.Preview(context.Background(), ch); err == nil {
				t.Fatal("unsafe preview accepted")
			}
			if len(r.inputs) > 0 {
				t.Fatal("preview mutated VM")
			}
		})
	}
}
func TestNetworkDetachAcknowledgementAndExactXML(t *testing.T) {
	for _, tc := range []string{"delayed", "refused", "stopped", "restarted", "uncertain submission"} {
		t.Run(tc, func(t *testing.T) {
			c, r := newNetworkClient()
			ch := networkRequest()
			ch.Kind = "nic.detach"
			ch.Mode = "live"
			raw := nicXML(netMAC, `<custom:device xmlns:custom="urn:keep" value="preserve"/>`)
			r.guests[tuningID].active = netDomain(tuningID, "pc", pciRoot+raw)
			if tc == "refused" || tc == "restarted" {
				r.refuse = true
			}
			if tc == "delayed" {
				r.refuse = true
			}
			if tc == "uncertain submission" {
				r.timeoutAfterSubmit = true
			}
			err := c.Apply(context.Background(), ch, "live")
			if (err != nil) != (tc == "uncertain submission") {
				t.Fatal(err)
			}
			if len(r.inputs) != 1 || r.inputs[0] != raw {
				t.Fatal("detach fragment changed", r.inputs)
			}
			r.domIDReads = 0
			if tc == "restarted" {
				r.restartAt = 5
			}
			timeout := time.Second
			if tc == "delayed" {
				r.pending = 2
			}
			if tc == "refused" {
				timeout = 30 * time.Millisecond
			}
			if tc == "stopped" {
				r.guests[tuningID].state = "shut off"
				r.guests[tuningID].id = "-"
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			ok, err := c.Verify(ctx, ch, "live")
			want := tc == "delayed" || tc == "uncertain submission"
			if ok != want || want && err != nil {
				t.Fatal(ok, err)
			}
			if len(r.inputs) != 1 {
				t.Fatal("verification replayed a mutation")
			}
		})
	}
}
func TestNetworkSysfsInventory(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "bonding_masters"), []byte("bond0"), 0600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "br0")
	if err := os.MkdirAll(filepath.Join(p, "bridge"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"address": "02:11:22:33:44:55\n", "ifindex": "5\n"} {
		if err := os.WriteFile(filepath.Join(p, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}

	for _, item := range []struct{ name, child, index, link, mac string }{
		{"bond0", "bonding", "6", "6", "02:11:22:33:44:66"},
		{"vhost0", "macvtap", "7", "6", "02:11:22:33:44:77"},
	} {
		dir := filepath.Join(root, item.name)
		if err := os.MkdirAll(filepath.Join(dir, item.child), 0700); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"ifindex": item.index, "iflink": item.link, "address": item.mac} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	out, err := networkAt(context.Background(), root)
	if err != nil || len(out.Interfaces) != 3 || !out.Interfaces[0].Bond || !out.Interfaces[1].Bridge || out.Interfaces[1].Index != 5 || !out.Interfaces[2].Macvtap || out.Interfaces[2].LinkIndex != 6 {
		t.Fatal(out, err)
	}
	if err := os.WriteFile(filepath.Join(p, "ifindex"), []byte("0"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := networkAt(context.Background(), root); err == nil {
		t.Fatal("invalid identity accepted")
	}
}

func TestNetworkSharedPCIFunctionBlocksRemoval(t *testing.T) {
	raw := netDomain(tuningID, "pc", pciRoot+nicXML(netMAC, "")+`<hostdev><address type="pci" bus="0" slot="3" function="1"/></hostdev>`)
	_, d, err := Parse(raw)
	if err != nil || len(d.NICs) != 1 || d.NICs[0].Detachable {
		t.Fatal("shared PCI slot permitted removal", d, err)
	}
	ch := networkRequest()
	ch.Kind = "nic.detach"
	if err := validateNetworkChange(d, ch); err == nil {
		t.Fatal("removal accepted")
	}
}

func TestReviewedAttachmentDetectsDestinationAndInstanceDrift(t *testing.T) {
	c, r := newNetworkClient()
	host := []model.NetworkInterface{{Name: "uplink", Index: 5}, {Name: "uplink.23", Index: 8, LinkIndex: 5, Parent: "uplink", VLAN: 23, Direct: true}}
	c.NetworkReader = func(context.Context) (model.Networks, error) { return model.Networks{Interfaces: host}, nil }
	ctx := context.Background()
	ch := networkRequest()
	ch.NetworkType = "direct"
	ch.Value = "uplink.23"
	p, err := c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	host[1].VLAN = 77
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("host VLAN changed after review")
	}
	host[1].VLAN = 23
	host[1].LinkIndex = 6
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("wrong lower interface")
	}
	host[1].LinkIndex = 5
	r.guests[tuningID].id = "8"
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("running VM restarted")
	}
	if len(r.inputs) != 0 {
		t.Fatal("stale plan submitted a command")
	}
}

func TestDirectAttachmentOwnershipAndPortReadback(t *testing.T) {
	c, r := newNetworkClient()
	ch := networkRequest()
	ch.Value = "eth0"
	ch.NetworkType = "direct"
	ch.Mode = "config"
	host := []model.NetworkInterface{{Name: "eth0", Index: 5, Direct: true}, {Name: "macvtap2", Index: 7, LinkIndex: 5, MAC: ch.Target}}
	c.NetworkReader = func(context.Context) (model.Networks, error) { return model.Networks{Interfaces: host}, nil }
	raw := strings.Replace(attachmentXML(ch), "</interface>", `<target dev="macvtap2"/></interface>`, 1)
	r.guests[tuningID].active = netDomain(tuningID, "pc-i440fx-9.2", pciRoot+raw)
	ctx := context.Background()
	if err := c.uniqueMAC(ctx, ch); err != nil {
		t.Fatal("live macvtap blocked persistence", err)
	}
	host = append(host, model.NetworkInterface{Name: "other", Index: 9, MAC: ch.Target})
	if err := c.uniqueMAC(ctx, ch); err == nil {
		t.Fatal("second host MAC collision was ignored")
	}
	host = host[:2]
	host[1].LinkIndex = 12
	if ok, err := c.Verify(ctx, ch, "live"); ok || err == nil {
		t.Fatal("XML masked wrong kernel link", ok, err)
	}
	if err := c.uniqueMAC(ctx, ch); err == nil {
		t.Fatal("wrong live macvtap was exempted")
	}
	if len(r.inputs) != 0 {
		t.Fatal("checking replayed an attachment")
	}
}

func TestRemovalPreviewAndFingerprint(t *testing.T) {
	c, r := newNetworkClient()
	c.bootIDPath = filepath.Join(t.TempDir(), "boot")
	if err := os.WriteFile(c.bootIDPath, []byte(otherVM), 0600); err != nil {
		t.Fatal(err)
	}
	ch := networkRequest()
	ch.Kind = "nic.detach"
	ch.NetworkType = "direct"
	ch.Value = "uplink.23"
	direct := strings.Replace(nicXML(netMAC, ""), `type="bridge"`, `type="direct"`, 1)
	direct = strings.Replace(direct, `bridge="br0"`, `dev="uplink.23" mode="bridge"`, 1)
	g := r.guests[tuningID]
	g.active = netDomain(tuningID, "pc", pciRoot+direct)
	g.saved = g.active
	ctx := context.Background()
	p, err := c.Preview(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	g.active = strings.Replace(g.active, "</interface>", `<boot order="1"/></interface>`, 1)
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("boot order changed after review")
	}
	g.active = strings.Replace(g.saved, "</interface>", `<alias name="ua-changed"/></interface>`, 1)
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("updated adapter was removed using stale review")
	}
	g.active = g.saved
	if err = os.WriteFile(c.bootIDPath, []byte(tuningID), 0600); err != nil {
		t.Fatal(err)
	}
	if err = c.ApplyPlan(ctx, p, "live"); err == nil {
		t.Fatal("host restarted with same numeric domain ID")
	}
	g.active = removeTestNIC(g.active)
	if yes, _ := c.VerifyPlan(ctx, p, "live"); yes {
		t.Fatal("verified absence in a different boot")
	}
	if err = c.ApplyPlan(ctx, p, "config"); err == nil || len(r.inputs) != 0 {
		t.Fatal("saved removal after loss of live instance", err)
	}
}

func TestNetworkRemovalScopesAndVLANIdentity(t *testing.T) {
	c, r := newNetworkClient()
	g := r.guests[tuningID]
	makeXML := func(controller string, tag string) string {
		return netDomain(tuningID, "pc", controller+nicXML(netMAC, `<vlan><tag id="`+tag+`"/></vlan>`))
	}
	off := `<controller type="pci" index="0" model="pci-root"><target hotplug="off"/></controller>`
	g.saved = makeXML(off, "23")
	g.active = g.saved
	ctx := context.Background()
	vm, e := c.VM(ctx, tuningID)
	if e != nil || vm.Active.NICs[0].Detachable || !vm.Saved.NICs[0].Detachable || strings.Join(vm.Capabilities["nic.detach"].Modes, ",") != "config" {
		t.Fatal(e, vm.Capabilities)
	}
	ch := networkRequest()
	ch.Kind = "nic.detach"
	ch.NetworkType = "bridge"
	ch.AccessVLAN = 23
	if _, e = c.Preview(ctx, ch); e == nil {
		t.Fatal("live detach on a fixed slot")
	}
	ch.Mode = "config"
	p, e := c.Preview(ctx, ch)
	if e != nil {
		t.Fatal(e)
	}
	g.saved = makeXML(off, "77")
	if e = c.ApplyPlan(ctx, p, "config"); e == nil {
		t.Fatal("reviewed VLAN was replaced")
	}
	g.active = makeXML(pciRoot, "23")
	g.saved = makeXML(pciRoot, "77")
	vm, e = c.VM(ctx, tuningID)
	if e != nil || strings.Join(vm.Capabilities["nic.detach"].Modes, ",") != "live,config" {
		t.Fatal(e, vm.Capabilities)
	}
	ch.Mode = "both"
	ch.NetworkType = ""
	ch.AccessVLAN = 0
	if _, e = c.Preview(ctx, ch); e == nil {
		t.Fatal("legacy request removed adapters on different VLANs")
	}
	g.saved = strings.Replace(g.saved, "</os>", `<boot dev="network"/></os>`, 1)
	ch.Mode = "config"
	if _, e = c.Preview(ctx, ch); e == nil {
		t.Fatal("network boot NIC removable")
	}
	if len(r.inputs) != 0 {
		t.Fatal("invalid operation sent a command")
	}
}
