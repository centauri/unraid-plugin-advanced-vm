package virt

import (
	"encoding/xml"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
)

func TestResourceNetworkIdentityAndScope(t *testing.T) {
	idx := resourceIndex{items: map[resourceID]*HostResource{}, host: map[string]model.NetworkInterface{}, uplinks: map[string][]model.NetworkInterface{}}
	idx.networks(model.Networks{Interfaces: []model.NetworkInterface{{Name: "br0", Bridge: true}, {Name: "br1", Bridge: true}, {Name: "bond0.17", Parent: "bond0", VLAN: 17, Master: "br1"}, {Name: "eth1", Master: "br1"}}})
	var dom XMLDomain
	err := xml.Unmarshal([]byte(`<domain><name>test</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><devices><interface type="network"><source network="office" portgroup="staff"/><mac address="52:54:00:00:00:01"/></interface><interface type="direct"><source dev="bond0.17"/><mac address="52:54:00:00:00:02"/></interface><interface type="bridge"><source bridge="br1"/><mac address="52:54:00:00:00:03"/></interface><interface type="direct"><source dev="eth1"/><mac address="52:54:00:00:00:04"/></interface></devices></domain>`), &dom)
	if err != nil {
		t.Fatal(err)
	}
	var net inventoryNetwork
	if e := xml.Unmarshal([]byte(`<network><bridge name="br0"/><portgroup name="staff"><vlan trunk="yes"><tag id="17"/><tag id="45"/></vlan></portgroup></network>`), &net); e != nil {
		t.Fatal(e)
	}
	resolve := func(name string, _ bool) *inventoryNetwork {
		if name != "office" {
			t.Fatal(name)
		}
		return &net
	}
	idx.domain(dom, false, resolve)
	for id, mac := range map[resourceID]string{{"bridge", "br0", 0}: "01", {"vlan", "br0", 17}: "01", {"vlan", "br0", 45}: "01", {"vlan", "bond0", 17}: "02", {"bridge", "br1", 0}: "03", {"interface", "eth1", 0}: "04"} {
		r := idx.items[id]
		if r == nil || len(r.Uses) != 1 || r.Uses[0].Device != "52:54:00:00:00:"+mac || r.Uses[0].Live || !r.Uses[0].Saved {
			t.Fatalf("%v: %+v", id, r)
		}
	}
}

func TestMacvtapResourceObservedParentAndSavedScope(t *testing.T) {
	idx := resourceIndex{items: map[resourceID]*HostResource{}, host: map[string]model.NetworkInterface{}, uplinks: map[string][]model.NetworkInterface{}}
	idx.networks(model.Networks{Interfaces: []model.NetworkInterface{
		{Name: "bond0", Index: 2, Bond: true, Direct: true},
		{Name: "bond1", Index: 3, Bond: true, Direct: true},
		{Name: "bond0.77", Index: 4, LinkIndex: 2, VLAN: 77, Parent: "bond0"},
		{Name: "vhost0.77", Index: 5, LinkIndex: 4, Macvtap: true},
		{Name: "guest-port", Index: 6, LinkIndex: 2, Macvtap: true, MAC: "52:54:00:00:00:01"},
		{Name: "macvtap8", Index: 7, LinkIndex: 4, Macvtap: true, MAC: "52:54:00:00:00:02"},
		{Name: "macvtap9", Index: 8, LinkIndex: 2, MAC: "52:54:00:00:00:03"},
	}})
	raw := `<domain><name>alpha</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><devices>
 <interface type="direct"><source dev="bond0" mode="bridge"/><target dev="guest-port"/><mac address="52:54:00:00:00:01"/></interface>
 <interface type="direct"><source dev="vhost0.77" mode="private"/><target dev="macvtap8"/><mac address="52:54:00:00:00:02"/></interface>
 </devices></domain>`
	var active, saved XMLDomain
	if err := xml.Unmarshal([]byte(raw), &active); err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal([]byte(strings.Replace(raw, `dev="bond0"`, `dev="bond1"`, 1)), &saved); err != nil {
		t.Fatal(err)
	}
	noNetwork := func(string, bool) *inventoryNetwork { t.Fatal("direct NIC queried libvirt network"); return nil }
	idx.domain(saved, false, noNetwork)
	idx.domain(active, true, noNetwork)
	for _, tc := range []struct {
		kind, name, mac string
		vlan            int
		live, saved     bool
		target          string
	}{
		{"bond", "bond0", "01", 0, true, false, "guest-port"},
		{"bond", "bond1", "01", 0, false, true, ""},
		{"bond", "bond0", "02", 0, true, true, "macvtap8"},
		{"vlan", "bond0", "02", 77, true, true, "macvtap8"},
		{"macvtap", "vhost0.77", "02", 0, false, true, ""},
		{"macvtap", "guest-port", "01", 0, true, false, "guest-port"},
		{"macvtap", "macvtap8", "02", 0, true, false, "macvtap8"},
	} {
		resource := idx.items[resourceID{tc.kind, tc.name, tc.vlan}]
		if resource == nil {
			t.Fatalf("missing %s %s", tc.kind, tc.name)
		}
		var rows []ResourceUse
		for _, use := range resource.Uses {
			if strings.HasSuffix(use.Device, tc.mac) {
				rows = append(rows, use)
			}
		}
		if len(rows) != 1 || rows[0].Live != tc.live || rows[0].Saved != tc.saved || rows[0].HostTarget != tc.target || rows[0].Connection != "macvtap" {
			t.Fatalf("%+v: %+v", tc, rows)
		}
	}
	if idx.items[resourceID{"macvtap", "guest-port", 0}].Parent != "bond0" || idx.items[resourceID{"macvtap", "vhost0.77", 0}].Parent != "bond0.77" {
		t.Fatal("wrong parent")
	}
	// A matching name or MAC must not attribute a guest to an unrelated host port.
	use := ResourceUse{VMID: "other", VMName: "other", Device: "52:54:00:00:00:03", Source: "bond0"}
	idx.directNIC(use, "bond0", "macvtap9", true)
	idx.directNIC(use, "bond0", "guest-port", true)
	use.Source = "missing"
	idx.directNIC(use, "missing", "", false)
	if len(idx.warnings) != 2 || len(idx.items[resourceID{"unmapped-network", "", 0}].Uses) != 2 {
		t.Fatal(idx.warnings, idx.items)
	}
	for _, r := range idx.items {
		if r.Kind == "bond" {
			for _, u := range r.Uses {
				if u.VMID == "other" {
					t.Fatal("unverified port attributed to bond")
				}
			}
		}
	}
}

func TestManagedMacvtapNetworkDoesNotGuessSavedPoolMember(t *testing.T) {
	for _, multiple := range []bool{false, true} {
		idx := resourceIndex{items: map[resourceID]*HostResource{}, host: map[string]model.NetworkInterface{}, uplinks: map[string][]model.NetworkInterface{}}
		idx.networks(model.Networks{Interfaces: []model.NetworkInterface{
			{Name: "bond0", Index: 2, Bond: true},
			{Name: "bond1", Index: 3, Bond: true},
			{Name: "guest0", Index: 4, LinkIndex: 3, Macvtap: true, MAC: "52:54:00:00:00:01"},
		}})
		var domain XMLDomain
		if err := xml.Unmarshal([]byte(`<domain><name>alpha</name><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><devices><interface type="network"><source network="office"/><target dev="guest0"/><mac address="52:54:00:00:00:01"/></interface></devices></domain>`), &domain); err != nil {
			t.Fatal(err)
		}
		forward := `<interface dev="bond1"/>`
		if multiple {
			forward += `<interface dev="bond0"/>`
		}
		var network inventoryNetwork
		if err := xml.Unmarshal([]byte(`<network><forward mode="bridge">`+forward+`</forward></network>`), &network); err != nil {
			t.Fatal(err)
		}
		resolve := func(string, bool) *inventoryNetwork { return &network }
		idx.domain(domain, false, resolve)
		idx.domain(domain, true, resolve)
		bond := idx.items[resourceID{"bond", "bond1", 0}]
		if len(bond.Uses) != 1 || !bond.Uses[0].Live || bond.Uses[0].Saved == multiple || bond.Uses[0].Mode != "bridge" {
			t.Fatalf("multiple=%v: %+v", multiple, bond.Uses)
		}
		unresolved := idx.items[resourceID{"unmapped-network", "", 0}]
		if (unresolved != nil) != multiple || len(idx.items[resourceID{"bond", "bond0", 0}].Uses) != 0 {
			t.Fatal("selected a saved destination from an ambiguous pool")
		}
	}
}

func TestBackingRowsKeepTheirOwningDiskSource(t *testing.T) {
	idx := resourceIndex{items: map[resourceID]*HostResource{}, locations: map[string]string{}, locate: func(string) string { return "/mnt/test" }}
	var dom XMLDomain
	raw := `<domain><devices><disk device="disk" type="file"><source file="/mnt/test/overlay"/><target dev="vda"/><backingStore type="file"><source file="base"/></backingStore></disk><disk device="disk" type="file"><source file="/mnt/test/other"/><target dev="vdb"/></disk></devices></domain>`
	if err := xml.Unmarshal([]byte(raw), &dom); err != nil {
		t.Fatal(err)
	}
	idx.domain(dom, false, nil)
	rows := idx.items[resourceID{"pool", "/mnt/test", 0}].Uses
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Kind == "backing" {
			if row.Device != "vda" || row.Source != "/mnt/test/base" || row.DiskSource != "/mnt/test/overlay" {
				t.Fatal(row)
			}
		} else if row.DiskSource != "" {
			t.Fatal(row)
		}
	}
}
