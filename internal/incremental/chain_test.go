// SPDX-License-Identifier: GPL-2.0-only
package incremental

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func chainFixture(t *testing.T) []Point {
	t.Helper()
	base := Point{Version: 2, ID: strings.Repeat("a", 32), VMID: "a0d8bfbc-ab15-4f0e-8cd8-1c9e6c3a4941", Created: time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC), Consistency: "crash", Disks: []PointDisk{{Target: "vda", Bytes: 4096, ImageSHA256: strings.Repeat("1", 64), FullSHA256: strings.Repeat("1", 64)}, {Target: "vdb", Bytes: 8192, ImageSHA256: strings.Repeat("2", 64), FullSHA256: strings.Repeat("2", 64)}}}
	points := []Point{base}
	for _, id := range []string{strings.Repeat("b", 32), strings.Repeat("c", 32)} {
		parent := points[len(points)-1]
		hash, e := parent.Digest()
		if e != nil {
			t.Fatal(e)
		}
		p := Point{Version: 2, ID: id, VMID: base.VMID, Created: parent.Created.Add(time.Minute), Consistency: "filesystem", Parent: parent.ID, ParentManifest: hash}
		for _, prev := range parent.Disks {
			p.Disks = append(p.Disks, PointDisk{Target: prev.Target, Bytes: prev.Bytes, ImageSHA256: strings.Repeat("3", 64), Delta: &DeltaArtifact{Header: Header{2, id, parent.ID, hash, prev.ImageSHA256, "avm-" + parent.ID, prev.Target, prev.Bytes}, Seal: Seal{SHA256: strings.Repeat("4", 64), Bytes: 1000, ChangedBytes: 512, Records: 1}}})
		}
		points = append(points, p)
	}
	return points
}
func TestChainDependencies(t *testing.T) {
	points := chainFixture(t)
	ids, e := ValidateChain(points)
	if e != nil || len(ids) != 3 {
		t.Fatal(ids, e)
	}
	for _, mode := range []string{"missing-base", "missing-parent", "changed-parent", "mixed-vm", "size-change", "target-change", "wrong-image", "missing-disk", "cycle", "wrong-boundary", "unknown-version"} {
		t.Run(mode, func(t *testing.T) {
			raw, _ := json.Marshal(points)
			var p []Point
			json.Unmarshal(raw, &p)
			switch mode {
			case "missing-base":
				p = p[1:]
			case "missing-parent":
				p = append(p[:1], p[2])
			case "changed-parent":
				p[0].Consistency = "filesystem"
			case "mixed-vm":
				p[1].VMID = "b0d8bfbc-ab15-4f0e-8cd8-1c9e6c3a4941"
			case "size-change":
				p[1].Disks[0].Bytes += 512
				p[1].Disks[0].Delta.Header.VirtualSize += 512
			case "target-change":
				p[1].Disks[0].Target = "sda"
				p[1].Disks[0].Delta.Header.Target = "sda"
			case "wrong-image":
				p[1].Disks[0].Delta.Header.ParentDiskSHA256 = strings.Repeat("f", 64)
			case "missing-disk":
				p[1].Disks = p[1].Disks[:1]
			case "cycle":
				p = append(p, p[0])
			case "wrong-boundary":
				p[1].Disks[0].Delta.Header.Boundary = strings.Repeat("e", 32)
			case "unknown-version":
				p[1].Version = 3
			}
			if _, e = ValidateChain(p); e == nil {
				t.Fatal("unsafe backup chain accepted")
			}
		})
	}
}
