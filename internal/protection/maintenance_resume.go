// SPDX-License-Identifier: GPL-2.0-only
package protection

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/startup"
)

type maintenanceTimeout struct {
	*startup.Blocked
	remaining []string
}

func (b maintenanceTimeout) UnstartedVMs() []string { return b.remaining }

// Earlier maintenance jobs stored a canonical timeout message and an ordered list
// of immutable UUIDs. Accept only an exact, unambiguous match to a suffix of that list.
func unstartedAfterTimeout(j model.Job, order []string, rules startup.Rules) ([]string, error) {
	if j.MaintenanceTimes != nil {
		return j.NotStarted, nil
	}
	id, ok := strings.CutPrefix(j.Stage, "waiting_")
	if !ok || j.Plan.Change.Mode != "graceful" {
		return nil, errors.New("This task did not record the remaining VMs.")
	}
	r, ok := rules[id]
	if !ok {
		r = startup.Rule{Ready: "running", Timeout: 60}
	}
	prefix := fmt.Sprintf("%s did not pass the %s readiness check within %d seconds. No further VMs were started.", j.Plan.Before["name-"+id], r.Ready, r.Timeout)
	if j.Message == prefix {
		return nil, nil
	}
	var names []string
	for _, vm := range order {
		names = append(names, j.Plan.Before["name-"+vm])
	}
	for i := range order {
		if prefix+" Not started: "+strings.Join(names[i:], ", ")+"." == j.Message {
			return order[i:], nil
		}
	}
	return nil, errors.New("The remaining VMs could not be verified from this older task.")
}

func (c *Coordinator) reviewMaintenanceResume(ctx context.Context, ch model.Change, id string, rules startup.Rules) (model.Plan, error) {
	var empty model.Plan
	key, err := hex.DecodeString(ch.Target)
	if err != nil || len(key) != 16 || c.MaintenanceJob == nil || ch != (model.Change{Kind: maintenanceKind, Mode: "resume", VMID: ch.VMID, Target: ch.Target}) {
		return empty, errors.New("Invalid maintenance continuation.")
	}
	source, err := c.MaintenanceJob(ch.Target)
	if err != nil {
		return empty, err
	}
	if source.State != "failed" || source.Code != "STARTUP_BLOCKED" || source.Plan.Change.Kind != maintenanceKind || source.Plan.Change.VMID != ch.VMID || !strings.HasPrefix(source.Stage, "waiting_") {
		return empty, errors.New("Only a confirmed readiness timeout can be continued.")
	}
	if source.MaintenanceNext != "" {
		child, e := c.MaintenanceJob(source.MaintenanceNext)
		if e != nil {
			return empty, e
		}
		if child.Plan.ID != id && child.State != "cancelled" && !(child.State == "failed" && child.Stage == "preflight") {
			return empty, errors.New("A continuation already exists. Open its task to see the outcome.")
		}
	}
	before := maps.Clone(source.Plan.Before)
	if before["policy"] != policyRevision(rules) {
		var previous startup.Rules
		if json.Unmarshal([]byte(before["checks"]), &previous) == nil {
			for _, vm := range slices.Sorted(maps.Keys(previous)) {
				if !slices.Equal(previous[vm].After, rules[vm].After) {
					return empty, fmt.Errorf("Startup dependencies changed for %s. Review the current startup plan.", before["name-"+vm])
				}
			}
		}
		return empty, errors.New("Startup dependencies or readiness settings changed since this task. Review the current startup plan.")
	}
	scope, err := orderedMaintenance(strings.Split(before["order"], ","), rules)
	if err != nil {
		return empty, err
	}
	eligible, err := unstartedAfterTimeout(source, scope.starts, rules)
	if err != nil {
		return empty, err
	}
	if err = CheckStartupOwnership(ctx, c.Virt, scope.managed); err != nil {
		return empty, err
	}
	d := startupDomain{v: c.Virt}
	for _, vm := range scope.observers {
		state, err := d.State(ctx, vm)
		if err != nil || state != "shut off" {
			return empty, fmt.Errorf("Select the running dependent or verify its state: %s", vm)
		}
	}
	persistent, err := c.Virt.Call(ctx, "--readonly", "list", "--all", "--persistent", "--uuid")
	if err != nil {
		return empty, err
	}
	defined := strings.Fields(string(persistent))
	var remaining, running []string
	for _, vm := range scope.required {
		name := before["name-"+vm]
		v, e := c.Virt.VM(ctx, vm)
		if e != nil {
			return empty, e
		}
		if before["xml-"+vm] != model.Revision(v.SavedXML) {
			return empty, fmt.Errorf("Saved configuration changed since maintenance: %s", name)
		}
		switch v.State {
		case "running":
			instance, e := c.Virt.MoveInstance(ctx, vm)
			if e != nil {
				return empty, e
			}
			before["instance-"+vm] = instance
			running = append(running, vm)
		case "shut off":
			if !slices.Contains(defined, vm) {
				return empty, fmt.Errorf("A persistent VM definition is required to restart %s", name)
			}
			if !slices.Contains(eligible, vm) {
				return empty, fmt.Errorf("A VM outside the remaining startup list is now off: %s", name)
			}
			if e = c.Virt.NoManagedSave(ctx, vm); e != nil {
				return empty, e
			}
			before["instance-"+vm] = ""
			remaining = append(remaining, vm)
		default:
			return empty, fmt.Errorf("Cannot continue while %s is %s", name, v.State)
		}
	}
	if len(remaining) == 0 {
		return empty, errors.New("All reviewed VMs are already running. No startup is needed.")
	}
	for _, vm := range running {
		r, ok := rules[vm]
		if !ok {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
		ready := startup.Probe(attempt, d, vm, r)
		cancel()
		if !ready {
			return empty, fmt.Errorf("%s has not passed the %s readiness check yet.", before["name-"+vm], r.Ready)
		}
	}
	before["remaining"] = strings.Join(remaining, " ")
	before["running"] = strings.Join(running, " ")
	encoded, _ := json.Marshal(before)
	return model.Plan{ID: id, Change: ch, Revision: model.Revision(ch.Target, string(encoded)), Before: before, Resources: slices.Clone(source.Plan.Resources), Expires: time.Now().UTC().Add(2 * time.Minute), Summary: "Start the remaining VMs in the reviewed order."}, nil
}
