// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
)

const maintenanceKind = "maintenance.run"

type maintenanceSet struct {
	starts, required, observers, managed []string
}

// The client authorizes an explicit shutdown list. Independently check its order,
// every required ancestor and each dependent just outside that boundary.
func maintenanceScope(ch model.Change, rules startup.Rules) (maintenanceSet, error) {
	var m maintenanceSet

	m.starts = strings.Split(ch.Value, ",")
	revisions := strings.Split(ch.Target, ",")
	if len(m.starts) > 64 || len(revisions) != len(m.starts) || ch.Mode != "graceful" || ch.VMID != m.starts[0] || ch != (model.Change{Kind: maintenanceKind, Mode: "graceful", VMID: ch.VMID, Target: ch.Target, Value: ch.Value}) {
		return m, errors.New("Invalid maintenance plan.")
	}
	for _, rev := range revisions {
		if rev == "" {
			return m, errors.New("Missing maintenance configuration revision.")
		}
	}
	return orderedMaintenance(m.starts, rules)
}

func orderedMaintenance(starts []string, rules startup.Rules) (maintenanceSet, error) {
	m := maintenanceSet{starts: starts}
	if err := rules.Validate(); err != nil {
		return m, err
	}
	if len(starts) == 0 || len(starts) > 64 {
		return m, errors.New("Invalid maintenance participants.")
	}
	seen := map[string]bool{}
	var roots, independent []string
	for _, id := range m.starts {
		if !vmID.MatchString(id) || seen[id] {
			return m, errors.New("Invalid maintenance VM or revision.")
		}
		seen[id] = true
		if _, ok := rules[id]; ok {
			roots = append(roots, id)
		} else {
			independent = append(independent, id)
		}
	}
	all, err := rules.Order(rules.Roots(false))
	if err != nil {
		return m, err
	}
	var sorted []string
	for _, id := range all {
		if seen[id] {
			sorted = append(sorted, id)
			continue
		}
		for _, dep := range rules[id].After {
			if seen[dep] {
				m.observers = append(m.observers, id)
				break
			}
		}
	}
	if !slices.Equal(append(sorted, independent...), m.starts) {
		return m, errors.New("Startup dependencies changed. Review the maintenance order again.")
	}
	m.managed, err = rules.Order(roots)
	for _, id := range all {
		if slices.Contains(m.managed, id) {
			m.required = append(m.required, id)
		}
	}
	m.required = append(m.required, independent...)
	return m, err
}

func policyRevision(r startup.Rules) string {
	b, _ := json.Marshal(r)
	return model.Revision(string(b))
}

func (c *Coordinator) reviewMaintenance(ctx context.Context, ch model.Change, id string) (model.Plan, error) {
	var p model.Plan
	if c.MaintenanceEnabled == nil || !c.MaintenanceEnabled() || c.StartupRules == nil {
		return p, errors.New("Maintenance execution is disabled.")
	}
	rules := c.StartupRules()
	if ch.Mode == "resume" {
		return c.reviewMaintenanceResume(ctx, ch, id, rules)
	}
	m, err := maintenanceScope(ch, rules)
	if err != nil {
		return p, err
	}
	if err = CheckStartupOwnership(ctx, c.Virt, m.managed); err != nil {
		return p, err
	}
	persistent, err := c.Virt.Call(ctx, "--readonly", "list", "--all", "--persistent", "--uuid")
	if err != nil {
		return p, err
	}
	defined := strings.Fields(string(persistent))
	for _, vm := range m.starts {
		if !slices.Contains(defined, vm) {
			return p, fmt.Errorf("A persistent VM definition is required to restart %s", vm)
		}
	}
	checks := startup.Rules{}
	for _, vm := range m.managed {
		checks[vm] = rules[vm]
	}
	encodedChecks, _ := json.Marshal(checks)
	d := startupDomain{v: c.Virt}
	before := map[string]string{"order": ch.Value, "policy": policyRevision(rules), "checks": string(encodedChecks)}
	resources := []string{"startup-orchestration"}
	for _, vm := range m.observers {
		state, e := d.State(ctx, vm)
		if e != nil || state != "shut off" {
			return p, fmt.Errorf("Select the running dependent or verify its state: %s", vm)
		}
		resources = append(resources, "vm:"+vm)
	}
	revisions := strings.Split(ch.Target, ",")
	for _, vm := range m.required {
		v, e := c.Virt.VM(ctx, vm)
		if e != nil {
			return p, e
		}
		if v.State != "running" || v.Active == nil {
			return p, fmt.Errorf("Required VM is not running: %s", v.Name)
		}
		def := v.Active
		if pos := slices.Index(m.starts, vm); pos >= 0 {
			rev := v.DiskDeviceRevision
			if rev == "" {
				rev = v.Revision
			}
			if rev != revisions[pos] {
				return p, fmt.Errorf("VM changed since selection: %s", v.Name)
			}
			def = &v.Saved
			if e = c.Virt.NoManagedSave(ctx, vm); e != nil {
				return p, e
			}
		}
		if rules[vm].Ready == "agent" && !def.Hotplug.Agent {
			return p, fmt.Errorf("Missing guest agent channel: %s", v.Name)
		}
		instance, e := c.Virt.MoveInstance(ctx, vm)
		if e != nil {
			return p, e
		}
		before["instance-"+vm] = instance
		before["xml-"+vm] = model.Revision(v.SavedXML)
		before["name-"+vm] = v.Name
		resources = append(resources, "vm:"+vm)
	}
	encoded, _ := json.Marshal(before)
	return model.Plan{ID: id, Change: ch, Resources: resources, Before: before, Revision: model.Revision(string(encoded), ch.Target), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Gracefully stop and restart the reviewed VMs in dependency order."}, nil
}

func (c *Coordinator) runMaintenance(ctx context.Context, j model.Job, mark func(string) error) (string, string, error) {
	p := j.Plan
	rules := c.StartupRules()
	m, err := orderedMaintenance(strings.Split(p.Before["order"], ","), rules)
	if err != nil {
		return "", "", err
	}
	d := startupDomain{v: c.Virt}
	instances := map[string]string{}
	for _, id := range m.required {
		instances[id] = p.Before["instance-"+id]
	}
	for _, id := range m.observers {
		instances[id] = ""
	}
	// Check external edits before every power command. An unselected prerequisite
	// can be observed but this task never starts it on the user's behalf.
	guard := func(id string) error {
		if !c.MaintenanceEnabled() || policyRevision(c.StartupRules()) != p.Before["policy"] {
			return errors.New("Maintenance settings changed during execution.")
		}
		if e := CheckStartupOwnership(ctx, c.Virt, m.managed); e != nil {
			return e
		}
		for vm, instance := range instances {
			st, e := d.State(ctx, vm)
			if e != nil {
				return e
			}
			if instance == "" && st == "shut off" {
				continue
			}
			if instance != "" && st == "running" {
				if actual, e := c.Virt.MoveInstance(ctx, vm); e == nil && actual == instance {
					continue
				}
			}
			return fmt.Errorf("VM power state or instance changed during maintenance: %s", vm)
		}
		persistent, e := c.Virt.Call(ctx, "--readonly", "list", "--all", "--persistent", "--uuid")
		if e != nil {
			return e
		}
		if !slices.Contains(strings.Fields(string(persistent)), id) {
			return errors.New("The persistent VM definition disappeared.")
		}
		raw, e := c.Virt.Call(ctx, "--readonly", "dumpxml", id, "--inactive")
		if e != nil {
			return e
		}
		if model.Revision(string(raw)) != p.Before["xml-"+id] {
			return fmt.Errorf("Saved configuration changed: %s", p.Before["name-"+id])
		}
		return nil
	}
	stops, starts := m.starts, m.starts
	if p.Change.Mode == "resume" {
		stops = nil
		starts = strings.Fields(p.Before["remaining"])
	}
	for i := len(stops) - 1; i >= 0; i-- {
		id := stops[i]
		if err = guard(id); err != nil {
			return "", "", err
		}
		// Target the reviewed running instance, not a replacement VM with the same UUID.
		mode := "acpi"
		if d.Agent(ctx, id) == nil {
			mode = "agent"
		}
		if err = mark("shutdown_" + id); err != nil {
			return "", "", err
		}
		if _, err = c.Virt.Call(ctx, "shutdown", instances[id], "--mode", mode); err != nil {
			return "", "", fmt.Errorf("Inspect graceful shutdown of %s: %w", p.Before["name-"+id], err)
		}
		if err = c.Virt.WaitPower(ctx, id, "shut off"); err != nil {
			return "", "", fmt.Errorf("Graceful shutdown was not verified for %s. Inspect the VMs before continuing: %w", p.Before["name-"+id], err)
		}
		instances[id] = ""
		if err = mark("stopped_" + id); err != nil {
			return "", "", err
		}
	}
	wait := func(id string) error {
		rule, ok := rules[id]
		if !ok {
			rule = startup.Rule{Ready: "running", Timeout: 60}
		}
		if err := mark("waiting_" + id); err != nil {
			return err
		}
		if startup.WaitReady(ctx, d, id, rule) {
			return mark("ready_" + id)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		message := fmt.Sprintf("%s did not pass the %s readiness check within %d seconds. No further VMs were started.", p.Before["name-"+id], rule.Ready, rule.Timeout)
		var remaining, names []string
		for _, vm := range starts {
			if instances[vm] == "" {
				remaining = append(remaining, vm)
				names = append(names, p.Before["name-"+vm])
			}
		}
		if len(remaining) > 0 {
			message += " Not started: " + strings.Join(names, ", ") + "."
		}
		return maintenanceTimeout{&startup.Blocked{Message: message}, remaining}
	}
	for _, id := range m.required {
		for _, parent := range rules[id].After {
			if err = wait(parent); err != nil {
				return "", "", err
			}
		}
		if slices.Contains(starts, id) {
			if err = guard(id); err != nil {
				return "", "", err
			}
			if err = c.Virt.NoManagedSave(ctx, id); err != nil {
				return "", "", err
			}
			if err = mark("starting_" + id); err != nil {
				return "", "", err
			}
			if _, err = c.Virt.Call(ctx, "start", id); err != nil {
				return "", "", fmt.Errorf("Inspect startup of %s: %w", p.Before["name-"+id], err)
			}
			instance, e := c.Virt.MoveInstance(ctx, id)
			if e != nil {
				return "", "", e
			}
			if instance == p.Before["instance-"+id] {
				return "", "", errors.New("VM restart identity could not be verified.")
			}
			instances[id] = instance
			if err = mark("started_" + id); err != nil {
				return "", "", err
			}
		}
		if err = wait(id); err != nil {
			return "", "", err
		}
	}
	if err = guard(m.starts[0]); err != nil {
		return "", "", err
	}
	if p.Change.Mode == "resume" {
		return "MAINTENANCE_COMPLETED", "The remaining VMs started and passed their readiness checks.", nil
	}
	return "MAINTENANCE_COMPLETED", "The reviewed VMs restarted in order and passed their readiness checks.", nil
}
