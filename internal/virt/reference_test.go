// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

func catalogueFixture(top, base string) []byte {
	x := map[string]any{"checkpoint": map[string]any{"name": "checkpoint", "method": "QEMU", "parent": "Base", "state": "shutoff", "desc": nil, "creationtime": "123", "primarypath": filepath.Dir(top), "memory": map[string]any{"@attributes": map[string]string{"snapshot": "no"}}, "backing": map[string][]string{"vda": {top, base}, "rvda": {base, top}}, "disks": []any{map[string]any{"@attributes": map[string]string{"name": "vda", "snapshot": "external", "type": "file"}, "driver": map[string]any{"@attributes": map[string]string{"type": "qcow2"}}, "source": map[string]any{"@attributes": map[string]string{"file": top}}}}}}
	b, _ := json.Marshal(x)
	return b
}
func TestNativeReferenceCatalogues(t *testing.T) {
	raw := catalogueFixture("/mnt/pool/top.qcow2", "/mnt/pool/base.raw")
	refs, e := nativeSnapshotReferences(raw)
	if e != nil || len(refs) != 2 {
		t.Fatal(refs, e)
	}
	for _, change := range []func(string) string{
		func(s string) string { return strings.Replace(s, `"method":"QEMU"`, `"method":"ZFS"`, 1) },
		func(s string) string {
			return strings.Replace(s, `"method":"QEMU"`, `"method":"QEMU","futureStorage":"/hidden"`, 1)
		},
		func(s string) string {
			return strings.Replace(s, `"method":"QEMU"`, `"method":"bad","method":"QEMU"`, 1)
		},
		func(s string) string { return strings.Replace(s, `"source":{`, `"source":{"dataStore":"/hidden",`, 1) },
		func(s string) string {
			return strings.Replace(s, `"rvda":["/mnt/pool/base.raw","/mnt/pool/top.qcow2"]`, `"rvda":[]`, 1)
		},
	} {
		if _, e = nativeSnapshotReferences([]byte(change(string(raw)))); e == nil {
			t.Fatal("unknown/inconsistent catalogue accepted")
		}
	}
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "vm"), 0700)
	p := filepath.Join(root, "vm/snapshots.db")
	os.WriteFile(p, raw, 0600)
	before, _ := os.Stat(p)
	_, seal, e := readNativeCatalogues(root)
	if e != nil || seal == "" {
		t.Fatal(e)
	}
	after, _ := os.Stat(p)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("catalogue written")
	}
	os.Remove(p)
	os.Symlink("missing", p)
	if _, _, e = readNativeCatalogues(root); e == nil {
		t.Fatal("symlink accepted")
	}
}

type referenceRunner struct {
	*networkRunner
	images    map[string]string
	reads     []string
	onRead    func()
	snapshots map[string]string
}

func (r *referenceRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "qemu-img" {
		if len(args) != 3 || args[0] != "info" || args[1] != "--output=json" {
			return nil, errors.New("unsafe image command")
		}
		r.reads = append(r.reads, args[2])
		if r.onRead != nil {
			f := r.onRead
			r.onRead = nil
			f()
		}
		raw, ok := r.images[args[2]]
		if !ok {
			return nil, errors.New("unexpected image read")
		}
		return []byte(raw), nil
	}
	a := args[3:]
	if a[0] == "--readonly" {
		a = a[1:]
	}
	if a[0] == "snapshot-list" {
		names := []string{}
		for n := range r.snapshots {
			names = append(names, n)
		}
		return []byte(strings.Join(names, "\n")), nil
	}
	if a[0] == "snapshot-dumpxml" {
		return []byte(r.snapshots[a[2]]), nil
	}
	return r.networkRunner.Run(ctx, name, args...)
}
func refDisk(path, format, extra string) string {
	return `<disk type="file" device="disk"><driver type="` + format + `"/><source file="` + path + `"/><target dev="vda" bus="virtio"/>` + extra + `</disk>`
}
func refInfo(format, backing string) string {
	x := map[string]any{"format": format, "virtual-size": 4096, "format-specific": map[string]any{"type": format, "data": map[string]any{"corrupt": false}}}
	if backing != "" {
		x["backing-filename"] = backing
		x["full-backing-filename"] = backing
		x["backing-filename-format"] = "raw"
	}
	b, _ := json.Marshal(x)
	return string(b)
}
func referenceClient(t *testing.T) (*Client, *referenceRunner, model.Change, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"candidate.raw", "top.qcow2", "base.raw", "active.raw"} {
		os.WriteFile(filepath.Join(dir, n), []byte("fixture"), 0600)
	}
	root := filepath.Join(dir, "catalogues")
	os.Mkdir(root, 0700)
	os.Mkdir(filepath.Join(root, "vm"), 0700)
	os.WriteFile(filepath.Join(root, "vm/snapshots.db"), catalogueFixture(filepath.Join(dir, "top.qcow2"), filepath.Join(dir, "base.raw")), 0600)
	c, n := newNetworkClient()
	r := &referenceRunner{networkRunner: n, images: map[string]string{}, snapshots: map[string]string{}}
	c.Runner = r
	saved := netDomain(tuningID, "pc", pciRoot+refDisk(filepath.Join(dir, "top.qcow2"), "qcow2", ""))
	n.guests[tuningID] = &netGuest{saved: saved, state: "shut off"}
	active := netDomain(otherVM, "pc", pciRoot+refDisk(filepath.Join(dir, "active.raw"), "raw", ""))
	n.guests[otherVM] = &netGuest{saved: active, active: active, state: "running", id: "42"}
	r.images[filepath.Join(dir, "top.qcow2")] = refInfo("qcow2", filepath.Join(dir, "base.raw"))
	r.images[filepath.Join(dir, "base.raw")] = refInfo("raw", "")
	c.referenceEnv = &referenceEnvironment{root, func() ([]storage.Mount, error) {
		return []storage.Mount{{ID: "1", Path: dir, Root: "/", Device: "1:1", FS: "xfs"}}, nil
	}}
	return c, r, model.Change{VMID: tuningID, Target: "vdb", Value: filepath.Join(dir, "candidate.raw"), Format: "raw"}, dir
}
func TestUnrelatedSnapshotsDoNotBlockAndActiveImagesAreNotOpened(t *testing.T) {
	c, r, ch, dir := referenceClient(t)
	if e := c.diskOwnership(context.Background(), ch); e != nil {
		t.Fatal(e)
	}
	for _, path := range r.reads {
		if path == filepath.Join(dir, "active.raw") {
			t.Fatal("qemu-img opened an active disk")
		}
	}
	if len(r.reads) != 2 {
		t.Fatal("unexpected or duplicate metadata reads", r.reads)
	}
	ch.Value = filepath.Join(dir, "base.raw")
	if e := c.diskOwnership(context.Background(), ch); e == nil {
		t.Fatal("snapshot ancestor accepted")
	}
}
func TestOwnershipAliasMissingCyclesAndDrift(t *testing.T) {
	for _, scenario := range []string{"hardlink", "missing", "cycle", "metadata drift", "domain drift", "unknown catalogue"} {
		t.Run(scenario, func(t *testing.T) {
			c, r, ch, dir := referenceClient(t)
			switch scenario {
			case "hardlink":
				os.Remove(ch.Value)
				os.Link(filepath.Join(dir, "base.raw"), ch.Value)
			case "missing":
				os.Remove(filepath.Join(dir, "base.raw"))
			case "cycle":
				r.images[filepath.Join(dir, "top.qcow2")] = strings.ReplaceAll(refInfo("qcow2", filepath.Join(dir, "top.qcow2")), `"backing-filename-format":"raw"`, `"backing-filename-format":"qcow2"`)
			case "metadata drift":
				r.onRead = func() { os.WriteFile(filepath.Join(dir, "top.qcow2"), []byte("changed fixture"), 0600) }
			case "domain drift":
				r.onRead = func() {
					r.guests[otherVM].active = strings.Replace(r.guests[otherVM].active, "</domain>", "<description>changed</description></domain>", 1)
				}
			case "unknown catalogue":
				os.WriteFile(filepath.Join(c.referenceEnv.catalogue, "vm/snapshots.db"), []byte(`{"future":{"newStorage":"/secret"}}`), 0600)
			}
			if e := c.diskOwnership(context.Background(), ch); e == nil {
				t.Fatal("uncertain ownership accepted")
			}
		})
	}
}
func TestActiveQCOW2ChainUsesLibvirtOnly(t *testing.T) {
	c, r, ch, dir := referenceClient(t)
	top := filepath.Join(dir, "top.qcow2")
	base := filepath.Join(dir, "base.raw")
	active := netDomain(tuningID, "pc", pciRoot+refDisk(top, "qcow2", `<backingStore type="file"><format type="raw"/><source file="`+base+`"/><backingStore/></backingStore>`))
	r.guests[tuningID].active = active
	r.guests[tuningID].state = "running"
	r.guests[tuningID].id = "7"
	if e := c.diskOwnership(context.Background(), ch); e != nil {
		t.Fatal(e)
	}
	if len(r.reads) != 0 {
		t.Fatal("active layer opened by qemu-img", r.reads)
	}
	r.guests[tuningID].active = r.guests[tuningID].saved
	if e := c.diskOwnership(context.Background(), ch); e == nil {
		t.Fatal("unresolved active chain accepted")
	}
}
func TestSnapshotXMLAndRelativeBackingPaths(t *testing.T) {
	raw := `<domainsnapshot><name>point</name><memory snapshot="no"/><disks><disk name="vda" snapshot="external" type="file"><source file="/mnt/pool/top.qcow2"/><driver type="qcow2"/></disk></disks>` + netDomain(tuningID, "pc", refDisk("/mnt/pool/base.raw", "raw", "")) + `</domainsnapshot>`
	refs, e := snapshotReferences(raw, tuningID, "point")
	if e != nil || len(refs) != 2 {
		t.Fatal(refs, e)
	}
	if _, e = snapshotReferences(strings.Replace(raw, "</domainsnapshot>", "<newStorage/></domainsnapshot>", 1), tuningID, "point"); e == nil {
		t.Fatal("unknown snapshot extension accepted")
	}
	for _, fragment := range []string{`<dataStore/>`, `<source file="/hidden"/>`} {
		malformed := strings.Replace(raw, `</disk></disks>`, fragment+`</disk></disks>`, 1)
		if _, e := snapshotReferences(malformed, tuningID, "point"); e == nil {
			t.Fatal("unknown or duplicate source accepted")
		}
	}
	info := strings.ReplaceAll(refInfo("qcow2", "/mnt/pool/base.raw"), `"backing-filename":"/mnt/pool/base.raw"`, `"backing-filename":"base.raw"`)
	parsed, e := parseReferencedImage([]byte(info), "/mnt/pool/top.qcow2")
	if e != nil || parsed.backing[0].Path != "/mnt/pool/base.raw" {
		t.Fatal(parsed, e)
	}
}

func TestEveryActiveChainProtectsItsOwnBackingFiles(t *testing.T) {
	c, r, ch, dir := referenceClient(t)
	top := filepath.Join(dir, "top.qcow2")
	makeActive := func(id, base string) string {
		return netDomain(id, "pc", pciRoot+refDisk(top, "qcow2", `<backingStore type="file"><format type="raw"/><source file="`+base+`"/><backingStore/></backingStore>`))
	}
	r.guests[tuningID].active = makeActive(tuningID, filepath.Join(dir, "base.raw"))
	r.guests[tuningID].state = "running"
	r.guests[tuningID].id = "7"
	r.guests[otherVM].active = makeActive(otherVM, ch.Value)
	if err := c.diskOwnership(context.Background(), ch); err == nil || !strings.Contains(err.Error(), "referenced by another disk or recovery point") {
		t.Fatal("second active chain was hidden by first", err)
	}
}

func TestRetirementDependenciesIncludesBootArtifacts(t *testing.T) {
	raw := `<domainsnapshot><domain><metadata><q:commandline xmlns:q="http://libvirt.org/schemas/domain/qemu/1.0"/></metadata><os><loader>/boot/firmware</loader><kernel>/mnt/pool/vmlinuz</kernel><initrd>/mnt/pool/initrd</initrd><nvram template="/usr/share/vars"/><acpi><table>/mnt/pool/table</table></acpi></os><sysinfo><entry file="/mnt/pool/secret"/></sysinfo></domain></domainsnapshot>`
	refs, err := retirementDependencies(raw)
	if err != nil || len(refs) != 6 {
		t.Fatal(refs, err)
	}
	for _, x := range []string{`<domain><devices><filesystem/></devices></domain>`, `<domain><q:commandline xmlns:q="http://libvirt.org/schemas/domain/qemu/1.0"/></domain>`, `<domain><os><kernel>relative</kernel></os></domain>`} {
		if _, err := retirementDependencies(x); err == nil {
			t.Fatal(x)
		}
	}
}
