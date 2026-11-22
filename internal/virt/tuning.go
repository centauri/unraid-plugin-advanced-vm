// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unraid-advanced-vm/internal/model"
)

// ReadScope uses only fixed read operations. Missing values remain errors;
// absent output must never be interpreted as a zero/unlimited setting.
func (c *Client) ReadScope(ctx context.Context, ch model.Change, scope string) (model.ScopeValue, error) {
	var zero model.ScopeValue
	if !ValidUUID(ch.VMID) || (scope != "live" && scope != "config") {
		return zero, errors.New("invalid tuning identity or scope")
	}
	// These commands have no explicit --live read option. Do not mistake saved
	// fallback output for live state if QEMU stops or restarts during the read.
	implicitLive := scope == "live" && (ch.Kind == "nic.link" || ch.Kind == "memory.balloon" || ch.Kind == "disk.grow")
	var before string
	var err error
	if implicitLive {
		before, err = c.liveID(ctx, ch.VMID)
		if err != nil {
			return zero, err
		}
	}
	out, err := c.readScope(ctx, ch, scope)
	if err != nil {
		return zero, err
	}
	if implicitLive {
		after, err := c.liveID(ctx, ch.VMID)
		if err != nil {
			return zero, err
		}
		if before != after {
			return zero, errors.New("running VM instance changed during read")
		}
	}
	return out, nil
}
func (c *Client) readScope(ctx context.Context, ch model.Change, scope string) (model.ScopeValue, error) {
	if opticalChange(ch) {
		d, _, err := c.deviceDefinition(ctx, ch.VMID, scope)
		if err != nil {
			return model.ScopeValue{}, err
		}
		return mediaValue(d, ch)
	}
	var out model.ScopeValue
	if !ValidUUID(ch.VMID) || (scope != "live" && scope != "config") {
		return out, errors.New("invalid tuning identity or scope")
	}
	flag := "--" + scope
	read := func(args ...string) ([]byte, error) { return c.Call(ctx, append([]string{"--readonly"}, args...)...) }
	var raw []byte
	var err error
	switch ch.Kind {
	case "disk.attach", "disk.detach":
		return c.readDiskScope(ctx, ch, scope)
	case "nic.attach", "nic.detach":
		return c.readNetworkScope(ctx, ch, scope)
	case "cpu.pin":
		raw, err = read("vcpupin", ch.VMID, ch.Target, flag)
	case "cpu.emulatorpin":
		raw, err = read("emulatorpin", ch.VMID, flag)
	case "cpu.iothreadpin":
		raw, err = read("iothreadinfo", ch.VMID, flag)
	case "cpu.quota", "cpu.shares":
		raw, err = read("schedinfo", ch.VMID, flag)
	case "disk.throttle":
		raw, err = read("blkdeviotune", ch.VMID, ch.Target, flag)
	case "nic.bandwidth":
		raw, err = read("domiftune", ch.VMID, ch.Target, flag)
	case "nic.link":
		args := []string{"domif-getlink", ch.VMID, ch.Target}
		if scope == "config" {
			args = append(args, "--config")
		}
		raw, err = read(args...)
	case "disk.grow":
		if scope != "live" {
			return out, errors.New("disk capacity has no temporary application scope")
		}
		raw, err = read("domblkinfo", ch.VMID, ch.Target)
	case "memory.reporting":
		if scope != "live" {
			return out, errors.New("Memory reporting requires live scope.")
		}
		instance, err := c.liveID(ctx, ch.VMID)
		if err != nil {
			return out, err
		}
		raw, err := read("dumpxml", instance)
		if err != nil {
			return out, err
		}
		x, d, err := parseDefinition(string(raw), true)
		if err != nil {
			return out, err
		}
		if !strings.EqualFold(x.UUID, ch.VMID) {
			return out, errors.New("VM identity changed")
		}
		if !supportsMemoryReporting(d) {
			return out, errors.New("The active VM has no virtio memory balloon.")
		}
		out.Value, out.Extra = strconv.FormatUint(uint64(d.MemoryStatsPeriod), 10), instance
		return out, nil
	case "memory.balloon":
		args := []string{"dumpxml", ch.VMID}
		if scope == "config" {
			args = append(args, "--inactive")
		}
		raw, err = read(args...)
		if err != nil {
			return out, err
		}
		x, d, e := Parse(string(raw))
		if e != nil {
			return out, e
		}
		if !strings.EqualFold(x.UUID, ch.VMID) {
			return out, errors.New("VM identity changed")
		}
		out.Value = strconv.FormatInt(d.MemoryKiB, 10)
		if scope == "live" {
			raw, e = read("dommemstat", ch.VMID)
			if e != nil {
				return out, e
			}
			count := 0
			for _, line := range strings.Split(string(raw), "\n") {
				f := strings.Fields(line)
				if len(f) == 2 && f[0] == "actual" {
					out.Observed, err = number(f[1], 0)
					if err != nil {
						return out, err
					}
					count++
				}
			}
			if count != 1 {
				return out, errors.New("observed balloon memory unavailable")
			}
		}
		return out, nil
	default:
		return out, errors.New("tuning read is unavailable")
	}
	if err != nil {
		return out, err
	}
	switch ch.Kind {
	case "cpu.pin", "cpu.emulatorpin", "cpu.iothreadpin":
		if ch.Kind == "cpu.emulatorpin" && len(strings.Fields(string(raw))) == 1 {
			out.Value, err = canonicalCPUSet(strings.TrimSpace(string(raw)))
			return out, err
		}
		target := ch.Target
		if ch.Kind == "cpu.emulatorpin" {
			target = "*:"
		}
		count := 0
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && f[0] == target {
				out.Value, err = canonicalCPUSet(f[1])
				if err != nil {
					return out, err
				}
				count++
			}
		}
		if count != 1 {
			return out, errors.New("CPU pinning value unavailable or ambiguous")
		}
	case "nic.link":
		f := strings.Fields(string(raw))
		if len(f) != 2 || !strings.EqualFold(f[0], ch.Target) || (f[1] != "up" && f[1] != "down") {
			return out, errors.New("network link value unavailable")
		}
		out.Value = f[1]
	default:
		values := map[string]string{}
		for _, line := range strings.Split(string(raw), "\n") {
			p := strings.SplitN(line, ":", 2)
			if len(p) != 2 {
				continue
			}
			key := strings.TrimSpace(p[0])
			if _, exists := values[key]; exists {
				return out, errors.New("ambiguous tuning output")
			}
			values[key] = strings.TrimSpace(p[1])
		}
		if ch.Kind == "nic.bandwidth" {
			for _, key := range []string{"peak", "burst"} {
				value, err := number(values[ch.Extra+"."+key], 0)
				if err != nil || value != "0" {
					return out, errors.New("existing peak or burst bandwidth cannot be changed by the simple limit editor")
				}
			}
			if ch.Extra == "inbound" {
				value, err := number(values["inbound.floor"], 0)
				if err != nil || value != "0" {
					return out, errors.New("inbound floor bandwidth requires a separate workflow")
				}
			}
		}
		if ch.Kind == "disk.throttle" {
			if values["group_name"] != "" {
				return out, errors.New("shared throttle groups require a group-aware editing workflow")
			}
			for key, value := range values {
				if key == "group_name" || key == "total_bytes_sec" || key == "total_iops_sec" {
					continue
				}
				n, err := number(value, 0)
				if err != nil || n != "0" {
					return out, errors.New("advanced disk limits require a separate editing workflow")
				}
			}
		}
		key := ""
		min := int64(0)
		switch ch.Kind {
		case "cpu.shares":
			key = "cpu_shares"
		case "cpu.quota":
			key = "vcpu_quota"
			min = -1
			out.Extra, err = number(values["vcpu_period"], 0)
		case "disk.throttle":
			key = ch.Extra
		case "nic.bandwidth":
			key = ch.Extra + ".average"
		case "disk.grow":
			key = "Capacity"
		}
		if err != nil {
			return out, err
		}
		out.Value, err = number(values[key], min)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
func number(s string, min int64) (string, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < min {
		return "", errors.New("numeric tuning value unavailable")
	}
	return strconv.FormatInt(v, 10), nil
}
func canonicalCPUSet(s string) (string, error) {
	if !cpuSet.MatchString(s) || len(s) > 65536 {
		return "", errors.New("CPU set unavailable")
	}
	values := map[int]bool{}
	for _, part := range strings.Split(s, ",") {
		r := strings.Split(part, "-")
		lo, err := strconv.Atoi(r[0])
		if err != nil || lo > 65535 {
			return "", errors.New("invalid CPU set")
		}
		hi := lo
		if len(r) == 2 {
			hi, err = strconv.Atoi(r[1])
			if err != nil || hi < lo || hi > 65535 {
				return "", errors.New("invalid CPU set")
			}
		}
		for n := lo; n <= hi; n++ {
			values[n] = true
		}
	}
	ids := make([]int, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	ranges := []string{}
	for i := 0; i < len(ids); i++ {
		lo, hi := ids[i], ids[i]
		for i+1 < len(ids) && ids[i+1] == hi+1 {
			i++
			hi = ids[i]
		}
		value := strconv.Itoa(lo)
		if hi != lo {
			value += "-" + strconv.Itoa(hi)
		}
		ranges = append(ranges, value)
	}
	return strings.Join(ranges, ","), nil
}
func validateDefinition(d model.Definition, ch model.Change) error {
	if opticalChange(ch) {
		drive, err := medium(d, ch.Target)
		if err != nil {
			return err
		}
		if ch.Extra != "" || ch.Kind == "media.eject" && (ch.Value != "" || drive.Source == "") {
			return errors.New("invalid media change or drive is empty")
		}
		return nil
	}
	if diskDeviceChange(ch) {
		return validateDiskDevice(d, ch)
	}
	if networkChange(ch) {
		return validateNetworkChange(d, ch)
	}
	switch ch.Kind {
	case "cpu.pin":
		_, err := integer(ch.Target, 0, int64(d.VCPUs-1))
		return err
	case "cpu.iothreadpin":
		for _, id := range d.IOThreads {
			if strconv.Itoa(id) == ch.Target {
				return nil
			}
		}
		return errors.New("I/O thread is absent from the selected definition")
	case "memory.reporting":
		if !supportsMemoryReporting(d) || ch.Mode != "live" || (ch.Value != "10" && ch.Value != "0") || ch.Target != "" || ch.Extra != "" {
			return errors.New("Unsupported memory reporting change.")
		}
		return nil
	case "memory.balloon":
		if !d.Balloon {
			return errors.New("balloon device is absent from the selected definition")
		}
		_, err := integer(ch.Value, 128*1024, d.MaxMemoryKiB)
		return err
	case "nic.link", "nic.bandwidth":
		n, err := findNIC(d, ch.Target)
		if err != nil {
			return err
		}
		if ch.Kind == "nic.bandwidth" {
			if n.Type != "bridge" {
				return errors.New("bandwidth controls currently require a bridge interface")
			}
			bw := n.Inbound
			if ch.Extra == "outbound" {
				bw = n.Outbound
			}
			if bw != nil && (bw.Peak != 0 || bw.Burst != 0 || bw.Floor != 0) {
				return errors.New("existing peak, burst or floor bandwidth requires an advanced editing workflow")
			}
		}
	case "disk.throttle":
		d, err := findDisk(d, ch.Target)
		if err != nil {
			return err
		}
		if d.ReadOnly {
			return errors.New("read-only or shared disk")
		}
		if d.IOGroup != "" {
			return errors.New("shared throttle groups require a group-aware editing workflow")
		}
		for key, value := range d.IOLimits {
			if value != 0 && key != "total_bytes_sec" && key != "total_iops_sec" {
				return fmt.Errorf("advanced disk limit %s requires a separate editing workflow", key)
			}
		}
	}
	return nil
}
