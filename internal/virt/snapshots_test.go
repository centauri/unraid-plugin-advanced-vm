// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unraid-advanced-vm/internal/model"
)

func snapshotFixtureClient(t *testing.T) (*Client, *referenceRunner, string) {
	t.Helper()
	c, r, _, dir := referenceClient(t)
	for id, g := range r.guests {
		g.saved = strings.Replace(g.saved, "<name>Network test</name>", "<name>vm</name>", 1)
		g.active = strings.Replace(g.active, "<name>Network test</name>", "<name>vm</name>", 1)
		r.guests[id] = g
	}
	return c, r, dir
}
func TestSnapshotTimelineReadOnlyAndSharedFileObservations(t *testing.T) {
	c, r, dir := snapshotFixtureClient(t)
	catalog := filepath.Join(c.referenceEnv.catalogue, "vm/snapshots.db")
	before, _ := os.ReadFile(catalog)
	st, _ := os.Stat(catalog)
	page, e := c.Snapshots(context.Background(), tuningID)
	if e != nil || !page.Complete || len(page.Entries) != 1 {
		t.Fatal(page, e)
	}
	entry := page.Entries[0]
	if entry.Source != "native" || entry.Identity != "name" || !entry.Recognized || entry.Capture != "disk_only" || entry.Created == nil || len(entry.Files) != 2 {
		t.Fatal(entry)
	}
	if entry.Files[0].Path != filepath.Join(dir, "top.qcow2") || len(entry.Files[0].UsedByVM) != 1 || entry.Files[0].UsedByVM[0] != "config" || !entry.Files[0].Available || entry.Files[0].AllocatedBytes == nil {
		t.Fatal(entry.Files)
	}
	if len(r.reads) != 0 || len(r.commands) != 0 {
		t.Fatal("timeline opened images or mutated VM")
	}
	after, _ := os.ReadFile(catalog)
	end, _ := os.Stat(catalog)
	if string(before) != string(after) || !st.ModTime().Equal(end.ModTime()) {
		t.Fatal("catalogue changed")
	}
}
func TestSnapshotTimelineDoesNotHideUnsupportedOrMissingData(t *testing.T) {
	for _, scenario := range []string{"unknown", "missing", "duplicate", "symlink", "unsafe-name"} {
		t.Run(scenario, func(t *testing.T) {
			c, r, dir := snapshotFixtureClient(t)
			catalog := filepath.Join(c.referenceEnv.catalogue, "vm/snapshots.db")
			switch scenario {
			case "unknown":
				os.WriteFile(catalog, []byte(`{"future snapshot":{"method":"new","foreign":"dependency"}}`), 0600)
			case "missing":
				os.Remove(filepath.Join(dir, "base.raw"))
			case "duplicate":
				os.WriteFile(catalog, []byte(`{"point":{},"point":{}}`), 0600)
			case "symlink":
				os.Remove(catalog)
				os.Symlink(filepath.Join(dir, "top.qcow2"), catalog)
			case "unsafe-name":
				r.guests[tuningID].saved = strings.Replace(r.guests[tuningID].saved, "<name>vm</name>", "<name>../outside</name>", 1)
			}
			page, e := c.Snapshots(context.Background(), tuningID)
			if e != nil || page.Complete {
				t.Fatal(page, e)
			}
			if scenario == "unknown" && (len(page.Entries) != 1 || page.Entries[0].Recognized) {
				t.Fatal("unknown snapshot hidden or recognized", page)
			}
			if scenario == "missing" && (page.Entries[0].Files[1].Available || len(page.Entries[0].Warnings) == 0) {
				t.Fatal("missing file hidden", page)
			}
			if len(r.reads) > 0 {
				t.Fatal("unexpected image read")
			}
		})
	}
}
func TestSnapshotTimelineKeepsNativeAndLibvirtRecordsSeparate(t *testing.T) {
	c, r, dir := snapshotFixtureClient(t)
	r.snapshots["checkpoint"] = `<domainsnapshot><name>checkpoint</name><description>&lt;script&gt;example&lt;/script&gt;</description><creationTime>200</creationTime><memory snapshot="no"/><disks><disk name="vda" snapshot="external" type="file"><driver type="qcow2"/><source file="` + filepath.Join(dir, "top.qcow2") + `"/></disk></disks>` + r.guests[tuningID].saved + `</domainsnapshot>`
	page, e := c.Snapshots(context.Background(), tuningID)
	if e != nil || len(page.Entries) != 2 || !page.Complete {
		t.Fatal(page, e)
	}
	if page.Entries[0].Source != "libvirt" || page.Entries[0].ID == page.Entries[1].ID || page.Entries[0].Description != "<script>example</script>" {
		t.Fatal(page.Entries)
	}
}
func TestSnapshotTimelineRejectsChangedMetadata(t *testing.T) {
	c, r, _ := snapshotFixtureClient(t)
	wrapper := &snapshotDriftRunner{referenceRunner: r}
	c.Runner = wrapper
	if _, e := c.Snapshots(context.Background(), tuningID); e == nil || !strings.Contains(e.Error(), "snapshot inventory changed") {
		t.Fatal("changed empty inventory accepted", e)
	}
}

type snapshotDriftRunner struct {
	*referenceRunner
	lists int
}

func (r *snapshotDriftRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if strings.Contains(strings.Join(args, " "), "snapshot-list") {
		r.lists++
		if r.lists == 2 {
			return []byte("new snapshot\n"), nil
		}
		return nil, nil
	}
	return r.referenceRunner.Run(ctx, name, args...)
}
func TestSnapshotTimelineBoundsAndInvalidID(t *testing.T) {
	c, r, _ := snapshotFixtureClient(t)
	if _, e := c.Snapshots(context.Background(), "../bad"); e == nil {
		t.Fatal("invalid id")
	}
	if len(r.commands) > 0 {
		t.Fatal("invalid id reached runner")
	}
	records := map[string]any{}
	for i := 0; i < 257; i++ {
		records[strings.Repeat("x", i+1)] = map[string]any{}
	}
	raw, _ := json.Marshal(records)
	if _, e := nativeSnapshotRows(raw); e == nil {
		t.Fatal("unbounded entries")
	}
	for _, v := range []string{"", "-1", "9999999999999999999"} {
		if snapshotTime(v) != nil {
			t.Fatal("invalid timestamp")
		}
	}
}

func TestNativeUnownedParentBlocksSnapshotNameReuse(t *testing.T) {
	c, _, _ := snapshotFixtureClient(t)
	file := filepath.Join(c.referenceEnv.catalogue, "vm/snapshots.db")
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	var data map[string]map[string]any
	if e = json.Unmarshal(raw, &data); e != nil {
		t.Fatal(e)
	}
	for _, entry := range data {
		entry["parent"] = "ForeignParent"
	}
	raw, e = json.Marshal(data)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = c.ChainCatalogue("vm", nil, "ForeignParent"); e == nil {
		t.Fatal("adopted name referenced as an unmanaged parent")
	}
	if _, e = c.ChainCatalogue("vm", nil, "NewPoint"); e != nil {
		t.Fatal(e)
	}
}

func TestJournalCheckpointNeedsMatchingTimelineOverlays(t *testing.T) {
	created := time.Unix(12345, 0)
	point := Checkpoint{Name: "Baseline", Created: created.Unix(), Disks: []CheckpointDisk{{Target: "vda", Overlay: "/pool/a"}, {Target: "vdb", Overlay: "/pool/b"}}}
	row := model.Snapshot{Source: "native", Recognized: true, Name: "Baseline", Created: &created, Files: []model.SnapshotFile{
		{Role: "overlay", Target: "vdb", Path: "/pool/b"}, {Role: "backing", Target: "vda", Path: "/pool/base"}, {Role: "overlay", Target: "vda", Path: "/pool/a"},
	}}
	if !point.MatchesSnapshot(row) {
		t.Fatal("complete matching disk map was unavailable")
	}
	row.Files[0].Path = "/pool/replacement"
	if point.MatchesSnapshot(row) {
		t.Fatal("matched a different snapshot with the same name and timestamp")
	}
}
