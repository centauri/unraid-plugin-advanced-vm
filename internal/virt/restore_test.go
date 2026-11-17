// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"strings"
	"testing"
)

func TestIsolatedRestorePreservesUnrelatedXMLAndChangesOnlyNewIdentity(t *testing.T) {
	metadata := `<metadata><custom xmlns="urn:fixture" retain="yes">preserve me</custom></metadata>`
	original := strings.Replace(backupXML, "<devices>", metadata+`<devices><interface type="direct"><source dev="bond0" mode="bridge"/><mac address="52:54:00:11:22:33"/><model type="virtio"/></interface>`, 1)
	output, e := RestoreDefinition(original, "11111111-2222-4333-8444-555555555555", "Recovered & isolated", "/mnt/pool/restore/job", map[string]string{"hdc": "disk-00.raw"})
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(output, metadata) || strings.Contains(output, "52:54:00") || strings.Contains(output, `type="qcow2"`) || !strings.Contains(output, `/mnt/pool/restore/job/disk-00.raw`) {
		t.Fatal(output)
	}
	if !strings.Contains(output, "Recovered &amp; isolated") {
		t.Fatal("name escaping failed")
	}
	for _, mapping := range []map[string]string{{}, {"hdc": "../source"}, {"hdc": "disk.raw", "vdb": "extra.raw"}} {
		if _, e := RestoreDefinition(original, "11111111-2222-4333-8444-555555555555", "New", "/mnt/pool/out", mapping); e == nil {
			t.Fatal("bad mapping admitted")
		}
	}
	if _, e := RestoreDefinition(original, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "New", "/mnt/pool/out", map[string]string{"hdc": "disk.raw"}); e == nil {
		t.Fatal("original UUID reused for isolated restore")
	}
}

func TestOriginalRestoreRetainsNetworkAndRefreshesGeneration(t *testing.T) {
	const id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	const gen = "11111111-2222-4333-8444-555555555555"
	for kind, src := range map[string]string{"bridge": `bridge="br0"`, "direct": `dev="bond0" mode="bridge"`, "network": `network="test-net"`} {
		nic := `<interface trustGuestRxFilters="yes" type="` + kind + `"><source ` + src + `/><mac address="52:54:00:11:22:33"/><model type="virtio"/></interface>`
		original := strings.Replace(strings.Replace(backupXML, "</uuid>", "</uuid><genid>"+id+"</genid>", 1), "<devices>", "<devices>"+nic, 1)
		mapping := map[string]string{"hdc": "disk-00.raw"}
		result, err := OriginalDefinition(original, id, "Fixture", "/mnt/pool/new", mapping, gen)
		if err != nil || !strings.Contains(result, nic) || !strings.Contains(result, "<genid>"+gen+"</genid>") || !strings.Contains(result, "<uuid>"+id+"</uuid>") {
			t.Fatal(kind, err, result)
		}
		unsafe := strings.Replace(original, "</interface>", `<script path="/tmp/hook"/></interface>`, 1)
		if _, err = OriginalDefinition(unsafe, id, "Fixture", "/mnt/pool/new", mapping, gen); err == nil {
			t.Fatal("unsafe network hook accepted", kind)
		}
	}
}

func TestRecoveryNativeDisplayAgentAndSharing(t *testing.T) {
	const channel = `<channel type="qemu-vdagent"><source><clipboard copypaste="yes"/><mouse mode="client"/></source><target type="virtio" name="com.redhat.spice.0"/><address type="virtio-serial" controller="0" bus="0" port="2"/></channel>`
	const console = `<graphics type="vnc" autoport="yes" listen="0.0.0.0" sharePolicy="ignore"/>`
	check := func(devices string) (string, error) {
		return OriginalDefinition(strings.Replace(backupXML, "</devices>", devices+"</devices>", 1), "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "Fixture", "/mnt/pool/restore/job", map[string]string{"hdc": "disk.raw"}, "11111111-2222-4333-8444-555555555555")
	}
	const nativeEmulator = `<emulator>/usr/local/sbin/qemu</emulator>`
	def, err := check(nativeEmulator + channel + console)
	if err != nil || !strings.Contains(def, nativeEmulator) || !strings.Contains(def, channel) || !strings.Contains(def, `sharePolicy='ignore'`) || !strings.Contains(def, "127.0.0.1") {
		t.Fatal(err, def)
	}
	for _, unsafe := range []string{`<emulator>/mnt/pool/custom-qemu</emulator>`, strings.Replace(channel, "<source>", `<source path="/tmp/socket">`, 1), strings.Replace(channel, "<mouse", `<hook file="/tmp/script"/><mouse`, 1), strings.Replace(channel, "com.redhat.spice.0", "unknown", 1), strings.Replace(console, "ignore", "unknown", 1)} {
		if _, err = check(unsafe); err == nil {
			t.Fatal("unrecognized display configuration accepted")
		}
	}
}
