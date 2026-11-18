// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"unraid-advanced-vm/internal/model"
)

func (c *Client) attachmentHost(ctx context.Context) (bridgeState, error) {
	var s bridgeState
	networks, err := c.Networks(ctx)
	if err != nil {
		return s, err
	}
	s.host = make(map[string]model.NetworkInterface, len(networks.Interfaces))
	for _, n := range networks.Interfaces {
		s.host[n.Name] = n
	}
	return s, nil
}

func (s bridgeState) attachmentIdentity(ch model.Change) (string, error) {
	dev := s.host[ch.Value]
	if dev.Index <= 0 || !interfaceName.MatchString(ch.Value) {
		return "", errors.New("Select an available destination network.")
	}
	switch ch.NetworkType {
	case "", "bridge": // Older clients selected Linux bridges only.
		if ch.AccessVLAN < 0 || ch.AccessVLAN > 4094 {
			return "", errors.New("Enter an access VLAN from 1 to 4094.")
		}
		if ch.AccessVLAN != 0 && !dev.AccessVLAN {
			return "", errors.New("Choose a VLAN-filtering Linux bridge for an access VLAN.")
		}
		return s.bridgeID(ch.Value)
	case "direct":
		if !dev.Direct || dev.Bridge || dev.HasMaster || ch.AccessVLAN != 0 {
			return "", errors.New("Choose an available direct interface without an additional VLAN tag.")
		}
		parent := s.host[dev.Parent]
		if dev.VLAN != 0 && (dev.LinkIndex != parent.Index || parent.Index <= 0) {
			return "", errors.New("The host VLAN parent changed. Refresh network choices.")
		}
		return model.Revision(dev.Name, strconv.Itoa(dev.Index), dev.Parent, strconv.Itoa(parent.Index), strconv.Itoa(dev.VLAN)), nil
	default:
		return "", errors.New("Select an existing direct interface or bridge.")
	}
}

func (c *Client) attachmentIdentity(ctx context.Context, ch model.Change) (string, error) {
	s, err := c.attachmentHost(ctx)
	if err != nil {
		return "", err
	}
	return s.attachmentIdentity(ch)
}

func attachmentLink(ch model.Change) string {
	if ch.LinkState == "up" {
		return "up"
	}
	return "down"
}

// The caller validates the MAC, host interface, VLAN and prepared PCI slot.
func attachmentXML(ch model.Change) string {
	kind, source := "bridge", fmt.Sprintf(`<source bridge="%s"/>`, ch.Value)
	if ch.NetworkType == "direct" {
		kind = "direct"
		source = fmt.Sprintf(`<source dev="%s" mode="bridge"/>`, ch.Value)
	}
	if ch.AccessVLAN != 0 {
		source += fmt.Sprintf(`<vlan><tag id="%d"/></vlan>`, ch.AccessVLAN)
	}
	return fmt.Sprintf(`<interface type="%s"><mac address="%s"/>%s<model type="virtio"/><link state="%s"/><address type="pci" domain="0x0000" bus="0x%s" slot="0x%s" function="0x0"/></interface>`, kind, ch.Target, source, attachmentLink(ch), ch.Extra[5:7], ch.Extra[8:10])
}

func (c *Client) verifyAttachmentPort(ctx context.Context, ch model.Change, n model.NIC) error {
	s, err := c.attachmentHost(ctx)
	if err != nil {
		return err
	}
	if _, err = s.attachmentIdentity(ch); err != nil {
		return err
	}
	if ch.NetworkType != "direct" {
		return c.verifyPort(ctx, s, n)
	}
	tap := s.host[n.HostTarget]
	if tap.Index <= 0 || tap.LinkIndex != s.host[ch.Value].Index || !strings.EqualFold(tap.MAC, ch.Target) {
		return errors.New("The active macvtap does not match the reviewed host interface and MAC.")
	}
	return nil
}

func (c *Client) checkAttachmentPlan(ctx context.Context, p model.Plan, scope string, applying bool) error {
	ch := p.Change
	s, err := c.attachmentHost(ctx)
	if err != nil {
		return err
	}
	id, err := s.attachmentIdentity(ch)
	if err != nil {
		return err
	}
	expected := p.BeforeScopes[scope].Extra
	// A previously queued bridge plan must be reviewed again. Older recovery
	// records can still identify the saved bridge by its original name/index.
	legacySaved := !applying && scope == "config" && ch.NetworkType == "" && ch.AccessVLAN == 0 && expected == fmt.Sprintf("%s:%d/%s", ch.Value, s.host[ch.Value].Index, ch.Extra)
	if !legacySaved && expected != id+"/"+ch.Extra {
		return errors.New("The reviewed destination changed. Refresh network choices.")
	}
	if scope == "live" || applying && ch.Mode == "both" {
		instance, err := c.liveID(ctx, ch.VMID)
		if err != nil || instance != p.Before["liveInstance"] {
			return errors.New("The running VM instance changed after review.")
		}
	}
	return nil
}
