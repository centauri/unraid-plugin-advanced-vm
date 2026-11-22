// SPDX-License-Identifier: GPL-2.0-only
package jobs

import (
	"context"
	"errors"
	"strings"
	"time"
	"unraid-advanced-vm/internal/model"
)

// CheckpointedWorkflow performs multi-stage storage operations. A durable stage
// must precede its side effect. Interrupted jobs are inspected, never replayed.
type CheckpointedWorkflow interface {
	SupportsWorkflow(string) bool
	CheckWorkflow(context.Context, model.Plan) error
	RunWorkflow(context.Context, model.Job, func(string) error) (string, string, error)
	InspectWorkflow(context.Context, model.Job) (map[string]any, error)
}

func (e *Engine) workflow(kind string) (CheckpointedWorkflow, bool) {
	b, ok := e.Backend.(CheckpointedWorkflow)
	return b, ok && b.SupportsWorkflow(kind)
}
func (e *Engine) runWorkflow(ctx context.Context, j model.Job, b CheckpointedWorkflow) {
	if err := b.CheckWorkflow(ctx, j.Plan); err != nil {
		if j.Plan.Change.Kind == "maintenance.run" {
			e.record(&j, "failed", "preflight", "STATE_CHANGED", err.Error())
			return
		}
		e.record(&j, "failed", "preflight", "STATE_CHANGED", "The reviewed sources or destination changed before execution. No storage work was started.")
		return
	}
	checkpoint := func(stage string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if stage == "external_copy_verified" && j.Plan.Change.Kind == "backup.copy" && j.Plan.Change.Mode == "external" {
			verified := time.Now().UTC()
			j.CopyVerifiedAt = &verified
		}
		if j.Plan.Change.Kind == "maintenance.run" {
			event, vm, ok := strings.Cut(stage, "_")
			if ok {
				j.NoteMaintenance(vm, event, time.Now())
			}
		}
		if !e.record(&j, "running", stage, "", "") {
			return errors.New("durable workflow checkpoint failed")
		}
		return nil
	}
	code, message, err := b.RunWorkflow(ctx, j, checkpoint)
	// A failed journal write stops admission. Do not attempt later stages or claim
	// a terminal outcome that the journal could not record.
	e.mu.Lock()
	fault := e.fault
	e.mu.Unlock()
	if fault != nil {
		return
	}
	if j.Plan.Change.Kind == "nic.bridge" || j.Plan.Change.Kind == "nic.reconnect" {
		if (code == "BRIDGE_PARTIAL" || code == "NETWORK_PARTIAL") && err != nil && j.Plan.Change.Mode == "both" {
			j.LiveVerified = true
			e.record(&j, "partial", j.Stage, code, message)
			return
		}
		if (code == "BRIDGE_VERIFIED" || code == "NETWORK_RECONNECTED") && err == nil {
			j.LiveVerified = j.Plan.Change.Mode != "config"
			j.SavedVerified = j.Plan.Change.Mode != "live"
			e.record(&j, "succeeded", "complete", code, message)
			return
		}
	}
	if j.Plan.Change.Kind == "backup.copy" && code == "CLOUD_RETENTION_PARTIAL" && err != nil {
		e.record(&j, "partial", j.Stage, code, message)
		return
	}
	if code == "RUNTIME_PARTIAL" && err != nil && j.Plan.Change.Mode == "both" {
		j.LiveVerified = true
		e.record(&j, "partial", j.Stage, code, message)
		return
	}
	if code == "RUNTIME_VERIFIED" && err == nil {
		j.LiveVerified = j.Plan.Change.Mode != "config"
		j.SavedVerified = j.Plan.Change.Mode != "live"
		e.record(&j, "succeeded", "complete", code, message)
		return
	}
	if err != nil {
		var outcome interface{ ConfirmedFailure() (string, string) }
		if errors.As(err, &outcome) {
			code, msg := outcome.ConfirmedFailure()
			var blocked interface{ UnstartedVMs() []string }
			if errors.As(err, &blocked) {
				now := time.Now()
				j.NotStarted = blocked.UnstartedVMs()
				j.NoteMaintenance(strings.TrimPrefix(j.Stage, "waiting_"), "timeout", now)
				for _, vm := range j.NotStarted {
					j.NoteMaintenance(vm, "skipped", now)
				}
			}
			e.record(&j, "failed", j.Stage, code, msg)
			return
		}
		if j.Plan.Change.Kind == "maintenance.run" {
			e.record(&j, "recovery_required", j.Stage, "MAINTENANCE_INTERRUPTED", err.Error())
			return
		}
		e.record(&j, "recovery_required", j.Stage, "WORKFLOW_UNCERTAIN", "The operation could not verify its complete outcome. Inspect the observed state before retrying.")
		return
	}
	if code == "USB_VERIFIED" {
		j.LiveVerified = j.Plan.Change.Mode == "live"
		j.SavedVerified = j.Plan.Change.Mode == "config"
		e.record(&j, "succeeded", "complete", code, message)
		return
	}
	if code == "STORAGE_DEVICE_VERIFIED" {
		j.LiveVerified = j.Plan.Change.Mode == "both"
		j.SavedVerified = true
		e.record(&j, "succeeded", "complete", code, message)
		return
	}
	if code == "POWER_VERIFIED" || code == "VM_INFO_SAVED" {
		j.LiveVerified = code == "POWER_VERIFIED"
		j.SavedVerified = code == "VM_INFO_SAVED"
		e.record(&j, "succeeded", "complete", code, message)
		return
	}
	if code == "HARDWARE_SAVED" && (j.Plan.Change.Kind == "numa.layout" || j.Plan.Change.Kind == "platform.prepare" || j.Plan.Change.Kind == "pci.group" || j.Plan.Change.Kind == "cpu.feature" || j.Plan.Change.Kind == "hardware.edit" || j.Plan.Change.Kind == "pcie.prepare" || j.Plan.Change.Kind == "boot.first" || j.Plan.Change.Kind == "cpu.assign" || j.Plan.Change.Kind == "memory.assign" || j.Plan.Change.Kind == "nic.source") && j.Plan.Change.Mode == "config" {
		j.SavedVerified = true
		e.record(&j, "succeeded", "complete", code, message)
		return
	}
	if code != "MAINTENANCE_COMPLETED" && code != "EXTERNAL_CHAIN_VERIFIED" && code != "INCREMENTAL_CHAIN_VERIFIED" && code != "INCREMENTAL_PRUNED" && code != "INCREMENTAL_COMPLETED" && code != "INCREMENTAL_MATERIALIZED" && code != "FILES_RECOVERED" && code != "BACKUP_RETRIEVED" && code != "BACKUP_COPIED" && code != "RESTORE_BOOT_TESTED" && code != "VM_RELOCATED" && code != "CAPACITY_PREPARED" && code != "HOTPLUG_VERIFIED" && code != "DISK_RELOCATED" && code != "VM_IMPORTED" && code != "VM_EXPORTED" && code != "STARTUP_COMPLETED" && code != "INSTANCE_DEFINED" && code != "TEMPLATE_CREATED" && code != "SNAPSHOT_RESTORED" && code != "SNAPSHOT_CREATED" && code != "SNAPSHOT_PRUNED" && code != "BACKUP_COMPLETED" && code != "RESTORE_STAGED" && code != "RESTORE_DEFINED" {
		e.record(&j, "recovery_required", j.Stage, "INVALID_RESULT", "The workflow returned an unsupported result; inspect recovery state.")
		return
	}
	if e.record(&j, "succeeded", "complete", code, message) {
		e.releaseRollbackProof(j)
	}
}

func (e *Engine) ReconcileRollback(ctx context.Context, id, revision string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active || e.draining || e.fault != nil {
		return errors.New("task service is busy or unavailable")
	}
	j, err := e.Store.Get(id)
	if err != nil {
		return err
	}
	if j.Plan.Change.Kind != "snapshot.restore" || j.State != "recovery_required" {
		return errors.New("task is not an interrupted snapshot restore")
	}
	backend, ok := e.Backend.(interface {
		ReconcileRollback(context.Context, model.Job, string) (bool, error)
	})
	if !ok {
		return errors.New("rollback recovery unavailable")
	}
	finished, err := backend.ReconcileRollback(ctx, j, revision)
	if err != nil {
		return err
	}
	j.Updated = time.Now().UTC()
	if finished {
		j.State = "succeeded"
		j.Stage = "registration_verified"
		j.Code = "SNAPSHOT_RESTORED"
		j.Message = "Restored disks and pre-restore point registration verified."
	} else {
		j.State = "failed"
		j.Stage = "preparation_closed"
		j.Code = "RESTORE_NOT_APPLIED"
		j.Message = "The original disk mapping was verified. Any staged copies were retained."
	}
	if err = e.Store.Update(j); err != nil {
		return err
	}
	e.releaseRollbackProof(j)
	if e.OnOutcome != nil {
		e.OnOutcome(j)
	}
	return nil
}

func (e *Engine) releaseRollbackProof(j model.Job) {
	if j.Plan.Change.Kind == "snapshot.restore" {
		if b, ok := e.Backend.(interface{ ReleaseRollbackProof(model.Job) }); ok {
			b.ReleaseRollbackProof(j)
		}
	}
}

func (e *Engine) ReconcileMove(ctx context.Context, id, revision, action string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active || e.draining || e.fault != nil {
		return errors.New("task service is busy or unavailable")
	}
	j, err := e.Store.Get(id)
	if err != nil {
		return err
	}
	if j.State == "recovery_required" && j.Plan.Change.Kind == "vm.relocate" && action == "finish_handover" {
		b, ok := e.workflow("vm.relocate")
		if !ok {
			return errors.New("offline move recovery unavailable")
		}
		inspection, err := b.InspectWorkflow(ctx, j)
		if err != nil {
			return err
		}
		if inspection["revision"] != revision || inspection["canFinishHandover"] != true {
			return errors.New("inspect both hosts before finishing the handover")
		}
		if len(e.queue) == cap(e.queue) {
			return errors.New("task queue is full")
		}
		j.Stage = "repair_finish_handover"
		j.State = "running"
		j.Updated = time.Now().UTC()
		if err = e.Store.Update(j); err != nil {
			return err
		}
		e.queue <- j
		return nil
	}
	if j.State != "recovery_required" || j.Plan.Change.Kind != "disk.relocate" || (action != "cancel_mirror" && action != "save_pivot") {
		return errors.New("invalid relocation recovery")
	}
	backend, ok := e.Backend.(interface {
		ReconcileMove(context.Context, model.Job, string, string) error
	})
	if !ok {
		return errors.New("relocation recovery unavailable")
	}
	j.Stage = "repair_" + action
	j.Updated = time.Now().UTC()
	if err = e.Store.Update(j); err != nil {
		return err
	}
	if err = backend.ReconcileMove(ctx, j, revision, action); err != nil {
		return err
	}
	j.State, j.Code, j.Message = "cancelled", "MIRROR_CANCELLED", "Verified the original active and saved paths. The staging file was retained."
	if action == "save_pivot" {
		j.State, j.Code, j.Message = "succeeded", "DISK_RELOCATED", "Verified the relocated active and saved disk. The original file was retained."
	}
	j.Stage = "recovery_verified"
	j.Updated = time.Now().UTC()
	if err = e.Store.Update(j); err != nil {
		return err
	}
	if e.OnOutcome != nil {
		e.OnOutcome(j)
	}
	return nil
}
