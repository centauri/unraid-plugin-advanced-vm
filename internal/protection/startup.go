// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
	"unraid-advanced-vm/internal/virt"
)

type startupDomain struct {
	v      *virt.Client
	before map[string]string
}

func (d startupDomain) State(ctx context.Context, id string) (string, error) {
	raw, e := d.v.Call(ctx, "--readonly", "domstate", id)
	return strings.TrimSpace(string(raw)), e
}
func (d startupDomain) Owned(ctx context.Context, ids []string) error {
	return CheckStartupOwnership(ctx, d.v, ids)
}
func CheckStartupOwnership(ctx context.Context, v *virt.Client, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	known, e := v.Call(ctx, "--readonly", "list", "--all", "--uuid")
	if e != nil {
		return e
	}
	present := strings.Fields(string(known))
	for _, id := range ids {
		if !slices.Contains(present, id) {
			return errors.New("startup VM is missing: " + id)
		}
	}
	raw, e := v.Call(ctx, "--readonly", "list", "--all", "--autostart", "--uuid")
	if e != nil {
		return e
	}
	on := strings.Fields(string(raw))
	for _, id := range ids {
		if slices.Contains(on, id) {
			return errors.New("disable native VM Manager autostart before assigning startup ownership: " + id)
		}
	}
	return nil
}
func (d startupDomain) Start(ctx context.Context, id string) error {
	raw, e := d.v.Call(ctx, "--readonly", "dumpxml", id, "--inactive")
	if e != nil {
		return e
	}
	if d.before[id] != "shut off" || d.before["xml-"+id] != model.Revision(string(raw)) {
		return errors.New("the reviewed VM changed before startup")
	}
	if e = d.Owned(ctx, []string{id}); e != nil {
		return e
	}
	if e = d.v.NoManagedSave(ctx, id); e != nil {
		return e
	}
	_, e = d.v.Call(ctx, "start", id)
	return e
}
func (d startupDomain) Agent(ctx context.Context, id string) error {
	_, e := d.v.Call(ctx, "qemu-agent-command", id, "{\"execute\":\"guest-ping\"}", "--timeout", "2")
	return e
}

func (c *Coordinator) startupOrder(ch model.Change) (startup.Rules, []string, error) {
	if c.StartupRules == nil || !vmID.MatchString(ch.VMID) || ch.Value != "" || ch.Target != "" || ch.Extra != "" || ch.Format != "" {
		return nil, nil, errors.New("invalid startup request")
	}
	rules := c.StartupRules()
	if e := rules.Validate(); e != nil {
		return nil, nil, e
	}
	roots := []string{ch.VMID}
	switch ch.Mode {
	case "dependencies":
	case "array-start":
		roots = rules.Roots(true)
		if len(roots) == 0 || roots[0] != ch.VMID {
			return nil, nil, errors.New("array startup policies changed")
		}
	default:
		return nil, nil, errors.New("invalid startup mode")
	}
	order, e := rules.Order(roots)
	return rules, order, e
}
func (c *Coordinator) reviewStartup(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	rules, order, e := c.startupOrder(ch)
	if e != nil {
		return p, e
	}
	d := startupDomain{v: c.Virt}
	if e = d.Owned(ctx, order); e != nil {
		return p, e
	}
	before := map[string]string{"order": strings.Join(order, ",")}
	resources := []string{"startup-orchestration"}
	for _, vm := range order {
		state, e := d.State(ctx, vm)
		if e != nil {
			return p, e
		}
		if state != "running" && state != "shut off" {
			return p, errors.New("VM is neither running nor fully stopped: " + vm)
		}
		if state == "shut off" {
			if e = c.Virt.NoManagedSave(ctx, vm); e != nil {
				return p, e
			}
		}
		raw, e := c.Virt.Call(ctx, "--readonly", "dumpxml", vm, "--inactive")
		if e != nil {
			return p, e
		}
		x, _, e := virt.Parse(string(raw))
		if e != nil || x.UUID != vm {
			return p, errors.New("startup VM identity changed")
		}
		before[vm] = state
		before["name-"+vm] = x.Name
		before["xml-"+vm] = model.Revision(string(raw))
		resources = append(resources, "vm:"+vm)
	}
	encoded, _ := json.Marshal(before)
	policy, _ := json.Marshal(rules)
	return model.Plan{ID: id, Change: ch, Resources: resources, Before: before, Revision: model.Revision(string(encoded), string(policy), ch.Mode, id), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Start the reviewed VMs in dependency order and wait for each readiness check."}, nil
}
func (c *Coordinator) runStartup(ctx context.Context, j model.Job, cp func(string) error) (string, string, error) {
	p := j.Plan
	review, e := c.reviewStartup(ctx, p.Change, p.ID)
	if e != nil || review.Revision != p.Revision {
		return "", "", errors.New("startup policies or VMs changed")
	}
	r, order, e := c.startupOrder(p.Change)
	if e != nil {
		return "", "", e
	}
	if e = r.Run(ctx, order, startupDomain{v: c.Virt, before: p.Before}, cp); e != nil {
		return "", "", e
	}
	return "STARTUP_COMPLETED", "The reviewed VMs reached their configured readiness checks.", nil
}
func (c *Coordinator) inspectStartup(ctx context.Context, j model.Job) (map[string]any, error) {
	states := map[string]string{}
	var known []string
	if j.Plan.Change.Kind == maintenanceKind {
		var err error
		known, err = c.Virt.RegisteredIDs(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, id := range strings.Split(j.Plan.Before["order"], ",") {
		if !vmID.MatchString(id) {
			return nil, errors.New("invalid recorded startup order")
		}
		if j.Plan.Change.Kind == maintenanceKind && !slices.Contains(known, id) {
			states[id] = "missing"
			continue
		}
		state, e := (startupDomain{v: c.Virt}).State(ctx, id)
		if e != nil {
			return nil, e
		}
		states[id] = state
	}
	b, _ := json.Marshal(states)
	return map[string]any{"outcomes": states, "canResolve": true, "revision": model.Revision(j.ID, string(b), j.Stage)}, nil
}
