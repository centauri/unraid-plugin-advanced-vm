// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

type hwField struct {
	key, label, path, attr string
	choices                []string
	min, max               int
	pattern                *regexp.Regexp
}
type hwGroup struct {
	key, title, help, path, identity string
	offline                          bool
	fields                           []hwField
}

var hwToken = regexp.MustCompile(`^[a-zA-Z0-9_.+-]{1,80}$`)
var hwSerial = regexp.MustCompile(`^[a-zA-Z0-9_. -]{1,64}$`)

func hf(key, label, path, attr string, choices ...string) hwField {
	return hwField{key: key, label: label, path: path, attr: attr, choices: choices}
}
func hn(key, label, path, attr string, min, max int) hwField {
	f := hf(key, label, path, attr)
	f.min = min
	f.max = max
	return f
}
func ht(key, label, path, attr string, pattern *regexp.Regexp) hwField {
	f := hf(key, label, path, attr)
	f.pattern = pattern
	return f
}

func hardwareSchemas(raw string) []hwGroup {
	groups := []hwGroup{
		{key: "cpu", title: "CPU model and topology", help: "CPU model and topology changes take effect after a full stop and start. Existing CPU pinning is retained.", path: "domain", fields: []hwField{
			hf("mode", "CPU mode", "cpu", "mode", "host-passthrough", "host-model", "custom"), ht("model", "CPU model", "cpu/model", "", hwToken),
			hf("migratable", "Migratable CPU", "cpu", "migratable", "", "on", "off"),
			hf("cache", "CPU cache exposure", "cpu/cache", "mode", "", "passthrough", "emulate", "disable"),
			hn("dies", "Dies per socket", "cpu/topology", "dies", 1, 16), hn("clusters", "Clusters per die", "cpu/topology", "clusters", 1, 16),
			hn("sockets", "Sockets", "cpu/topology", "sockets", 1, 256), hn("cores", "Cores per socket", "cpu/topology", "cores", 1, 256), hn("threads", "Threads per core", "cpu/topology", "threads", 1, 8),
		}},
		{key: "memory-backing", title: "Memory backing", help: "Memory backing changes require a full stop and start. Huge pages and NUMA reservations need a separately prepared host layout.", path: "domain", fields: []hwField{
			hf("sharing", "Disable memory page merging", "memoryBacking/nosharepages", "#present", "", "yes", "no"),
			hf("source", "Memory source", "memoryBacking/source", "type", "", "anonymous", "memfd"), hf("access", "Memory access", "memoryBacking/access", "mode", "", "private", "shared"),
			hf("allocation", "Memory allocation", "memoryBacking/allocation", "mode", "", "ondemand", "immediate"),
		}},
		{key: "clock", title: "Clock and timers", help: "Clock and timer changes take effect after a full stop and start.", path: "domain", fields: []hwField{hf("offset", "Clock offset", "clock", "offset", "utc", "localtime")}},
		{key: "lifecycle", title: "Power event policies", help: "These policies control the response to guest power events. Editing a policy does not issue a power command.", path: "domain", fields: []hwField{
			hf("poweroff", "On power off", "on_poweroff", "", "destroy", "restart"), hf("reboot", "On reboot", "on_reboot", "", "destroy", "restart"),
			hf("crash", "On crash", "on_crash", "", "destroy", "restart", "preserve", "coredump-destroy", "coredump-restart"),
		}},
		{key: "firmware-boot", title: "Firmware boot menu", help: "Change the firmware boot menu on a stopped VM. Firmware selection and boot disk order are preserved.", path: "domain", offline: true, fields: []hwField{hf("enabled", "Show firmware boot menu", "os/bootmenu", "enable", "yes", "no"), hn("timeout", "Boot menu timeout (milliseconds)", "os/bootmenu", "timeout", 0, 65535)}},
		{key: "numa-placement", title: "Host NUMA placement", help: "Choose host memory nodes for the next start. Strict binding can prevent startup when the selected nodes lack memory.", path: "domain", offline: true, fields: []hwField{hf("mode", "Memory placement policy", "numatune/memory", "mode", "strict", "preferred", "interleave"), ht("nodes", "Host NUMA node IDs", "numatune/memory", "nodeset", regexp.MustCompile(`^[0-9]+(,[0-9]+)*$`))}},
		{key: "platform", title: "Machine type", help: "Machine changes require a stopped VM. Firmware, NVRAM and TPM state are retained. A machine change can require guest recovery.", path: "domain", offline: true, fields: []hwField{ht("machine", "Machine type", "os/type", "machine", hwToken)}},
	}
	groups = append(groups, hwGroup{key: "metadata", title: "Unraid VM metadata", help: "Native template metadata is retained in the VM definition. The VM name and UUID remain unchanged.", path: "domain/metadata/vmtemplate", identity: "http://unraid", fields: []hwField{
		ht("template", "Template name", "vmtemplate", "name", hwSerial), ht("icon", "VM icon", "vmtemplate", "icon", regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}\.png$`)), ht("os", "Operating system", "vmtemplate", "os", hwToken), ht("webui", "Guest WebUI URL", "vmtemplate", "webui", regexp.MustCompile(`^https?://[^\s<>]{1,220}$`)),
	}})
	devices, _ := domainDevices(raw)
	for _, dev := range devices {
		n := dev.node
		switch n.XMLName.Local {
		case "disk":
			var x struct {
				Device string `xml:"device,attr"`
				Target struct {
					Dev string `xml:"dev,attr"`
					Bus string `xml:"bus,attr"`
				} `xml:"target"`
			}
			if xml.Unmarshal([]byte(dev.data), &x) != nil || x.Device != "disk" {
				continue
			}
			groups = append(groups, hwGroup{key: "disk:" + x.Target.Dev, title: "Disk tuning", help: "Disk tuning applies at the next full start. Unsafe write-cache modes are not offered.", path: "domain/devices/disk", identity: x.Target.Dev, fields: []hwField{
				hf("cache", "Cache mode", "disk/driver", "cache", "", "none", "writethrough", "writeback", "directsync"), hf("io", "I/O backend", "disk/driver", "io", "", "native", "threads", "io_uring"),
				hf("discard", "Discard", "disk/driver", "discard", "", "ignore", "unmap"), hf("zeroes", "Detect zeroes", "disk/driver", "detect_zeroes", "", "off", "on", "unmap"),
				hn("queues", "VirtIO queues", "disk/driver", "queues", 1, 256), hn("iothread", "I/O thread", "disk/driver", "iothread", 1, 65535), ht("serial", "Disk serial", "disk/serial", "", hwSerial),
			}})
		case "interface":
			address := pciAddress(n.Address.XMLPCIAddress)
			if address == "" || n.Address.Type != "pci" {
				continue
			}
			groups = append(groups, hwGroup{key: "nic:" + address, title: "Adapter hardware", help: "Adapter model, MAC address and queue changes need a full stop and start. Changing the MAC can change DHCP reservations and guest network settings.", path: "domain/devices/interface", identity: address, fields: []hwField{
				hf("model", "Adapter model", "interface/model", "type", "virtio", "virtio-net", "e1000", "e1000e", "rtl8139"), ht("mac", "MAC address", "interface/mac", "address", regexp.MustCompile(`^(?:[a-fA-F0-9]{2}:){5}[a-fA-F0-9]{2}$`)),
				hn("queues", "VirtIO queues", "interface/driver", "queues", 1, 256), hf("rxfilter", "Trust guest RX filters", "interface", "trustGuestRxFilters", "", "yes", "no"),
			}})
		case "controller":
			if n.Type == "usb" {
				address := pciAddress(n.Address.XMLPCIAddress)
				if address != "" {
					groups = append(groups, hwGroup{key: "usb-controller:" + n.Index + ":" + address, title: "USB controller", help: "USB controller changes require a full stop and start. Prepared companion-controller groups use the native editor.", path: "domain/devices/controller", identity: address, fields: []hwField{hf("model", "USB controller model", "controller", "model", "qemu-xhci", "nec-xhci")}})
				}
			}
		case "input":
			var x struct {
				Type string `xml:"type,attr"`
				Bus  string `xml:"bus,attr"`
			}
			_ = xml.Unmarshal([]byte(dev.data), &x)
			if x.Bus == "usb" {
				groups = append(groups, hwGroup{key: "input:" + x.Type, title: "USB input device", help: "Input device changes take effect after a full stop and start.", path: "domain/devices/input", identity: x.Type, fields: []hwField{hf("type", "Input device", "input", "type", "tablet", "mouse", "keyboard")}})
			}
		case "graphics":
			if n.Type == "vnc" {
				groups = append(groups, hwGroup{key: "graphics", title: "VNC console", help: "Console settings apply at the next full start. Existing listen addresses and passwords are preserved.", path: "domain/devices/graphics", fields: []hwField{hf("sharing", "Console sharing", "graphics", "sharePolicy", "", "allow-exclusive", "force-shared", "ignore"), hf("keymap", "Keyboard layout", "graphics", "keymap", "", "en-us", "en-gb", "nl", "de", "fr", "es")}})
			}
		case "tpm":
			var chip struct {
				Backend struct {
					Type    string `xml:"type,attr"`
					Version string `xml:"version,attr"`
				} `xml:"backend"`
			}
			if xml.Unmarshal([]byte(dev.data), &chip) == nil && chip.Backend.Type == "emulator" && chip.Backend.Version == "2.0" && (n.Model == "tpm-crb" || n.Model == "tpm-tis") {
				groups = append(groups, hwGroup{key: "tpm-interface", title: "Software TPM interface", help: "Changing the guest TPM interface can trigger BitLocker recovery. Have the recovery key and a stopped backup available. The emulator state and encryption settings are retained.", path: "domain/devices/tpm", offline: true, fields: []hwField{hf("model", "Guest TPM interface", "tpm", "model", "tpm-crb", "tpm-tis")}})
			}
		case "hostdev":
			if address := hostdevSource(dev.data); address != "" {
				groups = append(groups, hwGroup{key: "pci-rom:" + address, title: "PCI option ROM", help: "Choose whether the assigned PCI device exposes its option ROM to the guest. Changing the boot GPU ROM can affect startup and console access.", path: "domain/devices/hostdev", identity: address, offline: true, fields: []hwField{hf("bar", "Expose option ROM", "hostdev/rom", "bar", "on", "off")}})
			}
		case "watchdog":
			groups = append(groups, hwGroup{key: "watchdog", title: "Watchdog", help: "Watchdog changes are saved for the next full start. Live action changes are unavailable because their resulting state cannot be verified reliably.", path: "domain/devices/watchdog", fields: []hwField{hf("action", "Watchdog action", "watchdog", "action", "reset", "shutdown", "poweroff", "pause", "none", "dump")}})
		case "video":
			groups = append(groups, hwGroup{key: "video", title: "Virtual display", help: "Display model and video memory changes need a full stop and start. The guest may require a different display driver.", path: "domain/devices/video", fields: []hwField{
				hf("model", "Display model", "video/model", "type", "vga", "qxl", "virtio", "cirrus", "bochs"), hn("vram", "Video memory (KiB)", "video/model", "vram", 1024, 262144), hn("heads", "Display heads", "video/model", "heads", 1, 4),
			}})
		case "sound":
			groups = append(groups, hwGroup{key: "sound", title: "Virtual sound", help: "Sound model changes need a full stop and start. Existing audio routing is retained.", path: "domain/devices/sound", fields: []hwField{hf("model", "Sound model", "sound", "model", "ich6", "ich9", "ac97", "es1370")}})
		}
	}
	// Individual existing timers/features have separate keys, so unrelated children survive.
	_, _ = editElements(raw, map[string]elementChange{
		"domain/cpu/numa/cell": func(s string, n xml.StartElement) (string, error) {
			id := xmlAttr(n, "id")
			if _, e := integer(id, 0, 255); e == nil {
				groups = append(groups, hwGroup{key: "numa-cell:" + id, title: "Guest NUMA cell", help: "Guest cell memory access and discard policy apply at the next start. CPU assignments, distances and memory size are retained.", path: "domain/cpu/numa/cell", identity: id, offline: true, fields: []hwField{hf("access", "Cell memory access", "cell", "memAccess", "", "private", "shared"), hf("discard", "Discard released memory", "cell", "discard", "", "yes", "no")}})
			}
			return s, nil
		},
		"domain/iothreadids/iothread": func(s string, n xml.StartElement) (string, error) {
			id := xmlAttr(n, "id")
			if _, e := integer(id, 1, 65535); e != nil {
				return s, nil
			}
			groups = append(groups, hwGroup{key: "iothread:" + id, title: "I/O thread tuning", help: "Polling can reduce I/O latency at the cost of host CPU time. Use small values and compare guest performance.", path: "domain/iothreadids/iothread", identity: id, fields: []hwField{
				hn("poll-max-ns", "Maximum polling (ns)", "iothread/poll", "max", 0, 10000000), hn("poll-grow", "Polling growth", "iothread/poll", "grow", 0, 1024), hn("poll-shrink", "Polling shrink", "iothread/poll", "shrink", 0, 1024), hn("thread-pool-min", "Minimum worker threads", "iothread", "thread_pool_min", 0, 64), hn("thread-pool-max", "Maximum worker threads", "iothread", "thread_pool_max", 1, 64),
			}})
			return s, nil
		},
		"domain/clock/timer": func(s string, n xml.StartElement) (string, error) {
			name := xmlAttr(n, "name")
			if !slices.Contains([]string{"rtc", "pit", "hpet", "kvmclock", "hypervclock", "tsc"}, name) {
				return s, nil
			}
			groups = append(groups, hwGroup{key: "timer:" + name, title: "Timer", help: "Timer changes apply at the next full start.", path: "domain/clock/timer", identity: name, fields: []hwField{hf("present", "Timer enabled", "timer", "present", "", "yes", "no"), hf("tickpolicy", "Missed ticks", "timer", "tickpolicy", "", "delay", "catchup", "merge", "discard")}})
			return s, nil
		},
		"domain/cpu/feature": func(s string, n xml.StartElement) (string, error) {
			name := xmlAttr(n, "name")
			if !hwToken.MatchString(name) {
				return s, nil
			}
			groups = append(groups, hwGroup{key: "feature:" + name, title: "CPU feature", help: "CPU feature policy changes need a full stop and start and must be supported by the host.", path: "domain/cpu/feature", identity: name, fields: []hwField{hf("policy", "Feature policy", "feature", "policy", "require", "disable", "optional", "forbid")}})
			return s, nil
		},
	})
	for i := range groups {
		if groups[i].path == "domain" {
			for j := range groups[i].fields {
				groups[i].fields[j].path = "domain/" + groups[i].fields[j].path
			}
		}
	}
	return groups
}
func xmlAttr(n xml.StartElement, key string) string {
	for _, a := range n.Attr {
		if a.Name.Local == key && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}
func hardwareMatch(g hwGroup, s string, n xml.StartElement) bool {
	if strings.HasPrefix(g.key, "usb-controller:") {
		var x networkDevice
		return xml.Unmarshal([]byte(s), &x) == nil && x.Type == "usb" && pciAddress(x.Address.XMLPCIAddress) == g.identity
	}
	if strings.HasPrefix(g.key, "pci-rom:") {
		return hostdevSource(s) == g.identity
	}
	if strings.HasPrefix(g.key, "iothread:") || strings.HasPrefix(g.key, "numa-cell:") {
		return xmlAttr(n, "id") == g.identity
	}
	if g.key == "metadata" {
		return n.Name.Space == g.identity
	}
	if strings.HasPrefix(g.key, "input:") {
		return xmlAttr(n, "type") == g.identity && xmlAttr(n, "bus") == "usb"
	}
	if g.identity == "" {
		return true
	}
	if strings.HasPrefix(g.key, "disk:") {
		var x struct {
			Target struct {
				Dev string `xml:"dev,attr"`
			} `xml:"target"`
		}
		return xml.Unmarshal([]byte(s), &x) == nil && x.Target.Dev == g.identity
	}
	if strings.HasPrefix(g.key, "nic:") {
		var x networkDevice
		return xml.Unmarshal([]byte(s), &x) == nil && pciAddress(x.Address.XMLPCIAddress) == g.identity
	}
	return xmlAttr(n, "name") == g.identity
}
func hardwareFragment(raw string, g hwGroup) (string, error) {
	found := ""
	count := 0
	_, e := editElements(raw, map[string]elementChange{g.path: func(s string, n xml.StartElement) (string, error) {
		if hardwareMatch(g, s, n) {
			found = s
			count++
		}
		return s, nil
	}})
	if e != nil || count != 1 {
		return "", errors.New("The hardware section is absent or ambiguous.")
	}
	return found, nil
}
func hardwareValue(fragment string, f hwField) (string, error) {
	value := ""
	count := 0
	_, e := editElements(fragment, map[string]elementChange{f.path: func(s string, n xml.StartElement) (string, error) {
		count++
		if f.attr == "#present" {
			value = "yes"
		} else if f.attr != "" {
			value = xmlAttr(n, f.attr)
		} else {
			var text struct {
				Value string `xml:",chardata"`
			}
			if err := xml.Unmarshal([]byte(s), &text); err != nil {
				return "", err
			}
			value = strings.TrimSpace(text.Value)
		}
		return s, nil
	}})
	if e != nil || count > 1 {
		return "", errors.New("The hardware field is ambiguous.")
	}
	if f.attr == "#present" && count == 0 {
		value = "no"
	}
	return value, nil
}
func hardwareInventory(raw string) []model.HardwareGroup {
	out := []model.HardwareGroup{}
	schemas := hardwareSchemas(raw)
	if len(raw) > 512<<10 || len(schemas) > 256 {
		return []model.HardwareGroup{{Key: "cpu", Title: "Hardware settings", Reason: "This definition exceeds the detailed hardware editor limits. Use the native editor."}}
	}
	for _, g := range schemas {
		item := model.HardwareGroup{Key: g.key, Title: g.title, Help: g.help, Offline: g.offline, Fields: []model.HardwareField{}}
		fragment, e := hardwareFragment(raw, g)
		if e != nil {
			item.Reason = e.Error()
		} else {
			for _, f := range g.fields {
				value, e := hardwareValue(fragment, f)
				if e != nil {
					item.Reason = e.Error()
					break
				}
				if g.key == "metadata" && f.key == "webui" && value != "" {
					if _, e := guestWebURL(value, "guest", "192.0.2.1"); e != nil {
						value = ""
						item.Reason = "The stored WebUI URL is unsupported. Review it in the native editor."
					}
				}
				item.Fields = append(item.Fields, model.HardwareField{Key: f.key, Label: f.label, Value: value, Choices: f.choices, Minimum: f.min, Maximum: f.max})
			}
		}
		out = append(out, item)
	}
	return out
}
func parseHardwareChange(ch model.Change) (map[string]string, error) {
	if ch.Kind != "hardware.edit" || ch.Mode != "config" || ch.Extra != "" || len(ch.Value) > 4096 {
		return nil, errors.New("Select a named saved hardware editor.")
	}
	// Reject duplicate keys as well as non-string values and trailing input.
	dec := json.NewDecoder(strings.NewReader(ch.Value))
	token, e := dec.Token()
	if e != nil || token != json.Delim('{') {
		return nil, errors.New("Invalid hardware fields.")
	}
	fields := map[string]string{}
	for dec.More() {
		key, e := dec.Token()
		if e != nil {
			return nil, e
		}
		k, ok := key.(string)
		if !ok {
			return nil, errors.New("Invalid hardware fields.")
		}
		if _, ok := fields[k]; ok {
			return nil, errors.New("Duplicate hardware field.")
		}
		var value string
		if e := dec.Decode(&value); e != nil {
			return nil, e
		}
		fields[k] = value
	}
	if _, e = dec.Token(); e != nil {
		return nil, e
	}
	if _, e = dec.Token(); e != io.EOF {
		return nil, errors.New("Unexpected trailing hardware input.")
	}
	if len(fields) == 0 || len(fields) > 16 {
		return nil, errors.New("Choose a hardware field to change.")
	}
	return fields, nil
}
func hardwareApplied(d model.Definition, ch model.Change) bool {
	values, e := parseHardwareChange(ch)
	if e != nil {
		return false
	}
	for _, g := range d.HardwareEditors {
		key := ch.Target
		if strings.HasPrefix(key, "input:") && values["type"] != "" {
			key = "input:" + values["type"]
		}
		if g.Key != key || g.Reason != "" {
			continue
		}
		for k, v := range values {
			found := false
			for _, f := range g.Fields {
				if f.Key == k && f.Value == v {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	return false
}

// Replace a single known attribute without reserializing unknown descendants.
func hardwareLeaf(s string, n xml.StartElement, f hwField, value string) (string, error) {
	if f.attr == "#present" {
		if value == "no" || value == "" {
			return "", nil
		}
		return "<" + n.Name.Local + "/>", nil
	}
	if n.Name.Space == "http://unraid" && n.Name.Local == "vmtemplate" {
		n.Name.Space = ""
	}
	for _, a := range n.Attr {
		if a.Name.Space != "" {
			return "", errors.New("This namespaced hardware element requires the native editor.")
		}
	}
	if f.attr == "" {
		if value == "" {
			return "", nil
		}
		var x struct {
			Inner string `xml:",innerxml"`
		}
		_ = xml.Unmarshal([]byte(s), &x)
		if strings.Contains(x.Inner, "<") {
			return "", errors.New("Nested hardware text is unsupported.")
		}
		return leafXML(n, value, nil, nil)
	}
	head, e := leafXML(n, "", map[string]string{f.attr: value}, map[string]bool{f.attr: value == ""})
	if e != nil {
		return "", e
	}
	// leafXML removes existing attributes first; do not re-add an empty attribute.
	if value == "" {
		head, e = leafXML(n, "", nil, map[string]bool{f.attr: true})
		if e != nil {
			return "", e
		}
	}
	d := xml.NewDecoder(strings.NewReader(s))
	if _, e = d.Token(); e != nil {
		return "", e
	}
	offset := int(d.InputOffset())
	close := "</" + n.Name.Local + ">"
	body := ""
	if !strings.HasSuffix(strings.TrimSpace(s[:offset]), "/>") {
		body = s[offset:strings.LastIndex(s, "</")]
	}
	return strings.TrimSuffix(head, close) + body + close, nil
}

// Ensure only named schema paths; callers can never supply an XML path.
func setHardwareField(raw string, f hwField, value string) (string, error) {
	count := 0
	out, e := editElements(raw, map[string]elementChange{f.path: func(s string, n xml.StartElement) (string, error) { count++; return hardwareLeaf(s, n, f, value) }})
	if e != nil {
		return "", e
	}
	if count > 1 {
		return "", errors.New("The hardware field is ambiguous.")
	}
	if count == 1 {
		return out, nil
	}
	if value == "" || f.attr == "#present" && value == "no" {
		return raw, nil
	}
	split := strings.LastIndex(f.path, "/")
	if split < 0 {
		return "", errors.New("The hardware root is missing.")
	}
	parent, child := f.path[:split], f.path[split+1:]
	childXML, e := hardwareLeaf("<"+child+"/>", xml.StartElement{Name: xml.Name{Local: child}}, hwField{attr: f.attr}, value)
	if e != nil {
		return "", e
	}
	return insertHardwareChild(raw, parent, childXML)
}
func insertHardwareChild(raw, path, child string) (string, error) {
	count := 0
	out, e := editElements(raw, map[string]elementChange{path: func(s string, n xml.StartElement) (string, error) {
		count++
		d := xml.NewDecoder(strings.NewReader(s))
		_, e := d.Token()
		if e != nil {
			return "", e
		}
		if strings.HasSuffix(s, "/>") {
			return strings.TrimSuffix(s, "/>") + ">" + child + "</" + n.Name.Local + ">", nil
		}
		at := strings.LastIndex(s, "</")
		if at < 0 {
			return "", errors.New("Malformed hardware container.")
		}
		return s[:at] + child + s[at:], nil
	}})
	if e != nil {
		return "", e
	}
	if count > 1 {
		return "", errors.New("The hardware container is ambiguous.")
	}
	if count == 1 {
		return out, nil
	}
	split := strings.LastIndex(path, "/")
	if split < 0 {
		return "", errors.New("The hardware root is missing.")
	}
	name := path[split+1:]
	return insertHardwareChild(raw, path[:split], "<"+name+">"+child+"</"+name+">")
}
func patchHardware(raw string, d model.Definition, ch model.Change) (string, error) {
	index := slices.IndexFunc(d.HardwareEditors, func(group model.HardwareGroup) bool { return group.Key == ch.Target })
	if index < 0 {
		return "", errors.New("Unknown hardware section.")
	}
	if reason := d.HardwareEditors[index].Reason; reason != "" {
		return "", errors.New(reason)
	}
	values, e := parseHardwareChange(ch)
	if e != nil {
		return "", e
	}
	var group *hwGroup
	for _, g := range hardwareSchemas(raw) {
		if g.key == ch.Target {
			if group != nil {
				return "", errors.New("The hardware section is duplicated.")
			}
			copy := g
			group = &copy
		}
	}
	if group == nil {
		return "", errors.New("Unknown hardware section.")
	}
	g := *group
	fragment, e := hardwareFragment(raw, g)
	if e != nil {
		return "", e
	}
	keys := []string{}
	changed := false
	for key, value := range values {
		var field *hwField
		for _, f := range g.fields {
			if f.key == key {
				copy := f
				field = &copy
			}
		}
		if field == nil {
			return "", errors.New("Unknown hardware field.")
		}
		f := *field
		if ch.Target == "metadata" && key == "webui" && value != "" {
			if _, e := guestWebURL(value, "guest", "192.0.2.1"); e != nil {
				return "", errors.New("Use an HTTP or HTTPS guest WebUI URL without embedded credentials.")
			}
		}
		if len(value) > 256 || strings.ContainsAny(value, "\x00\r\n") {
			return "", errors.New("Invalid hardware value.")
		}
		if len(f.choices) > 0 && !slices.Contains(f.choices, value) {
			return "", errors.New("Choose a supported hardware value.")
		}
		if value != "" && f.max > 0 {
			n, e := strconv.Atoi(value)
			if e != nil || n < f.min || n > f.max || strconv.Itoa(n) != value {
				return "", errors.New("Hardware value is outside its supported range.")
			}
		}
		if value != "" && f.pattern != nil && !f.pattern.MatchString(value) {
			return "", errors.New("Invalid hardware identifier.")
		}
		old, e := hardwareValue(fragment, f)
		if e != nil {
			return "", e
		}
		changed = changed || old != value
		keys = append(keys, key)
	}
	if !changed {
		return "", errors.New("No change to save.")
	}
	sort.Strings(keys)
	for _, key := range keys {
		for _, f := range g.fields {
			if f.key == key {
				fragment, e = setHardwareField(fragment, f, values[key])
				if e != nil {
					return "", e
				}
			}
		}
	}
	out, e := editElements(raw, map[string]elementChange{g.path: func(s string, n xml.StartElement) (string, error) {
		if hardwareMatch(g, s, n) {
			return fragment, nil
		}
		return s, nil
	}})
	if e != nil {
		return "", e
	}
	if e = validateHardwareLayout(raw, out, d, ch); e != nil {
		return "", e
	}
	return out, nil
}
func validateHardwareLayout(before, after string, d model.Definition, ch model.Change) error {
	_, next, e := Parse(after)
	if e != nil {
		return e
	}
	if ch.Target == "cpu" {
		if e := fixedCPUConfig(before, d); e != nil {
			return e
		}
		top := next.Topology
		if top == nil || top.Sockets < 1 || top.Cores < 1 || top.Threads < 1 || top.Sockets*max(top.Dies, 1)*max(top.Clusters, 1)*top.Cores*top.Threads != d.MaxVCPUs {
			return errors.New("Sockets, cores and threads must match the assigned vCPU count.")
		}
		if next.CPUMode == "custom" && next.CPUModel == "" || next.CPUMode != "custom" && next.CPUModel != "" {
			return errors.New("A custom CPU requires a model. Clear the model when selecting a host CPU mode.")
		}
	}
	if ch.Target == "memory-backing" {
		var x struct {
			Huge   *struct{}  `xml:"memoryBacking>hugepages"`
			NUMA   *struct{}  `xml:"cpu>numa"`
			Memory []struct{} `xml:"devices>memory"`
		}
		_ = xml.Unmarshal([]byte(before), &x)
		if x.Huge != nil || x.NUMA != nil || len(x.Memory) > 0 {
			return errors.New("Edit prepared NUMA, huge pages and memory devices with their dedicated workflow.")
		}
	}
	if strings.HasPrefix(ch.Target, "iothread:") {
		for _, g := range next.HardwareEditors {
			if g.Key != ch.Target {
				continue
			}
			minimum, maximum := 0, 64
			for _, f := range g.Fields {
				if f.Value == "" {
					continue
				}
				if f.Key == "thread-pool-min" {
					minimum, _ = strconv.Atoi(f.Value)
				}
				if f.Key == "thread-pool-max" {
					maximum, _ = strconv.Atoi(f.Value)
				}
			}
			if minimum > maximum {
				return errors.New("Minimum worker threads must not exceed the maximum.")
			}
		}
	}
	if strings.HasPrefix(ch.Target, "disk:") {
		target := strings.TrimPrefix(ch.Target, "disk:")
		for _, disk := range next.Disks {
			if disk.Target != target {
				continue
			}
			fields, _ := parseHardwareChange(ch)
			for _, key := range []string{"queues", "iothread"} {
				if fields[key] != "" && disk.Bus != "virtio" {
					return errors.New("Disk queues and per-disk I/O threads require VirtIO.")
				}
			}
			for _, g := range next.HardwareEditors {
				if g.Key != ch.Target {
					continue
				}
				m := map[string]string{}
				for _, f := range g.Fields {
					m[f.Key] = f.Value
				}
				if m["iothread"] != "" {
					n, _ := strconv.Atoi(m["iothread"])
					if !slices.Contains(next.IOThreads, n) {
						return errors.New("Create the selected I/O thread before assigning it to a disk.")
					}
				}
				if (m["io"] == "native" || m["io"] == "io_uring") && m["cache"] != "none" && m["cache"] != "directsync" {
					return errors.New("This I/O backend requires none or directsync cache mode.")
				}
				if m["zeroes"] == "unmap" && m["discard"] != "unmap" {
					return errors.New("Unmap zero detection requires discard unmap.")
				}
			}
		}
	}
	if strings.HasPrefix(ch.Target, "nic:") {
		for _, g := range next.HardwareEditors {
			if g.Key != ch.Target {
				continue
			}
			m := map[string]string{}
			for _, f := range g.Fields {
				m[f.Key] = f.Value
			}
			if !validNewMAC(m["mac"]) {
				return errors.New("Use a unique unicast MAC address.")
			}
			// libvirt only serializes this driver setting for its native virtio
			// model. A generic QEMU virtio-net model can silently drop queues.
			if m["queues"] != "" && m["model"] != "virtio" {
				return errors.New("Network queues require the virtio adapter model. Select virtio or clear the queue setting. Changes take effect after a full stop and start.")
			}
		}
	}
	return nil
}
