// SPDX-License-Identifier: GPL-2.0-only
package virt

import "testing"

func TestGuestAddressesAreParsedByInterface(t *testing.T) {
	f := guestFields([]byte("if.count: 2\nif.0.name: lo\nif.0.addr.count: 1\nif.0.addr.0.addr: 127.0.0.1\nif.1.name: Ethernet 1\nif.1.addr.count: 3\nif.1.addr.0.addr: 192.0.2.7\nif.1.addr.0.prefix: 24\nif.1.addr.1.addr: 2001:db8::a\nif.1.addr.1.prefix: 64\nif.1.addr.2.addr: invalid"))
	v := guestInterfaces(f)
	if len(v) != 1 || v[0].Name != "Ethernet 1" || len(v[0].Addresses) != 2 || v[0].Addresses[0] != "192.0.2.7/24" || v[0].Addresses[1] != "2001:db8::a/64" {
		t.Fatalf("unexpected guest interfaces: %+v", v)
	}
}
