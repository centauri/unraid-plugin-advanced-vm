// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreparePreservesNUMAExtensionsAndGuestSize(t *testing.T) {
	raw := "<domain><uuid>aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</uuid><os><type arch='x86_64' machine='q35'>hvm</type></os><features><acpi/></features><vcpu>1</vcpu><maxMemory unit='MiB'>1024</maxMemory><memory unit='MiB'>512</memory><cpu><numa><cell id='0' cpus='0' memory='512' unit='MiB'><cache level='1'></cache></cell></numa></cpu><metadata><x:owner xmlns:x='urn:test'>keep</x:owner></metadata></domain>"
	_, d, e := Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = prepareResourceXML(raw, d, 2, 1024); e == nil {
		t.Fatal("silently removed NUMA cache")
	}
	got, e := prepareResourceXML(raw, d, 1, 1024)
	if e != nil {
		t.Fatal(e)
	}
	_, next, e := Parse(got)
	if e != nil || next.Hotplug.Slots < 1 || next.MaxMemoryKiB != 512*1024 || !strings.Contains(got, "<cache level='1'></cache>") || !strings.Contains(got, "<x:owner xmlns:x='urn:test'>keep</x:owner>") {
		t.Fatal("slot reservation changed unrelated settings", e, got)
	}
}
func TestMoveQCOWRefusesHiddenDependencies(t *testing.T) {
	const bytes = 8 << 20
	valid := make([]byte, 4096)
	copy(valid, "QFI\xfb")
	u := binary.BigEndian
	u.PutUint32(valid[4:], 3)
	u.PutUint32(valid[20:], 12)
	u.PutUint64(valid[24:], bytes)
	u.PutUint32(valid[100:], 104)
	for _, tc := range []struct {
		name  string
		off   int
		value uint32
		ok    bool
	}{
		{"standalone", 104, 0, true}, {"backing", 16, 8, false}, {"snapshot", 60, 1, false}, {"encrypted", 32, 1, false}, {"external-data", 76, 4, false}, {"bitmap-extension", 104, 0x23852875, false}, {"unknown", 104, 0xaaaaaaaa, false}, {"oversized-extension", 100, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := append([]byte(nil), valid...)
			u.PutUint32(buf[tc.off:], tc.value)
			path := filepath.Join(t.TempDir(), "disk")
			if err := os.WriteFile(path, buf, 0600); err != nil {
				t.Fatal(err)
			}
			if got := checkMoveQCOW(path, bytes); (got == nil) != tc.ok {
				t.Fatal(got)
			}
		})
	}
}

func TestMovePersistentXMLKeepsDiskExtensions(t *testing.T) {
	raw := `<source xmlns:x="urn:x" x:note=" file='other'" file='/old'><x:metadata>keep</x:metadata></source>`
	got, err := replaceDiskAttribute(raw, "file", "/pool/a&b")
	if err != nil || got != strings.Replace(raw, "file='/old'", "file='/pool/a&amp;b'", 1) {
		t.Fatal(got, err)
	}
}
