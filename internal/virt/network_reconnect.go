// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// A macvtap cannot change its lower interface with update-device. Reconnection
// is an explicit, journaled hot-unplug/hotplug operation, never a hidden fallback.
func reconnectProfile(dev deviceXML, n model.NIC, live bool) string {
	if !n.Detachable {
		return n.DetachReason
	}
	if n.Type == "direct" {
		if _, e := standardNetworkSource(dev.data, n.Type, live); e != nil {
			return e.Error()
		}
	} else if n.BridgePort == nil {
		return "This custom bridge port cannot be reconnected live."
	}
	var tree struct {
		Attrs    []xml.Attr  `xml:",any,attr"`
		Children []portChild `xml:",any"`
	}
	if xml.Unmarshal([]byte(dev.data), &tree) != nil {
		return "The adapter definition could not be read."
	}
	for _, a := range tree.Attrs {
		if a.Name.Space != "" || (a.Name.Local != "type" && a.Name.Local != "trustGuestRxFilters") {
			return "This adapter has unsupported reconnect attributes."
		}
	}
	seen := map[string]bool{}
	for _, child := range tree.Children {
		name := child.XMLName.Local
		if child.XMLName.Space != "" || seen[name] {
			return "This adapter has an ambiguous reconnect configuration."
		}
		seen[name] = true
		if !slices.Contains([]string{"mac", "source", "model", "link", "address", "alias", "target", "driver", "rom", "bandwidth", "mtu", "vlan"}, name) {
			return "This adapter uses options that cannot be reconnected live."
		}
	}
	return ""
}
func reconnectDevice(raw, mac string) (deviceXML, error) {
	devices, e := domainDevices(raw)
	if e != nil {
		return deviceXML{}, e
	}
	var found *deviceXML
	for _, d := range devices {
		if d.node.XMLName.Local == "interface" && strings.EqualFold(d.node.MAC.Address, mac) {
			if found != nil {
				return deviceXML{}, errors.New("The adapter identity is duplicated.")
			}
			copy := d
			found = &copy
		}
	}
	if found == nil {
		return deviceXML{}, errors.New("The adapter is absent.")
	}
	return *found, nil
}
func reconnectXML(dev deviceXML, ch model.Change) (string, error) {
	source := fmt.Sprintf(`<source bridge="%s"/>`, ch.Value)
	if ch.NetworkType == "direct" {
		source = fmt.Sprintf(`<source dev="%s" mode="bridge"/>`, ch.Value)
	}
	if ch.AccessVLAN != 0 {
		source += fmt.Sprintf(`<vlan><tag id="%d"/></vlan>`, ch.AccessVLAN)
	}
	out, e := editElements(dev.data, map[string]elementChange{
		"interface/source": func(string, xml.StartElement) (string, error) { return source, nil },
		"interface/vlan":   func(string, xml.StartElement) (string, error) { return "", nil },
		"interface/target": func(string, xml.StartElement) (string, error) { return "", nil },
		"interface/alias": func(s string, n xml.StartElement) (string, error) {
			for _, a := range n.Attr {
				if a.Name.Local == "name" && strings.HasPrefix(a.Value, "ua-") {
					return s, nil
				}
			}
			return "", nil
		},
	})
	if e != nil {
		return "", e
	}
	dec := xml.NewDecoder(strings.NewReader(out))
	tok, e := dec.Token()
	if e != nil {
		return "", e
	}
	node, ok := tok.(xml.StartElement)
	if !ok {
		return "", errors.New("Invalid interface opening tag.")
	}
	head, e := leafXML(node, "", map[string]string{"type": ch.NetworkType}, nil)
	if e != nil {
		return "", e
	}
	return strings.TrimSuffix(head, "</interface>") + out[dec.InputOffset():], nil
}
func reconnectMatches(n model.NIC, ch model.Change, old model.NIC) bool {
	return n.MAC == old.MAC && n.Model == old.Model && n.Address == old.Address && n.Link == old.Link && n.Type == ch.NetworkType && removalSource(n) == ch.Value && removalVLAN(n) == ch.AccessVLAN
}
func (c *Client) reconnectMAC(ctx context.Context, id, mac string, expectAbsent bool) error {
	raw, e := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return e
	}
	ids := strings.Fields(string(raw))
	if len(ids) > 1000 {
		return errors.New("VM inventory exceeds limit")
	}
	ownedTap := ""
	foundVM := false
	for _, vm := range ids {
		if !ValidUUID(vm) {
			return errors.New("VM identity could not be checked.")
		}
		v, e := c.VM(ctx, vm)
		if e != nil {
			return e
		}
		if vm == id {
			foundVM = true
		}
		for _, d := range []*model.Definition{&v.Saved, v.Active} {
			if d == nil {
				continue
			}
			count := 0
			for _, n := range d.NICs {
				if !strings.EqualFold(n.MAC, mac) {
					continue
				}
				count++
				if vm != id || count > 1 {
					return errors.New("The MAC address is assigned to another adapter.")
				}
				if d == v.Active {
					if expectAbsent {
						return errors.New("An adapter with this MAC appeared during reconnection.")
					}
					if n.Type != "direct" && (n.Type != "bridge" || n.BridgePort == nil) {
						return errors.New("The active adapter changed to an unsupported network type.")
					}
					check := model.Change{NetworkType: n.Type, Value: removalSource(n), Target: mac, AccessVLAN: removalVLAN(n)}
					if e = c.verifyAttachmentPort(ctx, check, n); e != nil {
						return e
					}
					ownedTap = n.HostTarget
				}
			}
		}
	}
	if !foundVM {
		return errors.New("The VM disappeared.")
	}
	host, e := c.Networks(ctx)
	if e != nil {
		return e
	}
	for _, n := range host.Interfaces {
		if strings.EqualFold(n.MAC, mac) && n.Name != ownedTap {
			return errors.New("The MAC address is used by a host interface.")
		}
	}
	return nil
}
func (c *Client) reviewReconnect(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if ch.Kind != "nic.reconnect" || (ch.Mode != "live" && ch.Mode != "both") || !validNewMAC(ch.Target) || ch.Extra != "" || ch.Format != "" || ch.CapacityMiB != 0 || ch.LinkState != "" || (ch.NetworkType != "bridge" && ch.NetworkType != "direct") {
		return p, errors.New("Invalid live network reconnect request.")
	}
	s, e := c.bridgeState(ctx, ch)
	if e != nil {
		return p, e
	}
	a, e := findNIC(*s.vm.Active, ch.Target)
	if e != nil {
		return p, e
	}
	if !a.Reconnectable {
		return p, errors.New(a.ReconnectReason)
	}
	destination, e := s.attachmentIdentity(ch)
	if e != nil {
		return p, e
	}
	source, e := s.attachmentIdentity(model.Change{NetworkType: a.Type, Value: removalSource(a), Target: a.MAC, AccessVLAN: removalVLAN(a)})
	if e != nil {
		return p, e
	}
	if a.Type == ch.NetworkType && removalSource(a) == ch.Value && removalVLAN(a) == ch.AccessVLAN {
		return p, errors.New("No change to save.")
	}
	// Prefer the less disruptive update-device workflow when both ends are bridges.
	if a.Type == "bridge" && ch.NetworkType == "bridge" {
		return p, errors.New("Use the live bridge switch for two Linux bridges.")
	}
	if e = c.reconnectMAC(ctx, ch.VMID, ch.Target, false); e != nil {
		return p, e
	}
	dev, e := reconnectDevice(s.vm.ActiveXML, ch.Target)
	if e != nil {
		return p, e
	}
	next, e := reconnectXML(dev, ch)
	if e != nil {
		return p, e
	}
	b := map[string]string{"instance": s.instance, "boot": s.boot, "destination": destination, "source": source, "tap": strconv.Itoa(s.host[a.HostTarget].Index), "live": a.Fingerprint, "liveXML": dev.data, "newLiveXML": next, "savedRevision": model.Revision(s.vm.SavedXML), "change": fmt.Sprintf("%s → %s. Briefly disconnect and reconnect the adapter while the VM keeps running. MAC %s and PCI %s are preserved.", removalSource(a), portText(ch.Value, ch.AccessVLAN), a.MAC, a.Address)}
	if ch.Mode == "both" {
		n, e := findNIC(s.vm.Saved, ch.Target)
		if e != nil {
			return p, e
		}
		if !n.Reconnectable || n.Address != a.Address || n.Model != a.Model {
			return p, errors.New("The saved adapter does not match the live MAC, model and PCI address.")
		}
		if e = c.NoManagedSave(ctx, ch.VMID); e != nil {
			return p, e
		}
		dev, e := reconnectDevice(s.vm.SavedXML, ch.Target)
		if e != nil {
			return p, e
		}
		next, e := reconnectXML(dev, ch)
		if e != nil {
			return p, e
		}
		b["config"] = n.Fingerprint
		b["configXML"] = dev.data
		b["newConfigXML"] = next
	}
	payload, _ := json.Marshal([]any{ch, b})
	return model.Plan{ID: id, Change: ch, Before: b, Revision: model.Revision(string(payload)), Resources: []string{"vm:" + ch.VMID, "mac:" + ch.Target}, Expires: time.Now().UTC().Add(2 * time.Minute), Summary: b["change"]}, nil
}
func (c *Client) reconnectGuard(ctx context.Context, p model.Plan) error {
	boot, e := c.hostBootID()
	if e != nil {
		return e
	}
	instance, e := c.liveID(ctx, p.Change.VMID)
	if e != nil || boot != p.Before["boot"] || instance != p.Before["instance"] {
		return errors.New("The running VM instance changed during reconnection.")
	}
	destination, e := c.attachmentIdentity(ctx, p.Change)
	if e != nil || destination != p.Before["destination"] {
		return errors.New("The destination interface changed during reconnection.")
	}
	return nil
}
func reconnectOld(p model.Plan, scope string) (model.NIC, error) {
	// Parse the trusted, service-generated device record for independent readback.
	_, d, e := parseDefinition(`<domain><uuid>`+p.Change.VMID+`</uuid><devices>`+p.Before[scope+"XML"]+`</devices></domain>`, scope == "live")
	if e != nil {
		return model.NIC{}, e
	}
	return findNIC(d, p.Change.Target)
}
func (c *Client) verifyReconnect(ctx context.Context, p model.Plan, scope string) error {
	if e := c.reconnectGuard(ctx, p); e != nil {
		return e
	}
	d, _, e := c.deviceDefinition(ctx, p.Change.VMID, scope)
	if e != nil {
		return e
	}
	n, e := findNIC(d, p.Change.Target)
	if e != nil {
		return e
	}
	old, e := reconnectOld(p, scope)
	if e != nil {
		return e
	}
	if !reconnectMatches(n, p.Change, old) {
		return errors.New("The reconnected adapter differs from its reviewed identity or destination.")
	}
	if scope == "live" {
		return c.verifyAttachmentPort(ctx, p.Change, n)
	}
	return nil
}
func (c *Client) runReconnect(ctx context.Context, p model.Plan, mark func(string) error) (string, string, error) {
	fresh, e := c.reviewReconnect(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("The network reconnect review changed.")
	}
	if e = mark("network_reconnect_detach"); e != nil {
		return "", "", e
	}
	fresh, e = c.reviewReconnect(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("The adapter changed before disconnection.")
	}
	if e = c.typedInput(ctx, p.Before["liveXML"], "detach-device", p.Before["instance"], "/dev/stdin", "--live"); e != nil {
		return "", "", e
	}
	detach := p.Change
	detach.Kind = "nic.detach"
	absent, e := c.verifyNetworkDevice(ctx, detach, "live")
	if e != nil || !absent {
		return "", "", errors.New("The guest did not release the adapter. No replacement was attached.")
	}
	if e = mark("network_reconnect_attach"); e != nil {
		return "", "", e
	}
	if e = c.reconnectGuard(ctx, p); e != nil {
		return "", "", e
	}
	d, _, e := c.deviceDefinition(ctx, p.Change.VMID, "live")
	if e != nil {
		return "", "", e
	}
	old, e := reconnectOld(p, "live")
	if e != nil {
		return "", "", e
	}
	if !slices.Contains(d.NICSlots, old.Address) {
		return "", "", errors.New("The original PCI slot is no longer free.")
	}
	if e = c.reconnectMAC(ctx, p.Change.VMID, p.Change.Target, true); e != nil {
		return "", "", e
	}
	if e = c.reconnectGuard(ctx, p); e != nil {
		return "", "", e
	}
	if e = c.typedInput(ctx, p.Before["newLiveXML"], "attach-device", p.Before["instance"], "/dev/stdin", "--live"); e != nil {
		return "", "", e
	}
	if e = c.verifyReconnect(ctx, p, "live"); e != nil {
		return "", "", e
	}
	if p.Change.Mode == "both" {
		err := func() error {
			if e := mark("network_reconnect_save"); e != nil {
				return e
			}
			if e := c.verifyReconnect(ctx, p, "live"); e != nil {
				return e
			}
			d, raw, e := c.deviceDefinition(ctx, p.Change.VMID, "config")
			if e != nil {
				return e
			}
			n, e := findNIC(d, p.Change.Target)
			if e != nil {
				return e
			}
			if model.Revision(raw) != p.Before["savedRevision"] || n.Fingerprint != p.Before["config"] {
				return errors.New("The saved configuration changed after live reconnection.")
			}
			if e = c.NoManagedSave(ctx, p.Change.VMID); e != nil {
				return e
			}
			if e = c.typedInput(ctx, p.Before["newConfigXML"], "update-device", p.Change.VMID, "/dev/stdin", "--config"); e != nil {
				return e
			}
			return c.verifyReconnect(ctx, p, "config")
		}()
		if err != nil {
			if c.verifyReconnect(ctx, p, "live") == nil {
				return "NETWORK_PARTIAL", "Live reconnection verified. Inspect the saved connection before retrying.", err
			}
			return "", "", err
		}
	}
	if e = c.verifyReconnect(ctx, p, "live"); e != nil {
		return "", "", e
	}
	return "NETWORK_RECONNECTED", "Live adapter identity, link and destination verified. The VM kept running.", nil
}
func (c *Client) inspectReconnect(ctx context.Context, p model.Plan) (map[string]any, error) {
	v, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return nil, e
	}
	out := map[string]string{}
	observed := map[string]string{}
	for _, scope := range []string{"live", "config"} {
		d := &v.Saved
		if scope == "live" {
			d = v.Active
		}
		if d == nil {
			out[scope] = "VM stopped"
			continue
		}
		n, e := findNIC(*d, p.Change.Target)
		if e != nil {
			out[scope] = "adapter absent"
			continue
		}
		observed[scope] = n.Type + ":" + portText(removalSource(n), removalVLAN(n)) + " · " + n.Address + " · " + n.Link
		out[scope] = "different"
		if scope == "config" && p.Change.Mode == "live" {
			out[scope] = "unchanged by this operation"
		} else if c.verifyReconnect(ctx, p, scope) == nil {
			out[scope] = "verified"
		} else if n.Fingerprint == p.Before[scope] {
			out[scope] = "original adapter present"
		}
	}
	out["recovery"] = "No automatic replay. If the adapter is absent, acknowledge this task only after inspection, then attach an adapter using the original MAC and PCI address. The saved configuration is retained until live reconnection is verified."
	old, _ := reconnectOld(p, "live")
	out["originalAdapter"] = p.Change.Target + " · " + old.Address + " · " + portText(removalSource(old), removalVLAN(old))
	for scope, value := range observed {
		out[scope+"Adapter"] = value
	}
	raw, _ := json.Marshal([]any{out, observed, v.Revision})
	return map[string]any{"revision": model.Revision(string(raw)), "workflow": true, "outcomes": out, "observed": observed, "canResolve": true, "originalMAC": p.Change.Target, "originalPCI": func() string { n, _ := reconnectOld(p, "live"); return n.Address }(), "destination": p.Change.Value, "vlan": strconv.Itoa(p.Change.AccessVLAN)}, nil
}
