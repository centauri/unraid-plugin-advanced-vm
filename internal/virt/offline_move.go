// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unraid-advanced-vm/internal/model"
)

// Only these libvirt elements and attributes have a host-to-host mapping.
// Metadata is opaque. Validate every executable part before preserving original XML bytes.
var moveFields = map[string]string{
	"loader": "readonly secure type format", "nvram": "type format template templateFormat", "firmware": "", "tpm": "model", "backend": "type version persistent_state", "active_pcr_banks": "", "sha1": "", "sha256": "", "sha384": "", "sha512": "",

	"domain": "type", "name": "", "uuid": "", "title": "", "description": "", "genid": "", "metadata": "",
	"memory": "unit", "currentMemory": "unit", "vcpu": "placement current", "os": "", "type": "arch machine", "boot": "dev order",
	"features": "", "acpi": "", "apic": "", "pae": "", "vmport": "state", "smm": "state", "cpu": "mode match check migratable", "model": "fallback type name", "vendor": "", "feature": "policy name", "topology": "sockets dies clusters cores threads",
	"clock": "offset", "timer": "name tickpolicy present", "on_poweroff": "", "on_reboot": "", "on_crash": "", "pm": "", "suspend-to-mem": "enabled", "suspend-to-disk": "enabled",
	"devices": "", "emulator": "", "disk": "type device", "driver": "name type cache io discard detect_zeroes", "source": "file bridge", "backingStore": "", "target": "dev bus type port chassis busNr hotplug index", "serial": "type", "address": "type domain bus slot function multifunction controller target unit port",
	"controller": "type index model ports", "alias": "name", "interface": "type", "mac": "address", "link": "state", "graphics": "type port autoport listen sharePolicy", "listen": "type address",
	"video": "", "memballoon": "model", "input": "type bus", "audio": "id type", "console": "type", "protocol": "type", "bootmenu": "enable timeout", "bios": "useserial rebootTimeout",
	"watchdog": "model action", "panic": "model", "port": "isolated", "rom": "enabled bar",
}

func moveXMLProfile(raw string) error {
	d := xml.NewDecoder(strings.NewReader(raw))
	stack := []string{}
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		switch n := tok.(type) {
		case xml.Directive, xml.ProcInst:
			return errors.New("offline move disallows XML directives")
		case xml.StartElement:
			stack = append(stack, n.Name.Local)
			if len(stack) > 64 {
				return errors.New("domain XML exceeds depth limit")
			}
			if len(stack) > 1 && stack[1] == "metadata" {
				continue
			}
			name := n.Name.Local
			fields, ok := moveFields[name]
			if !ok || n.Name.Space != "" {
				return fmt.Errorf("offline move has no mapping for element %s", name)
			}
			path := strings.Join(stack, "/")
			if path == "domain/devices/video/model" {
				fields = "type ram vram vgamem heads primary"
			}
			if path == "domain/os" {
				fields = "firmware"
			}
			if path == "domain/os/firmware/feature" {
				fields = "enabled name"
			}
			if path == "domain/devices/tpm/backend/source" {
				fields = "type path"
			}
			for _, a := range n.Attr {
				if path == "domain" && a.Value != "kvm" {
					return errors.New("offline relocation requires a KVM domain")
				}
				if !slices.Contains(strings.Fields(fields), a.Name.Local) || a.Name.Space != "" {
					return fmt.Errorf("offline move has no mapping for %s attribute %s", name, a.Name.Local)
				}
				// Source and target elements have different meanings on different devices.
				if name == "source" && path != "domain/devices/tpm/backend/source" && !((path == "domain/devices/disk/source" && a.Name.Local == "file") || (path == "domain/devices/interface/source" && a.Name.Local == "bridge")) {
					return errors.New("unmapped host device source")
				}
				if (path == "domain/devices/console" || path == "domain/devices/serial") && a.Name.Local == "type" && a.Value != "pty" {
					return errors.New("only local PTY consoles can move")
				}
				if path == "domain/devices/interface" && a.Value != "bridge" {
					return errors.New("only bridge interfaces can move")
				}
				if path == "domain/devices/disk" && a.Name.Local == "device" && a.Value != "disk" {
					return errors.New("remove removable media before moving")
				}
				if path == "domain/devices/graphics" && ((a.Name.Local == "type" && a.Value != "vnc") || (a.Name.Local == "autoport" && a.Value != "yes")) {
					return errors.New("graphics requires automatic VNC ports")
				}
				if (name == "listen" && a.Name.Local == "address" || name == "graphics" && a.Name.Local == "listen") && a.Value != "127.0.0.1" && a.Value != "0.0.0.0" && a.Value != "::1" {
					return errors.New("graphics address requires a destination mapping")
				}
				if name == "driver" && a.Name.Local == "name" && a.Value != "qemu" {
					return errors.New("only QEMU disk drivers can move")
				}
			}
		case xml.CharData:
			if strings.Join(stack, "/") == "domain/devices/emulator" && strings.TrimSpace(string(n)) != "/usr/bin/qemu-system-x86_64" {
				return errors.New("unsupported emulator path")
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	return nil
}
func MovedXML(raw, uuid, name string, disks map[string]string, directory, bridge string) (string, error) {
	if e := moveXMLProfile(raw); e != nil {
		return "", e
	}
	x, v, e := Parse(raw)
	if e != nil || x.UUID != uuid || x.Name != name || len(v.Disks) != len(disks) {
		return "", errors.New("offline move requires a matching file-disk definition")
	}
	if bridge != "" && len(v.NICs) == 0 {
		return "", errors.New("guest has no bridge to map")
	}
	for _, d := range v.Disks {
		if !filepath.IsAbs(disks[d.Target]) || d.ReadOnly || d.Backing || (d.Format != "raw" && d.Format != "qcow2") {
			return "", errors.New("only independent writable RAW or QCOW2 disks can move")
		}
	}
	callbacks := map[string]func(string, xml.StartElement) (string, error){
		"domain/devices/disk": func(part string, _ xml.StartElement) (string, error) {
			var disk struct {
				Target struct {
					Dev string `xml:"dev,attr"`
				} `xml:"target"`
			}
			if e := xml.Unmarshal([]byte(part), &disk); e != nil {
				return "", e
			}
			return editElements(part, map[string]func(string, xml.StartElement) (string, error){
				"disk/source": func(s string, _ xml.StartElement) (string, error) {
					return replaceDiskAttribute(s, "file", disks[disk.Target.Dev])
				},
				"disk/driver": func(s string, _ xml.StartElement) (string, error) { return replaceDiskAttribute(s, "type", "raw") },
			})
		}}
	_, loader, nv, e := BackupDefinition(raw)
	if e != nil {
		return "", e
	}
	if loader != "" && nv != "" {
		callbacks["domain/os/loader"] = func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, filepath.Join(directory, "firmware.bin"), nil, nil)
		}
		callbacks["domain/os/nvram"] = func(_ string, n xml.StartElement) (string, error) {
			return leafXML(n, filepath.Join(directory, "nvram.bin"), nil, map[string]bool{"template": true, "templateFormat": true})
		}
	}
	if v.TPM {
		callbacks["domain/devices/tpm/backend"] = tpmBackendAt(directory)
	}
	if bridge != "" {
		callbacks["domain/devices/interface/source"] = func(s string, _ xml.StartElement) (string, error) { return replaceDiskAttribute(s, "bridge", bridge) }
	}
	return editElements(raw, callbacks)
}
func (c *Client) CheckMoveSource(ctx context.Context, id, name string) error {
	return c.moveSnapshotCheck(ctx, id, name)
}
func (c *Client) MoveNetworks(ctx context.Context, id string, nics []model.NIC) error {
	if len(nics) == 0 {
		return nil
	}
	nets, e := c.Networks(ctx)
	if e != nil {
		return e
	}
	seen := map[string]bool{}
	for _, n := range nics {
		if n.Type != "bridge" || !slices.ContainsFunc(nets.Interfaces, func(v model.NetworkInterface) bool { return v.Bridge && v.Name == n.Bridge }) {
			return errors.New("required destination bridge is unavailable")
		}
		if seen[n.MAC] {
			return errors.New("duplicate guest MAC")
		}
		seen[n.MAC] = true
		if e = c.checkMACOwnership(ctx, model.Change{VMID: id, Target: n.MAC}, false); e != nil {
			return e
		}
	}
	return nil
}
