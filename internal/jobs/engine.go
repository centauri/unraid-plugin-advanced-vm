// SPDX-License-Identifier: GPL-2.0-only
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"
	"unraid-advanced-vm/internal/journal"
	"unraid-advanced-vm/internal/model"
)

type Backend interface {
	VM(context.Context, string) (model.VM, error)
	Preview(context.Context, model.Change) (model.Plan, error)
	Apply(context.Context, model.Change, string) error
	Verify(context.Context, model.Change, string) (bool, error)
}
type Engine struct {
	OnOutcome func(model.Job)

	mu       sync.Mutex
	Store    *journal.Store
	Backend  Backend
	plans    map[string]model.Plan
	queue    chan model.Job
	active   bool
	draining bool
	fault    error
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func New(s *journal.Store, b Backend) *Engine {
	return &Engine{Store: s, Backend: b, plans: map[string]model.Plan{}, queue: make(chan model.Job, 32)}
}
func (e *Engine) Start(ctx context.Context) error {
	if err := e.Store.Recover(); err != nil {
		return err
	}
	ctx, e.cancel = context.WithCancel(ctx)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case j := <-e.queue:
				e.run(ctx, j)
			}
		}
	}()
	return nil
}
func (e *Engine) Stop() {
	e.mu.Lock()
	e.draining = true
	e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
	e.wg.Wait()
}
func (e *Engine) Busy() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.active || len(e.queue) > 0 }
func (e *Engine) Preview(ctx context.Context, ch model.Change) (model.Plan, error) {
	p, err := e.Backend.Preview(ctx, ch)
	if err != nil {
		return p, err
	}
	// Bound the retained preview cache independently of the durable journal limit.
	encoded, err := json.Marshal(p)
	if err != nil || len(encoded) > 32<<10 {
		return model.Plan{}, errors.New("operation preview exceeds the supported size limit")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.draining || e.fault != nil {
		return p, errors.New("task service is unavailable")
	}
	now := time.Now()
	for k, v := range e.plans {
		if now.After(v.Expires) {
			delete(e.plans, k)
		}
	}
	if len(e.plans) >= 64 {
		return p, errors.New("too many outstanding previews")
	}
	e.plans[p.ID] = p
	return p, nil
}
func (e *Engine) Submit(ctx context.Context, id, key string) (model.Job, error) {
	return e.submit(ctx, id, key, false)
}
func (e *Engine) submit(ctx context.Context, id, key string, readOnly bool) (model.Job, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var empty model.Job
	if len(key) < 16 || len(key) > 128 {
		return empty, errors.New("invalid idempotency key")
	}
	if j, err := e.Store.ByKey(key); err == nil {
		if readOnly {
			if err := requireReadOnly(e, j.Plan); err != nil {
				return empty, err
			}
		}
		if j.Plan.ID != id {
			return empty, errors.New("idempotency key belongs to another preview")
		}
		return j, nil
	} else if err != sql.ErrNoRows {
		return empty, err
	}
	if e.draining || e.fault != nil {
		return empty, errors.New("task service is unavailable")
	}
	p, ok := e.plans[id]
	if !ok || time.Now().After(p.Expires) {
		return empty, errors.New("preview expired; request a new preview")
	}
	if readOnly {
		if err := requireReadOnly(e, p); err != nil {
			return empty, err
		}
	}
	if len(e.queue) == cap(e.queue) {
		return empty, errors.New("job queue is full")
	}
	var err error
	if backend, ok := e.readOnly(p.Change.Kind); ok {
		err = backend.CheckReadOnly(ctx, p)
	} else if backend, ok := e.workflow(p.Change.Kind); ok {
		err = backend.CheckWorkflow(ctx, p)
	} else {
		v, readErr := e.Backend.VM(ctx, p.Change.VMID)
		err = readErr
		if err == nil && v.RevisionFor(p.Change) != p.Revision {
			err = errors.New("VM configuration changed; request a new preview")
		}
	}
	if err != nil {
		return empty, err
	}
	now := time.Now().UTC()
	j := model.Job{ID: model.ID(), Key: key, Plan: p, State: "queued", Stage: "intent_recorded", Created: now, Updated: now}
	j, err = e.Store.Create(j)
	if err != nil {
		return j, err
	}
	delete(e.plans, id)
	e.queue <- j
	return j, nil
}
func (e *Engine) record(j *model.Job, state, stage, code, msg string) bool {
	j.State = state
	j.Stage = stage
	j.Code = code
	j.Message = msg
	j.Updated = time.Now().UTC()
	if err := e.Store.Update(*j); err != nil {
		e.mu.Lock()
		e.fault = err
		e.mu.Unlock()
		return false
	}
	if e.OnOutcome != nil && (j.Terminal() || j.State == "partial" || j.State == "recovery_required") {
		e.OnOutcome(*j)
	}
	return true
}
func (e *Engine) run(ctx context.Context, j model.Job) {
	e.mu.Lock()
	if e.fault != nil {
		e.mu.Unlock()
		return
	}
	fresh, err := e.Store.Get(j.ID)
	finishing := fresh.Plan.Change.Kind == "vm.relocate" && fresh.State == "running" && fresh.Stage == "repair_finish_handover"
	if err != nil || (fresh.State != "queued" && !finishing) {
		e.mu.Unlock()
		return
	}
	j = fresh
	j.State = "running"
	if !finishing {
		j.Stage = "preflight"
	}
	j.Updated = time.Now().UTC()
	if err = e.Store.Update(j); err != nil {
		e.fault = err
		e.mu.Unlock()
		return
	}
	e.active = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.active = false; e.mu.Unlock() }()
	if finishing {
		b, ok := e.Backend.(interface {
			FinishHostMove(context.Context, model.Plan) error
		})
		if !ok || b.FinishHostMove(ctx, j.Plan) != nil {
			e.record(&j, "recovery_required", j.Stage, "WORKFLOW_UNCERTAIN", "Inspect both hosts again before finishing the handover.")
			return
		}
		e.record(&j, "succeeded", "complete", "VM_RELOCATED", "Source absence and stopped destination registration verified.")
		return
	}
	if backend, ok := e.readOnly(j.Plan.Change.Kind); ok {
		e.runReadOnly(ctx, j, backend)
		return
	}
	if backend, ok := e.workflow(j.Plan.Change.Kind); ok {
		e.runWorkflow(ctx, j, backend)
		return
	}
	v, err := e.Backend.VM(ctx, j.Plan.Change.VMID)
	if err != nil || v.RevisionFor(j.Plan.Change) != j.Plan.Revision {
		e.record(&j, "failed", "preflight", "STATE_CHANGED", "VM state changed before execution; no change was submitted.")
		return
	}
	// Revalidate immediately before mutation, including disk capacity and guest state.
	reviewed, err := e.Backend.Preview(ctx, j.Plan.Change)
	if err != nil {
		e.record(&j, "failed", "preflight", "PRECONDITION_FAILED", "The operation no longer satisfies its preconditions.")
		return
	}
	if j.Plan.Change.Kind == "disk.grow" && j.Plan.Change.Mode == "offline" && !maps.Equal(j.Plan.Before, reviewed.Before) {
		e.record(&j, "failed", "preflight", "STATE_CHANGED", "The reviewed disk file or capacity changed. Request a new preview.")
		return
	}
	if reviewed.Revision != j.Plan.Revision || !sameBefore(j.Plan.BeforeScopes, reviewed.BeforeScopes) {
		e.record(&j, "failed", "preflight", "STATE_CHANGED", "Observed tuning values changed after review; no change was submitted.")
		return
	}
	scopes := []string{j.Plan.Change.Mode}
	if j.Plan.Change.Mode == "both" {
		scopes = []string{"live", "config"}
	}
	for _, scope := range scopes {
		if scope == "config" && j.LiveVerified {
			observed, readErr := e.Backend.VM(ctx, j.Plan.Change.VMID)
			if readErr != nil || observed.SavedXML != v.SavedXML {
				e.record(&j, "partial", "config_preflight", "STATE_CHANGED", "Saved configuration changed after the live action; no saved update was submitted.")
				return
			}
			configChange := j.Plan.Change
			configChange.Mode = "config"
			current, readErr := e.Backend.Preview(ctx, configChange)
			expected, exists := j.Plan.BeforeScopes["config"]
			actual, readable := current.BeforeScopes["config"]
			if readErr != nil || exists != readable || exists && (expected.Value != actual.Value || expected.Extra != actual.Extra) {
				e.record(&j, "partial", "config_preflight", "STATE_CHANGED", "Saved tuning values changed after the live action; no saved update was submitted.")
				return
			}
		}

		if ctx.Err() != nil {
			e.record(&j, "recovery_required", "interrupted", "INTERRUPTED", "Execution stopped; inspect actual state before retrying.")
			return
		}
		if !e.record(&j, "running", "submit_"+scope, "", "") {
			return
		}
		if err = e.applyPlan(ctx, j.Plan, scope); err != nil {
			state := "recovery_required"
			if j.LiveVerified {
				state = "partial"
			}
			e.record(&j, state, "verify_"+scope, "OUTCOME_UNCERTAIN", "The command did not establish a verified outcome. Inspect actual state before retrying.")
			return
		}
		if !e.record(&j, "verifying", "verify_"+scope, "", "") {
			return
		}
		verified, err := e.verifyPlan(ctx, j.Plan, scope)
		if err != nil || !verified {
			state := "recovery_required"
			if j.LiveVerified {
				state = "partial"
			}
			e.record(&j, state, "verify_"+scope, "NOT_VERIFIED", "The requested state has not been verified. No automatic retry will occur.")
			return
		}
		if scope == "live" {
			j.LiveVerified = true
		} else {
			j.SavedVerified = true
		}
		if !e.record(&j, "running", scope+"_verified", "", "") {
			return
		}
	}
	e.record(&j, "succeeded", "complete", "", "The requested hypervisor state was verified. Guest application behavior may require a separate check.")
}
func (e *Engine) Cancel(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	j, err := e.Store.Get(id)
	if err != nil {
		return err
	}
	if j.State != "queued" {
		return errors.New("only queued operations can be cancelled")
	}
	j.State = "cancelled"
	j.Stage = "cancelled_before_submission"
	j.Updated = time.Now().UTC()
	return e.Store.Update(j)
}

// Resolve acknowledges an interrupted operation after a new inspection; it never replays it.
func (e *Engine) Resolve(ctx context.Context, id, revision string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active {
		return errors.New("wait for the active operation")
	}
	j, err := e.Store.Get(id)
	if err != nil {
		return err
	}
	if j.State != "recovery_required" && j.State != "partial" {
		return errors.New("job does not require recovery")
	}
	currentRevision := ""
	if backend, ok := e.readOnly(j.Plan.Change.Kind); ok {
		inspection, err := backend.InspectReadOnly(ctx, j.Plan)
		if err != nil {
			return err
		}
		currentRevision, _ = inspection["revision"].(string)
	} else if backend, ok := e.workflow(j.Plan.Change.Kind); ok {
		inspection, err := backend.InspectWorkflow(ctx, j)
		if err != nil {
			return err
		}
		if ready, ok := inspection["canResolve"].(bool); ok && !ready {
			return errors.New("resolve the outstanding hypervisor or storage condition before acknowledging this task")
		}
		currentRevision, _ = inspection["revision"].(string)
	} else {
		v, err := e.Backend.VM(ctx, j.Plan.Change.VMID)
		if err != nil {
			return err
		}
		currentRevision = v.RevisionFor(j.Plan.Change)
	}
	if revision == "" || currentRevision != revision {
		return errors.New("inspect current state before acknowledging")
	}
	j.State = "failed"
	j.Stage = "manually_acknowledged"
	j.Message = "The operator acknowledged the observed state. The original operation was not replayed."
	j.Updated = time.Now().UTC()
	return e.Store.Update(j)
}

// Inspect only reads observed state. It never replays an interrupted command.
func (e *Engine) Inspect(ctx context.Context, id string) (map[string]any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	j, err := e.Store.Get(id)
	if err != nil {
		return nil, err
	}
	if j.State != "partial" && j.State != "recovery_required" {
		return nil, errors.New("task does not require recovery inspection")
	}
	if backend, ok := e.readOnly(j.Plan.Change.Kind); ok {
		return backend.InspectReadOnly(ctx, j.Plan)
	}
	if backend, ok := e.workflow(j.Plan.Change.Kind); ok {
		return backend.InspectWorkflow(ctx, j)
	}
	before, err := e.Backend.VM(ctx, j.Plan.Change.VMID)
	if err != nil {
		return nil, err
	}
	scopes := []string{j.Plan.Change.Mode}
	if j.Plan.Change.Mode == "both" {
		scopes = []string{"live", "config"}
	}
	outcomes := map[string]string{}
	for _, scope := range scopes {
		ok, err := e.verifyPlan(ctx, j.Plan, scope)
		if err != nil {
			outcomes[scope] = "unknown"
		} else if ok {
			outcomes[scope] = "verified"
		} else {
			outcomes[scope] = "not_verified"
		}
	}
	after, err := e.Backend.VM(ctx, j.Plan.Change.VMID)
	if err != nil {
		return nil, err
	}
	if before.RevisionFor(j.Plan.Change) != after.RevisionFor(j.Plan.Change) {
		return nil, errors.New("VM changed during recovery inspection")
	}
	return map[string]any{"revision": after.RevisionFor(j.Plan.Change), "outcomes": outcomes}, nil
}

// Observed guest balloon memory may converge asynchronously; guard the requested
// configuration, not that naturally changing observation.
func sameBefore(a, b map[string]model.ScopeValue) bool {
	if len(a) != len(b) {
		return false
	}
	for scope, expected := range a {
		actual, ok := b[scope]
		if !ok || expected.Value != actual.Value || expected.Extra != actual.Extra {
			return false
		}
	}
	return true
}

// Plan-aware adapters verify durable resource identities, including after restart.
type plannedBackend interface {
	ApplyPlan(context.Context, model.Plan, string) error
	VerifyPlan(context.Context, model.Plan, string) (bool, error)
}

func (e *Engine) applyPlan(ctx context.Context, p model.Plan, scope string) error {
	if b, ok := e.Backend.(plannedBackend); ok {
		return b.ApplyPlan(ctx, p, scope)
	}
	return e.Backend.Apply(ctx, p.Change, scope)
}
func (e *Engine) verifyPlan(ctx context.Context, p model.Plan, scope string) (bool, error) {
	if b, ok := e.Backend.(plannedBackend); ok {
		return b.VerifyPlan(ctx, p, scope)
	}
	return e.Backend.Verify(ctx, p.Change, scope)
}
