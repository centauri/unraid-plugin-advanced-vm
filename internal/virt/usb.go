// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

type USBDevice struct {
	Port                         string   `json:"port"`
	ID                           string   `json:"id"`
	Name                         string   `json:"name"`
	Blocked                      string   `json:"blocked,omitempty"`
	Live                         []string `json:"live,omitempty"`
	Saved                        []string `json:"saved,omitempty"`
	vendor, product, bus, device int
	stamp                        string
}

var usbPort = regexp.MustCompile(`^[0-9]{1,3}-[0-9]{1,3}([.][0-9]{1,3}){0,6}$`)

func usbDevices(root string) ([]USBDevice, error) {
	entries, e := os.ReadDir(root)
	if e != nil {
		return nil, e
	}
	devices := []USBDevice{}
	counts := map[string]int{}
	for _, entry := range entries {
		port := entry.Name()
		if !usbPort.MatchString(port) {
			continue
		}
		dir := filepath.Join(root, port)
		read := func(key string) string {
			b, _ := os.ReadFile(filepath.Join(dir, key))
			return strings.TrimSpace(string(b))
		}
		v, e1 := strconv.ParseUint(read("idVendor"), 16, 16)
		p, e2 := strconv.ParseUint(read("idProduct"), 16, 16)
		bus, e3 := strconv.Atoi(read("busnum"))
		dev, e4 := strconv.Atoi(read("devnum"))
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || bus < 1 || dev < 1 {
			return nil, errors.New("USB inventory changed during the read.")
		}
		d := USBDevice{Port: port, ID: fmt.Sprintf("%04x:%04x", v, p), Name: strings.TrimSpace(read("manufacturer") + " " + read("product")), vendor: int(v), product: int(p), bus: bus, device: dev}
		if d.Name == "" {
			d.Name = d.ID
		}
		interfaces, _ := filepath.Glob(dir + "/" + port + ":*/bInterfaceClass")
		if len(interfaces) == 0 {
			d.Blocked = "USB interface classes could not be identified."
		}
		for _, f := range interfaces {
			raw, e := os.ReadFile(f)
			cl := strings.TrimSpace(string(raw))
			switch cl {
			case "01", "03", "06", "07", "0e":
			default:
				d.Blocked = "Storage, hubs, networking and unrecognized USB interfaces are reserved for the host."
			}
			if e != nil {
				return nil, e
			}
		}
		d.stamp = model.Revision(port, d.ID, read("serial"), fmt.Sprint(bus, dev), read("bConfigurationValue"))
		devices = append(devices, d)
		counts[d.ID]++
	}
	for i := range devices {
		if counts[devices[i].ID] > 1 {
			devices[i].Blocked = "Several attached USB devices share this vendor and product ID."
		}
	}
	return devices, nil
}
func usbMatches(raw string, d USBDevice) ([]deviceXML, error) {
	items, e := domainDevices(raw)
	if e != nil {
		return nil, e
	}
	var found []deviceXML
	for _, item := range items {
		n := item.node
		if n.XMLName.Local != "hostdev" || n.Type != "usb" {
			continue
		}
		var h struct {
			Source struct {
				Vendor struct {
					ID string `xml:"id,attr"`
				} `xml:"vendor"`
				Product struct {
					ID string `xml:"id,attr"`
				} `xml:"product"`
				Address struct {
					Bus    string `xml:"bus,attr"`
					Device string `xml:"device,attr"`
				} `xml:"address"`
			} `xml:"source"`
		}
		if e = xml.Unmarshal([]byte(item.data), &h); e != nil {
			return nil, e
		}
		s := h.Source
		matches := func(k string, v int) bool {
			if k == "" {
				return true
			}
			base := 10
			if strings.HasPrefix(k, "0x") {
				k = k[2:]
				base = 16
			}
			n, e := strconv.ParseInt(k, base, 32)
			return e == nil && int(n) == v
		}
		if matches(s.Vendor.ID, d.vendor) && matches(s.Product.ID, d.product) && matches(s.Address.Bus, d.bus) && matches(s.Address.Device, d.device) {
			found = append(found, item)
		}
	}
	return found, nil
}
func (c *Client) USBInventory(ctx context.Context) ([]USBDevice, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	devices, e := usbDevices("/sys/bus/usb/devices")
	if e != nil || len(devices) == 0 {
		return devices, e
	}
	ids, e := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return nil, e
	}
	vmids := strings.Fields(string(ids))
	if len(vmids) > 1000 {
		return nil, errors.New("USB ownership inventory exceeds its limit.")
	}
	for _, id := range vmids {
		if !ValidUUID(id) {
			return nil, errors.New("Invalid USB owner identity.")
		}
		for _, scope := range []string{"config", "live"} {
			if scope == "live" {
				ids, e := c.Call(ctx, "--readonly", "domid", id)
				if e != nil {
					return nil, e
				}
				if strings.TrimSpace(string(ids)) == "-" {
					continue
				}
			}
			_, raw, e := c.deviceDefinition(ctx, id, scope)
			if e != nil {
				return nil, e
			}
			for i := range devices {
				refs, e := usbMatches(raw, devices[i])
				if e != nil {
					return nil, e
				}
				if len(refs) > 0 {
					d := &devices[i]
					if scope == "config" {
						d.Saved = append(d.Saved, id)
					} else {
						d.Live = append(d.Live, id)
					}
					if len(refs) > 1 || len(refs[0].node.Boot) > 0 {
						d.Blocked = "This USB device is bootable or has ambiguous assignments."
					}
				}
			}
		}
	}
	return devices, nil
}
func usbAction(k string) bool { return k == "usb.attach" || k == "usb.detach" }
func (c *Client) reviewUSB(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !ValidUUID(ch.VMID) || !usbPort.MatchString(ch.Target) || ch.Value == "" || ch.Extra != "" || ch.Format != "" || (ch.Mode != "live" && ch.Mode != "config") {
		return p, errors.New("Select a USB device and an application mode.")
	}
	inventory, e := c.USBInventory(ctx)
	if e != nil {
		return p, e
	}
	vm, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	if vm.State != "running" && (ch.Mode == "live" || vm.State != "shut off") {
		return p, errors.New("The selected USB mode is unavailable in this VM state.")
	}
	if ch.Mode == "config" {
		if e = c.NoManagedSave(ctx, vm.UUID); e != nil {
			return p, e
		}
	}
	for _, d := range inventory {
		if d.Port != ch.Target || d.ID != ch.Value {
			continue
		}
		if d.Blocked != "" {
			return p, errors.New(d.Blocked)
		}
		for _, owner := range append(append([]string{}, d.Saved...), d.Live...) {
			if owner != ch.VMID {
				return p, errors.New("Another VM uses this USB device.")
			}
		}
		raw := vm.SavedXML
		if ch.Mode == "live" {
			raw = vm.ActiveXML
		}
		found, e := usbMatches(raw, d)
		if e != nil {
			return p, e
		}
		if len(found) > 1 || ((len(found) == 0) != (ch.Kind == "usb.attach")) {
			return p, errors.New("The USB assignment has already changed.")
		}
		controllers, e := domainDevices(raw)
		if e != nil {
			return p, e
		}
		enabled := false
		for _, ctrl := range controllers {
			n := ctrl.node
			if n.XMLName.Local == "controller" && n.Type == "usb" && n.Model != "none" {
				enabled = true
			}
		}
		if !enabled && ch.Kind == "usb.attach" {
			return p, errors.New("Add a guest USB controller in Unraid first.")
		}
		instance := ""
		if ch.Mode == "live" {
			instance, e = c.liveID(ctx, ch.VMID)
			if e != nil {
				return p, e
			}
		}
		fragment := fmt.Sprintf("<hostdev mode='subsystem' type='usb'><source><vendor id='0x%04x'/><product id='0x%04x'/></source></hostdev>", d.vendor, d.product)
		if len(found) == 1 {
			fragment = found[0].data
		}
		p = model.Plan{ID: id, Change: ch, Revision: model.Revision(d.stamp, instance, model.Revision(vm.SavedXML), fragment, fmt.Sprint(d.Live, d.Saved)), Resources: []string{"vm:" + ch.VMID, "usb:" + d.ID}, Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{"device": d.Name, "fragment": fragment, "instance": instance}, Summary: "Change the selected guest USB assignment."}
		return p, nil
	}
	return p, errors.New("The selected USB device is no longer present.")
}
func (c *Client) inspectUSB(ctx context.Context, p model.Plan) (map[string]any, error) {
	devices, e := c.USBInventory(ctx)
	if e != nil {
		return nil, e
	}
	for _, d := range devices {
		if d.Port == p.Change.Target && d.ID == p.Change.Value {
			return map[string]any{"outcomes": map[string]string{"device": d.Name, "liveOwners": strings.Join(d.Live, ", "), "savedOwners": strings.Join(d.Saved, ", ")}, "canResolve": true, "revision": model.Revision(d.stamp, fmt.Sprint(d.Live, d.Saved))}, nil
		}
	}
	return nil, errors.New("Reconnect the reviewed USB device to inspect its assignment.")
}
func (c *Client) runUSB(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	ch := p.Change
	if e := cp("apply_usb_assignment"); e != nil {
		return "", "", e
	}
	fresh, e := c.reviewUSB(ctx, ch, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("USB device or ownership changed after review.")
	}
	op := "attach-device"
	if ch.Kind == "usb.detach" {
		op = "detach-device"
	}
	if e = c.typedInput(ctx, fresh.Before["fragment"], op, ch.VMID, "/dev/stdin", "--"+ch.Mode); e != nil {
		return "", "", e
	}
	until := time.Now().Add(8 * time.Second)
	for {
		devices, e := c.USBInventory(ctx)
		if e != nil {
			return "", "", e
		}
		for _, d := range devices {
			if d.Port != ch.Target || d.ID != ch.Value {
				continue
			}
			owners := d.Saved
			if ch.Mode == "live" {
				id, e := c.liveID(ctx, ch.VMID)
				if e != nil || id != p.Before["instance"] {
					return "", "", errors.New("Running USB instance changed.")
				}
				owners = d.Live
			}
			if (len(owners) == 1 && owners[0] == ch.VMID && ch.Kind == "usb.attach") || (len(owners) == 0 && ch.Kind == "usb.detach") {
				return "USB_VERIFIED", "USB assignment verified.", nil
			}
		}
		if time.Now().After(until) {
			return "", "", errors.New("The USB assignment could not be verified.")
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
