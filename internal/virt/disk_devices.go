// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

const diskDetachReason = "Only secondary non-boot file-backed VirtIO disks on supported PCI slots can be removed"

var diskTarget = regexp.MustCompile(`^vd[b-z]$`)
var existingVirtioTarget = regexp.MustCompile(`^(vd|hd)[a-z]{1,3}$`)

func diskDeviceChange(ch model.Change) bool {
	return ch.Kind == "disk.attach" || ch.Kind == "disk.detach"
}

// libvirt updates the active currentMemory as the guest balloon converges.
// Keep every other byte of the definition, including saved memory, in disk reviews.
func diskReviewXML(raw string) string {
	normalized, err := editElements(raw, map[string]elementChange{
		"domain/currentMemory": func(element string, node xml.StartElement) (string, error) {
			if node.Name.Space != "" {
				return element, nil
			}
			start, tail, ok := strings.Cut(element, ">")
			end := strings.LastIndex(tail, "<")
			if !ok || end < 0 {
				return element, nil
			}
			if _, err := strconv.ParseUint(strings.TrimSpace(tail[:end]), 10, 64); err != nil {
				return element, nil
			}
			return start + ">observed" + tail[end:], nil
		},
	})
	if err != nil {
		return raw
	}
	return normalized
}

func inspectDiskTopology(raw string, d *model.Definition, live bool) {
	free, all, devices, _ := pciSlots(raw, d.Machine, !live)
	d.DiskSlots = append([]string{}, free...)
	d.DiskHotplugSlots = []string{}
	for _, slot := range free {
		if all[slot] {
			d.DiskHotplugSlots = append(d.DiskHotplugSlots, slot)
		}
	}
	d.DiskTargets = []string{}
	targets := map[string]int{}
	slots := map[string]int{}
	hasBootDisk := false
	for _, x := range devices {
		if x.node.XMLName.Local == "disk" {
			targets[x.node.Target.Dev]++
			if x.node.Device == "disk" && len(x.node.Boot) > 0 {
				hasBootDisk = true
			}
		}
		if x.node.Address.Type == "pci" {
			a := pciAddress(x.node.Address.XMLPCIAddress)
			if a != "" {
				slots[a[:10]]++
			}
		}
	}
	inspectStorageControllers(d, devices)
	for letter := 'b'; letter <= 'z'; letter++ {
		t := "vd" + string(letter)
		if targets[t] == 0 {
			d.DiskTargets = append(d.DiskTargets, t)
		}
	}
	for i := range d.Disks {
		disk := &d.Disks[i]
		disk.DetachReason = diskDetachReason
		for _, x := range devices {
			if x.node.XMLName.Local != "disk" || x.node.Target.Dev != disk.Target {
				continue
			}
			if x.node.Address.Type == "pci" {
				disk.Address = pciAddress(x.node.Address.XMLPCIAddress)
			}
			disk.Fingerprint = model.Revision(x.data)
			// Libvirt may reorder a new VirtIO disk before an explicitly bootable disk.
			// Protect the first disk when there is no explicit disk boot order; always protect boot disks and vda.
			// Reject special backing/data/encryption/mirror/filter policies until supported.
			simple := simpleDiskXML(x.data)
			disk.Simple = simple
			disk.OfflineGrow = targets[disk.Target] == 1 && disk.Source != "" && !disk.ReadOnly && !disk.Backing && (disk.Format == "raw" || disk.Format == "qcow2") && backupDiskShape(x.data)
			hot, allowed := all[disk.Address]
			disk.HotplugSlot = hot
			switch {
			case len(x.node.Boot) > 0 || disk.Target == "vda" || (i == 0 && !hasBootDisk) || (!hasBootDisk && strings.HasPrefix(disk.Target, "hd")):
				disk.DetachReason = "This disk is protected by the VM boot order."
			case disk.Backing:
				disk.DetachReason = "This disk depends on a backing chain or snapshot."
			case !existingVirtioTarget.MatchString(disk.Target) || disk.Bus != "virtio":
				disk.DetachReason = "Removal requires a secondary VirtIO disk with a recognized target."
			case disk.ReadOnly || !simple || disk.Source == "" || (disk.Format != "raw" && disk.Format != "qcow2"):
				disk.DetachReason = "Removal requires an independent writable RAW or QCOW2 file."
			case targets[disk.Target] != 1 || disk.Address == "" || slots[disk.Address[:10]] != 1:
				disk.DetachReason = "The disk target or PCI slot is shared or cannot be identified."
			case !hot && live:
				disk.DetachReason = "This PCI slot does not support live disk removal."
			case !allowed:
				disk.DetachReason = "The saved disk uses an unsupported PCI topology."
			default:
				disk.Detachable = true
				disk.DetachReason = ""
			}
		}
	}
}
func simpleDiskXML(raw string) bool {
	dec := xml.NewDecoder(strings.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return err == io.EOF
		}
		if s, ok := tok.(xml.StartElement); ok {
			switch s.Name.Local {
			case "encryption", "dataStore", "mirror", "filterref", "reservations", "auth":
				return false
			}
		}
	}
}
func validateDiskDevice(d model.Definition, ch model.Change) error {
	if !(ch.Kind == "disk.attach" && diskTarget.MatchString(ch.Target) || ch.Kind == "disk.detach" && existingVirtioTarget.MatchString(ch.Target)) || !filepath.IsAbs(ch.Value) || filepath.Clean(ch.Value) != ch.Value || strings.ContainsAny(ch.Value, "\x00\r\n") || (ch.Format != "raw" && ch.Format != "qcow2") {
		return errors.New("a secondary VirtIO target, absolute image path and supported format are required")
	}
	if ch.Kind == "disk.attach" {
		target, slot := false, false
		for _, v := range d.DiskTargets {
			target = target || v == ch.Target
		}
		for _, v := range d.DiskSlots {
			slot = slot || v == ch.Extra
		}
		if !target || !slot {
			return errors.New("disk target or prepared PCI slot is unavailable")
		}
		return nil
	}
	disk, err := findDisk(d, ch.Target)
	if err != nil {
		return err
	}
	if !disk.Detachable || !matchesDisk(disk, ch) {
		return errors.New("disk changed or cannot be removed by this workflow")
	}
	return nil
}
func matchesDisk(d model.Disk, ch model.Change) bool {
	return d.Target == ch.Target && d.Source == ch.Value && d.Format == ch.Format && d.Bus == "virtio" && d.Address == ch.Extra && d.Simple && !d.ReadOnly && !d.Backing
}
func (c *Client) probeDisk(ctx context.Context, ch model.Change, inspect bool) (string, error) {
	if c.DiskProbe != nil {
		return c.DiskProbe(ctx, ch, inspect)
	}
	return c.diskFile(ctx, ch, inspect)
}
func (c *Client) readDiskScope(ctx context.Context, ch model.Change, scope string) (model.ScopeValue, error) {
	d, _, err := c.deviceDefinition(ctx, ch.VMID, scope)
	if err != nil {
		return model.ScopeValue{}, err
	}
	identity, err := c.probeDisk(ctx, ch, false)
	if err != nil {
		return model.ScopeValue{}, err
	}
	out := model.ScopeValue{Value: "absent", Extra: identity}
	count := 0
	for _, disk := range d.Disks {
		if disk.Target == ch.Target {
			count++
			out.Value = "present"
			out.Extra = identity + "/" + disk.Fingerprint
		}
	}
	if count > 1 {
		return out, errors.New("disk target is ambiguous")
	}
	return out, nil
}
func (c *Client) ApplyPlan(ctx context.Context, p model.Plan, scope string) error {
	if p.Change.Kind == "memory.reporting" {
		return c.applyMemoryReporting(ctx, p, scope)
	}
	if networkChange(p.Change) {
		return c.applyNetworkDevice(ctx, p.Change, scope, &p)
	}
	if offlineGrowth(p.Change) {
		if scope != "offline" {
			return errors.New("invalid offline growth scope")
		}
		_, err := c.offlineGrowPlan(ctx, p, true)
		return err
	}
	if opticalChange(p.Change) {
		return c.applyMedium(ctx, p, scope)
	}
	if !diskDeviceChange(p.Change) {
		return c.Apply(ctx, p.Change, scope)
	}
	return c.applyDiskDevice(ctx, p, scope)
}
func (c *Client) VerifyPlan(ctx context.Context, p model.Plan, scope string) (bool, error) {
	if p.Change.Kind == "memory.reporting" {
		if err := c.checkReviewedInstance(ctx, p); err != nil {
			return false, err
		}
		value, err := c.ReadScope(ctx, p.Change, scope)
		return err == nil && value.Value == p.Change.Value && value.Extra == p.Before["liveInstance"], err
	}
	if p.Change.Kind == "nic.detach" && scope == "live" {
		// A later instance can also lack the MAC. Only verify the reviewed boot.
		if err := c.checkReviewedInstance(ctx, p); err != nil {
			return false, err
		}
		ok, err := c.verifyNetworkDevice(ctx, p.Change, scope)
		if err != nil || !ok {
			return false, err
		}
		if err = c.checkReviewedInstance(ctx, p); err != nil {
			return false, err
		}
		return true, nil
	}
	if p.Change.Kind == "nic.attach" {
		if err := c.checkAttachmentPlan(ctx, p, scope, false); err != nil {
			return false, err
		}
	}
	if offlineGrowth(p.Change) {
		if scope != "offline" {
			return false, errors.New("invalid offline growth scope")
		}
		return c.offlineGrowPlan(ctx, p, false)
	}
	if opticalChange(p.Change) {
		got, err := c.checkMedium(ctx, p, scope, false)
		want, ok := p.BeforeScopes[scope]
		return ok && got.Value == p.Change.Value && got.Extra == want.Extra, err
	}
	if !diskDeviceChange(p.Change) {
		return c.Verify(ctx, p.Change, scope)
	}
	return c.verifyDiskDevice(ctx, p, scope)
}
func (c *Client) checkDiskIdentity(ctx context.Context, p model.Plan, inspect bool) error {
	want := p.Before["fileIdentity"]
	if want == "" {
		return errors.New("durable disk identity is missing")
	}
	got, err := c.probeDisk(ctx, p.Change, inspect)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("disk file or pool mount identity changed")
	}
	return nil
}
func (c *Client) applyDiskDevice(ctx context.Context, p model.Plan, scope string) error {
	ch := p.Change
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("device input transport unavailable")
	}
	domain := ch.VMID
	if scope == "config" {
		if err := c.NoManagedSave(ctx, domain); err != nil {
			return err
		}
		if ch.Mode == "both" {
			verified, err := c.verifyDiskDevice(ctx, p, "live")
			if err != nil {
				return err
			}
			if !verified {
				return errors.New("The live disk change could not be verified.")
			}
		}
	} else if scope == "live" {
		domain = p.Before["liveInstance"]
		if err := c.checkReviewedInstance(ctx, p); err != nil {
			return err
		}
	} else {
		return errors.New("invalid disk application scope")
	}
	d, raw, err := c.deviceDefinition(ctx, ch.VMID, scope)
	if err != nil {
		return err
	}
	if err = validateDiskDevice(d, ch); err != nil {
		return err
	}
	if err = c.checkDiskIdentity(ctx, p, true); err != nil {
		return err
	}
	command := "attach-device"
	device := ""
	if ch.Kind == "disk.attach" {
		var escaped bytes.Buffer
		if err = xml.EscapeText(&escaped, []byte(ch.Value)); err != nil {
			return err
		}
		device = fmt.Sprintf(`<disk type="file" device="disk"><driver name="qemu" type="%s" cache="none"/><source file="%s"/><target dev="%s" bus="virtio"/><address type="pci" domain="0x0000" bus="0x%s" slot="0x%s" function="0x0"/></disk>`, ch.Format, escaped.String(), ch.Target, ch.Extra[5:7], ch.Extra[8:10])
	} else {
		command = "detach-device"
		devices, err := domainDevices(raw)
		if err != nil {
			return err
		}
		for _, x := range devices {
			if x.node.XMLName.Local == "disk" && x.node.Target.Dev == ch.Target {
				if device != "" {
					return errors.New("ambiguous disk target")
				}
				device = x.data
			}
		}
		if device == "" {
			return errors.New("disk disappeared")
		}
	}
	// Re-read immediately before submission. Never write an older full definition.
	_, fresh, err := c.deviceDefinition(ctx, ch.VMID, scope)
	if err != nil {
		return err
	}
	if fresh != raw && (scope != "live" || !d.Balloon || diskReviewXML(fresh) != diskReviewXML(raw)) {
		return errors.New("VM definition changed before device submission")
	}
	if err = c.checkDiskIdentity(ctx, p, false); err != nil {
		return err
	}
	if ch.Kind == "disk.detach" {
		reviewed, ok := p.BeforeScopes[scope]
		disk, err := findDisk(d, ch.Target)
		if err != nil || !ok || reviewed.Value != "present" || reviewed.Extra != p.Before["fileIdentity"]+"/"+disk.Fingerprint {
			return errors.New("The selected disk changed after review.")
		}
	}
	if scope == "live" {
		if err := c.checkReviewedInstance(ctx, p); err != nil {
			return err
		}
	}
	_, err = runner.RunInput(ctx, "virsh", []byte(device), "--connect", "qemu:///system", "--quiet", command, domain, "/dev/stdin", "--"+scope)
	return err
}
func (c *Client) verifyDiskDevice(ctx context.Context, p model.Plan, scope string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ch := p.Change

	for {
		if err := c.checkDiskIdentity(ctx, p, false); err != nil {
			return false, err
		}
		d, _, err := c.deviceDefinition(ctx, ch.VMID, scope)
		if err != nil {
			return false, err
		}
		if scope == "live" {
			if err := c.checkReviewedInstance(ctx, p); err != nil {
				return false, err
			}
		}
		count := 0
		matches := false
		for _, disk := range d.Disks {
			if disk.Target == ch.Target {
				count++
				matches = matchesDisk(disk, ch)
			}
		}
		if count > 1 {
			return false, errors.New("disk target is ambiguous")
		}
		if ch.Kind == "disk.detach" && count == 0 {
			return true, nil
		}
		if ch.Kind == "disk.attach" && count == 1 {
			if !matches {
				return false, errors.New("attached disk differs from the reviewed configuration")
			}
			return true, nil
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
