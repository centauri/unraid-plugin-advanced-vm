// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

var interfaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)
var daemonMajor = regexp.MustCompile(`(?m)^Running against daemon: ([0-9]+)\.`)
var canonicalMAC = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func validNewMAC(s string) bool {
	if !canonicalMAC.MatchString(s) {
		return false
	}
	mac, err := net.ParseMAC(s)
	return err == nil && len(mac) == 6 && mac[0]&1 == 0 && s != "00:00:00:00:00:00"
}
func (c *Client) Networks(ctx context.Context) (model.Networks, error) {
	if c.NetworkReader != nil {
		return c.NetworkReader(ctx)
	}
	result, err := networkAt(ctx, "/sys/class/net")
	if err != nil {
		return result, err
	}
	raw, err := os.ReadFile("/proc/net/vlan/config")
	if err == nil {
		addVLANs(&result, string(raw))
	}
	for i := range result.Interfaces {
		if !result.Interfaces[i].Filtering {
			continue
		}
		output, err := c.Call(ctx, "--readonly", "version", "--daemon")
		m := daemonMajor.FindSubmatch(output)
		if err == nil && m != nil {
			major, _ := strconv.Atoi(string(m[1]))
			_, bridgeErr := os.Stat("/usr/sbin/bridge")
			for j := range result.Interfaces {
				result.Interfaces[j].AccessVLAN = result.Interfaces[j].Filtering && major >= 11 && bridgeErr == nil
			}
		}
		break
	}
	return result, nil
}
func networkAt(ctx context.Context, root string) (model.Networks, error) {
	result := model.Networks{Interfaces: []model.NetworkInterface{}}
	entries, err := os.ReadDir(root)
	if err != nil {
		return result, errors.New("host network inventory unavailable")
	}
	if len(entries) > 1024 {
		return result, errors.New("host network inventory exceeds limit")
	}
	read := func(path string) (string, error) {
		f, e := os.Open(path)
		if e != nil {
			return "", e
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, 257))
		if e != nil || len(b) > 256 {
			return "", errors.New("network attribute unavailable")
		}
		return strings.TrimSpace(string(b)), nil
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		name := entry.Name()
		if !interfaceName.MatchString(name) {
			return result, errors.New("unsupported host interface name")
		}
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		if err != nil {
			return result, errors.New("host network entry unavailable")
		}
		// sysfs also exposes control files such as bonding_masters. They are not interfaces.
		if !info.IsDir() {
			continue
		}
		address, err := read(filepath.Join(path, "address"))
		if err != nil {
			return result, errors.New("host network address unavailable")
		}
		raw, err := read(filepath.Join(path, "ifindex"))
		if err != nil {
			return result, errors.New("host network identity unavailable")
		}
		index, err := strconv.Atoi(raw)
		if err != nil || index <= 0 {
			return result, errors.New("host network identity invalid")
		}
		info, err = os.Stat(filepath.Join(path, "bridge"))
		bridge := err == nil && info.IsDir()
		if err != nil && !os.IsNotExist(err) {
			return result, errors.New("bridge identity unavailable")
		}
		_, bondErr := os.Stat(filepath.Join(path, "bonding"))
		_, deviceErr := os.Stat(filepath.Join(path, "device"))
		_, masterErr := os.Stat(filepath.Join(path, "master"))
		direct := !bridge && os.IsNotExist(masterErr) && (bondErr == nil || deviceErr == nil)
		dev := model.NetworkInterface{Name: name, MAC: strings.ToLower(address), Index: index, Bridge: bridge, Direct: direct, HasMaster: !os.IsNotExist(masterErr)}
		dev.Bond = bondErr == nil
		if info, err := os.Stat(filepath.Join(path, "macvtap")); err == nil {
			dev.Macvtap = info.IsDir()
		}
		if raw, e := read(filepath.Join(path, "iflink")); e == nil {
			dev.LinkIndex, _ = strconv.Atoi(raw)
		}
		if masterErr == nil {
			_, tapErr := os.Stat(filepath.Join(path, "tun_flags"))
			dev.Tap = tapErr == nil
			if master, e := os.Readlink(filepath.Join(path, "master")); e == nil {
				dev.Master = filepath.Base(master)
			}
		}
		if bridge {
			value, err := read(filepath.Join(path, "bridge", "vlan_filtering"))
			if err == nil && value == "1" {
				dev.Filtering = true
				pvid, err := read(filepath.Join(path, "bridge", "default_pvid"))
				dev.DefaultPVID = -1
				if err == nil {
					if v, e := strconv.Atoi(pvid); e == nil && v >= 0 && v <= 4094 {
						dev.DefaultPVID = v
					}
				}
			}
		}
		result.Interfaces = append(result.Interfaces, dev)
	}
	return result, nil
}

func addVLANs(n *model.Networks, config string) {
	byName := map[string]*model.NetworkInterface{}
	for i := range n.Interfaces {
		byName[n.Interfaces[i].Name] = &n.Interfaces[i]
	}
	for _, line := range strings.Split(config, "\n") {
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			continue
		}
		dev := byName[strings.TrimSpace(parts[0])]
		parent := strings.TrimSpace(parts[2])
		tag, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if dev == nil || dev.Bridge || byName[parent] == nil || err != nil || tag < 1 || tag > 4094 {
			continue
		}
		dev.VLAN, dev.Parent, dev.Direct = tag, parent, !dev.HasMaster
	}
}
