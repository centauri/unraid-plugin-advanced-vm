// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"regexp"

	"unraid-advanced-vm/internal/model"
)

var generatedMacvtap = regexp.MustCompile(`^macvtap[0-9]+$`)

func removalSource(n model.NIC) string {
	if n.Type == "direct" {
		return n.HostDevice
	}
	return n.Bridge
}
func removalVLAN(n model.NIC) int {
	if n.BridgePort != nil {
		return n.BridgePort.VLAN
	}
	return 0
}

// Persistent PCI edits do not require a hotplug port. Both scopes require a
// unique MAC and exclusive guest slot, including every PCI function.
func removalBlock(n model.NIC, uniqueMAC, exclusiveSlot, boot, unprepared bool) string {
	switch {
	case !uniqueMAC || !validNewMAC(n.MAC):
		return "The adapter MAC is missing or duplicated."
	case boot:
		return "Network boot uses this adapter or its network boot order is unspecified."
	case n.Type != "bridge" && n.Type != "direct":
		return "Removal supports Linux bridge and direct network adapters."
	case n.Model != "virtio" && n.Model != "virtio-net" && n.Model != "e1000" && n.Model != "e1000e":
		return "Removal supports VirtIO, E1000 and E1000e adapters."
	case !interfaceName.MatchString(removalSource(n)):
		return "The adapter network source could not be identified."
	case n.Type == "direct" && (n.DirectMode != "bridge" || n.HasVLAN):
		return "Use Unraid to remove this specialized direct adapter."
	case n.HasVLAN && n.BridgePort == nil:
		return "Use Unraid to remove this trunk or custom VLAN port."
	case !exclusiveSlot:
		return "The guest PCI slot is shared or cannot be identified."
	case unprepared:
		return "This PCI slot does not support live removal in Advanced VM."
	default:
		return ""
	}
}
func sameRemoval(a, b model.NIC) bool {
	return a.Detachable && b.Detachable && a.MAC == b.MAC && a.Type == b.Type &&
		a.Address == b.Address && a.Model == b.Model && removalSource(a) == removalSource(b) && removalVLAN(a) == removalVLAN(b)
}

func (c *Client) checkReviewedInstance(ctx context.Context, p model.Plan) error {
	boot, err := c.hostBootID()
	if err != nil {
		return err
	}
	instance, err := c.liveID(ctx, p.Change.VMID)
	if err != nil || instance != p.Before["liveInstance"] || boot != p.Before["hostBoot"] {
		return errors.New("The running VM instance changed after review.")
	}
	return nil
}
