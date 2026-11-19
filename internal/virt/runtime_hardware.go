// SPDX-License-Identifier: GPL-2.0-only
package virt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

func runtimeHardwareAction(kind string) bool {
	return kind == "iothread.tune" || kind == "lifecycle.set" || kind == "iothread.add" || kind == "iothread.remove"
}
func runtimeScopes(mode string) []string {
	switch mode {
	case "live":
		return []string{"live"}
	case "config":
		return []string{"saved"}
	case "both":
		return []string{"live", "saved"}
	}
	return nil
}
func runtimeApplied(d model.Definition, ch model.Change) bool {
	if ch.Kind == "lifecycle.set" {
		for _, g := range d.HardwareEditors {
			if g.Key == "lifecycle" {
				for _, f := range g.Fields {
					if f.Key == ch.Target {
						return f.Value == ch.Value
					}
				}
			}
		}
		return false
	}
	if ch.Kind == "iothread.tune" {
		for _, g := range d.HardwareEditors {
			if g.Key == "iothread:"+ch.Target {
				for _, f := range g.Fields {
					if f.Key == ch.Extra {
						return f.Value == ch.Value
					}
				}
			}
		}
		return false
	}
	id, _ := strconv.Atoi(ch.Target)
	present := slices.Contains(d.IOThreads, id)
	return ch.Kind == "iothread.add" && present || ch.Kind == "iothread.remove" && !present
}
func threadReferenced(raw, id string) bool {
	used := false
	_, _ = editElements(raw, map[string]elementChange{"domain/devices": func(s string, _ xml.StartElement) (string, error) {
		d := xml.NewDecoder(strings.NewReader(s))
		for {
			tok, e := d.Token()
			if e != nil {
				break
			}
			n, ok := tok.(xml.StartElement)
			if !ok {
				continue
			}
			for _, a := range n.Attr {
				if a.Name.Local == "iothread" && a.Value == id {
					used = true
				}
			}
		}
		return s, nil
	},
	})
	_, _ = editElements(raw, map[string]elementChange{"domain/devices/disk/driver/iothreads/iothread": func(s string, n xml.StartElement) (string, error) {
		used = used || xmlAttr(n, "id") == id
		return s, nil
	}})

	return used
}
func runtimeValid(raw string, d model.Definition, ch model.Change) error {
	if ch.Kind == "lifecycle.set" {
		if !slices.Contains([]string{"poweroff", "reboot", "crash"}, ch.Target) {
			return errors.New("Choose a guest power event.")
		}
		allowed := []string{"destroy", "restart"}
		if ch.Target == "crash" {
			allowed = append(allowed, "preserve", "coredump-destroy", "coredump-restart")
		}
		if !slices.Contains(allowed, ch.Value) {
			return errors.New("Choose a supported power event policy.")
		}
	} else {
		id, e := integer(ch.Target, 1, 65535)
		if e != nil || strconv.FormatInt(id, 10) != ch.Target || ch.Kind != "iothread.tune" && ch.Value != "" {
			return errors.New("Choose an I/O thread ID from 1 to 65535.")
		}
		if ch.Kind == "iothread.tune" {
			if !slices.Contains(d.IOThreads, int(id)) {
				return errors.New("The selected I/O thread does not exist.")
			}
			bounds := map[string]int64{"poll-max-ns": 10000000, "poll-grow": 1024, "poll-shrink": 1024, "thread-pool-min": 64, "thread-pool-max": 64}
			limit, ok := bounds[ch.Extra]
			minimum := int64(0)
			if ch.Extra == "thread-pool-max" {
				minimum = 1
			}
			if value, e := integer(ch.Value, minimum, limit); !ok || e != nil || strconv.FormatInt(value, 10) != ch.Value {
				return errors.New("Choose a supported I/O thread tuning value.")
			}
			for _, g := range d.HardwareEditors {
				if g.Key != "iothread:"+ch.Target {
					continue
				}
				min, max := 0, 64
				for _, f := range g.Fields {
					value := f.Value
					if f.Key == ch.Extra {
						value = ch.Value
					}
					if f.Key == "thread-pool-min" && value != "" {
						min, _ = strconv.Atoi(value)
					}
					if f.Key == "thread-pool-max" && value != "" {
						max, _ = strconv.Atoi(value)
					}
				}
				if min > max {
					return errors.New("Minimum worker threads must not exceed the maximum.")
				}
			}
		}
		if ch.Kind == "iothread.add" && len(d.IOThreads) >= 64 {
			return errors.New("The VM already has the maximum supported I/O threads.")
		}
		if ch.Kind == "iothread.remove" {
			if !slices.Contains(d.IOThreads, int(id)) {
				return errors.New("The selected I/O thread does not exist.")
			}
			if threadReferenced(raw, ch.Target) {
				return errors.New("The I/O thread is still assigned to a disk or controller.")
			}
		}
	}
	if runtimeApplied(d, ch) {
		return errors.New("No change to apply in the selected scope.")
	}
	return nil
}
func (c *Client) runtimeObservation(ctx context.Context, ch model.Change) (model.VM, map[string]string, error) {
	v, e := c.VM(ctx, ch.VMID)
	b := map[string]string{}
	if e != nil {
		return v, b, e
	}
	if v.State != "running" && v.State != "shut off" {
		return v, b, errors.New("Wait until the VM is running or fully stopped.")
	}
	b["savedRevision"] = model.Revision(v.SavedXML)
	if ch.Mode != "config" {
		if v.Active == nil || v.State != "running" {
			return v, b, errors.New("A live hardware policy change requires a running VM.")
		}
		b["instance"], e = c.liveID(ctx, v.UUID)
		if e != nil {
			return v, b, e
		}
		b["boot"], e = c.hostBootID()
		if e != nil {
			return v, b, e
		}
		var domain struct {
			ID string `xml:"id,attr"`
		}
		if xml.Unmarshal([]byte(v.ActiveXML), &domain) != nil || domain.ID != b["instance"] {
			return v, b, errors.New("The running VM instance changed.")
		}
		b["liveRevision"] = model.Revision(v.ActiveXML)
	}
	return v, b, nil
}
func (c *Client) reviewRuntimeHardware(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if !ValidUUID(ch.VMID) || !runtimeHardwareAction(ch.Kind) || len(runtimeScopes(ch.Mode)) == 0 || ch.Kind != "iothread.tune" && ch.Extra != "" || ch.Format != "" {
		return p, errors.New("Invalid hardware policy operation.")
	}
	v, b, e := c.runtimeObservation(ctx, ch)
	if e != nil {
		return p, e
	}
	if ch.Mode != "live" {
		if e = c.NoManagedSave(ctx, v.UUID); e != nil {
			return p, e
		}
	}
	for _, scope := range runtimeScopes(ch.Mode) {
		d, raw := v.Saved, v.SavedXML
		if scope == "live" {
			d, raw = *v.Active, v.ActiveXML
		}
		if e = runtimeValid(raw, d, ch); e != nil {
			return p, e
		}
	}
	b["change"] = ch.Kind + " · " + ch.Target + " · " + ch.Value
	p = model.Plan{ID: id, Change: ch, Before: b, Summary: b["change"], Resources: []string{"vm:" + v.UUID}, Revision: model.Revision(ch.VMID, ch.Kind, ch.Target, ch.Value, ch.Extra, ch.Mode, b["liveRevision"], b["savedRevision"], b["instance"], b["boot"]), Expires: time.Now().UTC().Add(2 * time.Minute)}
	return p, nil
}
func (c *Client) runRuntimeHardware(ctx context.Context, p model.Plan, cp func(string) error) (string, string, error) {
	fresh, e := c.reviewRuntimeHardware(ctx, p.Change, p.ID)
	if e != nil || fresh.Revision != p.Revision {
		return "", "", errors.New("Hardware policy preconditions changed since review.")
	}
	liveDone := false
	fail := func(e error) (string, string, error) {
		if liveDone {
			return "RUNTIME_PARTIAL", "The live change is verified. Inspect the saved configuration before retrying.", e
		}
		return "", "", e
	}
	for _, scope := range runtimeScopes(p.Change.Mode) {
		if e = cp("hardware_policy_" + scope); e != nil {
			return fail(e)
		}
		v, b, e := c.runtimeObservation(ctx, p.Change)
		if e != nil {
			return fail(e)
		}
		if scope == "live" && (b["instance"] != p.Before["instance"] || b["boot"] != p.Before["boot"] || b["liveRevision"] != p.Before["liveRevision"]) {
			return fail(errors.New("The running VM configuration changed."))
		}
		if scope == "saved" && b["savedRevision"] != p.Before["savedRevision"] {
			return fail(errors.New("The saved VM configuration changed."))
		}
		d, raw := v.Saved, v.SavedXML
		if scope == "live" {
			d, raw = *v.Active, v.ActiveXML
		}
		if e = runtimeValid(raw, d, p.Change); e != nil {
			return fail(e)
		}
		domain, flag := v.UUID, "--config"
		if scope == "live" {
			domain, flag = b["instance"], "--live"
		}
		command := []string{"iothreadadd", domain, p.Change.Target, flag}
		if p.Change.Kind == "iothread.tune" {
			command = []string{"iothreadset", domain, p.Change.Target, "--" + p.Change.Extra, p.Change.Value, flag}
		} else if p.Change.Kind == "iothread.remove" {
			command[0] = "iothreaddel"
		} else if p.Change.Kind == "lifecycle.set" {
			command = []string{"set-lifecycle-action", domain, p.Change.Target, p.Change.Value, flag}
		}
		_, callErr := c.Call(ctx, command...)
		after, observed, readErr := c.runtimeObservation(ctx, p.Change)
		if readErr != nil {
			return fail(readErr)
		}
		applied := runtimeApplied(after.Saved, p.Change)
		if scope == "live" {
			applied = observed["instance"] == p.Before["instance"] && observed["boot"] == p.Before["boot"] && runtimeApplied(*after.Active, p.Change)
		}
		if !applied {
			if callErr != nil {
				return fail(callErr)
			}
			return fail(errors.New("The hardware policy result could not be verified."))
		}
		if scope == "live" {
			liveDone = true
		}
	}
	return "RUNTIME_VERIFIED", "Selected hardware policy scopes verified.", nil
}
func (c *Client) inspectRuntimeHardware(ctx context.Context, p model.Plan) (map[string]any, error) {
	v, e := c.VM(ctx, p.Change.VMID)
	if e != nil {
		return nil, e
	}
	outcomes := map[string]string{"saved": fmt.Sprint(runtimeApplied(v.Saved, p.Change))}
	if p.Change.Mode != "config" {
		outcomes["live"] = "original instance stopped"
		if v.Active != nil {
			instance, e := c.liveID(ctx, v.UUID)
			if e != nil {
				return nil, e
			}
			boot, e := c.hostBootID()
			if e != nil {
				return nil, e
			}
			if instance == p.Before["instance"] && boot == p.Before["boot"] {
				outcomes["live"] = fmt.Sprint(runtimeApplied(*v.Active, p.Change))
			}
		}
	}
	data, _ := json.Marshal(outcomes)
	return map[string]any{"outcomes": outcomes, "revision": model.Revision(v.Revision, string(data)), "note": "Observed state only. This operation is never replayed automatically."}, nil
}
