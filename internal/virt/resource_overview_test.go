package virt

import (
	"encoding/xml"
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
	idx.domain(dom, true, resolve)
	idx.domain(dom, false, resolve)
	for id, mac := range map[resourceID]string{{"bridge", "br0", 0}: "01", {"vlan", "br0", 17}: "01", {"vlan", "br0", 45}: "01", {"vlan", "bond0", 17}: "02", {"bridge", "br1", 0}: "03", {"unmapped-network", "", 0}: "04"} {
		r := idx.items[id]
		if r == nil || len(r.Uses) != 1 || r.Uses[0].Device != "52:54:00:00:00:"+mac || !r.Uses[0].Live || !r.Uses[0].Saved {
			t.Fatalf("%v: %+v", id, r)
		}
	}
}
