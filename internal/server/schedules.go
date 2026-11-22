// SPDX-License-Identifier: GPL-2.0-only
package server

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unraid-advanced-vm/internal/backupcopy"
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
		var notice scheduler.RestoreNotice
		pool := a.schedulePool
		s := a.Settings.Get()
		if a.schedules != nil && s.Enabled && s.Notifications && !time.Now().Before(a.noticeRetry) {
			n, err := a.schedules.Store.NextRestoreNotice()
			if err == nil {
				notice = n
			} else if !errors.Is(err, sql.ErrNoRows) {
				a.scheduleError = err.Error()
			}
		}
		a.mu.Unlock()
		if notice.ID != "" {
			delivery, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := a.notices.DeliverRestore(delivery, notice.ID, strings.TrimPrefix(notice.Slot, "restore:"), notice.Recovered)
			cancel()
			a.mu.Lock()
			if a.schedules != nil && a.schedulePool == pool {
				if err == nil {
					err = a.schedules.Store.AckRestoreNotice(notice.ID)
				}
				if err != nil {
					a.noticeRetry = time.Now().Add(5 * time.Minute)
				}
			}
			a.mu.Unlock()
		}
	}
}
func (a *API) tickSchedules(ctx context.Context, now time.Time) error {
	s := a.Settings.Get()
	if a.draining {
		return nil
	}
	if len(s.BackupSchedules)+len(s.SnapshotSchedules)+len(s.CopySchedules)+len(s.RestoreTestSchedules) == 0 {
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
		a.schedules = &scheduler.Runner{Store: store, NotifyEnabled: func() bool { return a.Settings.Get().Notifications }, RestoreOutcome: a.restoreOutcome, Dispatch: a.dispatchSchedule, OnSkip: func(spec scheduler.Spec, run scheduler.Run) {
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

func (a *API) restoreOutcome(spec scheduler.Spec, key string) (time.Time, error) {
	if err := a.ensure(); err != nil {
		return time.Time{}, err
	}
	j, err := a.engine.Store.ByKey(key)
	if err != nil {
		return time.Time{}, err
	}
	ch := j.Plan.Change
	if j.State != "succeeded" || j.Code != "RESTORE_BOOT_TESTED" || ch.VMID != spec.VMID || ch.Kind != "restore.external-test" || ch.Mode != "external" || ch.Value != spec.Destination || ch.Extra != spec.Check {
		return time.Time{}, nil
	}
	for _, target := range a.Settings.Get().BackupTargets {
		if target.ID == spec.Destination && backupcopy.Revision(target) == j.Plan.Before["targetRevision"] {
			return j.Updated, nil
		}
	}
	return time.Time{}, nil
}

// Only complete captures may use the VM's explicit downtime policy.
func (a *API) scheduledChange(ctx context.Context, spec scheduler.Spec, due time.Time) (model.Change, error) {
	change, err := spec.Occurrence(due)
	if err == nil && spec.IsRestoreTest() {
		s := a.Settings.Get()
		c := protection.Coordinator{CopyTargets: func() []backupcopy.Target { return s.BackupTargets }, StateDirectory: func() string { return s.StateDirectory }}
		change.Target, err = c.LatestRestoreSet(ctx, spec.Destination, spec.VMID, time.Now().UTC(), spec.MaxAgeDays)
		return change, err
	}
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
	if spec.IsRestoreTest() {
		deadline = run.Due.Add(time.Duration(spec.WindowMinutes) * time.Minute)
	}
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
	health := []scheduler.RestoreHealth{}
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
		health, e = a.schedules.Store.RestoreHealth()
		if e != nil {
			return nil, e
		}
		runs, e = a.schedules.Store.Runs(false)
		if e != nil {
			return nil, e
		}
		for _, spec := range s.Schedules() {
			state, e := a.schedules.Store.Get(spec.Slot())
			if e == nil {
				state.VMID = spec.VMID
				if spec.IsRestoreTest() {
					state.Kind = "restore"
				}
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
	return map[string]any{"snapshotWritable": a.snapshotWritable(), "restoreHealth": health, "states": states, "runs": runs, "error": a.scheduleError, "paused": paused, "initialized": a.schedules != nil && a.schedulePool == s.StateDirectory}, nil
}
