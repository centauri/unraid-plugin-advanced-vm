// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"unraid-advanced-vm/internal/model"
)

type powerAction struct{ from, to, command string }

var powerActions = map[string]powerAction{
	"vm.start":    {"shut off", "running", "start"},
	"vm.shutdown": {"running", "shut off", "shutdown"},
	"vm.restart":  {"running", "running", "shutdown"},
	"vm.pause":    {"running", "paused", "suspend"},
	"vm.resume":   {"paused", "running", "resume"},
}

func ControlAction(kind string) bool {
	_, ok := powerActions[kind]
	return ok || kind == "vm.rename" || kind == "vm.autostart" || kind == "vm.title" || kind == "vm.description"
}

func (c *Client) nativeAutostart(ctx context.Context, id string) (string, error) {
	data, e := c.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	if e != nil {
		return "", e
	}
	found := false
	for _, key := range strings.Fields(string(data)) {
		if !ValidUUID(key) {
			return "", errors.New("Native autostart state is unavailable.")
		}
		found = found || strings.EqualFold(key, id)
	}
	return strconv.FormatBool(found), nil
}

func (c *Client) ReviewControl(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	p := model.Plan{ID: id, Change: ch, Expires: time.Now().UTC().Add(2 * time.Minute)}
	if !ControlAction(ch.Kind) || ch.Target != "" || ch.Extra != "" || ch.AccessVLAN != 0 || ch.NetworkType != "" || ch.Format != "" {
		return p, errors.New("Invalid VM control parameters.")
	}
	v, err := c.VM(ctx, ch.VMID)
	if err != nil {
		return p, err
	}
	boot, err := c.hostBootID()
	if err != nil {
		return p, err
	}
	instance := ""
	if v.Active != nil {
		instance, err = c.liveID(ctx, v.UUID)
		if err != nil {
			return p, err
		}
	}
	before := v.Description
	if ch.Kind == "vm.title" {
		before = v.Title
	}
	after := ch.Value
	if ch.Kind == "vm.rename" {
		if ch.Mode != "config" {
			return p, errors.New("Rename changes the saved VM definition.")
		}
		if err = c.reviewRename(ctx, v, ch.Value); err != nil {
			return p, err
		}
		before = v.Name
	} else if op, ok := powerActions[ch.Kind]; ok {
		if ch.Mode != "power" || ch.Value != "" || v.State != op.from {
			return p, errors.New("The VM power state changed. Reopen the VM to review the available actions.")
		}
		before, after = v.State, op.to
	} else if ch.Kind == "vm.autostart" {
		if ch.Mode != "config" || (ch.Value != "true" && ch.Value != "false") {
			return p, errors.New("Invalid native autostart preference.")
		}
		before, err = c.nativeAutostart(ctx, v.UUID)
		if err != nil {
			return p, err
		}
		if before == after {
			return p, errors.New("No change to save.")
		}
	} else {
		if ch.Mode != "config" || len(ch.Value) > 2048 || !utf8.ValidString(ch.Value) || strings.IndexFunc(ch.Value, func(r rune) bool { return unicode.IsControl(r) && !(r == '\n' && ch.Kind == "vm.description") }) >= 0 || (ch.Kind == "vm.title" && len(ch.Value) > 128) {
			return p, errors.New("Enter a valid VM title or description.")
		}
		if before == after {
			return p, errors.New("No change to save.")
		}
	}
	p.Before = map[string]string{"from": before, "to": after, "instance": instance, "state": v.State, "boot": boot, "definition": model.Revision(v.SavedXML)}
	p.Revision = model.Revision(v.SavedXML, boot, instance, v.State, before)
	p.Resources = []string{"vm:" + ch.VMID}
	p.Summary = ch.Kind
	return p, nil
}

func (c *Client) RunControl(ctx context.Context, p model.Plan, mark func(string) error) (string, string, error) {
	fresh, err := c.ReviewControl(ctx, p.Change, p.ID)
	if err != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("The reviewed VM changed before execution.")
	}
	if err = mark("applying_vm_control"); err != nil {
		return "", "", err
	}
	ch := p.Change
	if op, ok := powerActions[ch.Kind]; ok {
		target := ch.VMID
		if op.command != "start" {
			target = fresh.Before["instance"]
		}
		if _, err = c.Call(ctx, op.command, target); err != nil {
			return "", "", err
		}
		if err = mark("waiting_for_power_state"); err != nil {
			return "", "", err
		}
		if ch.Kind == "vm.restart" {
			if err = c.waitPower(ctx, ch.VMID, "shut off"); err != nil {
				return "", "", err
			}
			if err = mark("starting_after_verified_shutdown"); err != nil {
				return "", "", err
			}
			stopped, e := c.VM(ctx, ch.VMID)
			boot, be := c.hostBootID()
			if e != nil || be != nil || stopped.State != "shut off" || boot != p.Before["boot"] || model.Revision(stopped.SavedXML) != p.Before["definition"] {
				return "", "", errors.New("The stopped VM changed before restart.")
			}
			if _, err = c.Call(ctx, "start", ch.VMID); err != nil {
				return "", "", err
			}
		}
		if err = c.waitPower(ctx, ch.VMID, op.to); err != nil {
			return "", "", err
		}
		if ch.Kind == "vm.pause" || ch.Kind == "vm.resume" || ch.Kind == "vm.restart" {
			instance, e := c.liveID(ctx, ch.VMID)
			expectedSame := ch.Kind != "vm.restart"
			if e != nil || (instance == target) != expectedSame {
				return "", "", errors.New("Unexpected running VM instance after the power action.")
			}
		}
		return "POWER_VERIFIED", "The requested VM power state was verified.", nil
	}
	if ch.Kind == "vm.autostart" {
		args := []string{"autostart", ch.VMID}
		if ch.Value == "false" {
			args = append(args, "--disable")
		}
		if _, err = c.Call(ctx, args...); err != nil {
			return "", "", err
		}
		value, e := c.nativeAutostart(ctx, ch.VMID)
		if e != nil || value != ch.Value {
			return "", "", errors.New("Native autostart could not be verified.")
		}
		return "VM_INFO_SAVED", "Native autostart was verified.", nil
	}
	if ch.Kind == "vm.rename" {
		if _, err = c.Call(ctx, "domrename", ch.VMID, ch.Value); err != nil {
			return "", "", err
		}
		v, e := c.VM(ctx, ch.VMID)
		if e != nil || v.Name != ch.Value || v.UUID != ch.VMID || v.State != "shut off" {
			return "", "", errors.New("The renamed VM identity could not be verified.")
		}
		return "VM_INFO_SAVED", "VM name verified. UUID and data paths are retained.", nil
	}
	args := []string{"desc", ch.VMID, "--config"}
	if ch.Kind == "vm.title" {
		args = append(args, "--title")
	}
	if _, err = c.Call(ctx, append(args, "--new-desc", ch.Value)...); err != nil {
		return "", "", err
	}
	v, err := c.VM(ctx, ch.VMID)
	if err != nil {
		return "", "", err
	}
	if (ch.Kind == "vm.title" && v.Title != ch.Value) || (ch.Kind == "vm.description" && v.Description != ch.Value) {
		return "", "", errors.New("Saved VM information could not be verified.")
	}
	return "VM_INFO_SAVED", "Saved VM information was verified.", nil
}

func (c *Client) waitPower(ctx context.Context, id, want string) error {
	wait, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		state, e := c.Call(wait, "--readonly", "domstate", id)
		if e != nil {
			return e
		}
		if strings.TrimSpace(string(state)) == want {
			return nil
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-tick.C:
		}
	}
}

func (c *Client) InspectControl(ctx context.Context, p model.Plan) (map[string]any, error) {
	v, err := c.VM(ctx, p.Change.VMID)
	if err != nil {
		return nil, err
	}
	value := v.State
	scope := "live"
	switch p.Change.Kind {
	case "vm.autostart":
		value, err = c.nativeAutostart(ctx, v.UUID)
		if err != nil {
			return nil, err
		}
		scope = "config"
	case "vm.rename":
		value = v.Name
		scope = "config"
	case "vm.title":
		value = v.Title
		scope = "config"
	case "vm.description":
		value = v.Description
		scope = "config"
	}
	outcome := "different"
	if value == p.Before["to"] {
		outcome = "verified"
		if p.Change.Kind == "vm.restart" {
			instance, e := c.liveID(ctx, v.UUID)
			if e != nil || instance == p.Before["instance"] {
				outcome = "unknown"
			}
		}
	}
	instance := ""
	if v.Active != nil {
		instance, err = c.liveID(ctx, v.UUID)
		if err != nil {
			return nil, err
		}
	}
	boot, err := c.hostBootID()
	if err != nil {
		return nil, err
	}
	if scope == "live" && (boot != p.Before["boot"] || ((p.Change.Kind == "vm.resume" || p.Change.Kind == "vm.pause") && instance != p.Before["instance"])) {
		outcome = "unknown"
	}
	return map[string]any{"revision": model.Revision(v.SavedXML, v.State, boot, instance, value), "outcomes": map[string]string{scope: outcome}, "observed": value, "canResolve": true}, nil
}
