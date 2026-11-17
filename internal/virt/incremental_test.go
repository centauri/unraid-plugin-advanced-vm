// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"strings"
	"testing"
)

func TestIncrementalRefusesBackingLayersBeforeMetadataChanges(t *testing.T) {
	source := BackupCapture{Disks: []BackupDisk{{Target: "vda", Path: "/mnt/p/disk.qcow2", Format: "qcow2"}}, Files: []BackupFile{{Path: "/mnt/p/disk.qcow2", Role: "disk"}, {Path: "/mnt/p/base.raw", Role: "disk"}}}
	// No runner is installed: malformed layouts must stop before any command.
	if e := (&Client{}).CheckIncrementalSources(context.Background(), source); e == nil || !strings.Contains(e.Error(), "backing layers") {
		t.Fatal(e)
	}
	source.Files = source.Files[1:]
	if e := (&Client{}).CheckIncrementalSources(context.Background(), source); e == nil || !strings.Contains(e.Error(), "mapping") {
		t.Fatal(e)
	}
}
