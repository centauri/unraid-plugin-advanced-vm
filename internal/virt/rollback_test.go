// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestRollbackBackingSemantics(t *testing.T) {
	const layer = "<backingStore type='file'><format type='raw'/><source file='/mnt/p/d'/><backingStore/></backingStore>"
	expected := []checkpointLayer{{path: "/mnt/p/d", format: "raw"}}
	for i, raw := range []string{layer, strings.Replace(layer, "<source file='/mnt/p/d'/>", "<source file='/mnt/p/d'><slices/></source>", 1), strings.Replace(layer, "type='file'", "type='file' index='3'", 1), strings.Replace(layer, "<format type='raw'/>", "<format type='qcow2'/>", 1), strings.Replace(layer, "<backingStore/>", "<source file='/mnt/p/d'/>", 1), strings.Replace(layer, "<backingStore/>", "<backingStore><secret/></backingStore>", 1), strings.Replace(layer, "<source ", "<source xmlns='unknown' ", 1)} {
		var n rollbackNode
		if e := xml.Unmarshal([]byte(raw), &n); e != nil {
			t.Fatal(e)
		}
		if n.checkLayers(expected) != (i == 0) {
			t.Errorf("unexpected eligibility for %s", raw)
		}
	}
}
