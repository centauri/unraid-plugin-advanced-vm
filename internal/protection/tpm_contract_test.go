// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"strings"
	"testing"
	"unraid-advanced-vm/internal/virt"
)

func TestTPMRecoveryCoverageAndIsolation(t *testing.T) {
	fw := "<loader type='pflash' readonly='yes'>/usr/share/qemu/fw</loader><nvram>/mnt/pool/vars</nvram>"
	const backend = "<backend type='emulator' version='2.0'><active_pcr_banks><sha256/></active_pcr_banks></backend>"
	devices := "<graphics type='vnc' listen='0.0.0.0' autoport='yes'/><channel type='unix'><source mode='bind' path='/tmp/source.sock'/><target type='virtio' name='org.qemu.guest_agent.0'/></channel><tpm model='tpm-crb'>" + backend + "</tpm>"
	src := strings.Replace(strings.Replace(recoveryXML, "</os>", fw+"</os>", 1), "</devices>", devices+"</devices>", 1)
	m := Manifest{Intent: testIntent()}
	for _, role := range []string{"firmware", "nvram"} {
		m.Artifacts = append(m.Artifacts, ArtifactSpec{Name: role + ".bin", Role: role, Bytes: 1})
	}
	if _, e := recoveryConfig(m, src); e == nil {
		t.Fatal("missing TPM artifact accepted")
	}
	m.Artifacts = append(m.Artifacts, ArtifactSpec{Name: "tpm.bin", Role: "tpm", Bytes: 40})
	if _, e := recoveryConfig(m, src); e != nil {
		t.Fatal(e)
	}
	uuid := "bbbbbbbb-bbbb-cccc-dddd-eeeeeeeeeeee"
	data, e := virt.RestoreDefinition(src, uuid, "test copy", "/mnt/pool/recovery", map[string]string{"vda": "disk.raw"})
	if e != nil || !strings.Contains(data, "/mnt/pool/recovery/swtpm") || !strings.Contains(data, "sha256") || strings.Contains(data, "0.0.0.0") || strings.Contains(data, "source.sock") {
		t.Fatal("invalid isolated recovery", e)
	}
	if _, e := virt.TemplateDefinition(src, uuid, "clone", "/mnt/pool/clone", map[string]string{"vda": "disk.raw"}); e == nil {
		t.Fatal("copied a TPM identity into a template")
	}
	for _, unsupported := range []string{"<backend type='passthrough'/>", "<backend type='emulator' version='1.2'/>", "<backend type='emulator' version='2.0'><encryption secret='test'/></backend>", "<backend type='emulator' version='2.0'><source type='file' path='/mnt/test/state'/></backend>"} {
		if _, _, _, e := virt.BackupDefinition(strings.Replace(src, backend, unsupported, 1)); e == nil {
			t.Fatal("unsupported TPM accepted", unsupported)
		}
	}
	if _, _, _, e := virt.BackupDefinition(strings.Replace(src, "</devices>", "<serial type='file'><source path='/mnt/pool/source.log'/></serial></devices>", 1)); e == nil {
		t.Fatal("writable host dependency accepted")
	}
}
