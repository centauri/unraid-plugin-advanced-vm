// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"strings"
	"testing"
)

func TestOVFRejectsUnmappableOrExecutableInput(t *testing.T) {
	a, e := parseOVF([]byte(ovfFixture))
	if e != nil || a.Networks != 1 || len(a.Disks) != 1 || a.Memory != 256 || a.CPUs != 2 {
		t.Fatal(a, e)
	}
	for _, raw := range []string{
		strings.Replace(ovfFixture, "image.vmdk", "../image.vmdk", 1),
		strings.Replace(ovfFixture, "image.vmdk", "https://example.invalid/x", 1),
		strings.Replace(ovfFixture, `ovf:required="false"`, `ovf:required="true"`, 1),
		strings.Replace(ovfFixture, `<rasd:VirtualQuantity>2`, `<rasd:ResourceType>4</rasd:ResourceType><rasd:VirtualQuantity>2`, 1),
		strings.Replace(ovfFixture, `<rasd:VirtualQuantity>2`, `<Extension/><rasd:VirtualQuantity>2`, 1),
		strings.Replace(ovfFixture, "<Info>Disks", "<Info><q:commandline xmlns:q='http://libvirt.org/schemas/domain/qemu/1.0'/>Disks", 1),
		ovfFixture + `<Envelope xmlns="http://schemas.dmtf.org/ovf/envelope/1"/>`,
	} {
		if _, e = parseOVF([]byte(raw)); e == nil {
			t.Error("unsafe or ambiguous OVF accepted")
		}
	}
}
