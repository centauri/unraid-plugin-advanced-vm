// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unraid-advanced-vm/internal/model"
)

var templateBridge = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,15}$")

// Use a fresh, locally administered MAC for every instance. Links start down.
// Build adapters from the bridge and model only so filters, host scripts, PCI
// addresses and host-side targets from the source cannot leak into an instance.
func TemplateDefinition(raw, id, name, directory string, disks map[string]string) (string, error) {
	if e := CheckLiveRecoveryDefinition(raw); e != nil {
		return "", e
	}
	def, e := RestoreDefinition(raw, id, name, directory, disks)
	if e != nil {
		return "", e
	}
	devices, e := domainDevices(raw)
	if e != nil {
		return "", e
	}
	var adapters strings.Builder
	i := 0
	for _, v := range devices {
		if v.node.XMLName.Local != "interface" {
			continue
		}
		var n struct {
			Type   string `xml:"type,attr"`
			Source struct {
				Bridge string `xml:"bridge,attr"`
			} `xml:"source"`
			Model struct {
				Type string `xml:"type,attr"`
			} `xml:"model"`
			Children []rollbackNode `xml:",any"`
		}
		if xml.Unmarshal([]byte(v.data), &n) != nil || n.Type != "bridge" || !templateBridge.MatchString(n.Source.Bridge) || n.Model.Type != "virtio" {
			return "", errors.New("templates support ordinary bridged VirtIO adapters")
		}
		for _, child := range n.Children {
			switch child.XMLName.Local {
			case "mac", "target", "address", "alias", "link":
			default:
				return "", errors.New("template adapter has additional dependencies")
			}
		}
		h := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", id, i)))
		i++
		fmt.Fprintf(&adapters, "<interface type='bridge'><mac address='02:%02x:%02x:%02x:%02x:%02x'/><source bridge='%s'/><model type='virtio'/><link state='down'/></interface>", h[0], h[1], h[2], h[3], h[4], n.Source.Bridge)
	}
	return appendTemplateDevices(def, adapters.String())
}
func WithNoCloudDisk(def, directory string) (string, error) {
	x, _, err := Parse(def)
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, disk := range x.Devices.Disks {
		used[disk.Target.Dev] = true
	}
	source, err := leafXML(xml.StartElement{Name: xml.Name{Local: "source"}}, "", map[string]string{"file": filepath.Join(directory, "seed.img")}, nil)
	if err != nil {
		return "", err
	}
	for ch := 'a'; ch <= 'z'; ch++ {
		target := "vd" + string(ch)
		if !used[target] {
			return appendTemplateDevices(def, "<disk type='file' device='disk'><driver name='qemu' type='raw'/>"+source+"<target dev='"+target+"' bus='virtio'/><readonly/></disk>")
		}
	}
	return "", errors.New("no available VirtIO disk target for the NoCloud seed")
}
func appendTemplateDevices(def, devices string) (string, error) {
	return editElements(def, map[string]func(string, xml.StartElement) (string, error){"domain/devices": func(s string, _ xml.StartElement) (string, error) {
		i := strings.LastIndex(s, "</devices>")
		if i < 0 {
			return "", errors.New("missing devices closing tag")
		}
		return s[:i] + devices + s[i:], nil
	}})
}

func (c *Client) DefineTemplate(ctx context.Context, raw, id, name string) error {
	x, d, e := Parse(raw)
	if e != nil || x.UUID != id || x.Name != name || d.TPM || d.NVRAM != "" {
		return errors.New("invalid template instance")
	}
	for _, n := range d.NICs {
		if n.Link != "down" {
			return errors.New("instance adapter must start disconnected")
		}
		if e = c.checkMACOwnership(ctx, model.Change{VMID: id, Target: n.MAC}, false); e != nil {
			return e
		}
	}
	if e = c.RestoreIdentityAvailable(ctx, id, name); e != nil {
		return e
	}
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("validated template definition unavailable")
	}
	_, e = runner.RunInput(ctx, "virsh", []byte(raw), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate")
	return e
}
func (c *Client) VerifyTemplate(ctx context.Context, raw string) (bool, error) {
	x, want, e := Parse(raw)
	if e != nil {
		return false, e
	}
	v, e := c.VM(ctx, x.UUID)
	if e != nil {
		return false, e
	}
	if v.UUID != x.UUID || v.Name != x.Name || v.State != "shut off" || v.Active != nil || len(v.Saved.NICs) != len(want.NICs) || len(v.Saved.Disks) != len(want.Disks) || v.Saved.VCPUs != want.VCPUs || v.Saved.MemoryKiB != want.MemoryKiB || v.Saved.Machine != want.Machine {
		return false, nil
	}
	for i, d := range want.Disks {
		a := v.Saved.Disks[i]
		if d.ReadOnly != a.ReadOnly || d.Target != a.Target || d.Source != a.Source || !filepath.IsAbs(a.Source) || a.Format != "raw" || a.Backing {
			return false, nil
		}
	}
	for i, n := range want.NICs {
		a := v.Saved.NICs[i]
		if n.MAC != a.MAC || n.Bridge != a.Bridge || a.Model != "virtio" || a.Link != "down" {
			return false, nil
		}
	}
	ids, e := c.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	if e != nil {
		return false, e
	}
	for _, id := range strings.Fields(string(ids)) {
		if id == x.UUID {
			return false, nil
		}
	}
	return true, nil
}
