// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/storage"
)

type ResourceUse struct {
	VMID       string `json:"vmId"`
	VMName     string `json:"vmName"`
	Kind       string `json:"kind"`
	Device     string `json:"device"`
	Source     string `json:"source"`
	DiskSource string `json:"diskSource,omitempty"`
	Live       bool   `json:"live"`
	Saved      bool   `json:"saved"`
	Connection string `json:"connection,omitempty"`
	Mode       string `json:"mode,omitempty"`
	HostTarget string `json:"hostTarget,omitempty"`
}
type HostResource struct {
	Kind       string             `json:"kind"`
	Name       string             `json:"name"`
	VLAN       int                `json:"vlan,omitempty"`
	Parent     string             `json:"parent,omitempty"`
	Filesystem string             `json:"filesystem,omitempty"`
	Space      *storage.PoolSpace `json:"space,omitempty"`
	Uses       []ResourceUse      `json:"uses"`
	rows       map[ResourceUse]int
}
type ResourceOverview struct {
	At        time.Time       `json:"at"`
	Resources []*HostResource `json:"resources"`
	Warnings  []string        `json:"warnings"`
}
type resourceID struct {
	kind, name string
	vlan       int
}
type resourceIndex struct {
	items         map[resourceID]*HostResource
	host          map[string]model.NetworkInterface
	uplinks       map[string][]model.NetworkInterface
	locate        func(string) string
	locations     map[string]string
	observedPorts map[string]bridgeVLANPort
	count         int
	warnings      []string
}

func (i *resourceIndex) resource(kind, name string, vlan int) *HostResource {
	k := resourceID{kind, name, vlan}
	if prev := i.items[k]; prev != nil {
		return prev
	}
	r := &HostResource{Kind: kind, Name: name, VLAN: vlan, Uses: []ResourceUse{}, rows: map[ResourceUse]int{}}
	i.items[k] = r
	return r
}
func (i *resourceIndex) add(r *HostResource, use ResourceUse, live bool) {
	target := use.HostTarget
	use.HostTarget = ""
	n, ok := r.rows[use]
	if !ok {
		n = len(r.Uses)
		r.rows[use] = n
		r.Uses = append(r.Uses, use)
		i.count++
	}
	if live {
		r.Uses[n].Live = true
		r.Uses[n].HostTarget = target
	} else {
		r.Uses[n].Saved = true
	}
}
func (i *resourceIndex) file(u ResourceUse, live bool) {
	root, ok := i.locations[u.Source]
	if !ok {
		root = i.locate(u.Source)
		i.locations[u.Source] = root
	}
	kind := "pool"
	if root == "" {
		kind = "unmapped-storage"
	}
	i.add(i.resource(kind, root, 0), u, live)
}
func (i *resourceIndex) networks(n model.Networks) {
	for _, v := range n.Interfaces {
		i.host[v.Name] = v
	}
	for _, v := range n.Interfaces {
		if v.Macvtap {
			for _, parent := range n.Interfaces {
				if parent.Index > 0 && parent.Index != v.Index && parent.Index == v.LinkIndex {
					v.Parent = parent.Name
					i.host[v.Name] = v
					break
				}
			}
			i.resource("macvtap", v.Name, 0).Parent = v.Parent
		} else if v.Bond {
			i.resource("bond", v.Name, 0)
		} else if v.Direct && v.VLAN == 0 {
			i.resource("interface", v.Name, 0)
		}
		if v.Bridge {
			i.resource("bridge", v.Name, 0)
		}
		if v.VLAN != 0 {
			i.resource("vlan", v.Parent, v.VLAN)
		}
		if v.Master != "" && !v.Tap {
			i.uplinks[v.Master] = append(i.uplinks[v.Master], v)
		}
	}
}

// Follow only relationships observed on this host. A guest MAC alone does not
// identify a macvtap, and runtime device names cannot identify saved attachments.
func (i *resourceIndex) hostUse(name string, use ResourceUse, live bool) bool {
	seen := map[string]bool{}
	for name != "" && !seen[name] {
		seen[name] = true
		n, ok := i.host[name]
		if !ok {
			return len(seen) > 1
		}
		switch {
		case n.VLAN > 0:
			i.add(i.resource("vlan", n.Parent, n.VLAN), use, live)
			name = n.Parent
		case n.Macvtap:
			i.add(i.resource("macvtap", name, 0), use, live)
			name = n.Parent
		case n.Bond:
			i.add(i.resource("bond", name, 0), use, live)
			return true
		case n.Bridge:
			i.add(i.resource("bridge", name, 0), use, live)
			return true
		default:
			i.add(i.resource("interface", name, 0), use, live)
			return true
		}
	}
	return len(seen) > 0
}

func (i *resourceIndex) directNIC(use ResourceUse, source, target string, live bool) {
	use.Connection = "macvtap"
	if use.Mode == "" {
		use.Mode = "vepa"
	}
	if live {
		port := i.host[target]
		if !port.Macvtap || port.Index <= 0 || !strings.EqualFold(port.MAC, use.Device) {
			i.warnings = append(i.warnings, "Active macvtap could not be verified · "+use.VMName+" · "+use.Device)
			i.add(i.resource("unmapped-network", "", 0), use, true)
			return
		}
		use.HostTarget = target
		i.hostUse(target, use, true)
		if port.Parent == "" {
			i.warnings = append(i.warnings, "Macvtap parent interface unavailable · "+target)
		}
		return
	}
	if !i.hostUse(source, use, false) {
		i.add(i.resource("unmapped-network", "", 0), use, false)
	}
}

type inventoryVLAN struct {
	Tags []struct {
		ID string `xml:"id,attr"`
	} `xml:"tag"`
}
type inventoryNetwork struct {
	Forward struct {
		Mode       string `xml:"mode,attr"`
		Dev        string `xml:"dev,attr"`
		Interfaces []struct {
			Dev string `xml:"dev,attr"`
		} `xml:"interface"`
	} `xml:"forward"`
	Bridge struct {
		Name string `xml:"name,attr"`
	} `xml:"bridge"`
	VLAN   *inventoryVLAN `xml:"vlan"`
	Groups []struct {
		Name    string         `xml:"name,attr"`
		Default string         `xml:"default,attr"`
		VLAN    *inventoryVLAN `xml:"vlan"`
	} `xml:"portgroup"`
}

// The kernel may advertise a filtered VLAN even when no VM uses it.
func (i *resourceIndex) bridgePorts(ports []bridgeVLANPort) error {
	i.observedPorts = map[string]bridgeVLANPort{}
	for _, port := range ports {
		n := i.host[port.Name]
		bridge := n.Master
		if n.Bridge {
			bridge = n.Name
		}
		if !i.host[bridge].Filtering {
			continue
		}
		i.observedPorts[port.Name] = port
		for _, v := range port.VLANs {
			end := v.End
			if end == 0 {
				end = v.ID
			}
			if v.ID < 1 || end > 4094 || end < v.ID {
				continue
			}
			for id := v.ID; id <= end; id++ {
				i.resource("vlan", bridge, id)
				if len(i.items) > 8192 {
					return errors.New("bridge VLAN inventory exceeds limit")
				}
			}
		}
	}
	return nil
}

func (i *resourceIndex) nic(u ResourceUse, bridge, tap string, tags *inventoryVLAN, live bool) {
	if live && bridge != "" && i.host[tap].Tap && i.host[tap].Master != bridge {
		bridge = i.host[tap].Master
		u.Source = tap
		if bridge != "" {
			u.Source = tap + " · " + bridge
		}
	}
	if bridge == "" || !i.host[bridge].Bridge {
		i.add(i.resource("unmapped-network", "", 0), u, live)
		return
	}
	i.add(i.resource("bridge", bridge, 0), u, live)
	links := i.uplinks[bridge]
	if len(links) == 1 {
		i.hostUse(links[0].Name, u, live)
	}
	// A filtered Linux bridge's actual tap can differ from the XML after a host edit.
	if live && i.host[bridge].Filtering && i.host[tap].Master == bridge && i.observedPorts != nil {
		port := i.observedPorts[tap]
		for _, entry := range port.VLANs {
			end := entry.End
			if end == 0 {
				end = entry.ID
			}
			if entry.ID < 1 || end > 4094 || end < entry.ID {
				continue
			}
			for id := entry.ID; id <= end; id++ {
				if i.count >= 16384 {
					return
				}
				i.add(i.resource("vlan", bridge, id), u, true)
			}
		}
		return
	}
	if tags != nil {
		for _, tag := range tags.Tags {
			id, e := strconv.Atoi(tag.ID)
			if e == nil && id > 0 && id <= 4094 {
				i.add(i.resource("vlan", bridge, id), u, live)
			}
		}
		return
	}
	n := i.host[bridge]
	if n.Filtering && n.DefaultPVID > 0 {
		i.add(i.resource("vlan", bridge, n.DefaultPVID), u, live)
		return
	}
	// An unfiltered bridge with a single VLAN uplink is common on Unraid.
	// Multiple physical uplinks do not prove a guest belongs to one VLAN.
	if !n.Filtering && len(links) == 1 && links[0].VLAN > 0 {
		i.add(i.resource("vlan", links[0].Parent, links[0].VLAN), u, live)
	}
}

func (i *resourceIndex) domain(x XMLDomain, live bool, network func(string, bool) *inventoryNetwork) {
	u := ResourceUse{VMID: strings.ToLower(x.UUID), VMName: x.Name}
	for _, d := range x.Devices.Disks {
		u.DiskSource = ""
		u.Device = d.Target.Dev
		u.Kind = d.Device
		u.Source = d.Source.File
		if u.Source == "" {
			u.Source = d.Source.DevicePath
		}
		if u.Source == "" && (u.Kind == "cdrom" || u.Kind == "floppy") {
			continue
		}
		if u.Source == "" {
			u.Source = d.Type
		}
		i.file(u, live)
		parent := d.Source.File
		for layer := d.Backing; layer != nil && layer.Type != ""; layer = layer.Backing {
			u.DiskSource = d.Source.File
			u.Kind = "backing"
			u.Source = layer.Source.File
			if u.Source == "" {
				u.Source = layer.Type
			} else if !filepath.IsAbs(u.Source) && filepath.IsAbs(parent) {
				u.Source = filepath.Join(filepath.Dir(parent), u.Source)
			}
			i.file(u, live)
			parent = u.Source
		}
	}
	u.DiskSource = ""
	for _, nic := range x.Devices.NICs {
		u.Kind = "nic"
		u.Device = strings.ToLower(nic.MAC.Address)
		bridge, direct, tags := nic.Source.Bridge, "", nic.VLAN
		u.Source = bridge
		u.Mode = nic.Source.Mode
		u.Connection = ""
		directNetwork := nic.Type == "direct"
		switch nic.Type {
		case "network":
			u.Source = nic.Source.Network
			if net := network(nic.Source.Network, live); net != nil {
				if net.Forward.Mode == "private" || net.Forward.Mode == "vepa" || net.Forward.Mode == "passthrough" || net.Forward.Mode == "bridge" && net.Bridge.Name == "" {
					directNetwork = true
					u.Mode = net.Forward.Mode
					switch len(net.Forward.Interfaces) {
					case 0:
						direct = net.Forward.Dev
					case 1:
						direct = net.Forward.Interfaces[0].Dev
					}
				}
				if bridge == "" {
					bridge = net.Bridge.Name
				}
				if tags == nil {
					tags = net.VLAN
					for _, g := range net.Groups {
						if g.Name == nic.Source.PortGroup || nic.Source.PortGroup == "" && g.Default == "yes" {
							if g.VLAN != nil {
								tags = g.VLAN
							}
							break
						}
					}
				}
			}
		case "direct":
			direct = nic.Source.Dev
			u.Source = direct
		case "bridge":
		default:
			bridge = ""
			u.Source = nic.Type
		}
		if directNetwork {
			i.directNIC(u, direct, nic.Target.Dev, live)
		} else {
			i.nic(u, bridge, nic.Target.Dev, tags, live)
		}
	}
}

func (c *Client) ResourceOverview(ctx context.Context) (ResourceOverview, error) {
	report := ResourceOverview{At: time.Now().UTC(), Resources: []*HostResource{}, Warnings: []string{}}
	pools, err := storage.ReadPoolInventory()
	if err != nil {
		return report, err
	}
	index := resourceIndex{items: map[resourceID]*HostResource{}, host: map[string]model.NetworkInterface{}, uplinks: map[string][]model.NetworkInterface{}, locate: pools.Locate, locations: map[string]string{}}
	for path, m := range pools.Roots {
		pool := index.resource("pool", path, 0)
		pool.Filesystem = m.FS
		pool.Space = storage.ReadPoolSpace(path)
	}
	net, err := c.Networks(ctx)
	if err != nil {
		report.Warnings = append(report.Warnings, "Host network inventory unavailable.")
	} else {
		index.networks(net)
		for _, n := range net.Interfaces {
			if !n.Filtering {
				continue
			}
			raw, e := c.Runner.Run(ctx, "bridge", "-j", "vlan", "show")
			var ports []bridgeVLANPort
			if e != nil || json.Unmarshal(raw, &ports) != nil {
				report.Warnings = append(report.Warnings, "Live bridge port VLANs unavailable. Showing VM configuration.")
			} else if err := index.bridgePorts(ports); err != nil {
				return report, err
			}
			break
		}
	}
	type netKey struct {
		name string
		live bool
	}
	nets := map[netKey]*inventoryNetwork{}
	readNet := func(name string, live bool) *inventoryNetwork {
		k := netKey{name, live}
		if result, ok := nets[k]; ok {
			return result
		}
		if name == "" || strings.HasPrefix(name, "-") || len(name) > 255 || len(nets) >= 1024 {
			return nil
		}
		args := []string{"--readonly", "net-dumpxml", name}
		if !live {
			args = append(args, "--inactive")
		}
		raw, e := c.Call(ctx, args...)
		var n inventoryNetwork
		if e == nil && referenceXML(string(raw)) == nil && xml.Unmarshal(raw, &n) == nil {
			nets[k] = &n
		} else {
			nets[k] = nil
			report.Warnings = append(report.Warnings, "Libvirt network definition unavailable · "+name)
		}
		return nets[k]
	}
	total := 0
	for _, live := range []bool{false, true} {
		args := []string{"--readonly", "list", "--uuid"}
		if !live {
			args = append(args, "--all", "--persistent")
		}
		raw, e := c.Call(ctx, args...)
		if e != nil {
			return report, e
		}
		ids := strings.Fields(string(raw))
		if len(ids) > 1000 {
			return report, errors.New("VM inventory exceeds limit")
		}
		for _, id := range ids {
			if !ValidUUID(id) {
				return report, errors.New("invalid VM inventory identity")
			}
			args = []string{"--readonly", "dumpxml", id}
			if !live {
				args = append(args, "--inactive")
			}
			data, e := c.Call(ctx, args...)
			total += len(data)
			if total > 32<<20 {
				return report, errors.New("resource inventory exceeds XML budget")
			}
			var x XMLDomain
			if err := ctx.Err(); err != nil {
				return report, err
			}
			if e != nil || referenceXML(string(data)) != nil || xml.Unmarshal(data, &x) != nil || !strings.EqualFold(id, x.UUID) || live && (x.DomainID == "" || x.DomainID == "-1") {
				report.Warnings = append(report.Warnings, "VM definition unavailable · "+id)
				continue
			}
			index.domain(x, live, readNet)
			if index.count >= 16384 || len(index.items) > 8192 {
				return report, errors.New("resource inventory exceeds device limit")
			}
			if err := ctx.Err(); err != nil {
				return report, err
			}
		}
	}
	for _, r := range index.items {
		sort.Slice(r.Uses, func(a, b int) bool {
			x, y := r.Uses[a], r.Uses[b]
			if x.VMName != y.VMName {
				return x.VMName < y.VMName
			}
			if x.VMID != y.VMID {
				return x.VMID < y.VMID
			}
			if x.Device != y.Device {
				return x.Device < y.Device
			}
			if x.Kind != y.Kind {
				return x.Kind < y.Kind
			}
			return x.Source < y.Source
		})
		report.Resources = append(report.Resources, r)
	}
	report.Warnings = append(report.Warnings, index.warnings...)
	sort.Slice(report.Resources, func(a, b int) bool {
		x, y := report.Resources[a], report.Resources[b]
		if x.Kind != y.Kind {
			return x.Kind < y.Kind
		}
		if x.Name != y.Name {
			return x.Name < y.Name
		}
		return x.VLAN < y.VLAN
	})
	encoded, e := json.Marshal(report)
	if e != nil || len(encoded) > 8<<20 {
		return report, errors.New("resource overview exceeds response budget")
	}
	return report, nil
}
