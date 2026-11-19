// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

func ResourceAction(kind string) bool {
	return runtimeHardwareAction(kind) || usbAction(kind) || StorageEdit(kind) || storageAddition(kind) || kind == "nic.reconnect" || kind == "nic.bridge" || savedHardwareAction(kind) || kind == "resource.prepare" || kind == "cpu.hotplug" || kind == "memory.hotplug"
}

type guestUnits struct {
	online     []int
	visibleKiB int64
	block      int64
}

func (c *Client) guestUnits(ctx context.Context, id, kind string) (guestUnits, error) {
	var g guestUnits
	query := func(name string, out any) error {
		raw, e := c.Call(ctx, "qemu-agent-command", id, `{"execute":"`+name+`"}`, "--timeout", "3")
		if e != nil {
			return errors.New("the running guest agent must support " + name)
		}
		var res struct {
			Return json.RawMessage `json:"return"`
		}
		if json.Unmarshal(raw, &res) != nil || len(res.Return) == 0 || json.Unmarshal(res.Return, out) != nil {
			return errors.New("unsupported guest-agent response for " + name)
		}
		return nil
	}
	command := "guest-get-vcpus"
	if kind == "memory.hotplug" {
		var info struct {
			Size int64 `json:"size"`
		}
		if e := query("guest-get-memory-block-info", &info); e != nil {
			g.visibleKiB, e = c.windowsVisibleKiB(ctx, id)
			return g, e
		}
		if info.Size < 1<<20 || info.Size > 1<<34 || info.Size&(info.Size-1) != 0 {
			return g, errors.New("unknown guest memory block size")
		}
		g.block = info.Size
		command = "guest-get-memory-blocks"
	}
	var rows []struct {
		CPU    *int  `json:"logical-id"`
		Memory *int  `json:"phys-index"`
		Online *bool `json:"online"`
	}
	if e := query(command, &rows); e != nil {
		return g, e
	}
	seen := map[int]bool{}
	for _, r := range rows {
		n := r.CPU
		if kind == "memory.hotplug" {
			n = r.Memory
		}
		if n == nil || *n < 0 || seen[*n] || r.Online == nil {
			return g, errors.New("incomplete or ambiguous guest inventory")
		}
		seen[*n] = true
		if *r.Online {
			g.online = append(g.online, *n)
		}
	}
	if len(g.online) == 0 {
		return g, errors.New("no online resources reported by guest")
	}
	slices.Sort(g.online)
	return g, nil
}

// RequireHostMemory checks the requested guest capacity against available RAM and a host reserve.
func RequireHostMemory(mib int64) error {
	b, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return e
	}
	for _, line := range strings.Split(string(b), "\n") {
		var kb int64
		if _, e := fmt.Sscanf(line, "MemAvailable: %d kB", &kb); e == nil && kb >= (mib+256)*1024 {
			return nil
		}
	}
	return errors.New("insufficient available host RAM including the 256 MiB reserve")
}
func resourceModes(cap model.Capability, mode string) bool {
	return cap.Available && slices.Contains(cap.Modes, mode)
}
func parsePreparation(ch model.Change) (int, int64, error) {
	maxCPU, e := integer(ch.Value, 1, 256)
	if e != nil {
		return 0, 0, e
	}
	limit, e := integer(ch.Extra, 0, 1<<20)
	return int(maxCPU), limit, e
}
func (c *Client) ReviewResource(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if runtimeHardwareAction(ch.Kind) {
		return c.reviewRuntimeHardware(ctx, ch, id)
	}
	if usbAction(ch.Kind) {
		return c.reviewUSB(ctx, ch, id)
	}
	if StorageEdit(ch.Kind) {
		return c.reviewStorageEdit(ctx, ch, id)
	}
	if storageAddition(ch.Kind) {
		return c.reviewStorageAddition(ctx, ch, id)
	}
	if ch.Kind == "nic.reconnect" {
		return c.reviewReconnect(ctx, ch, id)
	}
	if ch.Kind == "nic.bridge" {
		return c.reviewBridge(ctx, ch, id)
	}
	if savedHardwareAction(ch.Kind) {
		return c.reviewSavedHardware(ctx, ch, id)
	}
	if !ResourceAction(ch.Kind) || ch.Target != "" || ch.Format != "" {
		return p, errors.New("invalid hotplug request")
	}
	vm, e := c.VM(ctx, ch.VMID)
	if e != nil {
		return p, e
	}
	cap := vm.Capabilities[ch.Kind]
	if !resourceModes(cap, ch.Mode) {
		return p, fmt.Errorf("operation unavailable: %s", cap.Reason)
	}
	b := map[string]string{"vm": vm.Name, "vmRevision": vm.Revision, "savedRevision": model.Revision(vm.SavedXML)}
	if ch.Kind == "resource.prepare" {
		if e = c.NoManagedSave(ctx, vm.UUID); e != nil {
			return p, e
		}
		n, m, e := parsePreparation(ch)
		if e != nil {
			return p, e
		}
		xml, e := prepareResourceXML(vm.SavedXML, vm.Saved, n, m)
		if e != nil {
			return p, e
		}
		b["definition"] = model.Revision(xml)
		b["change"] = fmt.Sprintf("Maximum vCPUs %d → %d. Memory ceiling %d → %d MiB.", vm.Saved.MaxVCPUs, n, vm.Saved.Hotplug.LimitKiB/1024, max(m, vm.Saved.Hotplug.LimitKiB/1024))
	} else {
		if ch.Extra != "" {
			return p, errors.New("unexpected resource options")
		}
		g, e := c.guestUnits(ctx, vm.UUID, ch.Kind)
		if e != nil {
			return p, e
		}
		live := *vm.Active
		saved := vm.Saved
		value, e := integer(ch.Value, 1, 1<<20)
		if e != nil {
			return p, e
		}
		b["instance"], e = c.liveID(ctx, vm.UUID)
		if e != nil {
			return p, e
		}
		b["online"] = fmt.Sprint(len(g.online))
		b["guestSet"] = model.Revision(fmt.Sprint(g.online))
		b["block"] = fmt.Sprint(g.block)
		if g.visibleKiB > 0 {
			b["visibleKiB"] = fmt.Sprint(g.visibleKiB)
		}
		if ch.Kind == "cpu.hotplug" {
			if value <= int64(live.VCPUs) || value > int64(live.MaxVCPUs) || len(g.online) != live.VCPUs || ch.Mode == "both" && (saved.VCPUs != live.VCPUs || int64(saved.MaxVCPUs) < value) {
				return p, errors.New("select a larger count within prepared capacity and bring existing guest CPUs online")
			}
			b["change"] = fmt.Sprintf("%d → %d vCPUs", live.VCPUs, value)
			b["expected"] = ch.Value
			b["cpuAdvisory"] = c.windowsCPUAdvisory(ctx, vm.UUID, live)
		} else {
			delta := value * 1024
			if value%128 != 0 || (g.block > 0 && value*(1<<20)%g.block != 0) || delta > live.Hotplug.LimitKiB-live.MaxMemoryKiB || ch.Mode == "both" && (saved.MaxMemoryKiB != live.MaxMemoryKiB || delta > saved.Hotplug.LimitKiB-saved.MaxMemoryKiB) {
				return p, errors.New("DIMM size must fit the reserved ceiling and align to 128 MiB and guest block size")
			}
			if e := RequireHostMemory(value); e != nil {
				return p, e
			}
			b["expected"] = fmt.Sprint(live.MaxMemoryKiB + delta)
			b["alias"] = "ua-avm-" + id
			b["change"] = fmt.Sprintf("%d → %d MiB (+%d MiB DIMM)", live.MaxMemoryKiB/1024, (live.MaxMemoryKiB+delta)/1024, value)
		}
	}
	p = model.Plan{ID: id, Change: ch, Before: b, Resources: []string{"vm:" + vm.UUID}, Summary: b["change"], Revision: model.Revision(vm.Revision, b["instance"], b["guestSet"], b["block"], b["visibleKiB"], b["cpuAdvisory"], b["definition"], ch.Mode, ch.Value, ch.Extra), Expires: time.Now().UTC().Add(2 * time.Minute)}
	return p, nil
}
func (c *Client) defineReviewed(ctx context.Context, id, prior, raw string, stopped bool) error {
	vm, e := c.VM(ctx, id)
	if e != nil {
		return e
	}
	if model.Revision(vm.SavedXML) != prior || stopped && vm.State != "shut off" {
		return errors.New("persistent definition changed")
	}
	return c.typedInput(ctx, raw, "define", "/dev/stdin", "--validate")
}
func (c *Client) typedInput(ctx context.Context, raw string, args ...string) error {
	r, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("typed XML input unavailable")
	}
	_, e := r.RunInput(ctx, "virsh", []byte(raw), append([]string{"--connect", "qemu:///system", "--quiet"}, args...)...)
	return e
}
func resourceApplied(raw string, d model.Definition, p model.Plan) bool {
	if savedHardwareAction(p.Change.Kind) {
		return savedHardwareApplied(d, p.Change)
	}
	if p.Change.Kind == "resource.prepare" {
		n, m, e := parsePreparation(p.Change)
		return e == nil && d.MaxVCPUs == n && (m == 0 || d.Hotplug.LimitKiB == m*1024 && d.Hotplug.Slots > d.Hotplug.Used && d.Hotplug.SingleNode)
	}
	if p.Change.Kind == "cpu.hotplug" {
		return strconv.Itoa(d.VCPUs) == p.Change.Value
	}
	x, _ := resourceLayout(raw, d)
	for _, m := range x.DIMMs {
		size, e := kib(m.Size.Value, m.Size.Unit)
		if e == nil && m.Model == "dimm" && m.Alias.Name == p.Before["alias"] && strconv.FormatInt(size/1024, 10) == p.Change.Value && fmt.Sprint(d.MaxMemoryKiB) == p.Before["expected"] {
			return true
		}
	}
	return false
}
func (c *Client) observeGuest(ctx context.Context, p model.Plan) (string, bool) {
	g, e := c.guestUnits(ctx, p.Change.VMID, p.Change.Kind)
	if e != nil {
		return "guest agent unavailable", false
	}
	count := len(g.online)
	want, _ := strconv.Atoi(p.Change.Value)
	if p.Change.Kind == "cpu.hotplug" {
		return fmt.Sprintf("%d online vCPUs", count), count == want
	}
	if baseline := p.Before["visibleKiB"]; baseline != "" {
		old, e := strconv.ParseInt(baseline, 10, 64)
		return fmt.Sprintf("%d KiB visible to Windows (previously %d KiB)", g.visibleKiB, old), e == nil && g.visibleKiB == old+int64(want)*1024
	}
	old, _ := strconv.Atoi(p.Before["online"])
	block, e := strconv.ParseInt(p.Before["block"], 10, 64)
	return fmt.Sprintf("%d online blocks of %d bytes", count, g.block), e == nil && block == g.block && int64(count-old)*block == int64(want)<<20
}
func (c *Client) RunResource(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	if runtimeHardwareAction(p.Change.Kind) {
		return c.runRuntimeHardware(ctx, p, cp)
	}
	if usbAction(p.Change.Kind) {
		return c.runUSB(ctx, p, cp)
	}
	if StorageEdit(p.Change.Kind) {
		return c.runStorageEdit(ctx, p, cp)
	}
	if storageAddition(p.Change.Kind) {
		return c.runStorageAddition(ctx, p, cp)
	}
	if p.Change.Kind == "nic.reconnect" {
		return c.runReconnect(ctx, p, cp)
	}
	if p.Change.Kind == "nic.bridge" {
		return c.runBridge(ctx, p, cp)
	}
	fresh, e := c.ReviewResource(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("hotplug preconditions changed")
	}
	ch := p.Change
	if savedHardwareAction(ch.Kind) {
		return c.runSavedHardware(ctx, p, cp)
	}
	if ch.Kind == "resource.prepare" {
		vm, e := c.VM(ctx, ch.VMID)
		if e != nil {
			return "", "", e
		}
		n, m, _ := parsePreparation(ch)
		raw, e := prepareResourceXML(vm.SavedXML, vm.Saved, n, m)
		if e != nil || model.Revision(raw) != p.Before["definition"] {
			return "", "", errors.New("preparation changed")
		}
		if e = cp("prepare_definition"); e == nil {
			e = c.defineReviewed(ctx, vm.UUID, p.Before["savedRevision"], raw, true)
		}
		if e != nil {
			return "", "", e
		}
		after, e := c.VM(ctx, vm.UUID)
		if e != nil || after.State != "shut off" || !resourceApplied(after.SavedXML, after.Saved, p) || after.Saved.VCPUs != vm.Saved.VCPUs || after.Saved.MaxMemoryKiB != vm.Saved.MaxMemoryKiB {
			return "", "", errors.New("verify the saved capacity before startup")
		}
		return "CAPACITY_PREPARED", "Stopped VM verified. Reserved capacity takes effect at the next start.", nil
	}
	scopes := []string{"live"}
	if ch.Mode == "both" {
		scopes = append(scopes, "config")
	}
	for _, scope := range scopes {
		if e = cp("hotplug_" + scope); e != nil {
			return "", "", e
		}
		vm, e := c.VM(ctx, ch.VMID)
		if e != nil {
			return "", "", e
		}
		instance, e := c.liveID(ctx, ch.VMID)
		if e != nil || instance != p.Before["instance"] || vm.State != "running" || vm.Active == nil || model.Revision(vm.SavedXML) != p.Before["savedRevision"] || scope == "live" && vm.Revision != p.Before["vmRevision"] || scope == "config" && !resourceApplied(vm.ActiveXML, *vm.Active, p) {
			return "", "", errors.New("VM or persistent configuration changed before resource update")
		}
		if ch.Kind == "cpu.hotplug" {
			_, e = c.Call(ctx, "setvcpus", ch.VMID, ch.Value, "--"+scope)
		} else {
			if scope == "live" {
				v, _ := strconv.ParseInt(ch.Value, 10, 64)
				if e = RequireHostMemory(v); e != nil {
					return "", "", e
				}
			}
			raw := fmt.Sprintf("<memory model='dimm'><target><size unit='MiB'>%s</size><node>0</node></target><alias name='%s'/></memory>", ch.Value, p.Before["alias"])
			e = c.typedInput(ctx, raw, "attach-device", ch.VMID, "/dev/stdin", "--"+scope)
		}
		if e != nil {
			return "", "", e
		}
		after, e := c.VM(ctx, ch.VMID)
		if e != nil || after.Active == nil || !resourceApplied(after.ActiveXML, *after.Active, p) || scope == "config" && !resourceApplied(after.SavedXML, after.Saved, p) {
			return "", "", errors.New("resource readback differs from request")
		}
	}
	if e = cp("guest_online"); e != nil {
		return "", "", e
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if obs, ok := c.observeGuest(ctx, p); ok {
			instance, err := c.liveID(ctx, ch.VMID)
			if err != nil || instance != p.Before["instance"] {
				return "", "", errors.New("VM restarted during guest verification")
			}
			return "HOTPLUG_VERIFIED", "Verified in libvirt and inside the guest: " + obs + ".", nil
		}
		if time.Now().After(deadline) {
			return "", "", errors.New("guest has not brought the requested resources online")
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
func (c *Client) InspectResource(ctx context.Context, p model.Plan) (map[string]any, error) {
	if runtimeHardwareAction(p.Change.Kind) {
		return c.inspectRuntimeHardware(ctx, p)
	}
	if usbAction(p.Change.Kind) {
		return c.inspectUSB(ctx, p)
	}
	if StorageEdit(p.Change.Kind) {
		return c.inspectStorageEdit(ctx, p)
	}
	if storageAddition(p.Change.Kind) {
		return c.inspectStorageAddition(ctx, p)
	}
	if p.Change.Kind == "nic.reconnect" {
		return c.inspectReconnect(ctx, p)
	}
	if p.Change.Kind == "nic.bridge" {
		return c.inspectBridge(ctx, p)
	}
	vm, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return nil, e
	}
	outcomes := map[string]string{"saved": fmt.Sprint(resourceApplied(vm.SavedXML, vm.Saved, p))}
	if p.Change.Kind != "resource.prepare" && !savedHardwareAction(p.Change.Kind) {
		outcomes["live"] = "original instance stopped"
		if vm.Active != nil {
			instance, e := c.liveID(ctx, vm.UUID)
			if e != nil {
				return nil, e
			}
			if instance == p.Before["instance"] {
				outcomes["live"] = fmt.Sprint(resourceApplied(vm.ActiveXML, *vm.Active, p))
				outcomes["guest"], _ = c.observeGuest(ctx, p)
			}
		}
	}
	b, _ := json.Marshal(outcomes)
	return map[string]any{"outcomes": outcomes, "revision": model.Revision(vm.Revision, string(b)), "canResolve": true}, nil
}

func (c *Client) GuestCapacity(ctx context.Context, id string) (map[string]string, error) {
	v, e := c.VM(ctx, id)
	if e != nil {
		return nil, e
	}
	if v.Active == nil || v.State != "running" || !v.Active.Hotplug.Agent {
		return nil, errors.New("a running guest with an agent channel is required")
	}
	out := map[string]string{"cpuAdvisory": c.windowsCPUAdvisory(ctx, id, *v.Active)}
	for _, key := range []string{"cpu", "memory"} {
		g, e := c.guestUnits(ctx, id, key+".hotplug")
		if e != nil {
			out[key] = e.Error()
			continue
		}
		if key == "cpu" {
			out[key] = fmt.Sprintf("%d online vCPUs", len(g.online))
		} else if g.visibleKiB > 0 {
			out[key] = fmt.Sprintf("%d KiB visible to Windows", g.visibleKiB)
		} else {
			out[key] = fmt.Sprintf("%d online blocks of %d MiB", len(g.online), g.block>>20)
		}
	}
	return out, nil
}
