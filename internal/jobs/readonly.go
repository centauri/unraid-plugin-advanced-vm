// SPDX-License-Identifier: GPL-2.0-only
package jobs

import (
	"context"
	"errors"
	"unraid-advanced-vm/internal/model"
)

// ReadOnlyWorkflow is deliberately limited to observations. It may persist task
// state through the engine, but must never mutate the VM or observed artifacts.
// Mutating backup/restore workflows need a separate checkpointed coordinator.
type ReadOnlyWorkflow interface {
	SupportsReadOnly(string) bool
	CheckReadOnly(context.Context, model.Plan) error
	RunReadOnly(context.Context, model.Plan) (string, string, error)
	InspectReadOnly(context.Context, model.Plan) (map[string]any, error)
}

func (e *Engine) readOnly(kind string) (ReadOnlyWorkflow, bool) {
	b, ok := e.Backend.(ReadOnlyWorkflow)
	return b, ok && b.SupportsReadOnly(kind)
}
func (e *Engine) SubmitReadOnly(ctx context.Context, id, key string) (model.Job, error) {
	return e.submit(ctx, id, key, true)
}
func (e *Engine) runReadOnly(ctx context.Context, j model.Job, b ReadOnlyWorkflow) {
	if err := b.CheckReadOnly(ctx, j.Plan); err != nil {
		e.record(&j, "failed", "preflight", "STATE_CHANGED", "Backup metadata changed or became unavailable before verification.")
		return
	}
	if !e.record(&j, "running", "integrity_read", "", "") {
		return
	}
	code, message, err := b.RunReadOnly(ctx, j.Plan)
	if err != nil {
		if ctx.Err() != nil {
			e.record(&j, "failed", "integrity_interrupted", "CHECK_INTERRUPTED", "Integrity checking was interrupted. No integrity result was established and no backup files were changed.")
		} else {
			e.record(&j, "failed", "integrity_failed", "INTEGRITY_FAILED", "Backup integrity could not be established. Inspect file availability, recorded sizes and checksums.")
		}
		return
	}
	if code != "INTEGRITY_CHECKED" {
		e.record(&j, "failed", "integrity_failed", "INVALID_RESULT", "The verification adapter returned an unsupported result.")
		return
	}
	e.record(&j, "succeeded", "integrity_checked", code, message)
}
func requireReadOnly(e *Engine, p model.Plan) error {
	if _, ok := e.readOnly(p.Change.Kind); !ok {
		return errors.New("this submission endpoint accepts read-only verification tasks only")
	}
	return nil
}
