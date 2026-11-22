// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

var cpuSet = regexp.MustCompile(`^[0-9]+(?:-[0-9]+)?(?:,[0-9]+(?:-[0-9]+)?)*$`)

func integer(s string, min, max int64) (int64, error) {
	v, e := strconv.ParseInt(s, 10, 64)
	if e != nil || v < min || v > max || strconv.FormatInt(v, 10) != s {
		return 0, errors.New("value outside allowed range")
	}
	return v, nil
}
func findDisk(v model.Definition, t string) (model.Disk, error) {
	for _, d := range v.Disks {
		if d.Target == t {
			return d, nil
		}
	}
	return model.Disk{}, errors.New("disk target not found")
}
func findNIC(v model.Definition, t string) (model.NIC, error) {
	for _, d := range v.NICs {
		if d.MAC == t {
			return d, nil
		}
	}
	return model.NIC{}, errors.New("network interface not found")
}
func (c *Client) Preview(ctx context.Context, ch model.Change) (model.Plan, error) {
	p := model.Plan{ID: model.ID(), Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute), Before: map[string]string{}}
	v, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	cap, ok := v.Capabilities[ch.Kind]
	if !ok || !cap.Available {
		return p, errors.New("operation is unavailable for this VM")
	}
	validMode := false
	for _, m := range cap.Modes {
		validMode = validMode || m == ch.Mode
	}
	if !validMode {
		return p, errors.New("unsupported application mode")
	}
	valueLimit := 256
	if diskDeviceChange(ch) || opticalChange(ch) {
		valueLimit = 4096
	}
	if !networkChange(ch) && (ch.NetworkType != "" || ch.AccessVLAN != 0) {
		return p, errors.New("network destination fields require a network device operation")
	}
	if len(ch.Value) > valueLimit || len(ch.Target) > 128 || len(ch.Extra) > 128 || len(ch.Format) > 16 || (!diskDeviceChange(ch) && ch.Format != "") {
		return p, errors.New("operation parameters exceed limit")
	}
	if offlineGrowth(ch) {
		return c.reviewOfflineGrowth(ctx, v, p)
	}
	d := v.Saved
	if ch.Mode != "config" {
		if v.Active == nil || v.State != "running" {
			return p, errors.New("VM must be running")
		}
		d = *v.Active
	}
	if err := validateDefinition(d, ch); err != nil {
		return p, err
	}
	if ch.Mode == "both" {
		if err := validateDefinition(v.Saved, ch); err != nil {
			return p, fmtScope(err, "saved")
		}
		if strings.HasPrefix(ch.Kind, "disk.") && ch.Kind != "disk.attach" {
			active, err := findDisk(d, ch.Target)
			if err != nil {
				return p, err
			}
			saved, err := findDisk(v.Saved, ch.Target)
			if err != nil {
				return p, err
			}
			if active.Source != saved.Source || active.Format != saved.Format {
				return p, errors.New("active and saved disk targets refer to different storage")
			}
		}
	}
	p.Revision = v.RevisionFor(ch)
	p.Resources = []string{"vm:" + v.UUID}
	p.Summary = ch.Kind
	switch ch.Kind {
	case "media.mount", "media.eject":
		if ch.Mode == "both" {
			a, _ := medium(d, ch.Target)
			s, _ := medium(v.Saved, ch.Target)
			if a.Identity != s.Identity {
				return p, errors.New("active and saved optical drive identities differ")
			}
		}
		if ch.Kind == "media.mount" {
			identity, err := mediaIdentity(ch.Value)
			if err != nil {
				return p, err
			}
			p.Before["mediaIdentity"], p.Before["mediaCTime"] = identity.Identity, identity.CTime
			p.Resources = append(p.Resources, "disk:"+ch.Value)
		}
		if ch.Mode != "config" {
			instance, err := c.liveID(ctx, ch.VMID)
			if err != nil {
				return p, err
			}
			p.Before["liveInstance"] = instance
		}
	case "disk.attach", "disk.detach":
		identity, err := c.probeDisk(ctx, ch, true)
		if err != nil {
			return p, err
		}
		p.Before["fileIdentity"] = identity
		if ch.Mode != "live" {
			if err := c.NoManagedSave(ctx, ch.VMID); err != nil {
				return p, err
			}
		}
		if ch.Mode != "config" {
			p.Before["hostBoot"], err = c.hostBootID()
			if err != nil {
				return p, err
			}
			p.Before["liveInstance"], err = c.liveID(ctx, ch.VMID)
			if err != nil {
				return p, err
			}
		}
		p.Resources = append(p.Resources, "disk:"+ch.Value, "file:"+strings.SplitN(identity, "/", 2)[0])
	case "nic.attach", "nic.detach":
		p.Resources = append(p.Resources, "mac:"+ch.Target)
		if ch.Kind == "nic.attach" {
			if e = c.uniqueMAC(ctx, ch); e != nil {
				return p, e
			}
		}
		if ch.Mode != "config" {
			p.Before["liveInstance"], e = c.liveID(ctx, ch.VMID)
			if e != nil {
				return p, e
			}
			if ch.Kind == "nic.detach" {
				p.Before["hostBoot"], e = c.hostBootID()
				if e != nil {
					return p, e
				}
			}
		}
		if ch.Mode != "live" {
			if e = c.NoManagedSave(ctx, ch.VMID); e != nil {
				return p, e
			}
		}
		if ch.Kind == "nic.detach" && ch.Mode == "both" {
			live, _ := findNIC(d, ch.Target)
			saved, _ := findNIC(v.Saved, ch.Target)
			if !sameRemoval(live, saved) {
				return p, errors.New("Removal requires the same adapter and network in both configurations.")
			}
		}
	case "memory.reporting":
		if (d.MemoryStatsPeriod > 0) == (ch.Value != "0") {
			return p, errors.New("Memory reporting is already in the requested state.")
		}
		p.Before["hostBoot"], e = c.hostBootID()
		if e != nil {
			return p, e
		}
		p.Before["liveInstance"], e = c.liveID(ctx, ch.VMID)
		if e != nil {
			return p, e
		}
	case "disk.grow":
		disk, e := findDisk(d, ch.Target)
		if e != nil {
			return p, e
		}
		size, e := integer(ch.Value, 1, 1<<60)
		if e != nil {
			return p, e
		}
		names, e := c.diskSnapshotBlockers(ctx, v, disk)
		if e != nil {
			return p, e
		}
		if len(names) != 0 {
			return p, errors.New("disk growth is blocked by snapshots: " + strings.Join(names, ", "))
		}
		old, e := c.liveGrowthCapacity(ctx, v.UUID, disk)
		if e != nil {
			return p, e
		}
		if size <= old {
			return p, errors.New("disk growth must increase capacity; shrinking is forbidden")
		}
		p.Before["capacity"] = strconv.FormatInt(old, 10)
		p.Before["source"] = disk.Source
		p.Resources = append(p.Resources, "disk:"+disk.Source)
	case "cpu.pin", "cpu.emulatorpin", "cpu.iothreadpin":
		switch ch.Kind {
		case "cpu.pin":
			if _, e = integer(ch.Target, 0, int64(d.VCPUs-1)); e != nil {
				return p, e
			}
		case "cpu.emulatorpin":
			if ch.Target != "" {
				return p, errors.New("emulator pinning has no target index")
			}
		case "cpu.iothreadpin":
			found := false
			for _, id := range d.IOThreads {
				found = found || strconv.Itoa(id) == ch.Target
			}
			if !found {
				return p, errors.New("I/O thread does not exist in the selected configuration")
			}
		}
		if !cpuSet.MatchString(ch.Value) {
			return p, errors.New("invalid CPU set")
		}
		b, e := c.Call(ctx, "nodecpumap")
		if e != nil {
			return p, e
		}
		max := int64(-1)
		online := ""
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "CPU map:") {
				online = strings.TrimSpace(strings.TrimPrefix(line, "CPU map:"))
			}
			if strings.HasPrefix(line, "CPUs present:") {
				n, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "CPUs present:")), 10, 64)
				max = n - 1
			}
		}
		if max < 0 || max > 65535 || len(online) != int(max+1) {
			return p, errors.New("host CPU inventory unavailable")
		}
		for _, part := range strings.Split(ch.Value, ",") {
			rng := strings.Split(part, "-")
			lo, e := integer(rng[0], 0, max)
			if e != nil {
				return p, e
			}
			hi := lo
			if len(rng) == 2 {
				hi, e = integer(rng[1], lo, max)
				if e != nil {
					return p, e
				}
			}
			for i := lo; i <= hi; i++ {
				if online[i] != 'y' {
					return p, errors.New("CPU set includes an offline host CPU")
				}
			}
		}
	case "cpu.shares":
		if ch.Target != "" || ch.Extra != "" {
			return p, errors.New("unexpected CPU weight parameters")
		}
		if _, e = integer(ch.Value, 2, 10000); e != nil {
			return p, e
		}
	case "cpu.quota":
		if _, e = integer(ch.Value, 1000, 1000000000); e != nil && ch.Value != "-1" {
			return p, e
		}
		if _, e = integer(ch.Extra, 1000, 1000000); e != nil {
			return p, e
		}
	case "nic.link":
		if _, e = findNIC(d, ch.Target); e != nil {
			return p, e
		}
		if ch.Value != "up" && ch.Value != "down" {
			return p, errors.New("link state must be up or down")
		}
	case "nic.bandwidth":
		n, e := findNIC(d, ch.Target)
		if e != nil {
			return p, e
		}
		if n.Type != "bridge" {
			return p, errors.New("bandwidth controls currently require a bridge interface")
		}
		if _, e = integer(ch.Value, 0, 1<<40); e != nil {
			return p, e
		}
		if ch.Extra != "inbound" && ch.Extra != "outbound" {
			return p, errors.New("select inbound or outbound bandwidth")
		}
	case "disk.throttle":
		disk, e := findDisk(d, ch.Target)
		if e != nil {
			return p, e
		}
		p.Before["source"] = disk.Source
		if disk.ReadOnly {
			return p, errors.New("read-only or shared disk")
		}
		if _, e = integer(ch.Value, 0, 1<<50); e != nil {
			return p, e
		}
		if ch.Extra != "total_bytes_sec" && ch.Extra != "total_iops_sec" {
			return p, errors.New("unsupported disk limit")
		}
	case "memory.balloon":
		if !d.Balloon {
			return p, errors.New("balloon device missing")
		}
		if _, e = integer(ch.Value, 128*1024, d.MaxMemoryKiB); e != nil {
			return p, e
		}
	default:
		return p, errors.New("unsupported operation")
	}
	p.BeforeScopes = map[string]model.ScopeValue{}
	scopes := []string{ch.Mode}
	if ch.Mode == "both" {
		scopes = []string{"live", "config"}
	}
	for _, scope := range scopes {
		before, err := c.ReadScope(ctx, ch, scope)
		if err != nil {
			return p, fmtScope(err, scope)
		}
		p.BeforeScopes[scope] = before
	}
	after, err := c.VM(ctx, ch.VMID)
	if err != nil {
		return p, err
	}
	if after.RevisionFor(ch) != p.Revision {
		return p, errors.New("VM changed while the operation was being reviewed")
	}
	return p, nil
}
func fmtScope(err error, scope string) error {
	return errors.New(scope + " configuration: " + err.Error())
}
func (c *Client) Apply(ctx context.Context, ch model.Change, scope string) error {
	if diskDeviceChange(ch) {
		return errors.New("disk device operations require their durable plan")
	}
	if networkChange(ch) {
		return c.applyNetworkDevice(ctx, ch, scope, nil)
	}
	flag := "--" + scope
	var a []string
	switch ch.Kind {
	case "disk.grow":
		if scope != "live" || offlineGrowth(ch) {
			return errors.New("offline growth requires its durable plan")
		}
		a = []string{"blockresize", ch.VMID, ch.Target, ch.Value + "B", "--extend"}
	case "cpu.emulatorpin":
		a = []string{"emulatorpin", ch.VMID, ch.Value, flag}
	case "cpu.iothreadpin":
		a = []string{"iothreadpin", ch.VMID, ch.Target, ch.Value, flag}
	case "cpu.pin":
		a = []string{"vcpupin", ch.VMID, ch.Target, ch.Value, flag}
	case "cpu.shares":
		a = []string{"schedinfo", ch.VMID, "--set", "cpu_shares=" + ch.Value, flag}
	case "cpu.quota":
		a = []string{"schedinfo", ch.VMID, "--set", "vcpu_quota=" + ch.Value, "--set", "vcpu_period=" + ch.Extra, flag}
	case "nic.link":
		if scope == "live" {
			return c.applyLiveLink(ctx, ch)
		}
		if scope != "config" {
			return errors.New("invalid network link scope")
		}
		a = []string{"domif-setlink", ch.VMID, ch.Target, ch.Value, "--config"}
	case "nic.bandwidth":
		a = []string{"domiftune", ch.VMID, ch.Target, "--" + ch.Extra, ch.Value, flag}
	case "disk.throttle":
		a = []string{"blkdeviotune", ch.VMID, ch.Target, "--" + strings.ReplaceAll(ch.Extra, "_", "-"), ch.Value, flag}
	case "memory.balloon":
		a = []string{"setmem", ch.VMID, ch.Value + "KiB", flag}
	default:
		return errors.New("operation has no executor")
	}
	_, e := c.Call(ctx, a...)
	return e
}
func (c *Client) Verify(ctx context.Context, ch model.Change, scope string) (bool, error) {
	if diskDeviceChange(ch) {
		return false, errors.New("disk device verification requires its durable plan")
	}
	if networkChange(ch) {
		return c.verifyNetworkDevice(ctx, ch, scope)
	}
	actual, err := c.ReadScope(ctx, ch, scope)
	if err != nil {
		return false, err
	}
	if strings.HasSuffix(ch.Kind, "pin") {
		return sameCPUSet(actual.Value, ch.Value), nil
	}
	if ch.Kind == "nic.link" {
		return actual.Value == ch.Value, nil
	}
	want, err := number(ch.Value, -1)
	if err != nil {
		return false, err
	}
	if ch.Kind == "memory.balloon" && scope == "live" {
		return actual.Observed == want, nil
	}
	if ch.Kind == "cpu.quota" {
		period, err := number(ch.Extra, 0)
		return actual.Value == want && actual.Extra == period, err
	}
	return actual.Value == want, nil
}
func sameCPUSet(a, b string) bool {
	x, e := canonicalCPUSet(a)
	if e != nil {
		return false
	}
	y, e := canonicalCPUSet(b)
	return e == nil && x == y
}
