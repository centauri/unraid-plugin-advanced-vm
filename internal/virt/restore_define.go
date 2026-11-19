// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
)

func (c *Client) RestoreIdentityAvailable(ctx context.Context, id, name string) error {
	if !ValidUUID(id) || name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return errors.New("invalid recovery VM identity")
	}
	ids, e := c.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return e
	}
	for _, v := range strings.Fields(string(ids)) {
		if strings.EqualFold(v, id) {
			return errors.New("recovery VM UUID already exists")
		}
	}
	names, e := c.Call(ctx, "--readonly", "list", "--all", "--name")
	if e != nil {
		return e
	}
	for _, v := range strings.Split(string(names), "\n") {
		if v == name {
			return errors.New("recovery VM name already exists")
		}
	}
	return nil
}
func (c *Client) DefineIsolatedRestore(ctx context.Context, definition, id, name string) error {
	x, d, e := Parse(definition)
	if e != nil || x.UUID != id || x.Name != name || len(d.NICs) != 0 {
		return errors.New("restored definition must have no network interfaces")
	}
	if e = c.RestoreIdentityAvailable(ctx, id, name); e != nil {
		return e
	}
	runner, ok := c.Runner.(InputRunner)
	if !ok {
		return errors.New("validated definition input unavailable")
	}
	_, e = runner.RunInput(ctx, "virsh", []byte(definition), "--connect", "qemu:///system", "--quiet", "define", "/dev/stdin", "--validate")
	return e
}
func (c *Client) VerifyIsolatedRestore(ctx context.Context, definition string) (bool, error) {
	x, want, e := Parse(definition)
	if e != nil {
		return false, e
	}
	observed, e := c.VM(ctx, x.UUID)
	if e != nil {
		return false, e
	}
	if observed.UUID != x.UUID || observed.Name != x.Name || observed.State != "shut off" || observed.Active != nil || len(observed.Saved.NICs) != 0 || observed.Saved.NVRAM != want.NVRAM || observed.Saved.Machine != want.Machine || observed.Saved.VCPUs != want.VCPUs || observed.Saved.MemoryKiB != want.MemoryKiB || len(observed.Saved.Disks) != len(want.Disks) {
		return false, nil
	}
	for _, disk := range want.Disks {
		found := false
		for _, d := range observed.Saved.Disks {
			if d.Target == disk.Target && d.Source == disk.Source && d.Format == disk.Format && !d.Backing {
				found = true
			}
		}
		if !found {
			return false, nil
		}
	}
	loader := func(raw string) string {
		var v struct {
			OS struct {
				Loader string `xml:"loader"`
			} `xml:"os"`
		}
		if xml.Unmarshal([]byte(raw), &v) != nil {
			return ""
		}
		return v.OS.Loader
	}
	a, ea := SoftwareTPM(definition)
	b, eb := SoftwareTPM(observed.SavedXML)
	if ea != nil || eb != nil || (a == nil) != (b == nil) || a != nil && *a != *b {
		return false, nil
	}
	if loader(definition) != loader(observed.SavedXML) {
		return false, nil
	}
	// Defining does not enable native autostart. Confirm it independently.
	ids, e := c.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	if e != nil {
		return false, e
	}
	for _, id := range strings.Fields(string(ids)) {
		if strings.EqualFold(id, x.UUID) {
			return false, nil
		}
	}
	return true, nil
}
