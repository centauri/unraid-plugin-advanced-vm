// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"encoding/xml"
	"errors"
	"sort"
	"strconv"
	"strings"
)

type bootEntry struct {
	key   string
	order int
}

func bootConfig(raw string) (choices, order []string, deviceMode bool, err error) {
	var os struct {
		OS struct {
			Boot []struct {
				Dev string `xml:"dev,attr"`
			} `xml:"boot"`
		} `xml:"os"`
	}
	if err = xml.Unmarshal([]byte(raw), &os); err != nil {
		return
	}
	nodes, e := domainDevices(raw)
	if e != nil {
		err = e
		return
	}
	classes := map[string]bool{}
	seen := map[string]bool{}
	ranks := map[int]bool{}
	var entries []bootEntry
	for _, item := range nodes {
		n := item.node
		key, group := "", ""
		switch {
		case n.XMLName.Local == "disk" && (n.Device == "disk" || n.Device == "cdrom" || n.Device == "floppy"):
			key = n.Target.Dev
			group = map[string]string{"disk": "hd", "cdrom": "cdrom", "floppy": "fd"}[n.Device]
		case n.XMLName.Local == "interface":
			key = strings.ToLower(n.MAC.Address)
			group = "network"
		}
		if group != "" {
			classes[group] = true
			if key == "" || seen[key] {
				err = errors.New("Boot device identity is missing or duplicated.")
				return
			}
			seen[key] = true
			choices = append(choices, key)
		}
		if len(n.Boot) == 0 {
			continue
		}
		var b struct {
			Boot struct {
				Order int `xml:"order,attr"`
			} `xml:"boot"`
		}
		if len(n.Boot) != 1 || key == "" || xml.Unmarshal([]byte(item.data), &b) != nil || b.Boot.Order <= 0 || ranks[b.Boot.Order] {
			err = errors.New("Edit this custom boot order in Unraid.")
			return
		}
		ranks[b.Boot.Order] = true
		entries = append(entries, bootEntry{key, b.Boot.Order})
	}
	if len(entries) > 0 {
		if len(os.OS.Boot) > 0 {
			err = errors.New("Edit this mixed boot order in Unraid.")
			return
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
		for _, b := range entries {
			order = append(order, b.key)
		}
		deviceMode = true
		return
	}
	choices = nil
	for _, group := range []string{"hd", "cdrom", "network", "fd"} {
		if classes[group] {
			choices = append(choices, group)
		}
	}
	for _, b := range os.OS.Boot {
		order = append(order, b.Dev)
	}
	if len(order) == 0 {
		order = []string{"hd"}
	}
	return
}
func bootFirstXML(raw string, key string) (string, error) {
	if e := nativeDiskLockPolicy(raw); e != nil {
		return "", e
	}
	choices, order, perDevice, e := bootConfig(raw)
	if e != nil {
		return "", e
	}
	allowed := false
	for _, v := range choices {
		allowed = allowed || v == key
	}
	if !allowed || len(order) > 0 && order[0] == key {
		return "", errors.New("Choose a different available boot device.")
	}
	wanted := []string{key}
	for _, v := range order {
		if v != key {
			wanted = append(wanted, v)
		}
	}
	if !perDevice {
		var boots strings.Builder
		for _, v := range wanted {
			switch v {
			case "hd", "cdrom", "network", "fd":
			default:
				return "", errors.New("Unknown firmware boot device.")
			}
			boots.WriteString("<boot dev='" + v + "'/>")
		}
		return editElements(raw, map[string]elementChange{"domain/os": func(fragment string, _ xml.StartElement) (string, error) {
			cleaned, e := editElements(fragment, map[string]elementChange{"os/boot": func(s string, n xml.StartElement) (string, error) {
				if len(n.Attr) != 1 {
					return "", errors.New("Edit this custom boot order in Unraid.")
				}
				return "", nil
			}})
			if e != nil {
				return "", e
			}
			end := strings.LastIndex(cleaned, "</os>")
			if end < 0 {
				return "", errors.New("Missing OS definition.")
			}
			return cleaned[:end] + boots.String() + cleaned[end:], nil
		}})
	}
	ranks := map[string]string{}
	for i, v := range wanted {
		ranks[v] = strconv.Itoa(i + 1)
	}
	patch := func(s string, n xml.StartElement) (string, error) {
		var dev networkDevice
		if e := xml.Unmarshal([]byte(s), &dev); e != nil {
			return "", e
		}
		k := dev.Target.Dev
		if n.Name.Local == "interface" {
			k = strings.ToLower(dev.MAC.Address)
		}
		rank, ok := ranks[k]
		if !ok {
			return s, nil
		}
		if len(dev.Boot) > 0 {
			return editElements(s, map[string]elementChange{n.Name.Local + "/boot": func(b string, _ xml.StartElement) (string, error) { return replaceDiskAttribute(b, "order", rank) }})
		}
		end := strings.LastIndex(s, "</"+n.Name.Local+">")
		if end < 0 {
			return "", errors.New("Missing boot device definition.")
		}
		return s[:end] + "<boot order='" + rank + "'/>" + s[end:], nil
	}
	return editElements(raw, map[string]elementChange{"domain/devices/disk": patch, "domain/devices/interface": patch})
}
