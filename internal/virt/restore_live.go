// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
)

// Called after BackupDefinition validates the disk and device shapes.
// A live set has no synchronized firmware or auxiliary host device state.
func CheckLiveRecoveryDefinition(raw string) error {
	return checkRecoveryDevices(raw, false)
}
func checkRecoveryDevices(raw string, withFirmware bool) error {
	decoder := xml.NewDecoder(strings.NewReader(raw))
	var stack []string
	localGraphics := false
	for {
		token, e := decoder.Token()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		switch n := token.(type) {
		case xml.EndElement:
			if strings.Join(stack, "/") == "domain/devices/graphics" && !localGraphics {
				return errors.New("recovery requires an explicit local console listener")
			}
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			if len(stack) == 1 && n.Name.Local == "metadata" {
				if e = decoder.Skip(); e != nil {
					return e
				}
				continue
			}
			stack = append(stack, n.Name.Local)
			path := strings.Join(stack, "/")
			attrs := map[string]string{}
			for _, a := range n.Attr {
				attrs[a.Name.Local] = a.Value
			}
			switch path {
			case "domain/devices/emulator":
				var path string
				if e = decoder.DecodeElement(&path, &n); e != nil {
					return e
				}
				path = strings.TrimSpace(path)
				if path != "/usr/bin/qemu-system-x86_64" && !(withFirmware && path == "/usr/local/sbin/qemu") {
					return errors.New("recovery requires the host QEMU emulator")
				}
				stack = stack[:len(stack)-1]
				continue
			case "domain/os":
				if f := attrs["firmware"]; !withFirmware && f != "" && f != "bios" {
					return errors.New("live disk recovery requires a BIOS guest")
				}
			case "domain/os/loader", "domain/os/nvram", "domain/os/varstore", "domain/os/firmware", "domain/devices/tpm":
				if !withFirmware {
					return errors.New("live disk backup has no synchronized firmware or TPM recovery state")
				}
			case "domain/devices/audio":
				if attrs["type"] != "none" {
					return errors.New("recovery requires an isolated audio device")
				}
			case "domain/devices/channel":
				if withFirmware && attrs["type"] == "qemu-vdagent" {
					var channel rollbackNode
					if err := decoder.DecodeElement(&channel, &n); err != nil {
						return err
					}
					if !validDisplayAgent(channel) {
						return errors.New("unsupported QEMU display agent configuration")
					}
					stack = stack[:len(stack)-1]
					continue
				}
				if attrs["type"] != "unix" {
					return errors.New("recovery requires an automatically allocated guest-agent channel")
				}
			case "domain/devices/channel/target":
				if attrs["type"] != "virtio" || attrs["name"] != "org.qemu.guest_agent.0" {
					return errors.New("unsupported recovery channel")
				}
			case "domain/devices/serial", "domain/devices/console":
				if attrs["type"] != "pty" {
					return errors.New("recovery requires isolated serial and console devices")
				}
			case "domain/devices/graphics":
				localGraphics = attrs["listen"] == "127.0.0.1" || attrs["listen"] == "::1"
				if attrs["type"] != "vnc" || attrs["autoport"] != "yes" || (attrs["listen"] != "" && attrs["listen"] != "127.0.0.1" && attrs["listen"] != "::1") {
					return errors.New("recovery requires an isolated graphical console")
				}
			case "domain/devices/graphics/listen":
				localGraphics = true
				if attrs["type"] != "none" && (attrs["type"] != "address" || attrs["address"] != "127.0.0.1" && attrs["address"] != "::1") {
					return errors.New("recovery requires a local console listener")
				}
			case "domain/devices/graphics/gl", "domain/devices/audio/backend", "domain/devices/rng/backend", "domain/devices/disk/auth", "domain/devices/input/source":
				return errors.New("recovery cannot isolate this host device dependency")
			}
			// Disk sources are replaced, network interfaces removed. All other
			// explicit host files, device nodes and transport endpoints are excluded.
			if !(withFirmware && path == "domain/devices/tpm/backend/source") && path != "domain/devices/disk/source" && !strings.HasPrefix(path, "domain/devices/interface/") {
				for _, k := range []string{"file", "path", "socket", "devnode", "service", "host", "device", "rendernode", "keyfile"} {
					if k == "device" && path == "domain/devices/disk" {
						continue
					}
					if attrs[k] != "" {
						return errors.New("recovery requires separate host files or endpoints")
					}
				}
			}
		}
	}
}

// Give a validation copy its own local VNC port and libvirt-generated agent
// socket. The source may use the ordinary Unraid wildcard console listener.
func isolatedTPMDevices(raw string) (string, error) {
	isolated, e := editElements(raw, map[string]func(string, xml.StartElement) (string, error){
		"domain/devices/graphics": func(original string, n xml.StartElement) (string, error) {
			var g rollbackNode
			if xml.Unmarshal([]byte(original), &g) != nil {
				return "", errors.New("invalid console definition")
			}
			if !slices.Contains(n.Attr, xml.Attr{Name: xml.Name{Local: "type"}, Value: "vnc"}) {
				return original, nil
			}
			policy := ""
			for _, a := range n.Attr {
				if a.Name.Space != "" {
					return "", errors.New("unrecognized VNC console attribute namespace")
				}
				switch a.Name.Local {
				case "type", "listen", "autoport", "port", "websocket", "keymap":
				case "sharePolicy":
					if !slices.Contains([]string{"ignore", "allow-exclusive", "force-shared"}, a.Value) {
						return "", errors.New("unsupported VNC sharing policy")
					}
					policy = " sharePolicy='" + a.Value + "'"
				default:
					return "", errors.New("unrecognized VNC console setting")
				}
			}
			for _, ch := range g.Children {
				if ch.XMLName != (xml.Name{Local: "listen"}) || len(ch.Children) > 0 {
					return "", errors.New("unrecognized VNC console extension")
				}
			}
			return "<graphics type='vnc' autoport='yes' listen='127.0.0.1'" + policy + "/>", nil
		},
		"domain/devices/channel": func(channel string, n xml.StartElement) (string, error) {
			if !slices.Contains(n.Attr, xml.Attr{Name: xml.Name{Local: "type"}, Value: "unix"}) {
				return channel, nil
			}
			return editElements(channel, map[string]func(string, xml.StartElement) (string, error){"channel/source": func(original string, n xml.StartElement) (string, error) {
				var ch rollbackNode
				if xml.Unmarshal([]byte(original), &ch) != nil || len(ch.Children) > 0 || !slices.Contains(n.Attr, xml.Attr{Name: xml.Name{Local: "mode"}, Value: "bind"}) {
					return original, nil
				}
				for _, a := range n.Attr {
					if a.Name.Local != "mode" && a.Name.Local != "path" {
						return original, nil
					}
				}
				return "", nil
			}})
		},
	})
	if e != nil {
		return "", e
	}
	return isolated, checkRecoveryDevices(isolated, true)
}

// QEMU implements this channel internally. Accept only the saved virtio display
// agent target and in-process clipboard/mouse options, without host endpoints.
func validDisplayAgent(n rollbackNode) bool {
	if !n.hasAttribute("type", "qemu-vdagent") || strings.TrimSpace(n.Text) != "" {
		return false
	}
	seen := map[string]bool{}
	for _, child := range n.Children {
		key := child.XMLName.Local
		if child.XMLName.Space != "" || seen[key] || strings.TrimSpace(child.Text) != "" || (key != "source" && len(child.Children) > 0) {
			return false
		}
		seen[key] = true
		switch key {
		case "target":
			if len(child.Attr) != 2 || !slices.Contains(child.Attr, xml.Attr{Name: xml.Name{Local: "type"}, Value: "virtio"}) || !slices.Contains(child.Attr, xml.Attr{Name: xml.Name{Local: "name"}, Value: "com.redhat.spice.0"}) {
				return false
			}
		case "source":
			if len(child.Attr) != 0 {
				return false
			}
			options := map[string]bool{}
			for _, option := range child.Children {
				k := option.XMLName.Local
				if options[k] || option.XMLName.Space != "" || len(option.Children) > 0 || strings.TrimSpace(option.Text) != "" {
					return false
				}
				options[k] = true
				switch k {
				case "clipboard":
					if !option.hasAttribute("copypaste", "yes") && !option.hasAttribute("copypaste", "no") {
						return false
					}
				case "mouse":
					if !option.hasAttribute("mode", "client") && !option.hasAttribute("mode", "server") {
						return false
					}
				default:
					return false
				}
			}
		case "address":
			for _, a := range child.Attr {
				if a.Name.Space != "" || !slices.Contains([]string{"type", "controller", "bus", "port"}, a.Name.Local) {
					return false
				}
			}
			if !slices.Contains(child.Attr, xml.Attr{Name: xml.Name{Local: "type"}, Value: "virtio-serial"}) {
				return false
			}
		case "alias":
			if len(child.Attr) != 1 || child.Attr[0].Name != (xml.Name{Local: "name"}) {
				return false
			}
		default:
			return false
		}
	}
	return seen["target"]
}
