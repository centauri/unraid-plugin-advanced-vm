// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGuestWebURL(t *testing.T) {
	cases := []struct{ template, ip, want string }{
		{"http://[IP]:[PORT:8080]/app", "2001:db8::3", "http://[2001:db8::3]:8080/app"},
		{"https://[VMNAME]/", "", "https://Test-VM/"}, {"http://[IP]/", "", ""},
		{"javascript:alert(1)", "", ""}, {"//outside.example/", "", ""}, {"https://a.example/\r\nX-Test: value", "", ""}, {"https://u:p@a.example", "", ""},
	}
	for _, tc := range cases {
		got, e := guestWebURL(tc.template, "Test VM", tc.ip)
		if got != tc.want || (e != nil) != (tc.want == "") {
			t.Errorf("URL %q got %q, %v", tc.template, got, e)
		}
	}
}

// This acceptance test reads the selected running guest and makes no VM changes.
func TestNativeRDPMatchesGuestAgent(t *testing.T) {
	id := os.Getenv("AVM_CONSOLE_READONLY_UUID")
	if id == "" {
		t.Skip("native guest required")
	}
	if !ValidUUID(id) {
		t.Fatal("invalid guest UUID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client := &Client{Runner: ExecRunner{}}
	guest, err := client.GuestDetails(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := client.ConsoleView(ctx, id, "rdp")
	if err != nil {
		t.Fatal(err)
	}
	address := endpoint.(map[string]string)["ip"]
	if ip, e := netip.ParseAddr(address); e != nil || !ip.IsGlobalUnicast() {
		t.Fatal("missing routable guest address")
	}
	for _, nic := range guest.Interfaces {
		for _, a := range nic.Addresses {
			if strings.SplitN(a, "/", 2)[0] == address {
				return
			}
		}
	}
	t.Fatal("RDP target differed from guest inventory")
}
