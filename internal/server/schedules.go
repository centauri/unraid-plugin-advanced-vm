// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"errors"
	"strings"
	"time"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/model"
	"unraid-advanced-vm/internal/protection"
	"unraid-advanced-vm/internal/scheduler"
)

func (a *API) RunSchedules(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		a.mu.Lock()
		tickCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		e := a.tickSchedules(tickCtx, time.Now().UTC())
		cancel()
		a.scheduleError = ""
		if e != nil {
			a.scheduleError = e.Error()
		}
		a.mu.Unlock()
	}
}
func (a *API) tickSchedules(ctx context.Context, now time.Time) error {
	s := a.Settings.Get()
	if a.draining {
		return nil
	}
	if len(s.BackupSchedules)+len(s.SnapshotSchedules)+len(s.CopySchedules) == 0 {
		if a.schedules != nil {
			if err := a.schedules.Tick(ctx, nil, now, "The shared backup schedule was removed."); err != nil {
				return err
			}
			a.schedules.Store.Close()
			a.schedules = nil
		}
		return nil
	}
	if !a.Compatible {
		return errors.New("scheduler requires a supported Unraid host")
	}
	if a.schedules == nil || a.schedulePool != s.StateDirectory {
		store, e := scheduler.Open(s.StateDirectory)
		if e != nil {
			return e
		}
		if a.schedules != nil {
			a.schedules.Store.Close()
		}
		a.schedulePool = s.StateDirectory
		a.schedules = &scheduler.Runner{Store: store, Dispatch: a.dispatchSchedule, OnSkip: func(spec scheduler.Spec, run scheduler.Run) {
			topic := "Backup"
			if spec.IsCopy() {
				topic = "External copy"
			}
			if spec.IsSnapshot() {
				topic = "Snapshot"
			}
			a.notices.Offer(host.Notice{Event: "Advanced VM " + model.Revision(run.Key)[:32], Subject: topic + " schedule skipped", Description: "Open schedule activity in Advanced VM for the reason.", Severity: "warning"})
		}, Lookup: func(key string) (string, error) {
			if e := a.ensure(); e != nil {
				return "", e
			}
			j, e := a.engine.Store.ByKey(key)
			return j.ID, e
		}}
	}
	paused := ""
	if !s.Enabled {
		paused = "Service is disabled."
	} else if !s.AllowChanges {
		paused = "Experimental VM changes are disabled."
	}
	return a.schedules.Tick(ctx, s.Schedules(), now, paused)
}

// Only complete captures may use the VM's explicit downtime policy.
func (a *API) scheduledChange(ctx context.Context, spec scheduler.Spec, due time.Time) (model.Change, error) {
	change, err := spec.Occurrence(due)
	if err == nil && spec.IsCopy() {
		inventory, err := protection.ReadInventory(ctx, a.Settings.Get().BackupDirectory, spec.VMID)
		if err != nil {
			return change, err
		}
		change.Target, err = latestCopySource(inventory, spec.VMID)
		return change, err
	}
	if err != nil || change.Kind != "backup.complete" || a.Settings.Get().BackupShutdownSeconds[change.VMID] == 0 {
		return change, err
	}
	state, err := a.Virt.Call(ctx, "--readonly", "domstate", change.VMID)
	if err == nil && strings.TrimSpace(string(state)) == "running" {
		change.Mode = "graceful-full"
	}
	return change, err
}
func latestCopySource(inventory protection.Inventory, vmID string) (string, error) {
	var latest protection.Summary
	for _, set := range inventory.Sets {
		if set.VMID != vmID || set.Status != "completed" || set.Created == nil || set.CopySource != "" || (set.Mode != "live-disks" && set.Mode != "stopped-full") {
			continue
		}
		if latest.Created == nil || set.Created.After(*latest.Created) || (set.Created.Equal(*latest.Created) && set.ID > latest.ID) {
			latest = set
		}
	}
	if latest.ID == "" {
		return "", errors.New("No completed local standalone backup is available to copy.")
	}
	return latest.ID, nil
}
func (a *API) dispatchSchedule(ctx context.Context, spec scheduler.Spec, run scheduler.Run) (string, error) {
	if e := a.ensure(); e != nil {
		return "", e
	}
	if a.engine.Busy() {
		return "", scheduler.ErrBusy
	}
	change, e := a.scheduledChange(ctx, spec, run.Due)
	if e != nil {
		return "", e
	}
	plan, e := a.engine.Preview(ctx, change)
	if e != nil {
		return "", e
	}
	if spec.IsCopy() && plan.Before["copyState"] == "completed" {
		return "", scheduler.ErrCopyCurrent
	}
	deadline := run.Due.Add(time.Minute)
	if spec.Group != "" {
		deadline, e = scheduler.Next(spec, run.Due, scheduler.Day(spec, run.Due))
		if e != nil {
			return "", e
		}
	}
	now := time.Now()
	if now.Before(run.Due) || !now.Before(deadline) {
		return "", errors.New("Schedule review exceeded its admission window; skipped.")
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	job, e := a.engine.Submit(ctx, plan.ID, run.Key)
	return job.ID, e
}
func (a *API) scheduleStatus() (any, error) {
	states := []scheduler.State{}
	runs := []scheduler.Run{}
	s := a.Settings.Get()
	paused := ""
	if !s.Enabled {
		paused = "Service is disabled."
	} else if !s.AllowChanges {
		paused = "Experimental VM changes are disabled."
	}
	if a.schedules != nil && a.schedulePool == s.StateDirectory {
		var e error
		runs, e = a.schedules.Store.Runs(false)
		if e != nil {
			return nil, e
		}
		for _, spec := range s.Schedules() {
			state, e := a.schedules.Store.Get(spec.Slot())
			if e == nil {
				state.VMID = spec.VMID
				if spec.IsCopy() {
					state.Kind = "copy"
				}
				if spec.IsSnapshot() {
					state.Kind = "snapshot"
				}
				states = append(states, state)
			}
		}
	}
	return map[string]any{"snapshotWritable": a.snapshotWritable(), "states": states, "runs": runs, "error": a.scheduleError, "paused": paused, "initialized": a.schedules != nil && a.schedulePool == s.StateDirectory}, nil
}
