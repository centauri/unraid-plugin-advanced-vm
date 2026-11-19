// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
)

var generatedTap = regexp.MustCompile(`^vnet[0-9]+$`)
var errBridgeProfile = errors.New("Live changes require a supported tap adapter on a Linux bridge. Direct interfaces, custom ports and trunks require a different configuration.")

type portChild struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Inner   string     `xml:",innerxml"`
}

type bridgeVLANPort struct {
	Name  string `json:"ifname"`
	VLANs []struct {
		ID    int      `json:"vlan"`
		End   int      `json:"vlanEnd"`
		Flags []string `json:"flags"`
	} `json:"vlans"`
}

func simpleBridgePort(dev deviceXML) (*model.BridgePort, error) {
	n := dev.node
	if n.Type != "bridge" || !slices.Contains([]string{"virtio", "virtio-net", "e1000", "e1000e"}, n.AdapterModel.Type) {
		return nil, errBridgeProfile
	}
	var tree struct {
		Attrs    []xml.Attr  `xml:",any,attr"`
		Children []portChild `xml:",any"`
	}
	if e := xml.Unmarshal([]byte(dev.data), &tree); e != nil {
		return nil, e
	}
	for _, a := range tree.Attrs {
		if a.Name.Space != "" || a.Name.Local != "type" && a.Name.Local != "trustGuestRxFilters" {
			return nil, errBridgeProfile
		}
	}
	result := &model.BridgePort{}
	seen := map[string]bool{}
	for _, child := range tree.Children {
		name := child.XMLName.Local
		if child.XMLName.Space != "" || seen[name] {
			return nil, errBridgeProfile
		}
		seen[name] = true
		switch name {
		case "mac", "alias", "address", "link", "boot", "model", "rom", "driver", "bandwidth", "mtu":
		case "target", "source":
			attr := "bridge"
			if name == "target" {
				attr = "dev"
			}
			if len(child.Attrs) != 1 || child.Attrs[0].Name != (xml.Name{Local: attr}) || strings.TrimSpace(child.Inner) != "" {
				return nil, errBridgeProfile
			}
			if name == "target" {
				result.Tap = child.Attrs[0].Value
				if !generatedTap.MatchString(result.Tap) {
					return nil, errBridgeProfile
				}
			}
		case "vlan":
			var v struct {
				Tags []portChild `xml:",any"`
			}
			if len(child.Attrs) != 0 || xml.Unmarshal([]byte("<vlan>"+child.Inner+"</vlan>"), &v) != nil || len(v.Tags) != 1 {
				return nil, errBridgeProfile
			}
			tag := v.Tags[0]
			if tag.XMLName != (xml.Name{Local: "tag"}) || strings.TrimSpace(tag.Inner) != "" || len(tag.Attrs) != 1 || tag.Attrs[0].Name != (xml.Name{Local: "id"}) {
				return nil, errBridgeProfile
			}
			id, e := integer(tag.Attrs[0].Value, 1, 4094)
			if e != nil {
				return nil, errBridgeProfile
			}
			result.VLAN = int(id)
		default:
			return nil, errBridgeProfile
		}
	}
	if !seen["source"] || !seen["mac"] {
		return nil, errBridgeProfile
	}
	return result, nil
}

func bridgeFragment(raw string, ch model.Change, live bool) (string, error) {
	devs, e := domainDevices(raw)
	if e != nil {
		return "", e
	}
	found := ""
	for _, dev := range devs {
		if dev.node.XMLName.Local != "interface" || !strings.EqualFold(dev.node.MAC.Address, ch.Target) {
			continue
		}
		if found != "" {
			return "", errBridgeProfile
		}
		port, e := simpleBridgePort(dev)
		if e != nil || (port.Tap != "") != live {
			return "", errBridgeProfile
		}
		tag := ""
		if ch.Extra != "" {
			tag = "<vlan><tag id='" + ch.Extra + "'/></vlan>"
		}
		found, e = editElements(dev.data, map[string]elementChange{
			"interface/source": func(string, xml.StartElement) (string, error) {
				s := "<source bridge='" + ch.Value + "'/>"
				if port.VLAN == 0 {
					s += tag
				}
				return s, nil
			},
			"interface/vlan": func(string, xml.StartElement) (string, error) { return tag, nil },
		})
		if e != nil {
			return "", e
		}
	}
	if found == "" {
		return "", errBridgeProfile
	}
	return found, nil
}

type bridgeState struct {
	vm             model.VM
	host           map[string]model.NetworkInterface
	instance, boot string
}

func (c *Client) bridgeState(ctx context.Context, ch model.Change) (bridgeState, error) {
	var obs bridgeState
	v, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return obs, e
	}
	obs.vm = v
	if v.State != "running" && v.State != "shut off" {
		return obs, errors.New("Wait until the VM is running or fully stopped.")
	}
	networks, e := c.Networks(ctx)
	if e != nil {
		return obs, e
	}
	obs.host = map[string]model.NetworkInterface{}
	for _, n := range networks.Interfaces {
		obs.host[n.Name] = n
	}
	if ch.Mode != "config" {
		if v.Active == nil || v.State != "running" {
			return obs, errors.New("A live network change requires a running VM.")
		}
		obs.instance, e = c.liveID(ctx, v.UUID)
		if e != nil {
			return obs, e
		}
		obs.boot, e = c.hostBootID()
		if e != nil {
			return obs, e
		}
		// Libvirt includes the numeric domain ID in the active XML. Bind the observation to this instance.
		var domain struct {
			ID string `xml:"id,attr"`
		}
		if xml.Unmarshal([]byte(v.ActiveXML), &domain) != nil || domain.ID != obs.instance {
			return obs, errors.New("The running VM instance changed after review.")
		}
	}
	return obs, nil
}

func (c *Client) hostBootID() (string, error) {
	path := c.bootIDPath
	if path == "" {
		path = "/proc/sys/kernel/random/boot_id"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if !ValidUUID(id) {
		return "", errors.New("Host boot identity is unavailable.")
	}
	return id, nil
}

func (s bridgeState) bridgeID(name string) (string, error) {
	b := s.host[name]
	if !b.Bridge || b.Index <= 0 {
		return "", errors.New("The selected Linux bridge is unavailable.")
	}
	return model.Revision(name, strconv.Itoa(b.Index), strconv.FormatBool(b.Filtering), strconv.Itoa(b.DefaultPVID), strconv.FormatBool(b.AccessVLAN)), nil
}

func portText(name string, vlan int) string {
	if vlan != 0 {
		return fmt.Sprintf("%s · VLAN %d", name, vlan)
	}
	return name
}

func bridgeNIC(d model.Definition, mac string, live bool) (model.NIC, error) {
	n, e := findNIC(d, mac)
	if e != nil {
		return n, e
	}
	if n.BridgePort == nil || (n.BridgePort.Tap != "") != live {
		return n, errBridgeProfile
	}
	return n, nil
}

func (c *Client) verifyPort(ctx context.Context, s bridgeState, n model.NIC) error {
	tap := s.host[n.BridgePort.Tap]
	b := s.host[n.Bridge]
	if !b.Bridge || tap.Index < 1 || tap.Master != b.Name {
		return errors.New("The active tap is not attached to the expected host bridge.")
	}
	tag := n.BridgePort.VLAN
	if !b.Filtering && tag == 0 {
		return nil
	}
	if !b.Filtering || (tag != 0 && !b.AccessVLAN) {
		return errors.New("This bridge cannot verify the requested access VLAN.")
	}
	if tag == 0 {
		tag = b.DefaultPVID
	}
	raw, e := c.Runner.Run(ctx, "bridge", "-j", "vlan", "show", "dev", tap.Name)
	if e != nil {
		return e
	}
	var ports []bridgeVLANPort
	if e = json.Unmarshal(raw, &ports); e != nil {
		return e
	}
	if tag == 0 && (len(ports) == 0 || len(ports) == 1 && ports[0].Name == tap.Name && len(ports[0].VLANs) == 0) {
		return nil
	}
	if len(ports) == 1 && ports[0].Name == tap.Name && len(ports[0].VLANs) == 1 {
		v := ports[0].VLANs[0]
		if v.ID == tag && v.End == 0 && slices.Contains(v.Flags, "PVID") && slices.Contains(v.Flags, "Egress Untagged") {
			return nil
		}
	}
	return errors.New("The host tap VLAN membership differs from the VM configuration.")
}

func bridgeMatches(n model.NIC, ch model.Change) bool {
	if n.BridgePort == nil || n.Bridge != ch.Value {
		return false
	}
	return n.BridgePort.VLAN == 0 && ch.Extra == "" || strconv.Itoa(n.BridgePort.VLAN) == ch.Extra
}

func (c *Client) reviewBridge(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !ValidUUID(ch.VMID) || !validNewMAC(ch.Target) || !interfaceName.MatchString(ch.Value) || ch.Format != "" || (ch.Mode != "live" && ch.Mode != "both" && ch.Mode != "config") {
		return p, errors.New("Invalid network change.")
	}
	var tag int64
	if ch.Extra != "" {
		var e error
		tag, e = integer(ch.Extra, 1, 4094)
		if e != nil {
			return p, errors.New("Enter an access VLAN from 1 to 4094.")
		}
	}
	s, e := c.bridgeState(ctx, ch)
	if e != nil {
		return p, e
	}
	dest, e := s.bridgeID(ch.Value)
	if e != nil {
		return p, e
	}
	if tag != 0 && !s.host[ch.Value].AccessVLAN {
		return p, errors.New("Choose a VLAN-filtering Linux bridge for an access VLAN.")
	}
	b := map[string]string{"destination": dest, "instance": s.instance, "boot": s.boot}
	rev := []string{ch.VMID, ch.Target, ch.Mode, ch.Value, ch.Extra, s.vm.State, dest, s.instance, s.boot}
	changes := []string{}
	for _, scope := range []string{"live", "config"} {
		if ch.Mode != scope && ch.Mode != "both" {
			continue
		}
		live := scope == "live"
		d := s.vm.Saved
		if live {
			d = *s.vm.Active
		} else if e = c.NoManagedSave(ctx, s.vm.UUID); e != nil {
			return p, e
		}
		n, e := bridgeNIC(d, ch.Target, live)
		if e != nil {
			return p, e
		}
		b[scope] = n.Fingerprint
		b[scope+"Address"], b[scope+"Model"] = n.Address, n.Model
		rev = append(rev, n.Fingerprint)
		if live {
			from, e := s.bridgeID(n.Bridge)
			if e != nil {
				return p, e
			}
			if e = c.verifyPort(ctx, s, n); e != nil {
				return p, e
			}
			b["fromBridge"] = from
			b["tap"] = n.BridgePort.Tap
			b["tapIndex"] = strconv.Itoa(s.host[b["tap"]].Index)
			rev = append(rev, from, b["tap"], b["tapIndex"])
		}
		if !bridgeMatches(n, ch) {
			changes = append(changes, scope+" · "+portText(n.Bridge, n.BridgePort.VLAN)+" → "+portText(ch.Value, int(tag)))
		}
	}
	if len(changes) == 0 {
		return p, errors.New("No change to save.")
	}
	b["change"] = strings.Join(changes, " / ")
	return model.Plan{ID: id, Change: ch, Resources: []string{"vm:" + s.vm.UUID, "mac:" + ch.Target}, Before: b, Summary: b["change"], Revision: model.Revision(rev...), Expires: time.Now().UTC().Add(2 * time.Minute)}, nil
}

func (c *Client) observedBridge(ctx context.Context, p model.Plan, live bool) (bridgeState, model.NIC, error) {
	ch := p.Change
	s, e := c.bridgeState(ctx, ch)
	var n model.NIC
	if e != nil {
		return s, n, e
	}
	identity, e := s.bridgeID(ch.Value)
	if e != nil || identity != p.Before["destination"] {
		return s, n, errors.New("The destination bridge changed after review.")
	}
	if ch.Mode != "config" && (s.instance != p.Before["instance"] || s.boot != p.Before["boot"]) {
		return s, n, errors.New("The running VM instance changed after review.")
	}
	d := s.vm.Saved
	if live {
		d = *s.vm.Active
	}
	n, e = bridgeNIC(d, ch.Target, live)
	if e != nil {
		return s, n, e
	}
	scope := "config"
	if live {
		scope = "live"
	}
	if n.Address != p.Before[scope+"Address"] || n.Model != p.Before[scope+"Model"] {
		return s, n, errors.New("The reviewed adapter identity changed.")
	}
	if live {
		if n.BridgePort.Tap != p.Before["tap"] || strconv.Itoa(s.host[n.BridgePort.Tap].Index) != p.Before["tapIndex"] {
			return s, n, errors.New("The active tap changed after review.")
		}
		e = c.verifyPort(ctx, s, n)
	}
	return s, n, e
}

func (c *Client) applyBridgeScope(ctx context.Context, p model.Plan, scope string, checkpoint func(string) error) error {
	live := scope == "live"
	ch := p.Change
	if e := checkpoint("network_" + scope); e != nil {
		return e
	}
	s, n, e := c.observedBridge(ctx, p, live)
	if e != nil {
		return e
	}
	if live && !bridgeMatches(n, ch) {
		from, err := s.bridgeID(n.Bridge)
		if err != nil || from != p.Before["fromBridge"] {
			return errors.New("The source bridge changed after review.")
		}
	}
	if n.Fingerprint != p.Before[scope] {
		return errors.New("The network adapter changed after review.")
	}
	if bridgeMatches(n, ch) {
		return nil
	}
	raw := s.vm.SavedXML
	domain := s.vm.UUID
	if live {
		raw = s.vm.ActiveXML
		domain = s.instance
	} else if e = c.NoManagedSave(ctx, domain); e != nil {
		return e
	}
	frag, e := bridgeFragment(raw, ch, live)
	if e != nil {
		return e
	}
	if e = c.typedInput(ctx, frag, "update-device", domain, "/dev/stdin", "--"+scope); e != nil {
		return e
	}
	_, n, e = c.observedBridge(ctx, p, live)
	if e != nil {
		return e
	}
	if !bridgeMatches(n, ch) {
		return errors.New("The network readback differs from the reviewed change.")
	}
	return nil
}
func (c *Client) runBridge(ctx context.Context, p model.Plan, checkpoint func(string) error) (string, string, error) {
	fresh, e := c.reviewBridge(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("The network change must be reviewed again.")
	}
	if p.Change.Mode != "config" {
		if e = c.applyBridgeScope(ctx, p, "live", checkpoint); e != nil {
			return "", "", e
		}
	}
	if p.Change.Mode != "live" {
		if p.Change.Mode == "both" {
			_, n, e := c.observedBridge(ctx, p, true)
			if e != nil || !bridgeMatches(n, p.Change) {
				return "", "", errors.New("The live adapter changed before the saved update.")
			}
		}
		if e = c.applyBridgeScope(ctx, p, "config", checkpoint); e != nil {
			if p.Change.Mode == "both" {
				if _, n, readErr := c.observedBridge(ctx, p, true); readErr == nil && bridgeMatches(n, p.Change) {
					return "BRIDGE_PARTIAL", "Live network verified. Inspect the saved connection before retrying.", e
				}
			}
			return "", "", e
		}
	}
	if p.Change.Mode == "both" {
		_, n, e := c.observedBridge(ctx, p, true)
		if e != nil || !bridgeMatches(n, p.Change) {
			return "", "", errors.New("The live adapter changed before final verification.")
		}
	}
	return "BRIDGE_VERIFIED", "Reviewed network settings verified.", nil
}
func (c *Client) inspectBridge(ctx context.Context, p model.Plan) (map[string]any, error) {
	outcomes := map[string]string{}
	parts := []string{}
	known := true
	for _, scope := range []string{"live", "config"} {
		if p.Change.Mode != "both" && scope != p.Change.Mode {
			continue
		}
		live := scope == "live"
		s, n, e := c.observedBridge(ctx, p, live)
		if e != nil {
			// The saved adapter can still be inspected if the original instance has stopped.
			if !live {
				vm, err := c.VM(ctx, p.Change.VMID)
				if err == nil {
					n, e = bridgeNIC(vm.Saved, p.Change.Target, false)
				}
			}
			if e != nil {
				if live && (s.vm.State == "shut off" || s.instance != "" && (s.instance != p.Before["instance"] || s.boot != p.Before["boot"])) {
					outcomes[scope] = "original instance stopped"
				} else {
					outcomes[scope] = "unknown"
					known = false
				}
				parts = append(parts, scope, outcomes[scope])
				continue
			}
		}
		outcomes[scope] = portText(n.Bridge, n.BridgePort.VLAN)
		parts = append(parts, scope, outcomes[scope], n.Fingerprint)
	}
	return map[string]any{"outcomes": outcomes, "revision": model.Revision(parts...), "canResolve": known}, nil
}
