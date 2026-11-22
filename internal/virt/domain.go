// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

var uuidPattern = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func ValidUUID(s string) bool { return uuidPattern.MatchString(s) }

type XMLBacking struct {
	Type   string `xml:"type,attr"`
	Source struct {
		File string `xml:"file,attr"`
	} `xml:"source"`
	Backing *XMLBacking `xml:"backingStore"`
}
type XMLPCIAddress struct {
	Domain   string `xml:"domain,attr"`
	Bus      string `xml:"bus,attr"`
	Slot     string `xml:"slot,attr"`
	Function string `xml:"function,attr"`
}

func pciAddress(a XMLPCIAddress) string {
	values := []string{a.Domain, a.Bus, a.Slot, a.Function}
	limits := []uint64{65535, 255, 31, 7}
	numbers := make([]uint64, 4)
	for i, value := range values {
		if value == "" && (i == 0 || i == 3) {
			value = "0"
		}
		base := 10
		if strings.HasPrefix(value, "0x") {
			base = 16
			value = value[2:]
		}
		n, err := strconv.ParseUint(value, base, 16)
		if err != nil || n > limits[i] {
			return ""
		}
		numbers[i] = n
	}
	return fmt.Sprintf("%04x:%02x:%02x.%x", numbers[0], numbers[1], numbers[2], numbers[3])
}

type XMLDomain struct {
	DomainID string `xml:"id,attr"`
	Title    string `xml:"title"`
	Template struct {
		WebUI   string `xml:"webui,attr"`
		XMLName xml.Name
	} `xml:"metadata>vmtemplate"`
	Description string `xml:"description"`
	CPU         struct {
		Mode     string             `xml:"mode,attr"`
		Model    string             `xml:"model"`
		Topology *model.CPUTopology `xml:"topology"`
	} `xml:"cpu"`
	CPUTune struct {
		Shares *int64 `xml:"shares"`
		Quota  *int64 `xml:"quota"`
		Period *int64 `xml:"period"`
		VCPU   []struct {
			ID     int    `xml:"vcpu,attr"`
			CPUSet string `xml:"cpuset,attr"`
		} `xml:"vcpupin"`
		Emulator struct {
			CPUSet string `xml:"cpuset,attr"`
		} `xml:"emulatorpin"`
		IOThread []struct {
			ID     int    `xml:"iothread,attr"`
			CPUSet string `xml:"cpuset,attr"`
		} `xml:"iothreadpin"`
	} `xml:"cputune"`

	IOThreads   int `xml:"iothreads"`
	IOThreadIDs []struct {
		ID int `xml:"id,attr"`
	} `xml:"iothreadids>iothread"`
	Name string `xml:"name"`
	UUID string `xml:"uuid"`
	VCPU struct {
		CPUSet  string `xml:"cpuset,attr"`
		Max     int    `xml:",chardata"`
		Current int    `xml:"current,attr"`
	} `xml:"vcpu"`
	Memory struct {
		Value int64  `xml:",chardata"`
		Unit  string `xml:"unit,attr"`
	} `xml:"memory"`
	Current struct {
		Value int64  `xml:",chardata"`
		Unit  string `xml:"unit,attr"`
	} `xml:"currentMemory"`
	OS struct {
		Firmware string `xml:"firmware,attr"`
		Loader   struct {
			Type string `xml:"type,attr"`
		} `xml:"loader"`
		Boot []struct {
			Dev string `xml:"dev,attr"`
		} `xml:"boot"`
		Type struct {
			Machine string `xml:"machine,attr"`
		} `xml:"type"`
		NVRAM string `xml:"nvram"`
	} `xml:"os"`
	Devices struct {
		Graphics []graphicsDevice `xml:"graphics"`
		Disks    []struct {
			Address struct {
				Type       string `xml:"type,attr"`
				Controller string `xml:"controller,attr"`
				Bus        string `xml:"bus,attr"`
				Target     string `xml:"target,attr"`
				Unit       string `xml:"unit,attr"`
			} `xml:"address"`
			IOTune struct {
				Fields []struct {
					Name  xml.Name
					Value string `xml:",chardata"`
				} `xml:",any"`
			} `xml:"iotune"`
			Type   string `xml:"type,attr"`
			Device string `xml:"device,attr"`
			Driver struct {
				Type string `xml:"type,attr"`
			} `xml:"driver"`
			Source struct {
				File       string     `xml:"file,attr"`
				DevicePath string     `xml:"dev,attr"`
				Other      []xml.Attr `xml:",any,attr"`
				Children   []struct{} `xml:",any"`
			} `xml:"source"`
			Target struct {
				Dev string `xml:"dev,attr"`
				Bus string `xml:"bus,attr"`
			} `xml:"target"`
			ReadOnly  *struct{}   `xml:"readonly"`
			Shareable *struct{}   `xml:"shareable"`
			Backing   *XMLBacking `xml:"backingStore"`
		} `xml:"disk"`
		NICs []struct {
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
			VLAN      *inventoryVLAN `xml:"vlan"`
			Bandwidth struct {
				Inbound  *model.Bandwidth `xml:"inbound"`
				Outbound *model.Bandwidth `xml:"outbound"`
			} `xml:"bandwidth"`
			Type string `xml:"type,attr"`
			MAC  struct {
				Address string `xml:"address,attr"`
			} `xml:"mac"`
			Source struct {
				Mode      string        `xml:"mode,attr"`
				Bridge    string        `xml:"bridge,attr"`
				Dev       string        `xml:"dev,attr"`
				Network   string        `xml:"network,attr"`
				PortGroup string        `xml:"portgroup,attr"`
				Address   XMLPCIAddress `xml:"address"`
			} `xml:"source"`
			Managed string `xml:"managed,attr"`
			Model   struct {
				Type string `xml:"type,attr"`
			} `xml:"model"`
			Link struct {
				State string `xml:"state,attr"`
			} `xml:"link"`
		} `xml:"interface"`
		Balloon *struct {
			Model string `xml:"model,attr"`
			Stats struct {
				Period uint32 `xml:"period,attr"`
			} `xml:"stats"`
		} `xml:"memballoon"`
		TPM         *struct{} `xml:"tpm"`
		HostDevices []struct {
			Type    string `xml:"type,attr"`
			Managed string `xml:"managed,attr"`
			Source  struct {
				Address XMLPCIAddress `xml:"address"`
				Vendor  struct {
					ID string `xml:"id,attr"`
				} `xml:"vendor"`
				Product struct {
					ID string `xml:"id,attr"`
				} `xml:"product"`
			} `xml:"source"`
		} `xml:"hostdev"`
	} `xml:"devices"`
}

func kib(v int64, u string) (int64, error) {
	switch strings.ToLower(u) {
	case "kib", "k", "kb", "":
		return v, nil
	case "mib", "m":
		return v * 1024, nil
	case "gib", "g":
		return v * 1024 * 1024, nil
	case "b", "bytes":
		return v / 1024, nil
	}
	return 0, errors.New("unsupported memory unit")
}
func Parse(data string) (XMLDomain, model.Definition, error) { return parseDefinition(data, false) }

func parseDefinition(data string, live bool) (XMLDomain, model.Definition, error) {
	var x XMLDomain
	var d model.Definition
	if len(data) > 2<<20 || strings.Contains(strings.ToUpper(data), "<!DOCTYPE") || strings.Contains(data, "<!ENTITY") {
		return x, d, errors.New("unsafe or oversized domain XML")
	}
	if e := xml.Unmarshal([]byte(data), &x); e != nil {
		return x, d, e
	}
	if !ValidUUID(x.UUID) {
		return x, d, errors.New("invalid domain UUID")
	}
	d.VCPUs = x.VCPU.Current
	if d.VCPUs == 0 {
		d.VCPUs = x.VCPU.Max
	}
	d.MaxVCPUs = x.VCPU.Max
	d.CPUShares = x.CPUTune.Shares
	d.CPUQuota, d.CPUPeriod = x.CPUTune.Quota, x.CPUTune.Period
	d.CPUMode, d.CPUModel, d.Topology, d.CPUSet = x.CPU.Mode, x.CPU.Model, x.CPU.Topology, x.VCPU.CPUSet
	d.VCPUPins, d.IOThreadPins = []model.CPUPin{}, []model.CPUPin{}
	d.EmulatorPin = x.CPUTune.Emulator.CPUSet
	for _, pin := range x.CPUTune.VCPU {
		d.VCPUPins = append(d.VCPUPins, model.CPUPin{ID: pin.ID, CPUSet: pin.CPUSet})
	}
	for _, pin := range x.CPUTune.IOThread {
		d.IOThreadPins = append(d.IOThreadPins, model.CPUPin{ID: pin.ID, CPUSet: pin.CPUSet})
	}
	d.PCIDevices = []model.PCIAssignment{}
	for _, device := range x.Devices.HostDevices {
		if device.Type == "pci" {
			d.PCIDevices = append(d.PCIDevices, model.PCIAssignment{Address: pciAddress(device.Source.Address), Managed: device.Managed == "yes", Source: "hostdev"})
		}
	}
	for _, device := range x.Devices.NICs {
		if device.Type == "hostdev" {
			d.PCIDevices = append(d.PCIDevices, model.PCIAssignment{Address: pciAddress(device.Source.Address), Managed: device.Managed == "yes", Source: "interface"})
		}
	}

	d.IOThreads = []int{}
	if x.IOThreads < 0 || x.IOThreads > 256 {
		return x, d, errors.New("unsupported I/O thread count")
	}
	seen := map[int]bool{}
	for _, thread := range x.IOThreadIDs {
		if thread.ID <= 0 || thread.ID > 65535 || seen[thread.ID] {
			return x, d, errors.New("invalid I/O thread identity")
		}
		seen[thread.ID] = true
		d.IOThreads = append(d.IOThreads, thread.ID)
	}
	for id := 1; len(d.IOThreads) < x.IOThreads; id++ {
		if !seen[id] {
			d.IOThreads = append(d.IOThreads, id)
		}
	}
	var e error
	d.MemoryKiB, e = kib(x.Memory.Value, x.Memory.Unit)
	if e != nil {
		return x, d, e
	}
	d.MaxMemoryKiB = d.MemoryKiB
	if x.Current.Value > 0 {
		d.MemoryKiB, e = kib(x.Current.Value, x.Current.Unit)
		if e != nil {
			return x, d, e
		}
	}
	d.Machine = x.OS.Type.Machine
	d.Firmware = x.OS.Firmware
	if d.Firmware == "" && x.OS.Loader.Type == "pflash" {
		d.Firmware = "efi"
	}
	d.NVRAM = x.OS.NVRAM
	d.TPM = x.Devices.TPM != nil
	d.HostDevices = len(x.Devices.HostDevices)
	for _, h := range x.Devices.HostDevices {
		if h.Type == "usb" {
			key := h.Source.Vendor.ID + ":" + h.Source.Product.ID
			if key == ":" {
				key = "USB " + h.Source.Address.Bus
			}
			d.USBAssignments = append(d.USBAssignments, key)
		}
	}

	d.Balloon = x.Devices.Balloon != nil && x.Devices.Balloon.Model != "none"
	if balloon := x.Devices.Balloon; balloon != nil {
		d.BalloonModel, d.MemoryStatsPeriod = balloon.Model, balloon.Stats.Period
	}
	d.Disks = []model.Disk{}
	d.NICs = []model.NIC{}
	if len(x.Devices.Graphics) == 1 {
		g := x.Devices.Graphics[0]
		port, err := strconv.Atoi(g.Port)
		if (g.Type == "vnc" || g.Type == "spice") && err == nil && port > 0 && port <= 65535 {
			d.RemoteProtocol = g.Type
		}
	}
	if console, ok := consoleFor(x.Devices.Graphics); ok {
		d.ConsoleProtocol, d.ConsolePort = console.Protocol, console.Port
	}
	counts := map[string]int{}
	for _, v := range x.Devices.Disks {
		counts[v.Target.Dev]++
	}
	for _, v := range x.Devices.Disks {
		if v.Device == "cdrom" {
			allowed := v.Type == "file" && v.Source.DevicePath == "" && v.ReadOnly != nil && v.Shareable == nil && (v.Backing == nil || v.Backing.Type == "") && (v.Driver.Type == "" || v.Driver.Type == "raw") && (v.Target.Bus == "sata" || v.Target.Bus == "ide" || v.Target.Bus == "scsi") && opticalTarget.MatchString(v.Target.Dev) && counts[v.Target.Dev] == 1 && len(v.Source.Children) == 0 && (v.Source.File == "" || strings.HasPrefix(v.Source.File, "/"))
			for _, attr := range v.Source.Other {
				if attr.Name.Space != "" || attr.Name.Local != "index" {
					allowed = false
				}
			}
			d.Optical = append(d.Optical, model.OpticalDrive{Target: v.Target.Dev, Source: v.Source.File, Bus: v.Target.Bus, Supported: allowed, Identity: model.Revision(v.Target.Dev, v.Target.Bus, v.Address.Type, v.Address.Controller, v.Address.Bus, v.Address.Target, v.Address.Unit)})
		}
		if v.Device != "disk" {
			if v.Device == "floppy" || v.Device == "lun" {
				source := v.Source.File
				if source == "" {
					source = v.Source.DevicePath
				}
				d.OtherStorage = append(d.OtherStorage, model.OtherStorage{Target: v.Target.Dev, Kind: v.Device, Bus: v.Target.Bus, Source: source})
			}
			continue
		}
		disk := model.Disk{Target: v.Target.Dev, Source: v.Source.File, Format: v.Driver.Type, Bus: v.Target.Bus, ReadOnly: v.ReadOnly != nil || v.Shareable != nil || v.Type != "file", Backing: v.Backing != nil && v.Backing.Type != "", ChainKnown: v.Driver.Type == "raw"}
		disk.DisplaySource = v.Source.DevicePath
		disk.IOLimits = map[string]int64{}
		for _, field := range v.IOTune.Fields {
			if field.Name.Local == "group_name" {
				disk.IOGroup = field.Value
				continue
			}
			if value, err := strconv.ParseInt(strings.TrimSpace(field.Value), 10, 64); err == nil && value >= 0 {
				disk.IOLimits[field.Name.Local] = value
			}
		}
		for layer := v.Backing; layer != nil; layer = layer.Backing {
			if layer.Type == "" {
				disk.ChainKnown = true
				break
			}
			if layer.Type != "file" || layer.Source.File == "" {
				break
			}
			disk.BackingFiles = append(disk.BackingFiles, layer.Source.File)
		}
		d.Disks = append(d.Disks, disk)
	}
	for _, v := range x.Devices.NICs {
		link := v.Link.State
		if link == "" {
			link = "up"
		}
		d.NICs = append(d.NICs, model.NIC{HostTarget: v.Target.Dev, DirectMode: v.Source.Mode, HasVLAN: v.VLAN != nil, MAC: v.MAC.Address, Bridge: v.Source.Bridge, HostDevice: v.Source.Dev, Network: v.Source.Network, Model: v.Model.Type, Link: link, Type: v.Type, Inbound: v.Bandwidth.Inbound, Outbound: v.Bandwidth.Outbound})
	}
	networkBoot := false
	for _, boot := range x.OS.Boot {
		networkBoot = networkBoot || boot.Dev == "network"
	}
	choices, order, _, bootErr := bootConfig(data)
	if bootErr == nil {
		d.BootChoices, d.BootOrder = choices, order
	} else {
		d.BootReason = bootErr.Error()
	}
	inspectNetworkTopology(data, &d, live, networkBoot)
	inspectDiskTopology(data, &d, live)
	_, d.Hotplug = resourceLayout(data, d)
	d.HardwareEditors = hardwareInventory(data)
	d.NUMACells, d.NUMAReason = numaInventory(data, d)
	hardwareReasons(data, &d)
	return x, d, nil
}

type Client struct {
	CatalogueRoot   string
	referenceEnv    *referenceEnvironment
	DiskProbe       func(context.Context, model.Change, bool) (string, error)
	DiskTuningProbe func(string) (string, error)

	Runner        Runner
	NetworkReader func(context.Context) (model.Networks, error)
	bootIDPath    string
}

func (c *Client) Call(ctx context.Context, args ...string) ([]byte, error) {
	return c.Runner.Run(ctx, "virsh", append([]string{"--connect", "qemu:///system", "--quiet"}, args...)...)
}
func (c *Client) VM(ctx context.Context, id string) (model.VM, error) {
	var vm model.VM
	if !ValidUUID(id) {
		return vm, errors.New("invalid VM UUID")
	}
	b, e := c.Call(ctx, "dumpxml", id, "--inactive")
	if e != nil {
		return vm, e
	}
	x, d, e := Parse(string(b))
	if e != nil {
		return vm, e
	}
	if !strings.EqualFold(id, x.UUID) {
		return vm, errors.New("VM identity changed")
	}
	vm = model.VM{Title: x.Title, Description: x.Description, UUID: x.UUID, Name: x.Name, Saved: d, SavedXML: string(b)}
	vm.HostMemoryMiB, vm.HostAvailableMiB = memoryLimitsMiB()
	if x.Template.XMLName.Space == "unraid" {
		vm.WebUI = x.Template.WebUI
		vm.HasWebUI = vm.WebUI != ""
	}
	b, e = c.Call(ctx, "domstate", id)
	if e != nil {
		return vm, e
	}
	vm.State = strings.TrimSpace(string(b))
	if vm.State == "running" || vm.State == "paused" {
		b, e = c.Call(ctx, "dumpxml", id)
		if e != nil {
			return vm, e
		}
		_, d, e = parseDefinition(string(b), true)
		if e != nil {
			return vm, e
		}
		vm.Active = &d
		vm.ActiveXML = string(b)
	}
	if vm.Active != nil {
		for i := range vm.Active.Disks {
			disk := &vm.Active.Disks[i]
			if capacity, err := c.Capacity(ctx, id, disk.Target); err == nil {
				disk.Capacity = capacity
			}
			for j := range vm.Saved.Disks {
				if vm.Saved.Disks[j].Source == disk.Source {
					vm.Saved.Disks[j].Capacity = disk.Capacity
				}
			}
		}
	}
	capacities, _ := json.Marshal(vm.Active)
	vm.Revision = model.Revision(vm.SavedXML, vm.ActiveXML, vm.State, string(capacities))
	if vm.Active != nil && vm.Active.Balloon {
		disks, _ := json.Marshal(vm.Active.Disks)
		vm.DiskDeviceRevision = model.Revision(vm.SavedXML, diskReviewXML(vm.ActiveXML), vm.State, string(disks))
	}
	vm.Capabilities = Capabilities(vm)
	return vm, nil
}

// RegisteredIDs observes domain membership without reading each domain's XML and disks.
func (c *Client) RegisteredIDs(ctx context.Context) ([]string, error) {
	raw, err := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(strings.ToLower(string(raw)))
	if len(ids) > 1000 {
		return nil, errors.New("inventory exceeds supported size")
	}
	for _, id := range ids {
		if !ValidUUID(id) {
			return nil, errors.New("invalid inventory identity")
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func (c *Client) List(ctx context.Context) ([]model.VM, error) {
	b, e := c.Call(ctx, "list", "--all", "--uuid")
	if e != nil {
		return nil, e
	}
	ids := strings.Fields(string(b))
	if len(ids) > 1000 {
		return nil, errors.New("inventory exceeds supported size")
	}
	out := []model.VM{}
	// Startup ownership is one host observation. An unavailable observation
	// must not hide the rest of the inventory or imply native autostart is off.
	autostartIDs, autostartErr := c.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	autostart := map[string]bool{}
	for _, id := range strings.Fields(string(autostartIDs)) {
		if !ValidUUID(id) {
			autostartErr = errors.New("invalid native autostart inventory")
			break
		}
		autostart[strings.ToLower(id)] = true
	}
	resizeHelp, resizeError := c.Call(ctx, "help", "blockresize")
	guardedResize := resizeError == nil && strings.Contains(string(resizeHelp), "--extend")
	totalBytes := 0
	for _, id := range ids {
		v, e := c.VM(ctx, id)
		if e == nil {
			v.BackupProfile = scheduleBackupProfile(v.SavedXML)
		}
		if e != nil {
			v = model.VM{UUID: id, Name: id, State: "unavailable", Error: "VM details are unavailable; no changes are permitted", Capabilities: map[string]model.Capability{}}
			if !ValidUUID(id) {
				return nil, errors.New("invalid inventory identity")
			}
		}
		if capability, exists := v.Capabilities["disk.grow"]; exists && v.State == "running" && !guardedResize {
			capability.Available = false
			capability.Modes = nil
			capability.Reason = "This host lacks the libvirt grow-only resize guard (--extend); disk growth is disabled"
			v.Capabilities["disk.grow"] = capability
		}
		if autostartErr == nil {
			on := autostart[strings.ToLower(id)]
			v.NativeAutostart = &on
		}
		v.ActiveXML = ""
		v.SavedXML = "" // Inventory is not an XML cache.
		if v.Active != nil {
			v.UptimeSeconds = qemuUptime(v.Name, v.UUID)
		}
		encoded, _ := json.Marshal(v)
		totalBytes += len(encoded)
		if totalBytes > 8<<20 {
			return nil, errors.New("inventory exceeds response budget")
		}
		out = append(out, v)
	}
	return out, nil
}
func (c *Client) Capacity(ctx context.Context, id, target string) (int64, error) {
	b, e := c.Call(ctx, "domblkinfo", id, target)
	if e != nil {
		return 0, e
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "Capacity:" {
			return strconv.ParseInt(f[1], 10, 64)
		}
	}
	return 0, errors.New("capacity unavailable")
}
func Capabilities(v model.VM) map[string]model.Capability {
	m := map[string]model.Capability{}
	running := v.State == "running"
	modes := []string{"config"}
	if running {
		modes = []string{"live", "both", "config"}
	}
	for _, k := range []string{"cpu.pin", "cpu.emulatorpin", "cpu.iothreadpin", "cpu.quota", "cpu.shares", "disk.throttle", "nic.link", "nic.bandwidth"} {
		m[k] = model.Capability{Available: true, Modes: modes}
	}
	for _, kind := range []string{"nic.attach", "nic.detach", "disk.attach", "disk.detach", "media.mount", "media.eject"} {
		available := []string{}
		supports := func(d model.Definition) bool {
			if strings.HasPrefix(kind, "media.") {
				for _, drive := range d.Optical {
					if drive.Supported && (kind == "media.mount" || drive.Source != "") {
						return true
					}
				}
				return false
			}
			if kind == "disk.attach" {
				return len(d.DiskSlots) > 0 && len(d.DiskTargets) > 0
			}
			if kind == "disk.detach" {
				for _, disk := range d.Disks {
					if disk.Detachable {
						return true
					}
				}
				return false
			}
			if kind == "nic.attach" {
				return len(d.NICSlots) > 0
			}
			for _, n := range d.NICs {
				if n.Detachable {
					return true
				}
			}
			return false
		}
		live := running && v.Active != nil && supports(*v.Active)
		saved := supports(v.Saved)
		if strings.HasPrefix(kind, "disk.") {
			saved = saved && (running || v.State == "shut off")
		}
		if live {
			available = append(available, "live")
		}
		if live && saved {
			common := true
			switch kind {
			case "disk.attach":
				common = slices.ContainsFunc(v.Active.DiskSlots, func(s string) bool { return slices.Contains(v.Saved.DiskSlots, s) }) &&
					slices.ContainsFunc(v.Active.DiskTargets, func(t string) bool { return slices.Contains(v.Saved.DiskTargets, t) })
			case "disk.detach":
				common = slices.ContainsFunc(v.Active.Disks, func(d model.Disk) bool {
					saved, err := findDisk(v.Saved, d.Target)
					return err == nil && d.Detachable && saved.Detachable && d.Source == saved.Source && d.Format == saved.Format && d.Address == saved.Address
				})
			case "nic.attach":
				common = slices.ContainsFunc(v.Active.NICSlots, func(slot string) bool { return slices.Contains(v.Saved.NICSlots, slot) })
			case "nic.detach":
				common = slices.ContainsFunc(v.Active.NICs, func(n model.NIC) bool { other, e := findNIC(v.Saved, n.MAC); return e == nil && sameRemoval(n, other) })
			}
			if common {
				available = append(available, "both")
			}
		}
		if saved {
			available = append(available, "config")
		}
		reason := "A supported PCI topology and a free prepared slot are required"
		if kind == "nic.detach" {
			reason = "Select a removable network adapter."
		}
		if strings.HasPrefix(kind, "media.") {
			reason = mediaReason
			if kind == "media.eject" {
				reason = "A supported CD-ROM drive with inserted media is required"
			}
		}
		if kind == "disk.detach" {
			reason = diskDetachReason
		}
		m[kind] = model.Capability{Available: len(available) > 0, Modes: available, Reason: reason}
	}
	m["disk.grow"] = model.Capability{Available: running, Modes: []string{"live"}, Reason: "A running VM and an exclusive file-backed RAW or QCOW2 disk are required"}
	if v.State == "shut off" {
		grow := model.Capability{Reason: "A standalone writable RAW or QCOW2 file disk is required"}
		for _, disk := range v.Saved.Disks {
			if disk.OfflineGrow {
				grow.Available = true
				grow.Modes = []string{"offline"}
				break
			}
		}
		m["disk.grow"] = grow
	}
	m["memory.reporting"] = model.Capability{Available: running && v.Active != nil && supportsMemoryReporting(*v.Active), Modes: []string{"live"}, Reason: "Live reporting requires a running VM with a virtio memory balloon."}
	m["memory.balloon"] = model.Capability{Available: running && v.Active != nil && v.Active.Balloon, Modes: []string{"live", "both", "config"}, Reason: "A working guest balloon driver is required; guest acceptance must be verified"}
	for _, k := range []string{"memory.assign", "cpu.assign", "nic.source", "boot.first"} {
		cap := model.Capability{Available: running || v.State == "shut off", Modes: []string{"config"}}
		if !cap.Available {
			cap.Reason = "Save hardware changes while the VM is running or fully stopped."
		}
		if k == "memory.assign" && v.SavedXML != "" {
			if err := memoryLayoutAllowsEdit(v.SavedXML, v.Saved); err != nil {
				cap.Available = false
				cap.Reason = err.Error()
			}
		}
		if k == "cpu.assign" && v.SavedXML != "" {
			if e := fixedCPUConfig(v.SavedXML, v.Saved); e != nil {
				cap.Available = false
				cap.Reason = e.Error()
			}
		}
		m[k] = cap
	}
	bridgeCap := model.Capability{Modes: []string{}, Reason: "This adapter requires a full stop/start to change its network."}
	for _, n := range v.Saved.NICs {
		if n.BridgePort != nil && n.BridgePort.Tap == "" && (running || v.State == "shut off") {
			bridgeCap.Available = true
			bridgeCap.Modes = []string{"config"}
			break
		}
	}
	if running && v.Active != nil {
		for _, n := range v.Active.NICs {
			if n.BridgePort != nil && n.BridgePort.Tap != "" {
				bridgeCap.Available = true
				bridgeCap.Modes = append(bridgeCap.Modes, "live", "both")
				break
			}
		}
	}
	m["nic.bridge"] = bridgeCap
	reconnectCap := model.Capability{Modes: []string{}, Reason: "Live reconnection requires a removable adapter on a prepared PCI port."}
	if running && v.Active != nil {
		for _, n := range v.Active.NICs {
			if n.Reconnectable {
				reconnectCap.Available = true
				if len(reconnectCap.Modes) == 0 {
					reconnectCap.Modes = []string{"live"}
				}
				for _, saved := range v.Saved.NICs {
					if saved.Reconnectable && saved.MAC == n.MAC && saved.Model == n.Model && saved.Address == n.Address {
						if len(reconnectCap.Modes) == 1 {
							reconnectCap.Modes = append(reconnectCap.Modes, "both")
						}
						break
					}
				}
			}
		}
	}
	m["nic.reconnect"] = reconnectCap
	for _, k := range []string{"restore", "clone", "import", "export"} {
		m[k] = model.Capability{Reason: "This action is unavailable here."}
	}
	for _, k := range []string{"lifecycle.set", "iothread.add", "iothread.remove", "iothread.tune"} {
		modes := []string{"config"}
		if v.State == "running" {
			modes = []string{"live", "both", "config"}
		}
		m[k] = model.Capability{Available: v.State == "running" || v.State == "shut off", Modes: modes, Reason: "Wait until the VM is running or fully stopped."}
	}
	m["hardware.edit"] = model.Capability{Available: v.State == "running" || v.State == "shut off", Modes: []string{"config"}, Reason: "Save hardware changes while the VM is running or fully stopped."}
	m["cpu.feature"] = m["hardware.edit"]
	m["numa.layout"] = model.Capability{Available: v.State == "shut off" && v.Saved.NUMAReason == "", Modes: []string{"config"}, Reason: v.Saved.NUMAReason}
	m["platform.prepare"] = model.Capability{Available: v.State == "shut off", Modes: []string{"config"}, Reason: "Fully stop the VM before preparing firmware or a TPM."}
	m["pci.group"] = model.Capability{Available: v.State == "shut off", Modes: []string{"config"}, Reason: "Fully stop the VM before changing PCI assignments."}
	m["pcie.prepare"] = model.Capability{Available: v.State == "shut off" && (v.Saved.Machine == "q35" || strings.HasPrefix(v.Saved.Machine, "pc-q35-")), Modes: []string{"config"}, Reason: "Stop a Q35 VM to reserve free PCIe ports."}
	m["resource.prepare"] = model.Capability{Available: v.State == "shut off" && v.Saved.Hotplug.Platform, Modes: []string{"config"}, Reason: "Stop the VM to reserve capacity."}
	for _, kind := range []string{"cpu.hotplug", "memory.hotplug"} {
		d := v.Saved
		if v.Active != nil {
			d = *v.Active
		}
		reason := d.Hotplug.CPUReason
		if kind == "memory.hotplug" {
			reason = d.Hotplug.MemoryReason
		}
		if reason == "" && !d.Hotplug.Agent {
			reason = "Configure and start the QEMU guest agent for online verification."
		}
		if reason == "" && !running {
			reason = "Start the prepared VM to add resources."
		}
		cap := model.Capability{Available: running && reason == "", Reason: reason}
		if cap.Available {
			cap.Modes = []string{"live"}
			if kind == "cpu.hotplug" && v.Saved.Hotplug.CPUReason == "" || kind == "memory.hotplug" && v.Saved.Hotplug.MemoryReason == "" {
				cap.Modes = append(cap.Modes, "both")
			}
		}
		m[kind] = cap
	}
	m["disk.relocate"] = model.Capability{Available: running, Modes: []string{"both"}, Reason: "Requires matching independent active and saved disks and no conflicting storage jobs."}
	m["backup.live"] = model.Capability{Available: running, Modes: []string{"live-disks"}, Reason: "Requires a running persistent VM with supported writable disks and sufficient backup space"}
	m["backup.complete"] = model.Capability{Available: v.State == "shut off", Modes: []string{"stopped-full"}, Reason: "Requires an already stopped VM and a supported complete set of disk and firmware dependencies"}
	return m
}
