// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

func networkChange(ch model.Change) bool { return ch.Kind == "nic.attach" || ch.Kind == "nic.detach" }
func validateNetworkChange(d model.Definition, ch model.Change) error {
	if ch.LinkState != "" && (ch.Kind != "nic.attach" || (ch.LinkState != "up" && ch.LinkState != "down")) {
		return errors.New("Choose a connected or disconnected adapter link.")
	}
	if !validNewMAC(ch.Target) {
		return errors.New("a canonical unicast MAC address is required")
	}
	if !interfaceName.MatchString(ch.Value) {
		return errors.New("a valid bridge name is required")
	}
	if ch.Kind == "nic.attach" {
		for _, n := range d.NICs {
			if strings.EqualFold(n.MAC, ch.Target) {
				return errors.New("MAC address already exists in the selected definition")
			}
		}
		for _, slot := range d.NICSlots {
			if slot == ch.Extra {
				return nil
			}
		}
		return errors.New("the selected PCI slot is unavailable or unprepared")
	}
	n, err := findNIC(d, ch.Target)
	if err != nil {
		return err
	}
	if !n.Detachable {
		return errors.New(n.DetachReason)
	}
	backend := ch.NetworkType
	if backend == "" {
		backend = "bridge"
	}
	// Original bridge-only clients omitted the VLAN. The fresh XML fingerprint
	// still binds their reviewed device, including its VLAN, at submission.
	explicitVLAN := ch.NetworkType != "" || ch.AccessVLAN != 0
	if n.Type != backend || removalSource(n) != ch.Value || n.Address != ch.Extra || explicitVLAN && removalVLAN(n) != ch.AccessVLAN {
		return errors.New("network adapter changed or cannot be safely removed by this workflow")
	}
	return nil
}
func matchesNewNIC(n model.NIC, ch model.Change) bool {
	if !strings.EqualFold(n.MAC, ch.Target) || n.Address != ch.Extra || n.Link != attachmentLink(ch) || (n.Model != "virtio" && n.Model != "virtio-net") {
		return false
	}
	if ch.NetworkType == "direct" {
		return n.Type == "direct" && n.DirectMode == "bridge" && n.HostDevice == ch.Value && !n.HasVLAN
	}
	return n.Type == "bridge" && n.Bridge == ch.Value && n.BridgePort != nil && n.BridgePort.VLAN == ch.AccessVLAN
}

// Use explicit inactive XML and bracket active reads with the QEMU domain ID.
// dumpxml alone can fall back to saved XML when a guest has stopped.
func (c *Client) deviceDefinition(ctx context.Context, id, scope string) (model.Definition, string, error) {
	var d model.Definition
	if !ValidUUID(id) || (scope != "live" && scope != "config") {
		return d, "", errors.New("invalid device identity or scope")
	}
	instance := ""
	var err error
	if scope == "live" {
		instance, err = c.liveID(ctx, id)
		if err != nil {
			return d, "", err
		}
	}
	args := []string{"--readonly", "dumpxml", id}
	if scope == "config" {
		args = append(args, "--inactive")
	}
	raw, err := c.Call(ctx, args...)
	if err != nil {
		return d, "", err
	}
	x, d, err := parseDefinition(string(raw), scope == "live")
	if err != nil {
		return d, "", err
	}
	if !strings.EqualFold(x.UUID, id) {
		return d, "", errors.New("VM identity changed")
	}
	if scope == "live" {
		after, e := c.liveID(ctx, id)
		if e != nil {
			return d, "", e
		}
		if after != instance {
			return d, "", errors.New("running VM instance changed during read")
		}
	}
	return d, string(raw), nil
}

// A MAC belongs to one VM. The opposite scope may already contain the exact
// requested adapter, including after the live half of an apply-and-save job.
func (c *Client) uniqueMAC(ctx context.Context, ch model.Change) error {
	return c.checkMACOwnership(ctx, ch, true)
}
func (c *Client) checkMACOwnership(ctx context.Context, ch model.Change, existing bool) error {
	networks, err := c.Networks(ctx)
	if err != nil {
		return err
	}
	// A live macvtap normally owns the same MAC as its guest. Only exempt the
	// exact target independently matched in this VM's opposite live definition.
	ownedTap := ""
	raw, err := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if err != nil {
		return err
	}
	ids := strings.Fields(string(raw))
	if len(ids) > 1000 {
		return errors.New("VM inventory exceeds limit")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !ValidUUID(id) || seen[strings.ToLower(id)] {
			return errors.New("VM inventory identity is ambiguous")
		}
		seen[strings.ToLower(id)] = true
		state, err := c.Call(ctx, "--readonly", "domstate", id)
		if err != nil {
			return errors.New("MAC ownership could not be established")
		}
		scopes := []string{"config"}
		switch strings.TrimSpace(string(state)) {
		case "shut off":
		case "running", "paused", "in shutdown", "pmsuspended":
			scopes = append(scopes, "live")
		default:
			return errors.New("VM state prevents reliable MAC ownership inspection")
		}
		for _, scope := range scopes {
			d, _, err := c.deviceDefinition(ctx, id, scope)
			if err != nil {
				return errors.New("MAC ownership could not be established")
			}
			count := 0
			for _, n := range d.NICs {
				if !strings.EqualFold(n.MAC, ch.Target) {
					continue
				}
				count++
				selected := ch.Mode == "both" || ch.Mode == scope
				if !strings.EqualFold(id, ch.VMID) || selected || count > 1 || !matchesNewNIC(n, ch) {
					return errors.New("MAC address is already assigned or conflicts with the other configuration")
				}
				if existing && scope == "live" && ch.NetworkType == "direct" {
					if err = c.verifyAttachmentPort(ctx, ch, n); err != nil {
						return err
					}
					ownedTap = n.HostTarget
				}
			}
		}
	}
	for _, n := range networks.Interfaces {
		if strings.EqualFold(n.MAC, ch.Target) && (ownedTap == "" || n.Name != ownedTap) {
			return errors.New("MAC address is already used by a host interface")
		}
	}
	if existing && !seen[strings.ToLower(ch.VMID)] {
		return errors.New("target VM disappeared during MAC ownership inspection")
	}
	return nil
}
func (c *Client) readNetworkScope(ctx context.Context, ch model.Change, scope string) (model.ScopeValue, error) {
	d, _, err := c.deviceDefinition(ctx, ch.VMID, scope)
	if err != nil {
		return model.ScopeValue{}, err
	}
	var found *model.NIC
	for i := range d.NICs {
		if strings.EqualFold(d.NICs[i].MAC, ch.Target) {
			if found != nil {
				return model.ScopeValue{}, errors.New("network identity is ambiguous")
			}
			found = &d.NICs[i]
		}
	}
	if found != nil {
		return model.ScopeValue{Value: "present", Extra: found.Fingerprint}, nil
	}
	out := model.ScopeValue{Value: "absent"}
	if ch.Kind == "nic.attach" {
		identity, err := c.attachmentIdentity(ctx, ch)
		if err != nil {
			return out, err
		}
		out.Extra = identity + "/" + ch.Extra
	}
	return out, nil
}
func (c *Client) applyNetworkDevice(ctx context.Context, ch model.Change, scope string, plan *model.Plan) error {
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("device input transport unavailable")
	}
	instance := ""
	var err error
	if scope == "live" {
		instance, err = c.liveID(ctx, ch.VMID)
		if err != nil {
			return err
		}
	}
	d, raw, err := c.deviceDefinition(ctx, ch.VMID, scope)
	if err != nil {
		return err
	}
	if err = validateNetworkChange(d, ch); err != nil {
		return err
	}
	command := "attach-device"
	var device string
	if ch.Kind == "nic.attach" {
		scoped := ch
		scoped.Mode = scope
		if err = c.uniqueMAC(ctx, scoped); err != nil {
			return err
		}
		if plan != nil {
			if scope == "config" {
				if err = c.NoManagedSave(ctx, ch.VMID); err != nil {
					return err
				}
			}
			if err = c.checkAttachmentPlan(ctx, *plan, scope, true); err != nil {
				return err
			}
		} else if _, err = c.attachmentIdentity(ctx, ch); err != nil {
			return err
		}
		// All interpolated values passed restrictive validators above. Slot membership
		// comes only from the parsed prepared topology, never caller-supplied XML.
		device = attachmentXML(ch)
	} else {
		command = "detach-device"
		if plan != nil {
			expected := plan.BeforeScopes[scope]
			n, _ := findNIC(d, ch.Target)
			if expected.Value != "present" || n.Fingerprint != expected.Extra {
				return errors.New("The adapter changed after review.")
			}
			if scope == "config" {
				if err = c.NoManagedSave(ctx, ch.VMID); err != nil {
					return err
				}
			}
			if plan.Change.Mode != "config" {
				if err = c.checkReviewedInstance(ctx, *plan); err != nil {
					return err
				}
			}
			if scope == "config" && ch.Mode == "both" {
				ok, e := c.VerifyPlan(ctx, *plan, "live")
				if e != nil || !ok {
					return errors.New("Live removal could not be confirmed before saving.")
				}
			}
		}
		devices, err := domainDevices(raw)
		if err != nil {
			return err
		}
		for _, x := range devices {
			if x.node.XMLName.Local == "interface" && strings.EqualFold(x.node.MAC.Address, ch.Target) {
				if device != "" {
					return errors.New("network identity is ambiguous")
				}
				device = x.data
			}
		}
		if device == "" {
			return errors.New("network adapter disappeared")
		}
	}
	domain := ch.VMID
	if scope == "live" {
		after, e := c.liveID(ctx, ch.VMID)
		if e != nil {
			return e
		}
		domain = instance
		if after != instance || plan != nil && instance != plan.Before["liveInstance"] {
			return errors.New("running VM instance changed before device submission")
		}
	}
	_, err = runner.RunInput(ctx, "virsh", []byte(device), "--connect", "qemu:///system", "--quiet", command, domain, "/dev/stdin", "--"+scope)
	return err
}
func (c *Client) verifyNetworkDevice(ctx context.Context, ch model.Change, scope string) (bool, error) {
	// Command acceptance does not establish unplug. Poll read-only XML for at most
	// 15 seconds, without re-submission or persistent progress writes.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	instance := ""
	if scope == "live" {
		var err error
		instance, err = c.liveID(ctx, ch.VMID)
		if err != nil {
			return false, err
		}
	}
	for {
		d, _, err := c.deviceDefinition(ctx, ch.VMID, scope)
		if err != nil {
			return false, err
		}
		if scope == "live" {
			after, e := c.liveID(ctx, ch.VMID)
			if e != nil {
				return false, e
			}
			if after != instance {
				return false, errors.New("running VM instance changed during device verification")
			}
		}
		found := []model.NIC{}
		for _, n := range d.NICs {
			if strings.EqualFold(n.MAC, ch.Target) {
				found = append(found, n)
			}
		}
		if len(found) > 1 {
			return false, errors.New("network identity is ambiguous")
		}
		if ch.Kind == "nic.detach" && len(found) == 0 {
			return true, nil
		}
		if ch.Kind == "nic.attach" && len(found) == 1 {
			if matchesNewNIC(found[0], ch) {
				if scope == "live" {
					if e := c.verifyAttachmentPort(ctx, ch, found[0]); e != nil {
						return false, e
					}
				}
				return true, nil
			}
			return false, errors.New("attached network adapter does not match the requested configuration")
		}
		if scope == "config" {
			return false, nil
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
}
